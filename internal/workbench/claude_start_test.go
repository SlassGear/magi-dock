package workbench

import (
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// refusingClaude stands in for a Claude Code that does not continue a
// session of another account unless told to. It writes its arguments down.
func refusingClaude(t *testing.T) (*Manager, Session, string) {
	t.Helper()
	if goruntime.GOOS == "windows" {
		t.Skip("a shell script stands in for the CLI")
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "args")
	script := `#!/bin/sh
case "$1" in --help)
  echo "  --allow-account-switch   Let the current sign-in continue"
  echo "  --autocompact <tokens>   Window"; exit 0;; esac
echo "$@" >> ` + log + `
case " $* " in
  *" --allow-account-switch "*) ;;
  *" --resume "*) echo "Another account. To continue on the current sign-in, add --allow-account-switch (same session)" >&2; exit 1;;
esac
while read -r line; do
  case "$line" in *'"init"'*) echo '{"type":"control_response","response":{"subtype":"success","request_id":"init","response":{}}}';; esac
done
`
	cli := filepath.Join(dir, "claude")
	if err := os.WriteFile(cli, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	m, err := NewManager(store, DirectLaunch, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	m.agents.Claude.Path = cli
	s, err := m.Create("claude", t.TempDir(), "Test")
	if err != nil {
		t.Fatal(err)
	}
	m.sessions[s.ID].session.NativeID = "11111111-2222-4333-8444-555555555555"
	return m, s, log
}

func accountEvents(t *testing.T, m *Manager) string {
	t.Helper()
	events, err := m.store.Events("", 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range events {
		if e.Kind == "account" || e.Kind == "error" || e.Kind == "user" {
			out = append(out, e.Kind+string(e.Data))
		}
	}
	return strings.Join(out, "\n")
}

func TestClaudeOfAnotherAccount(t *testing.T) {
	m, s, log := refusingClaude(t)
	err := m.Send(s.ID, "hello")
	if err == nil || !strings.Contains(err.Error(), "account signed in now") {
		t.Fatalf("sent: %v", err)
	}
	if got := accountEvents(t, m); got != `account{"refused":true}` {
		t.Fatalf("events %s", got)
	}
	// Never by itself.
	if args, _ := os.ReadFile(log); strings.Contains(string(args), claudeSwitchFlag) {
		t.Fatalf("switched unasked: %s", args)
	}
	if err := m.ContinueAccount(s.ID); err != nil {
		t.Fatal(err)
	}
	if got := accountEvents(t, m); !strings.HasSuffix(got, `account{"refused":false}`) {
		t.Fatalf("events %s", got)
	}
	// Good for that start only.
	if err := m.Stop(s.ID, true); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		r := m.find(s.ID)
		gone := r.proc == nil && r.session.Status == "sleeping"
		m.mu.Unlock()
		if gone {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still running")
		}
	}
	if err := m.Send(s.ID, "again"); err == nil {
		t.Fatal("went on without being asked")
	}
	args, _ := os.ReadFile(log)
	if n := strings.Count(string(args), claudeSwitchFlag); n != 1 {
		t.Fatalf("switched %d times:\n%s", n, args)
	}
}

func TestAccountRefusalIsReadFromWhatClaudeSays(t *testing.T) {
	hint := "add --allow-account-switch (same session)"
	for _, c := range []struct {
		v    map[string]any
		want bool
	}{
		{map[string]any{"type": "stderr", "text": hint}, true},
		{map[string]any{"type": "stderr", "text": "error"}, false},
		{map[string]any{"type": "result", "is_error": true, "errors": []any{hint}}, true},
		// An answer that only speaks of it.
		{map[string]any{"type": "result", "is_error": false, "result": hint}, false},
		{map[string]any{"type": "assistant", "message": hint}, false},
		{map[string]any{"type": "control_response", "response": map[string]any{"error": hint}}, true},
	} {
		if got := accountRefusal(c.v); got != c.want {
			t.Errorf("%v: %v", c.v, got)
		}
	}
	m, _ := fixture(t)
	s, _ := m.Create("codex", t.TempDir(), "Test")
	if err := m.ContinueAccount(s.ID); err == nil {
		t.Fatal("continued a Codex session")
	}
}

func TestClaudeCompactWindow(t *testing.T) {
	m, s, _ := refusingClaude(t)
	m.sessions[s.ID].session.NativeID = ""
	if err := m.SetOptions(s.ID, Options{Compact: "200000"}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.readyEngine(s.ID); err != nil {
		t.Fatal(err)
	}
	if v := m.Telemetry(s.ID); v.Effective.Compact != "200000" || v.Pending {
		t.Fatalf("%+v", v)
	}
	// A running engine keeps its own until it starts again.
	if err := m.SetOptions(s.ID, Options{}); err != nil {
		t.Fatal(err)
	}
	if v := m.Telemetry(s.ID); v.Effective.Compact != "200000" || v.Options.Compact != "" || v.Pending {
		t.Fatalf("%+v", v)
	}
	run := agentRun{Binary: m.Agents().of("claude").Path}
	args := func(compact string) []string {
		_ = m.store.setting("options:"+s.ID, Options{Compact: compact})
		m.claudeStart(m.sessions[s.ID], &run)
		out := run.claudeArgs()
		run.Compact = ""
		return out
	}
	if got := args("400000"); !slices.Equal(got, []string{"--autocompact", "400000"}) {
		t.Fatal(got)
	}
	for _, bad := range []string{"", "--help", "1", "auto"} {
		if got := args(bad); len(got) != 0 {
			t.Fatalf("%q gave %v", bad, got)
		}
	}
}
