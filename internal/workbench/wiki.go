package workbench

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The wiki browser (docs/architecture.md#wiki-browser): the page reads the
// whole shared wiki of the repository of assistants in one answer and works
// out links, backlinks, search and the graph itself. It only reads: Moss
// keeps the wiki, and the page sends the user to Moss for changes.

const wikiDir = "shared/wiki"

// Bounds on one answer: the wiki is a few hundred KB of Markdown, and a page
// over the editor's limit is not one a person reads.
const (
	wikiMaxPages = 2000
	wikiMaxBytes = 16 << 20
)

var errWikiOutside = errors.New("the path is outside the wiki")

// WikiPage is one Markdown file of the wiki; Path is relative to the wiki,
// with forward slashes.
type WikiPage struct {
	Path  string `json:"path"`
	Size  int64  `json:"size"`
	MTime int64  `json:"mtime"`
	Text  string `json:"text"`
}

type Wiki struct {
	// Root is the wiki's folder, links followed: the page resolves links
	// written as absolute paths against it. Empty while there is no wiki.
	Root      string     `json:"root"`
	Pages     []WikiPage `json:"pages"`
	Truncated bool       `json:"truncated,omitempty"`
}

// wikiRoot is the wiki's folder, links followed, once it is known to be
// inside the repository of assistants; "" (no error) while it is missing.
func (m *Manager) wikiRoot() (string, error) {
	root := m.assistantsRoot()
	if root == "" {
		return "", errNoAssistants
	}
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(wikiDir)))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !underDir(root, real) {
		return "", errWikiOutside
	}
	return real, nil
}

// underDir: p is under dir (not dir itself).
func underDir(dir, p string) bool {
	rel, err := filepath.Rel(dir, p)
	return err == nil && rel != "." && filepath.IsLocal(rel)
}

type wikiEntry struct {
	path, full string
	info       fs.FileInfo
}

// wikiEntries lists the wiki's Markdown files, sorted by path. Folders whose
// name starts with a dot (an editor's settings) are left out, folder links
// are not followed, and a file link counts only when it stays in the wiki.
func wikiEntries(root string) (entries []wikiEntry, truncated bool, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			// An unreadable folder is skipped, not the whole wiki.
			if d != nil && d.IsDir() && p != root {
				return fs.SkipDir
			}
			return err
		}
		if d.IsDir() {
			if p != root && strings.HasPrefix(d.Name(), ".") {
				return fs.SkipDir
			}
			return nil
		}
		if !strings.EqualFold(filepath.Ext(d.Name()), ".md") || strings.HasPrefix(d.Name(), ".") {
			return nil
		}
		full := p
		if d.Type()&fs.ModeSymlink != 0 {
			real, err := filepath.EvalSymlinks(p)
			if err != nil || !underDir(root, real) {
				return nil
			}
			full = real
		}
		// Stat, not open: a FIFO would wait for a writer.
		info, err := os.Stat(full)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		if len(entries) == wikiMaxPages {
			truncated = true
			return fs.SkipAll
		}
		rel, _ := filepath.Rel(root, p)
		entries = append(entries, wikiEntry{filepath.ToSlash(rel), full, info})
		return nil
	})
	sort.Slice(entries, func(i, j int) bool { return entries[i].path < entries[j].path })
	return entries, truncated, err
}

// wikiTag names one version of the whole wiki: every page's path, size and
// time, so an unchanged wiki costs a 304.
func wikiTag(root string, entries []wikiEntry) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", root)
	for _, e := range entries {
		fmt.Fprintf(h, "%s\x00%d\x00%d\x00", e.path, e.info.Size(), e.info.ModTime().UnixNano())
	}
	return `"w-` + hex.EncodeToString(h.Sum(nil)[:12]) + `"`
}

// readWikiPages reads the entries' text. A page that is not UTF-8 text or is
// over the editor's limit is left out; past the total budget the rest are.
func readWikiPages(entries []wikiEntry) (pages []WikiPage, truncated bool) {
	pages = []WikiPage{}
	var total int64
	for _, e := range entries {
		if e.info.Size() > textEditMax {
			continue
		}
		if total+e.info.Size() > wikiMaxBytes {
			return pages, true
		}
		f, err := os.Open(e.full)
		if err != nil {
			continue
		}
		data, err := io.ReadAll(io.LimitReader(f, textEditMax+1))
		f.Close()
		if err != nil || len(data) > textEditMax || !looksText(data, true) {
			continue
		}
		total += int64(len(data))
		pages = append(pages, WikiPage{e.path, int64(len(data)), e.info.ModTime().UnixMilli(), string(data)})
	}
	return pages, false
}

// wikiFile is the file a path relative to the wiki names, links followed,
// when it stays in the wiki.
func (m *Manager) wikiFile(path string) (string, error) {
	root, err := m.wikiRoot()
	if err != nil {
		return "", err
	}
	if root == "" {
		return "", fs.ErrNotExist
	}
	rel := filepath.FromSlash(strings.TrimPrefix(path, "/"))
	if !filepath.IsLocal(rel) {
		return "", errWikiOutside
	}
	real, err := filepath.EvalSymlinks(filepath.Join(root, rel))
	if err != nil {
		return "", err
	}
	if !underDir(root, real) {
		return "", errWikiOutside
	}
	return real, nil
}

// wikiAPI: GET /api/wiki is the whole wiki; GET /api/wiki/media?path= one of
// its images or videos, served as /api/media serves a session's.
func (s *Server) wikiAPI(w http.ResponseWriter, r *http.Request, path string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "The wiki is read here, not changed.", http.StatusMethodNotAllowed)
		return
	}
	if path == "wiki/media" {
		f, info, mime, ok := openMediaAt(w, r, r.URL.Query().Get("path"), s.Manager.wikiFile)
		if !ok {
			return
		}
		defer f.Close()
		mediaHeaders(w, mime)
		revalidate(w, info)
		http.ServeContent(w, r, "", info.ModTime(), f)
		return
	}
	root, err := s.Manager.wikiRoot()
	if err != nil {
		wikiError(w, err)
		return
	}
	wiki := Wiki{Root: root, Pages: []WikiPage{}}
	if root != "" {
		entries, truncated, err := wikiEntries(root)
		if err != nil {
			wikiError(w, err)
			return
		}
		tag := wikiTag(root, entries)
		w.Header().Set("Cache-Control", "private, no-cache")
		w.Header().Set("ETag", tag)
		if match := r.Header.Get("If-None-Match"); match != "" && match == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		var over bool
		wiki.Pages, over = readWikiPages(entries)
		wiki.Truncated = truncated || over
	}
	writeJSON(w, wiki)
}

func wikiError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, errNoAssistants):
		http.Error(w, "Set up assistants first: the wiki is kept in their repository.", http.StatusNotFound)
	case errors.Is(err, errWikiOutside):
		http.Error(w, "The wiki folder leads outside the repository of assistants.", http.StatusForbidden)
	case errors.Is(err, fs.ErrPermission):
		http.Error(w, "The wiki can't be read.", http.StatusForbidden)
	default:
		http.Error(w, "Wiki: "+err.Error(), http.StatusInternalServerError)
	}
}
