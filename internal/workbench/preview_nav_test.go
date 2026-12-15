package workbench

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// A page a file preview serves to a frame ends with the panel's script;
// other files, and the page opened in a tab of its own, are left as they are.
func TestFilePreviewPagesTellThePanelWhereTheyAre(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		"a.html":    "<!doctype html><a href=b.html>b</a>",
		"notes":     "<!DOCTYPE html><p>no extension</p>",
		"app.js":    "console.log(1)",
		"doc.xhtml": `<html xmlns="http://www.w3.org/1999/xhtml"/>`,
		"big.html":  "<p>" + strings.Repeat("a", previewNavMax),
	} {
		os.WriteFile(filepath.Join(root, name), []byte(body), 0o600)
	}
	p := &Preview{root: root, Entry: "/a.html"}
	get := func(path, dest string, header ...string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "/"+path, nil)
		if dest != "" {
			r.Header.Set("Sec-Fetch-Dest", dest)
		}
		for i := 0; i+1 < len(header); i += 2 {
			r.Header.Set(header[i], header[i+1])
		}
		w := httptest.NewRecorder()
		p.serveFile(w, r, path, true)
		return w
	}
	for _, dest := range []string{"iframe", ""} {
		w := get("a.html", dest)
		body := w.Body.String()
		if w.Code != 200 || body != "<!doctype html><a href=b.html>b</a>"+previewNavScript || strings.Count(body, "aw-preview-nav") != 1 {
			t.Fatalf("framed page (%q): %d %q", dest, w.Code, body)
		}
		if w.Header().Get("Content-Length") != strconv.Itoa(len(body)) || !strings.HasSuffix(w.Header().Get("ETag"), `-nav"`) || w.Header().Get("Vary") != "Sec-Fetch-Dest" {
			t.Fatalf("headers: %v", w.Header())
		}
		if !strings.HasPrefix(w.Header().Get("Content-Security-Policy"), "sandbox") {
			t.Fatalf("sandbox lost: %v", w.Header())
		}
	}
	if body := get("notes", "iframe").Body.String(); !strings.HasSuffix(body, previewNavScript) {
		t.Fatalf("sniffed page: %q", body)
	}
	for _, c := range []struct{ path, dest string }{{"a.html", "document"}, {"app.js", "iframe"}, {"doc.xhtml", "iframe"}, {"big.html", "iframe"}} {
		if w := get(c.path, c.dest); w.Code != 200 || strings.Contains(w.Body.String(), "aw-preview-nav") {
			t.Errorf("%s as %q: %d, script added", c.path, c.dest, w.Code)
		}
	}
	// A range is taken from the page as served.
	if w := get("a.html", "iframe", "Range", "bytes=0-14"); w.Code != 206 || w.Body.String() != "<!doctype html>" {
		t.Fatalf("range: %d %q", w.Code, w.Body.String())
	}
}

// A service preview's HTML for a frame gets the script too, uncompressed;
// other answers pass through unchanged.
func TestServicePreviewPagesTellThePanelWhereTheyAre(t *testing.T) {
	encodings := make(chan string, 8)
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		encodings <- r.Header.Get("Accept-Encoding")
		switch r.URL.Path {
		case "/":
			// Compressed when asked: the workbench's own request decodes it.
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("ETag", `"v1"`)
			if r.Header.Get("Accept-Encoding") == "gzip" {
				w.Header().Set("Content-Encoding", "gzip")
				z := gzip.NewWriter(w)
				io.WriteString(z, "<!doctype html><h1>app</h1>")
				z.Close()
				return
			}
			io.WriteString(w, "<!doctype html><h1>app</h1>")
		case "/data":
			w.Header().Set("Content-Type", "application/json")
			io.WriteString(w, `{"a":1}`)
		case "/zipped":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Encoding", "gzip")
			z := gzip.NewWriter(w)
			io.WriteString(z, "<p>zipped</p>")
			z.Close()
		}
	}))
	defer up.Close()
	m, _ := fixture(t)
	v, _ := m.Create("codex", t.TempDir(), "")
	p, err := m.CreatePreview(v.ID, "service", "", "", up.URL, "", 0, "agent.localhost:17880")
	if err != nil {
		t.Fatal(err)
	}
	get := func(path, dest string) (*http.Response, string, string) {
		r := httptest.NewRequest("GET", p.URL+path, nil)
		r.Header.Set("Accept-Encoding", "gzip")
		if dest != "" {
			r.Header.Set("Sec-Fetch-Dest", dest)
		}
		w := httptest.NewRecorder()
		p.ServeHTTP(w, r)
		b, _ := io.ReadAll(w.Result().Body)
		return w.Result(), string(b), <-encodings
	}
	resp, body, _ := get("/", "iframe")
	if body != "<!doctype html><h1>app</h1>"+previewNavScript || resp.Header.Get("Content-Length") != strconv.Itoa(len(body)) || resp.Header.Get("Content-Encoding") != "" {
		t.Fatalf("framed page: %q %v", body, resp.Header)
	}
	// Opened in a tab of its own: as the service sent it, compression asked.
	if _, body, enc := get("/", "document"); strings.Contains(body, "aw-preview-nav") || enc != "gzip" {
		t.Fatalf("top-level page: %q %q", body, enc)
	}
	if _, body, _ := get("/data", "iframe"); body != `{"a":1}` {
		t.Fatalf("json: %q", body)
	}
	if resp, body, _ := get("/zipped", "document"); resp.Header.Get("Content-Encoding") != "gzip" || strings.Contains(body, "aw-preview-nav") {
		t.Fatalf("compressed page: %v", resp.Header)
	}
}
