package workbench

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"testing/fstest"
)

// As the build writes the page (web/index.html, Vite base "./").
const shell = `<!doctype html><head><meta name="workbench-base" content="/"/><script src="./theme-init.js"></script><script type="module" crossorigin src="./assets/app-1.js"></script><link rel="stylesheet" href="./assets/app-1.css"></head>app`

func TestCleanBasePath(t *testing.T) {
	for in, want := range map[string]string{"": "", "/": "", " / ": "", "aw1": "/aw1/", "/aw1": "/aw1/", "/aw1/": "/aw1/", "//a//b.c_d-e/": "/a/b.c_d-e/"} {
		if got, err := CleanBasePath(in); err != nil || got != want {
			t.Errorf("%q: %q %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"/../x/", "/./", "/a b/", "/api/", "/assets/x/", "/__files/", "/a?b/", "/é/", "/x/__files/", "/" + strings.Repeat("a", 201) + "/"} {
		if got, err := CleanBasePath(in); err == nil {
			t.Errorf("%q accepted as %q", in, got)
		}
	}
}

func prefixed(t *testing.T, base string) (*Server, *Manager) {
	t.Helper()
	m, _ := fixture(t)
	if _, err := SaveBasePath(m.store, base); err != nil {
		t.Fatal(err)
	}
	s := NewServer(m, fstest.MapFS{"index.html": {Data: []byte(shell)}, "assets/app-1.js": {Data: []byte("js")}}, "agent.localhost:17880", "")
	if s.initErr != nil {
		t.Fatal(s.initErr)
	}
	return s, m
}

// Under a prefix, the pages, the API and the assets answer there; at the
// root a page address moves there, and the API (the CLI's) still answers.
func TestServedUnderAPathPrefix(t *testing.T) {
	s, _ := prefixed(t, "aw1")
	w := request(t, s, s.Host, "GET", "/aw1/session/codex:1", "", nil)
	if b := w.Body.String(); w.Code != 200 || !strings.Contains(b, `src="/aw1/assets/app-1.js"`) || !strings.Contains(b, `href="/aw1/assets/app-1.css"`) || !strings.Contains(b, `src="/aw1/theme-init.js"`) || !strings.Contains(b, `content="/aw1/"`) {
		t.Fatalf("page: %d %s", w.Code, w.Body.String())
	}
	if w := request(t, s, s.Host, "GET", "/aw1/assets/app-1.js", "", nil); w.Code != 200 || w.Body.String() != "js" {
		t.Fatalf("asset: %d", w.Code)
	}
	if w := request(t, s, s.Host, "GET", "/aw1/api/sessions", "", nil); w.Code != 200 {
		t.Fatalf("API under the prefix: %d", w.Code)
	}
	for path, to := range map[string]string{"/": "/aw1/", "/session/codex:1?x=1": "/aw1/session/codex:1?x=1", "/aw1": "/aw1/", "/favicon.svg": "/aw1/favicon.svg"} {
		w := request(t, s, s.Host, "GET", path, "", nil)
		if w.Code != 302 || w.Header().Get("Location") != to {
			t.Fatalf("%s: %d %q, want %q", path, w.Code, w.Header().Get("Location"), to)
		}
	}
	for _, path := range []string{"/api/auth/status", "/api/sessions"} {
		if w := request(t, s, s.Host, "GET", path, "", nil); w.Code != 200 {
			t.Fatalf("%s at the root: %d", path, w.Code)
		}
	}
	if w := request(t, s, s.Host, "GET", "/assets/app-1.js", "", nil); w.Code != 200 {
		t.Fatalf("an asset at the root is not moved: %d", w.Code)
	}
	// A tunnel to the root moves there too (cloudflared adds its headers).
	if w := fromTunnel(t, s, "ai.example.com", "https://ai.example.com", "GET", "/", ""); w.Code != 302 || w.Header().Get("Location") != "/aw1/" {
		t.Fatalf("tunnel: %d %q", w.Code, w.Header().Get("Location"))
	}
	// Changes at the root are not moved (a redirect would drop the body),
	// nor answered with the page.
	if w := request(t, s, s.Host, "POST", "/session/x", "", nil); w.Code != 405 {
		t.Fatalf("a POST to a page address: %d", w.Code)
	}
}

// Without a prefix nothing moves, and the page names the root.
func TestRootIsTheDefault(t *testing.T) {
	s, _ := prefixed(t, "")
	w := request(t, s, s.Host, "GET", "/session/a", "", nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `src="/assets/app-1.js"`) {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if s.cookiePath() != "/" || strings.Contains(s.basicChallenge(), "(") {
		t.Fatalf("root: %q %q", s.cookiePath(), s.basicChallenge())
	}
}

// The sign-in cookie and the password prompt belong to the prefix, so
// workbenches sharing a host name keep their sign-ins apart.
func TestSignInBelongsToThePrefix(t *testing.T) {
	s, _ := prefixed(t, "/aw1/")
	setAccess(t, s, `{"remoteAccess":"pairing"}`)
	code := secrets(t, s)["pairingCode"]
	body, _ := json.Marshal(map[string]string{"code": code})
	w := lan(t, s, "POST", "/aw1/api/login", string(body), nil)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].Path != "/aw1/" {
		t.Fatalf("login: %d %v", w.Code, w.Result().Cookies())
	}
	if w := lan(t, s, "GET", "/aw1/api/sessions", "", w.Result().Cookies()[0]); w.Code != 200 {
		t.Fatalf("signed in under the prefix: %d", w.Code)
	}
	if !strings.Contains(s.basicChallenge(), `realm="Agent Workbench (agent-workbench /aw1/)"`) {
		t.Fatalf("realm: %s", s.basicChallenge())
	}
}

// The device that changes the prefix stays signed in under the new one.
func TestPrefixChangeKeepsTheSignIn(t *testing.T) {
	s, _ := prefixed(t, "/aw1/")
	setAccess(t, s, `{"remoteAccess":"pairing"}`)
	body, _ := json.Marshal(map[string]string{"code": secrets(t, s)["pairingCode"]})
	cookie := lan(t, s, "POST", "/aw1/api/login", string(body), nil).Result().Cookies()[0]
	w := lan(t, s, "PUT", "/aw1/api/settings/base-path", `{"basePath":"/aw2/"}`, cookie)
	if w.Code != 200 || len(w.Result().Cookies()) != 1 || w.Result().Cookies()[0].Path != "/aw2/" || w.Result().Cookies()[0].Value != cookie.Value {
		t.Fatalf("%d %v", w.Code, w.Result().Cookies())
	}
}

// Settings changes the prefix at once; the old one is gone.
func TestPrefixChangesFromSettings(t *testing.T) {
	s, m := prefixed(t, "/aw1/")
	w := request(t, s, s.Host, "PUT", "/aw1/api/settings/base-path", `{"basePath":"/tools/aw2"}`, nil)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"basePath":"/tools/aw2/"`) {
		t.Fatalf("save: %d %s", w.Code, w.Body.String())
	}
	if got, _ := loadBasePath(m.store.db); got != "/tools/aw2/" {
		t.Fatalf("saved %q", got)
	}
	if w := request(t, s, s.Host, "GET", "/tools/aw2/", "", nil); w.Code != 200 || !strings.Contains(w.Body.String(), `"/tools/aw2/"`) {
		t.Fatalf("new prefix: %d", w.Code)
	}
	// The old prefix stays an alias: pages open there keep working, and
	// their addresses move.
	if w := request(t, s, s.Host, "GET", "/aw1/session/a%2Fb?x=1", "", nil); w.Code != 302 || w.Header().Get("Location") != "/tools/aw2/session/a%2Fb?x=1" {
		t.Fatalf("old prefix: %d %q", w.Code, w.Header().Get("Location"))
	}
	if w := request(t, s, s.Host, "GET", "/aw1/api/sessions", "", nil); w.Code != 200 {
		t.Fatalf("old prefix API: %d", w.Code)
	}
	if w := request(t, s, s.Host, "PUT", "/tools/aw2/api/settings/base-path", `{"basePath":"/api/"}`, nil); w.Code != 400 {
		t.Fatalf("refused prefix: %d", w.Code)
	}
	if w := request(t, s, s.Host, "PUT", "/tools/aw2/api/settings/base-path", `{"basePath":""}`, nil); w.Code != 200 {
		t.Fatalf("back to the root: %d", w.Code)
	}
	if w := request(t, s, s.Host, "GET", "/session/a", "", nil); w.Code != 200 {
		t.Fatalf("root again: %d", w.Code)
	}
	if w := request(t, s, s.Host, "GET", "/tools/aw2/session/a", "", nil); w.Code != 302 || w.Header().Get("Location") != "/session/a" {
		t.Fatalf("old prefix to the root: %d %q", w.Code, w.Header().Get("Location"))
	}
}

// The page the build starts from has what basePage fills in.
func TestThePageNamesItsFilesRelatively(t *testing.T) {
	data, err := os.ReadFile("../../web/index.html")
	if err != nil {
		t.Fatal(err)
	}
	page := string(data)
	for _, want := range []string{`<meta name="workbench-base" content="/"/>`, `src="./theme-init.js"`, `href="./favicon.svg"`} {
		if !strings.Contains(page, want) {
			t.Fatalf("web/index.html lacks %s", want)
		}
	}
	if strings.Contains(page, "<base") {
		t.Fatal("web/index.html has a <base>")
	}
	out := string(basePage(data, "/aw1/"))
	if !strings.Contains(out, `src="/aw1/theme-init.js"`) || !strings.Contains(out, `content="/aw1/"`) {
		t.Fatal(out)
	}
}
