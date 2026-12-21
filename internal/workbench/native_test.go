package workbench

import (
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"testing"
	"time"
)

func TestNativeCatalogAndHistory(t *testing.T) {
	posixOnly(t)
	root := t.TempDir()
	codex := filepath.Join(root, "codex")
	claude := filepath.Join(root, "claude")
	os.MkdirAll(codex, 0700)
	os.MkdirAll(filepath.Join(claude, "projects", "encoded-name"), 0700)
	db, err := sql.Open("sqlite", filepath.Join(codex, "state_5.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE threads(id TEXT,cwd TEXT,name TEXT,title TEXT,updated_at INTEGER,source TEXT,rollout_path TEXT,archived INTEGER);INSERT INTO threads VALUES('one','/tmp/work','Native','',10,'cli','',0),('hidden','/tmp','', '',20,'cli','',1);`)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	file := filepath.Join(claude, "projects", "encoded-name", "two.jsonl")
	os.WriteFile(file, []byte("{\"type\":\"user\",\"uuid\":\"u\",\"sessionId\":\"two\",\"cwd\":\"/tmp/work\",\"message\":{\"content\":\"hello\"}}\n{\"type\":\"assistant\",\"uuid\":\"a\",\"message\":{\"content\":[{\"type\":\"text\",\"text\":\"answer\"}]}}\n{partial"), 0600)
	c := NewNativeCatalog()
	c.CodexHome = codex
	c.ClaudeHome = claude
	list, err := c.List()
	// The archived thread is listed, marked so the sidebar can keep it apart.
	if err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	if archived, _ := c.Find("codex:hidden"); !archived.Archived {
		t.Fatal("archived thread not marked")
	}
	s, ok := c.Find("claude:two")
	if !ok || s.Cwd != "/tmp/work" {
		t.Fatal("native identity/cwd")
	}
	page, err := c.History(s, "", 200)
	if err != nil || len(page.Events) != 2 || page.HasMore {
		t.Fatal(page, err)
	}
	if c.Busy(s) {
		t.Fatal("false active")
	}
	os.MkdirAll(filepath.Join(codex, "thread-writer-locks"), 0700)
	f, _ := os.Create(filepath.Join(codex, "thread-writer-locks", "one.lock"))
	defer f.Close()
	release := holdLock(f)
	native, _ := c.Find("codex:one")
	if !c.Busy(native) {
		t.Fatal("writer lock ignored")
	}
	release()
	if c.Busy(native) {
		t.Fatal("stale lock treated as owner")
	}
}
func TestNewSessionRequiresFirstMessage(t *testing.T) {
	posixOnly(t)
	m, _ := fixture(t)
	server := pairedServer(m, nil, "magi.localhost:17880", "pair")
	login := request(t, server, server.Host, "POST", "/api/login", `{"code":"pair"}`, nil)
	w := request(t, server, server.Host, "POST", "/api/sessions", `{"agent":"claude","cwd":"/tmp"}`, login.Result().Cookies()[0])
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
}

func TestClaudeBranchSelection(t *testing.T) {
	p := filepath.Join(t.TempDir(), "history.jsonl")
	os.WriteFile(p, []byte("{\"type\":\"user\",\"uuid\":\"u\",\"message\":{\"content\":\"question\"}}\n{\"type\":\"assistant\",\"uuid\":\"abandoned\",\"parentUuid\":\"u\",\"message\":{\"content\":\"old\"}}\n{\"type\":\"assistant\",\"uuid\":\"kept\",\"parentUuid\":\"u\",\"message\":{\"content\":\"new\"}}\n"), 0600)
	page, err := readClaudeHistory(p, Session{ID: "claude:x"}, "", 200)
	if err != nil || len(page.Events) != 2 {
		t.Fatal(page, err)
	}
	events := page.Events
	if !strings.Contains(string(events[1].Data), "kept") || strings.Contains(string(events[1].Data), "abandoned") {
		t.Fatal("wrong native branch")
	}
}

func TestNativeCreationRetryUsesSavedIdentity(t *testing.T) {
	posixOnly(t)
	m, _ := fixture(t)
	server := pairedServer(m, nil, "magi.localhost:17880", "pair")
	login := request(t, server, server.Host, "POST", "/api/login", `{"code":"pair"}`, nil)
	input := struct{ Agent, Cwd, Title, InitialMessage, RequestID string }{"claude", "/tmp", "test", "hello", "retry-key"}
	raw, _ := json.Marshal(input)
	hash := fmt.Sprintf("%x", sha256.Sum256(raw))
	_, err := m.store.db.Exec("INSERT INTO native_creations(request_id,payload_hash,response,created) VALUES(?,?,?,?)", input.RequestID, hash, `{"id":"claude:original","nativeId":"original"}`, nowStamp())
	if err != nil {
		t.Fatal(err)
	}
	w := request(t, server, server.Host, "POST", "/api/sessions", `{"agent":"claude","cwd":"/tmp","title":"test","initialMessage":"hello","requestID":"retry-key"}`, login.Result().Cookies()[0])
	if w.Code != 200 || !strings.Contains(w.Body.String(), "claude:original") {
		t.Fatal(w.Code, w.Body.String())
	}
	if len(m.sessions) != 0 {
		t.Fatal("retry created another session")
	}
}

func TestNativeNamespaceMergesAgentsAndPathAliases(t *testing.T) {
	posixOnly(t)
	root := realTempDir(t)
	actual := filepath.Join(root, "workspace")
	alias := filepath.Join(root, "alias")
	os.MkdirAll(actual, 0700)
	if err := os.Symlink(actual, alias); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(root, "codex")
	claude := filepath.Join(root, "claude")
	os.MkdirAll(codex, 0700)
	os.MkdirAll(filepath.Join(claude, "projects", "encoded"), 0700)
	db, _ := sql.Open("sqlite", filepath.Join(codex, "state_5.sqlite"))
	_, err := db.Exec(`CREATE TABLE threads(id TEXT,cwd TEXT,name TEXT,title TEXT,updated_at INTEGER,source TEXT,rollout_path TEXT,archived INTEGER);INSERT INTO threads VALUES('one',?,'one','',10,'cli','',0)`, actual+string(os.PathSeparator))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	data, _ := json.Marshal(map[string]any{"type": "user", "uuid": "u", "cwd": alias, "message": map[string]any{"content": "hello"}})
	os.WriteFile(filepath.Join(claude, "projects", "encoded", "two.jsonl"), append(data, '\n'), 0600)
	c := NewNativeCatalog()
	c.CodexHome = codex
	c.ClaudeHome = claude
	sessions, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	namespaces := map[string]bool{}
	for _, session := range sessions {
		raw, _ := json.Marshal(session)
		var v map[string]any
		json.Unmarshal(raw, &v)
		key, _ := v["workspace"].(string)
		if key == "" {
			key = session.Cwd
		}
		namespaces[key] = true
		if session.Agent == "claude" && session.Cwd != alias {
			t.Fatal("launch cwd was rewritten")
		}
	}
	if len(sessions) != 2 || len(namespaces) != 1 || !namespaces[actual] {
		t.Fatalf("same directory split into %d namespaces", len(namespaces))
	}
}

func TestWorkspaceNamespaceKeepsDistinctDirectoriesAndMissingLeaves(t *testing.T) {
	posixOnly(t)
	root := realTempDir(t)
	real := filepath.Join(root, "real")
	alias := filepath.Join(root, "alias")
	os.MkdirAll(real, 0700)
	if err := os.Symlink(real, alias); err != nil {
		t.Fatal(err)
	}
	if workspaceNamespace(filepath.Join(alias, "deleted")) != filepath.Join(real, "deleted") {
		t.Fatal("missing leaf lost namespace alias")
	}
	a := filepath.Join(root, "a", "project")
	b := filepath.Join(root, "b", "project")
	if workspaceNamespace(a) == workspaceNamespace(b) {
		t.Fatal("same basename merged different directories")
	}
}

func TestCatalogRereadsOnlyWhatChanged(t *testing.T) {
	posixOnly(t)
	root := t.TempDir()
	codex := filepath.Join(root, "codex")
	claude := filepath.Join(root, "claude")
	dir := filepath.Join(claude, "projects", "-work")
	os.MkdirAll(codex, 0o700)
	os.MkdirAll(dir, 0o700)
	line := func(title string) string {
		return `{"type":"user","uuid":"u","cwd":"/work","message":{"content":"` + title + `"}}` + "\n"
	}
	one, two := filepath.Join(dir, "one.jsonl"), filepath.Join(dir, "two.jsonl")
	os.WriteFile(one, []byte(line("first title")), 0o600)
	os.WriteFile(two, []byte(line("second")), 0o600)
	db, _ := sql.Open("sqlite", filepath.Join(codex, "state_5.sqlite"))
	db.Exec(`CREATE TABLE threads(id TEXT,cwd TEXT,name TEXT,title TEXT,updated_at INTEGER,source TEXT,rollout_path TEXT,archived INTEGER);INSERT INTO threads VALUES('a','/work','A','',10,'cli','',0)`)
	db.Close()
	c := NewNativeCatalog()
	c.CodexHome, c.ClaudeHome = codex, claude
	if list, _ := c.List(); len(list) != 3 {
		t.Fatalf("listed %d", len(list))
	}
	again := func() []Session {
		c.mu.Lock()
		c.updated = time.Time{}
		c.mu.Unlock()
		list, _ := c.List()
		return list
	}
	// Same size and time: not read again, though its bytes changed.
	info, _ := os.Stat(one)
	os.WriteFile(one, []byte(line("other title")), 0o600)
	os.Chtimes(one, info.ModTime(), info.ModTime())
	again()
	if s, _ := c.Find("claude:one"); s.Title != "first title" {
		t.Fatalf("an unchanged transcript was read again: %q", s.Title)
	}
	// Grown: read again.
	os.WriteFile(one, []byte(line("a longer, changed title")), 0o600)
	again()
	if s, _ := c.Find("claude:one"); s.Title != "a longer, changed title" {
		t.Fatalf("a changed transcript was not read: %q", s.Title)
	}
	// Gone: forgotten. A thread added to Codex's index: listed.
	os.Remove(two)
	db, _ = sql.Open("sqlite", filepath.Join(codex, "state_5.sqlite"))
	db.Exec(`INSERT INTO threads VALUES('b','/work','B','',20,'cli','',0)`)
	db.Close()
	list := again()
	if _, ok := c.Find("claude:two"); ok || len(list) != 3 {
		t.Fatalf("after changes: %d listed", len(list))
	}
	if _, ok := c.Find("codex:b"); !ok {
		t.Fatal("new Codex thread not listed")
	}
	c.mu.Lock()
	files := len(c.claudeFiles)
	c.mu.Unlock()
	if files != 1 {
		t.Fatalf("%d transcripts remembered", files)
	}
}

// Claude leaves the registry file of a stopped process behind: the registry
// is read once for all sessions, and a file is parsed again only when it
// changes.
func TestClaudeRegistryReadsChangedFilesOnly(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("a live entry is matched by its start time on Linux only")
	}
	c := NewNativeCatalog()
	c.ClaudeHome = t.TempDir()
	dir := filepath.Join(c.ClaudeHome, "sessions")
	os.MkdirAll(dir, 0o700)
	write := func(name string, pid int, session, status string) {
		data := fmt.Sprintf(`{"pid":%d,"procStart":"any","sessionId":%q,"status":%q}`, pid, session, status)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Above any PID Linux hands out: never alive.
	for i := 0; i < 300; i++ {
		write(fmt.Sprintf("%d.json", 1<<22+1+i), 1<<22+1+i, fmt.Sprintf("s%d", i), "idle")
	}
	write("1.json", os.Getpid(), "live", "busy")
	if c.Busy(Session{Agent: "claude", NativeID: "s7"}) {
		t.Fatal("a stopped process holds no session")
	}
	if got := c.ClaudeStatus(Session{Agent: "claude", NativeID: "live"}); got != "busy" {
		t.Fatalf("live status %q", got)
	}
	if len(c.registryFiles) != 301 {
		t.Fatalf("kept %d files", len(c.registryFiles))
	}
	// Unchanged size and time: not read again.
	live := filepath.Join(dir, "1.json")
	info, _ := os.Stat(live)
	write("1.json", os.Getpid(), "live", "xxxx")
	os.Chtimes(live, info.ModTime(), info.ModTime())
	if got := c.ClaudeStatus(Session{Agent: "claude", NativeID: "live"}); got != "busy" {
		t.Fatalf("unchanged file read again: %q", got)
	}
	// Changed: read again.
	write("1.json", os.Getpid(), "live", "idle")
	os.Chtimes(live, info.ModTime().Add(time.Second), info.ModTime().Add(time.Second))
	if got := c.ClaudeStatus(Session{Agent: "claude", NativeID: "live"}); got != "idle" {
		t.Fatalf("changed file not read: %q", got)
	}
	if _, ok := c.claudeOwner(Session{Agent: "claude", NativeID: "live"}, func(pid int) bool { return pid == os.Getpid() }); ok {
		t.Fatal("our own process counts as another client")
	}
	// Gone: forgotten.
	os.Remove(live)
	if c.Busy(Session{Agent: "claude", NativeID: "live"}) || len(c.registryFiles) != 300 {
		t.Fatalf("removed file still counts (%d kept)", len(c.registryFiles))
	}
}
