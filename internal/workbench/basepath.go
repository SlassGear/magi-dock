package workbench

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

// A workbench can be served under a path prefix (docs/install.md#under-a-path):
// a reverse proxy forwards https://example.com/aw1/… unchanged, and several
// workbenches share one host name. The prefix is a setting of the data
// folder ("/aw1/"; "" is the root), changed in Settings or by serve
// --base-path, and applies at once.
//
// Requests under the prefix are served with it taken off; at the root, the
// API and file grants still answer (the CLI and pages opened before a
// change), and a page address moves to the prefix, so this computer's
// address and a tunnel to the root keep working.

// CleanBasePath checks a prefix and gives it as "/a/b/", or "" for the root.
func CleanBasePath(v string) (string, error) {
	v = strings.TrimSpace(v)
	segs := []string{}
	for _, s := range strings.Split(v, "/") {
		if s != "" {
			segs = append(segs, s)
		}
	}
	if len(segs) == 0 {
		return "", nil
	}
	for _, s := range segs {
		if s == "." || s == ".." || strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._-") != "" {
			return "", errors.New("a path prefix is made of letters, digits, '.', '_' and '-' between slashes")
		}
		if s == strings.Trim(filesPrefix, "/") {
			// The page finds a file grant's folder by this name (frameHistory.ts).
			return "", errors.New("a path prefix can't hold /" + s + "/")
		}
	}
	switch segs[0] {
	case "api", "assets", strings.Trim(filesPrefix, "/"):
		// Addresses the workbench answers at the root.
		return "", errors.New("a path prefix can't start with /" + segs[0] + "/")
	}
	if len(v) > 200 {
		return "", errors.New("a path prefix is at most 200 characters")
	}
	return "/" + strings.Join(segs, "/") + "/", nil
}

func loadBasePath(db *sql.DB) (string, error) {
	var v string
	err := db.QueryRow("SELECT value FROM settings WHERE key='base_path'").Scan(&v)
	if err == sql.ErrNoRows {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if v, err = CleanBasePath(v); err != nil {
		// A bad value saved by hand: the root, where the page can fix it.
		return "", nil
	}
	return v, nil
}

// SaveBasePath sets the prefix of the workbench keeping its data in store,
// for serve --base-path; a running one reads it when it starts.
func SaveBasePath(store *Store, v string) (string, error) {
	v, err := CleanBasePath(v)
	if err != nil {
		return "", err
	}
	return v, saveSettings(store.db, map[string]string{"base_path": v})
}

// basePath is the prefix in force.
func (s *Server) basePath() string {
	v, _ := s.base.Load().(string)
	return v
}

// cookiePath scopes the sign-in cookie to this workbench's pages.
func (s *Server) cookiePath() string {
	if b := s.basePath(); b != "" {
		return b
	}
	return "/"
}

// underBase takes the prefix off a request under it. Otherwise it answers
// a page address with a move to the prefix, and says whether it did. The
// prefix in force before a change from Settings stays an alias until the
// workbench restarts: pages still open there keep working, and their
// addresses move.
func (s *Server) underBase(w http.ResponseWriter, r *http.Request) (moved bool) {
	base := s.basePath()
	if base == "" && s.oldBase() == "" {
		return false
	}
	p := r.URL.Path
	if base != "" && p+"/" == base {
		// The prefix without its slash: the page's relative addresses need it.
		http.Redirect(w, r, base+query(r), http.StatusFound)
		return true
	}
	from := ""
	for _, b := range []string{base, s.oldBase()} {
		if b != "" && strings.HasPrefix(p, b) {
			from = b
			break
		}
	}
	if from == "" && base == "" {
		// At the root, where the pages are.
		return false
	}
	if from != "" {
		strip(r, from)
		if from == base {
			return false
		}
	}
	page := r.Method == "GET" || r.Method == "HEAD"
	p = r.URL.Path
	if !page || strings.HasPrefix(p, "/api/") || strings.HasPrefix(p, filesPrefix) || strings.HasPrefix(p, "/assets/") {
		return false
	}
	if from != "" {
		// From the old prefix: the sign-in moves with the page.
		s.mu.Lock()
		if s.validSessionLocked(r) {
			c, _ := r.Cookie(sessionCookie)
			s.sessionCookie(w, c.Value)
		}
		s.mu.Unlock()
	}
	to := strings.TrimSuffix(base, "/") + r.URL.EscapedPath()
	http.Redirect(w, r, to+query(r), http.StatusFound)
	return true
}

func strip(r *http.Request, base string) {
	r.URL.Path = "/" + strings.TrimPrefix(r.URL.Path, base)
	if r.URL.RawPath != "" {
		if raw, ok := strings.CutPrefix(r.URL.RawPath, base); ok {
			r.URL.RawPath = "/" + raw
		} else {
			r.URL.RawPath = ""
		}
	}
}

// oldBase is the prefix before the last change from Settings.
func (s *Server) oldBase() string {
	v, _ := s.prevBase.Load().(string)
	return v
}

func query(r *http.Request) string {
	if r.URL.RawQuery == "" {
		return ""
	}
	return "?" + r.URL.RawQuery
}

// basePage fills the prefix into the page: its own files, which the build
// names relative to the page ("./assets/…"), are named under the prefix, so
// they load from any address of the page (no <base>: it would also move
// "#name" links and SVG url(#id) references); its scripts read the prefix
// from the meta tag (the CSP allows no inline script).
func basePage(page []byte, base string) []byte {
	if base == "" {
		base = "/"
	}
	out := strings.NewReplacer(
		`src="./`, `src="`+base,
		`href="./`, `href="`+base,
		`<meta name="workbench-base" content="/"/>`, `<meta name="workbench-base" content="`+base+`"/>`,
	).Replace(string(page))
	return []byte(out)
}
