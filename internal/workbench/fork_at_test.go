package workbench

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A fork ends with a reply of the conversation as it is now: not with a
// message of the user's, one on a branch given up, or one from before a
// compaction.
func TestClaudeForkCut(t *testing.T) {
	path := filepath.Join(t.TempDir(), "r.jsonl")
	lines := []string{
		`{"type":"user","uuid":"u1","message":{"content":"one"}}`,
		`{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"content":[{"type":"text","text":"1"}]}}`,
		`{"type":"system","subtype":"compact_boundary","uuid":"c","logicalParentUuid":"a1"}`,
		`{"type":"user","uuid":"u2","parentUuid":"c","message":{"content":"two"}}`,
		`{"type":"assistant","uuid":"gone","parentUuid":"u2","message":{"content":[{"type":"text","text":"x"}]}}`,
		`{"type":"assistant","uuid":"a2","parentUuid":"u2","message":{"content":[{"type":"text","text":"2"}]}}`,
		`{"type":"user","uuid":"u3","parentUuid":"a2","message":{"content":"three"}}`,
		`{"type":"assistant","uuid":"a3","parentUuid":"u3","message":{"content":[{"type":"text","text":"3"}]}}`,
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	c := NewNativeCatalog()
	s := Session{ID: "claude:s", Agent: "claude", NativeID: "s"}
	c.paths = map[string]string{s.ID: path}
	for at, want := range map[string]string{"a2": "", "a3": "", "u3": "not in", "gone": "not in", "nope": "not in", "--resume": "not in", "a1": "compacted"} {
		got, err := c.forkCut(s, at)
		if want == "" && (err != nil || got != at) || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %q %v", at, got, err)
		}
	}
	if _, err := c.forkCut(Session{ID: "codex:s", Agent: "codex"}, "-x y"); err == nil {
		t.Error("a turn id of another form was taken")
	}
}

// dsh forks where a turn ended; the page names the turn.
func TestDshForkCut(t *testing.T) {
	c, home := dshTestCatalog(t)
	header := `{"type":"session","version":4,"id":"session-f","createdAt":1700000000000,"cwd":"/work/app"}` + "\n"
	writeDshRecord(t, home, "session-f", header+`{"type":"turn/start","seq":2,"time":1700000000000,"data":{"turn":1}}
{"type":"turn/end","seq":7,"time":1700000000000,"data":{"turn":1}}
{"type":"turn/start","seq":8,"time":1700000000000,"data":{"turn":2}}
`)
	s := Session{ID: "dsh:session-f", Agent: "dsh", NativeID: "session-f"}
	if got, err := c.forkCut(s, "1"); err != nil || got != "7" {
		t.Errorf("%q %v", got, err)
	}
	for _, at := range []string{"2", "9", "x"} {
		if got, err := c.forkCut(s, at); err == nil {
			t.Errorf("%s: %q", at, got)
		}
	}
}

// Antigravity's history keeps the id of the last message put together.
func TestAgyForkCut(t *testing.T) {
	s := Session{ID: "agy:s", Agent: "agy", NativeID: "s"}
	chunk := func(kind, id, text string) map[string]any {
		u := map[string]any{"sessionUpdate": kind, "content": map[string]any{"type": "text", "text": text}}
		if id != "" {
			u["messageId"] = id
		}
		return map[string]any{"method": "session/update", "params": map[string]any{"update": u}}
	}
	events := coalesceAgyUpdates(s, []map[string]any{
		chunk("user_message_chunk", "", "one"), chunk("agent_message_chunk", "step-1", "a"), chunk("agent_message_chunk", "step-2", "b"),
		chunk("user_message_chunk", "", "two"),
	})
	if len(events) != 3 {
		t.Fatalf("%d events", len(events))
	}
	ids := []string{}
	for _, e := range events {
		var v map[string]any
		_ = json.Unmarshal(e.Data, &v)
		ids = append(ids, str(obj(obj(v["params"])["update"])["messageId"]))
	}
	if ids[0] != "" || ids[1] != "step-2" || ids[2] != "" {
		t.Errorf("ids %q", ids)
	}
	c := NewNativeCatalog()
	c.agyHistoryCache = map[string]agyCachedHistory{s.ID: {stamp: agyHistoryStamp("", ""), source: "acp", events: events, loaded: time.Now()}}
	if got, err := c.forkCut(s, "step-2"); err != nil || got != "step-2" {
		t.Errorf("%q %v", got, err)
	}
	if _, err := c.forkCut(s, "step-1"); err == nil {
		t.Error("a message in the middle of a reply was taken")
	}
}

