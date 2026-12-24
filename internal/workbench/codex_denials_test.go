package workbench

import (
	"reflect"
	"strings"
	"testing"
)

func denial(id string, action map[string]any) map[string]any {
	return map[string]any{"threadId": "t", "turnId": "u", "reviewId": id, "targetItemId": "i", "startedAtMs": 1.0, "completedAtMs": 2.0, "decisionSource": "agent",
		"review": map[string]any{"status": "denied", "riskLevel": "high", "userAuthorization": "low", "rationale": "Not asked for."}, "action": action}
}

// Codex takes its own names back, not those of the app server.
func TestDeniedEvent(t *testing.T) {
	for _, c := range []struct{ in, want map[string]any }{
		{map[string]any{"type": "command", "source": "unifiedExec", "command": "echo unifiedExec", "cwd": "/w"},
			map[string]any{"type": "command", "source": "unified_exec", "command": "echo unifiedExec", "cwd": "/w"}},
		{map[string]any{"type": "networkAccess", "protocol": "socks5Tcp", "host": "a.example", "port": 1.0, "target": "tcp://a.example:1"},
			map[string]any{"type": "network_access", "protocol": "socks5_tcp", "host": "a.example", "port": 1.0, "target": "tcp://a.example:1"}},
		{map[string]any{"type": "requestPermissions", "reason": "r", "permissions": map[string]any{"fileSystem": map[string]any{"entries": []any{map[string]any{"access": "read", "path": map[string]any{"type": "special", "value": map[string]any{"kind": "project_roots"}}}}}}},
			map[string]any{"type": "request_permissions", "reason": "r", "permissions": map[string]any{"file_system": map[string]any{"entries": []any{map[string]any{"access": "read", "path": map[string]any{"type": "special", "value": map[string]any{"kind": "project_roots"}}}}}}}},
	} {
		if got := deniedEvent(denial("r", c.in)); !reflect.DeepEqual(got["action"], c.want) {
			t.Errorf("%v", got["action"])
		}
	}
	approved := denial("r", map[string]any{"type": "command"})
	obj(approved["review"])["status"] = "approved"
	if deniedEvent(approved) != nil || deniedEvent(denial("r", map[string]any{"type": "command", "command": strings.Repeat("x", deniedActionMax)})) != nil {
		t.Error("kept what was not denied, or what the page cannot show whole")
	}
}

// Only a denial Codex reported can be allowed, once, and not after the
// session went on.
func TestAllowDenied(t *testing.T) {
	m, r, p := dshTestManager(t)
	r.session.Agent, r.session.NativeID = "codex", "t"
	deny := func() {
		m.mu.Lock()
		trackDenials(r, "item/autoApprovalReview/completed", denial("r1", map[string]any{"type": "command", "source": "shell", "command": "make", "cwd": "/w"}))
		m.mu.Unlock()
	}
	allow := func(id string) error {
		done := make(chan error, 1)
		sent := len(p.sent)
		go func() { done <- m.AllowDenied("dsh:s1", id) }()
		answered := false
		for {
			select {
			case err := <-done:
				return err
			default:
			}
			m.mu.Lock()
			if !answered && len(p.sent) > sent {
				answered = true
				r.rpc[str(p.sent[sent]["id"])] <- map[string]any{"result": map[string]any{}}
			}
			m.mu.Unlock()
		}
	}
	deny()
	if allow("made-up") == nil {
		t.Error("allowed what was never denied")
	}
	r.session.ReadOnly = true
	if allow("r1") == nil {
		t.Error("allowed in a read-only session")
	}
	r.session.ReadOnly = false
	if len(p.sent) != 0 {
		t.Fatalf("sent %v", p.sent)
	}
	if err := allow("r1"); err != nil {
		t.Fatal(err)
	}
	if params := obj(p.sent[0]["params"]); p.sent[0]["method"] != "thread/approveGuardianDeniedAction" || params["threadId"] != "t" || obj(params["event"])["id"] != "r1" {
		t.Errorf("sent %v", p.sent[0])
	}
	if allow("r1") == nil {
		t.Error("allowed twice")
	}
	deny()
	m.mu.Lock()
	trackDenials(r, "turn/started", nil)
	m.mu.Unlock()
	if allow("r1") == nil || len(p.sent) != 1 {
		t.Error("allowed after the session went on")
	}
}
