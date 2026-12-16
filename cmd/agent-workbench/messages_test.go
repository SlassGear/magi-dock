package main

import (
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/winkidney/agent-workbench/internal/workbench"
)

// ask sends and, with --wait, waits for the answer; reply and sessions
// call theirs.
func TestAskWaitsReplyAndSessions(t *testing.T) {
	polls := 0
	var asked map[string]any
	dir := agentServer(t, func(r *http.Request, body map[string]any) any {
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/local/messages":
			asked = body
			return workbench.AgentMessageResult{Message: workbench.AgentMessage{ID: "m-1", ToLabel: "Mail"}, State: "queued", Ahead: 1}
		case r.Method == "GET" && r.URL.Path == "/api/local/messages/m-1":
			polls++
			if polls < 2 {
				return workbench.AgentMessage{ID: "m-1", Status: "working"}
			}
			return workbench.AgentMessage{ID: "m-1", Status: "answered", Reply: "Two mails."}
		case r.Method == "POST" && r.URL.Path == "/api/local/messages/m-9/reply":
			return workbench.AgentMessage{ID: "m-9", FromLabel: "Moss", ReplyStatus: "queued"}
		case r.URL.Path == "/api/local/targets":
			return []workbench.MessageTarget{{ID: "mail", Kind: "assistant", Name: "Mail"}, {ID: "codex:abcdef123456", Kind: "session", Name: "Fix it", Status: "idle"}}
		}
		return nil
	})
	t.Setenv(workbench.EnvDataDir, dir)
	t.Setenv(workbench.EnvSession, "claude:me")
	out := captureStdout(t, func() error { return messageCommand("ask", []string{"mail", "Anything", "new?", "--wait", "1m"}) })
	if asked["to"] != "mail" || asked["text"] != "Anything new?" || asked["caller"] != "claude:me" {
		t.Fatalf("asked %v", asked)
	}
	if !strings.Contains(out, "Queued for Mail (message m-1; 1 ahead of it).") || !strings.Contains(out, "Mail replied:\n\nTwo mails.") {
		t.Fatalf("%q", out)
	}
	if out := captureStdout(t, func() error { return messageCommand("reply", []string{"m-9", "Done."}) }); !strings.Contains(out, "Replied to m-9: sent back to Moss.") {
		t.Fatalf("%q", out)
	}
	out = captureStdout(t, func() error { return messageCommand("sessions", nil) })
	if !strings.Contains(out, "mail       assistant Mail") || !strings.Contains(out, "abcdef12   session") {
		t.Fatalf("%q", out)
	}
	if err := messageCommand("ask", []string{"mail"}); err == nil {
		t.Fatal("an ask without text")
	}
	if err := messageCommand("ask", []string{"mail", "x", "--wait", "2h"}); err == nil {
		t.Fatal("a wait of two hours")
	}
}

// With no way to connect (a sandbox without network), the command leaves
// its request in the mailbox and reads the answer there.
func TestTheMailboxStandsInForTheNetwork(t *testing.T) {
	dir := t.TempDir()
	info := `{"pid":` + strconv.Itoa(os.Getpid()) + `,"listen":"127.0.0.1:1"}`
	os.WriteFile(filepath.Join(dir, "server.json"), []byte(info), 0o600)
	os.WriteFile(filepath.Join(dir, "agent-token"), []byte("tok\n"), 0o600)
	box := t.TempDir()
	t.Setenv(workbench.EnvDataDir, dir)
	t.Setenv(workbench.EnvMailbox, box)
	go func() {
		// The workbench's side: answer the first request it finds.
		for i := 0; i < 200; i++ {
			entries, _ := os.ReadDir(box)
			for _, e := range entries {
				if strings.HasSuffix(e.Name(), ".req") {
					data, _ := os.ReadFile(filepath.Join(box, e.Name()))
					os.Remove(filepath.Join(box, e.Name()))
					if !strings.Contains(string(data), `"token":"tok"`) || !strings.Contains(string(data), `"path":"targets"`) {
						return
					}
					id := strings.TrimSuffix(e.Name(), ".req")
					os.WriteFile(filepath.Join(box, id+".res"), []byte(`{"status":200,"body":"[{\"id\":\"mail\",\"kind\":\"assistant\",\"name\":\"Mail\"}]"}`), 0o600)
					return
				}
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	out := captureStdout(t, func() error { return messageCommand("sessions", nil) })
	if !strings.Contains(out, "mail       assistant Mail") {
		t.Fatalf("%q", out)
	}
}

// A message goes into the receiver's running turn; the command says so.
func TestNowSendsIntoTheRunningTurn(t *testing.T) {
	var told map[string]any
	dir := agentServer(t, func(r *http.Request, body map[string]any) any {
		if r.Method == "POST" && r.URL.Path == "/api/local/messages" {
			told = body
			return workbench.AgentMessageResult{Message: workbench.AgentMessage{ID: "m-2", ToLabel: "Mail"}, State: "steered"}
		}
		return nil
	})
	t.Setenv(workbench.EnvDataDir, dir)
	t.Setenv(workbench.EnvSession, "claude:me")
	out := captureStdout(t, func() error { return messageCommand("ask", []string{"mail", "Stop", "the", "send"}) })
	if told["text"] != "Stop the send" {
		t.Fatalf("told %v", told)
	}
	if !strings.Contains(out, "Sent into Mail's current turn (message m-2).") {
		t.Fatalf("%q", out)
	}
}

// To an assistant with a session per request, the command names the
// session and says where later asks go; --new reaches the request.
func TestAskNamesThePerTaskSession(t *testing.T) {
	var told []map[string]any
	dir := agentServer(t, func(r *http.Request, body map[string]any) any {
		if r.Method == "POST" && r.URL.Path == "/api/local/messages" {
			told = append(told, body)
			res := workbench.AgentMessageResult{Message: workbench.AgentMessage{ID: "m-3", ToLabel: "Video", ToSession: "agy:3995df87-08e9"}, State: "sent"}
			if body["new"] == true {
				res.Started = true
			} else {
				res.Continued = true
			}
			return res
		}
		return nil
	})
	t.Setenv(workbench.EnvDataDir, dir)
	t.Setenv(workbench.EnvSession, "claude:me")
	out := captureStdout(t, func() error { return messageCommand("ask", []string{"video", "And", "the", "cover"}) })
	if !strings.Contains(out, "It went to session agy:3995df87-08e9, the one your earlier message to video started.") {
		t.Fatalf("%q", out)
	}
	out = captureStdout(t, func() error { return messageCommand("ask", []string{"--new", "video", "Unrelated"}) })
	if len(told) != 2 || told[0]["new"] != nil || told[1]["new"] != true || told[1]["text"] != "Unrelated" {
		t.Fatalf("told %v", told)
	}
	if !strings.Contains(out, "It started session agy:3995df87-08e9; your later asks to video go on there") {
		t.Fatalf("%q", out)
	}
}

// tell is gone: every message expects a reply.
func TestTellIsRemoved(t *testing.T) {
	saved := os.Args
	defer func() { os.Args = saved }()
	os.Args = []string{"agent-workbench", "tell", "mail", "hi"}
	if err := run(); err == nil || !strings.Contains(err.Error(), "use agent-workbench ask") {
		t.Fatalf("tell: %v", err)
	}
}