// The chosen reply goes with the fork, also after a restart, and a session
// the page may not write to is not forked.
func TestForkFromReply(t *testing.T) {
	m, _ := fixture(t)
	s, err := m.Create("claude", t.TempDir(), "src")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "r.jsonl")
	if err := os.WriteFile(path, []byte(`{"type":"assistant","uuid":"a1","message":{"content":[{"type":"text","text":"1"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	r := m.sessions[s.ID]
	r.session.NativeID = "src-native"
	m.mu.Unlock()
	m.catalog.mu.Lock()
	m.catalog.paths = map[string]string{s.ID: path}
	m.catalog.mu.Unlock()
	if _, err := m.Fork(s.ID, "made-up"); err == nil {
		t.Error("forked at a reply that is not there")
	}
	id, err := m.Fork(s.ID, "a1")
	if err != nil {
		t.Fatal(err)
	}
	var kept forkSource
	m.store.readSetting("fork:"+id, &kept)
	if kept.At != "a1" {
		t.Errorf("kept %+v", kept)
	}
	// The source is looked at again before the fork's first start.
	m.catalog.mu.Lock()
	m.catalog.paths["claude:src-native"] = path
	m.catalog.mu.Unlock()
	if err := m.checkPendingFork(id); err != nil {
		t.Error(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString(`{"type":"system","subtype":"compact_boundary","uuid":"c","logicalParentUuid":"a1"}` + "\n" + `{"type":"user","uuid":"u2","parentUuid":"c","message":{"content":"two"}}` + "\n")
	f.Close()
	if err := m.checkPendingFork(id); err == nil || !strings.Contains(err.Error(), "fork again") {
		t.Errorf("a source compacted since: %v", err)
	}
	launched := Session{ID: id, Agent: "claude", fork: &kept}
	launched.run.Binary = "/nonexistent/claude"
	if _, args, _ := agentCommand(launched); !strings.Contains(strings.Join(args, " "), "--session-id "+kept.Session+" --resume-session-at a1") {
		t.Errorf("args %v", args)
	}
	for _, off := range []func(*Session){func(s *Session) { s.ReadOnly = true }, func(s *Session) { s.ParentID = "claude:p" }} {
		m.mu.Lock()
		was := r.session
		off(&r.session)
		m.mu.Unlock()
		if m.forkable(s.ID) == nil {
			t.Error("a session that is only read was forked")
		}
		m.mu.Lock()
		r.session = was
		m.mu.Unlock()
	}
	if err := m.forkable(s.ID); err != nil {
		t.Error(err)
	}
}

// Claude writes a fork's record with its first message. Until then the fork
// shows its source, up to the reply it was made from, a page at a time.
func TestPendingForkShowsItsSource(t *testing.T) {
	c := NewNativeCatalog()
	c.ClaudeHome, c.CodexHome, c.AgyHome, c.DshHome = t.TempDir(), t.TempDir(), t.TempDir(), t.TempDir()
	dir := filepath.Join(c.ClaudeHome, "projects", "-tmp-p")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	const src = "11111111-1111-4111-8111-111111111111"
	lines, parent := []string{}, ""
	for _, n := range []string{"1", "2", "3"} {
		lines = append(lines, `{"type":"user","sessionId":"`+src+`","cwd":"/tmp/p","uuid":"u`+n+`","parentUuid":"`+parent+`","message":{"role":"user","content":"ask `+n+`"}}`,
			`{"type":"assistant","sessionId":"`+src+`","cwd":"/tmp/p","uuid":"a`+n+`","parentUuid":"u`+n+`","message":{"role":"assistant","content":[{"type":"text","text":"answer `+n+`"}]}}`)
		parent = "a" + n
	}
	// Listed just before Claude wrote the source's record.
	if _, err := c.List(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, src+".jsonl"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fork := Session{ID: "waiting", Agent: "claude"}
	read := func(at, before string, limit int) (string, HistoryPage) {
		t.Helper()
		page, err := c.pendingForkHistory(fork, forkSource{From: src, At: at}, before, limit)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, e := range page.Events {
			var v map[string]any
			_ = json.Unmarshal(e.Data, &v)
			if e.Session != fork.ID {
				t.Errorf("an event of %q", e.Session)
			}
			ids = append(ids, str(v["uuid"]))
		}
		return strings.Join(ids, " "), page
	}
	if got, _ := read("a2", "", 200); got != "u1 a1 u2 a2" {
		t.Errorf("up to the reply: %s", got)
	}
	got, page := read("a2", "", 2)
	if got != "u2 a2" || !page.HasMore {
		t.Errorf("the newest page: %s %v", got, page.HasMore)
	}
	if got, _ := read("a2", page.Before, 2); got != "u1 a1" {
		t.Errorf("the page before: %s", got)
	}
	if got, _ := read("", "", 200); got != "u1 a1 u2 a2 u3 a3" {
		t.Errorf("the whole conversation: %s", got)
	}
	if _, err := c.pendingForkHistory(fork, forkSource{From: "gone"}, "", 200); !errors.Is(err, errNoTranscript) {
		t.Errorf("a source that is gone: %v", err)
	}
}
