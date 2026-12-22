package workbench

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

// A 1×1 PNG, enough for the media endpoint's sniffing.
var tinyPNG = []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\rIDATx\x9cc\xf8\x0f\x00\x00\x01\x01\x00\x05\x18\xd8N\x00\x00\x00\x00IEND\xaeB`\x82")

func wikiServer(t *testing.T) (*Server, string) {
	t.Helper()
	s, _, root := snippetsServer(t)
	wiki := filepath.Join(root, "shared", "wiki")
	if err := os.MkdirAll(wiki, 0o755); err != nil {
		t.Fatal(err)
	}
	return s, wiki
}

func getWiki(t *testing.T, s *Server) (int, Wiki, string) {
	t.Helper()
	w := request(t, s, s.Host, "GET", "/api/wiki", "", nil)
	var v Wiki
	if w.Code == 200 {
		if err := json.Unmarshal(w.Body.Bytes(), &v); err != nil {
			t.Fatal(err)
		}
	}
	return w.Code, v, w.Header().Get("ETag")
}

func wikiPaths(v Wiki) string {
	var ps []string
	for _, p := range v.Pages {
		ps = append(ps, p.Path)
	}
	return strings.Join(ps, " ")
}

func TestWikiListsItsMarkdownPages(t *testing.T) {
	s, wiki := wikiServer(t)
	write := func(rel, text string) {
		p := filepath.Join(wiki, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("index.md", "# Index\n\n- [Topic](topic.md)\n")
	write("topic.md", "# Topic\n")
	write("work/notes.MD", "# Notes\n")
	write("assets/a.png", string(tinyPNG))
	write("readme.txt", "not a page")
	write(".obsidian/workspace.md", "an editor's settings")
	write(".hidden.md", "hidden")
	write("binary.md", "caf\xe9")

	code, v, tag := getWiki(t, s)
	if code != 200 || tag == "" {
		t.Fatalf("GET: %d %q", code, tag)
	}
	if got := wikiPaths(v); got != "index.md topic.md work/notes.MD" {
		t.Fatalf("pages: %q", got)
	}
	if v.Pages[0].Text != "# Index\n\n- [Topic](topic.md)\n" || v.Pages[0].Size != int64(len(v.Pages[0].Text)) || v.Pages[0].MTime == 0 {
		t.Fatalf("page: %+v", v.Pages[0])
	}
	if real, _ := filepath.EvalSymlinks(wiki); v.Root != real || v.Truncated {
		t.Fatalf("root %q truncated %v", v.Root, v.Truncated)
	}

	// Unchanged: a 304 without the pages; a change: a new tag.
	r := httptest.NewRequest("GET", "http://"+s.Host+"/api/wiki", nil)
	r.Host, r.RemoteAddr = s.Host, "127.0.0.1:1234"
	r.Header.Set("If-None-Match", tag)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 304 || w.Body.Len() != 0 {
		t.Fatalf("revalidate: %d %q", w.Code, w.Body.String())
	}
	write("topic.md", "# Topic, longer\n")
	if _, _, again := getWiki(t, s); again == tag {
		t.Fatal("same tag after a change")
	}
}

func TestWikiIsReadOnlyAndNeedsAssistants(t *testing.T) {
	s, _ := wikiServer(t)
	for _, method := range []string{"PUT", "POST", "DELETE"} {
		if w := request(t, s, s.Host, method, "/api/wiki", "x", nil); w.Code != 405 {
			t.Fatalf("%s: %d", method, w.Code)
		}
	}
	s2, _ := authServer(t)
	if w := request(t, s2, s2.Host, "GET", "/api/wiki", "", nil); w.Code != 404 {
		t.Fatalf("without assistants: %d", w.Code)
	}
	// A missing wiki is an empty one.
	s3, _, _ := snippetsServer(t)
	code, v, _ := getWiki(t, s3)
	if code != 200 || v.Root != "" || len(v.Pages) != 0 {
		t.Fatalf("no wiki yet: %d %+v", code, v)
	}
}

func TestWikiStaysInsideTheWiki(t *testing.T) {
	posixOnly(t)
	s, wiki := wikiServer(t)
	outside := realTempDir(t)
	_ = os.WriteFile(filepath.Join(outside, "secret.md"), []byte("secret"), 0o600)
	_ = os.WriteFile(filepath.Join(outside, "secret.png"), tinyPNG, 0o600)
	_ = os.WriteFile(filepath.Join(wiki, "page.md"), []byte("# Page"), 0o644)
	_ = os.WriteFile(filepath.Join(wiki, "pic.png"), tinyPNG, 0o644)
	_ = os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(wiki, "leak.md"))
	_ = os.Symlink(outside, filepath.Join(wiki, "away"))
	_ = os.Symlink(filepath.Join(wiki, "page.md"), filepath.Join(wiki, "alias.md"))
	_ = os.Symlink(filepath.Join(outside, "secret.png"), filepath.Join(wiki, "leak.png"))

	_, v, _ := getWiki(t, s)
	if got := wikiPaths(v); got != "alias.md page.md" {
		t.Fatalf("pages: %q", got)
	}

	media := func(path string) int {
		return request(t, s, s.Host, "GET", "/api/wiki/media?path="+path, "", nil).Code
	}
	w := request(t, s, s.Host, "GET", "/api/wiki/media?path=pic.png", "", nil)
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" ||
		!strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox") || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("media: %d %v", w.Code, w.Header())
	}
	for _, p := range []string{"leak.png", "away/secret.png", "../../../" + filepath.Base(outside) + "/secret.png", filepath.Join(outside, "secret.png")} {
		if code := media(p); code == 200 {
			t.Fatalf("served %s", p)
		}
	}
	if code := media("page.md"); code != 415 {
		t.Fatalf("media of a page: %d", code)
	}
	if code := media("gone.png"); code != 404 {
		t.Fatalf("missing media: %d", code)
	}

	// The wiki folder itself leads out of the repository.
	s2, _, root := snippetsServer(t)
	_ = os.MkdirAll(filepath.Join(root, "shared"), 0o755)
	_ = os.Symlink(outside, filepath.Join(root, "shared", "wiki"))
	if w := request(t, s2, s2.Host, "GET", "/api/wiki", "", nil); w.Code != 403 {
		t.Fatalf("wiki leading out: %d", w.Code)
	}
}

func TestWikiNeedsSignInFromElsewhere(t *testing.T) {
	m, _ := fixture(t)
	root := realTempDir(t)
	_ = os.MkdirAll(filepath.Join(root, "shared", "wiki"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "shared", "wiki", "page.md"), []byte("# Private"), 0o644)
	if err := m.store.setting("assistants", assistantsSetting{Root: root}); err != nil {
		t.Fatal(err)
	}
	s := pairedServer(m, fstest.MapFS{"index.html": {Data: []byte("app")}}, "magi.localhost:17880", "pair")
	if w := lan(t, s, "GET", "/api/wiki", "", nil); w.Code != 401 || strings.Contains(w.Body.String(), "Private") {
		t.Fatalf("unsigned wiki: %d", w.Code)
	}
}
