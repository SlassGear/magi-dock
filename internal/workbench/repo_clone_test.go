package workbench

import (
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// usersRepository makes, on "another computer", a repository of assistants
// with one installed from a catalog (mail: its definition is not committed)
// and one of the user's own (quark), and returns its address as a bare
// clone, as the user's private repository is.
func usersRepository(t *testing.T) (catalog, url string) {
	t.Helper()
	m, root, _, cat := installFixture(t)
	if _, err := m.InstallAssistant(cat, "mail", "", "claude"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.NewAssistant("Quark", "quark", "claude", "per-task"); err != nil {
		t.Fatal(err)
	}
	if in := tracked(t, root); in["mail/assistant.toml"] || !in["quark/assistant.toml"] {
		t.Fatalf("tracked %v", in)
	}
	bare := filepath.Join(t.TempDir(), "assistants.git")
	if out, err := exec.Command("git", "clone", "-q", "--bare", root, bare).CombinedOutput(); err != nil {
		t.Fatalf("bare: %s", out)
	}
	return cat, "file://" + bare
}

func assistantNames(m *Manager) string {
	names := []string{}
	for _, a := range m.Assistants() {
		names = append(names, a.Dir)
	}
	return strings.Join(names, ",")
}

// On a new computer set up with Moss only, the user's repository takes the
// folder's place at once: every assistant is there, the catalog's
// definitions back, without a restart.
func TestUsersRepositoryOnANewComputer(t *testing.T) {
	_, url := usersRepository(t)
	m, _ := fixture(t)
	if _, err := m.setUp(filepath.Join(t.TempDir(), "assistants"), "claude", "", "en"); err != nil {
		t.Fatal(err)
	}
	root := m.assistantsRoot()
	before, _ := gitRun(root, "rev-parse", "HEAD")
	if got := assistantNames(m); got != "main" {
		t.Fatalf("fresh: %s", got)
	}
	out, err := m.UseRepository(url)
	if err != nil {
		t.Fatal(err)
	}
	if got := assistantNames(m); got != "main,mail,quark" {
		t.Fatalf("after: %s (%+v)", got, out)
	}
	if out.Branch == "" || out.Kept == "" || len(out.Assistants) != 3 || len(out.Missing) != 0 {
		t.Fatalf("result %+v", out)
	}
	if _, err := os.Stat(filepath.Join(root, "mail", "tools", "fetch.py")); err != nil {
		t.Fatal("mail's definition did not come back")
	}
	if kept, _ := gitRun(root, "rev-parse", out.Kept); kept != before {
		t.Fatalf("kept %q, had %q", kept, before)
	}
	if up, err := gitRun(root, "rev-parse", "--abbrev-ref", "@{upstream}"); err != nil || strings.TrimSpace(up) != "origin/"+out.Branch {
		t.Fatalf("upstream %q %v", up, err)
	}
	// Definitions as the catalog has them stay out of the index.
	if in := tracked(t, root); in["mail/assistant.toml"] {
		t.Fatal("mail's definition was committed")
	}
	// Again: the same remote is only read again; another is refused.
	if out, err := m.UseRepository(url); err != nil || !out.Already {
		t.Fatalf("again: %+v %v", out, err)
	}
	if _, err := m.UseRepository("file:///elsewhere.git"); err == nil || !strings.Contains(err.Error(), "already uses") {
		t.Fatalf("another remote: %v", err)
	}
}

// An empty remote gets this repository: it becomes the backup.
func TestUsersRepositoryEmptyRemote(t *testing.T) {
	m, root, _, _ := installFixture(t)
	bare := filepath.Join(t.TempDir(), "empty.git")
	if out, err := exec.Command("git", "init", "-q", "--bare", bare).CombinedOutput(); err != nil {
		t.Fatalf("bare: %s", out)
	}
	out, err := m.UseRepository("file://" + bare)
	if err != nil || !out.Pushed || out.Kept != "" {
		t.Fatalf("empty remote: %+v %v", out, err)
	}
	local, _ := gitRun(root, "rev-parse", "HEAD")
	remote, _ := gitRun(bare, "rev-parse", "HEAD")
	if local != remote {
		t.Fatalf("pushed %q, have %q", remote, local)
	}
}

// Not set up yet: the repository is cloned to ~/assistants and set up.
func TestUsersRepositoryBeforeSettingUp(t *testing.T) {
	_, url := usersRepository(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	m, _ := fixture(t)
	out, err := m.UseRepository(url)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := filepath.EvalSymlinks(filepath.Join(home, "assistants"))
	if out.Root != want || assistantNames(m) != "main,mail,quark" {
		t.Fatalf("result %+v, assistants %s", out, assistantNames(m))
	}
}

func TestUsersRepositoryRefusesOptions(t *testing.T) {
	m, _ := fixture(t)
	for _, url := range []string{"", "--upload-pack=x", "a b", "https://ghp_token@github.com/you/a.git", "https://you:pw@github.com/you/a.git", "ssh://you:pw@host/a.git"} {
		if _, err := m.UseRepository(url); err == nil {
			t.Fatalf("%q taken", url)
		}
	}
}

// A repository cloned by hand: Reload brings the installed assistants'
// definitions back, as starting does.
func TestReloadRestoresDefinitions(t *testing.T) {
	cat, url := usersRepository(t)
	m, _ := fixture(t)
	m.SetCatalogSources([]CatalogSource{{URL: cat}})
	root := filepath.Join(t.TempDir(), "assistants")
	if out, err := exec.Command("git", "clone", "-q", url, root).CombinedOutput(); err != nil {
		t.Fatalf("clone: %s", out)
	}
	if _, err := m.setUp(root, "claude", "", "en"); err != nil {
		t.Fatal(err)
	}
	root = m.assistantsRoot()
	os.Remove(filepath.Join(root, "mail", "assistant.toml"))
	m.assistantsChanged()
	if got := assistantNames(m); got != "main,quark" {
		t.Fatalf("without mail's file: %s", got)
	}
	s := NewServer(m, nil, "magi.localhost:17880", "")
	if err := s.writeAgentToken(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:17880/api/local/assistants/reload", nil)
	r.RemoteAddr = "127.0.0.1:4000"
	r.Header.Set(agentHeader, s.agentToken)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 200 || assistantNames(m) != "main,mail,quark" {
		t.Fatalf("reload %d %s: %s", w.Code, w.Body, assistantNames(m))
	}
}

// A checkout that fails leaves the repository as it was: same branch and
// commit, its changes uncommitted, no kept branch.
func TestSwitchingBackWhenTheCheckoutFails(t *testing.T) {
	m, root, _, _ := installFixture(t)
	head, _ := gitRun(root, "rev-parse", "HEAD")
	branch, _ := gitRun(root, "symbolic-ref", "--short", "HEAD")
	os.WriteFile(filepath.Join(root, "main", "state", "wip.md"), []byte("x"), 0o644)
	if _, err := m.switchTo(root, "file:///x.git", "nope"); err == nil {
		t.Fatal("checked out a branch origin does not have")
	}
	now, _ := gitRun(root, "rev-parse", "HEAD")
	cur, _ := gitRun(root, "symbolic-ref", "--short", "HEAD")
	st, _ := gitRun(root, "status", "--porcelain")
	branches, _ := gitRun(root, "branch", "--list", "before-clone-*")
	if now != head || cur != branch || st != "?? main/state/wip.md\n" || strings.TrimSpace(branches) != "" {
		t.Fatalf("head %q→%q, branch %q→%q, status %q, kept %q", head, now, branch, cur, st, branches)
	}
}

// Only Moss (or the user in a terminal) may bring in a repository.
func TestCloneOnlyFromMoss(t *testing.T) {
	m, _, _, _ := installFixture(t)
	s := NewServer(m, nil, "magi.localhost:17880", "")
	if err := s.writeAgentToken(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "http://127.0.0.1:17880/api/local/assistants/clone", strings.NewReader(`{"url":"file:///x.git","caller":"someone-else"}`))
	r.RemoteAddr = "127.0.0.1:4000"
	r.Header.Set(agentHeader, s.agentToken)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("another session: %d %s", w.Code, w.Body)
	}
}

// The page's reload answers at once and brings definitions back after,
// saying so with an "assistants" event.
func TestPageReloadRestoresInTheBackground(t *testing.T) {
	_, url := usersRepository(t)
	m, _ := fixture(t)
	root := filepath.Join(t.TempDir(), "assistants")
	if out, err := exec.Command("git", "clone", "-q", url, root).CombinedOutput(); err != nil {
		t.Fatalf("clone: %s", out)
	}
	if _, err := m.setUp(root, "claude", "", "en"); err != nil {
		t.Fatal(err)
	}
	root = m.assistantsRoot()
	os.Remove(filepath.Join(root, "mail", "assistant.toml"))
	m.assistantsChanged()
	m.reloadSharedSoon()
	for i := 0; i < 100 && assistantNames(m) != "main,mail,quark"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if got := assistantNames(m); got != "main,mail,quark" {
		t.Fatalf("after the page's reload: %s", got)
	}
}
