package workbench

import (
	"net"
	"net/url"
	"os"
	"testing"
	"time"
)

// An engine that failed to start, or never said it was ready, is stopped
// too, and the next message starts another.
func TestEngineThatNeverStartedIsStopped(t *testing.T) {
	for name, said := range map[string]map[string]any{
		"failed": {"id": "init", "error": map[string]any{"message": "no such model"}},
		"silent": nil,
	} {
		t.Run(name, func(t *testing.T) {
			store, err := OpenStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = store.Close() })
			// Until it is ready, an engine's own processes are not known and
			// all count as extra.
			m, _ := NewManager(store, func(Session, func(map[string]any), func(error)) (Process, error) {
				return &extraProcess{pids: []int{os.Getpid()}}, nil
			}, time.Millisecond)
			s, _ := m.Create("codex", t.TempDir(), "stuck")
			if err := m.Start(s.ID); err != nil {
				t.Fatal(err)
			}
			r := m.sessions[s.ID]
			if said != nil {
				m.receive(s.ID, r.generation, said)
			}
			if !sweptAwake(m, r, startGrace/2) {
				t.Fatal("stopped while it may still start")
			}
			if sweptAwake(m, r, 10*time.Minute) {
				t.Fatal("kept for good")
			}
			if err := m.Start(s.ID); err != nil || r.proc == nil {
				t.Fatal("not started again", err)
			}
		})
	}
}

// A preview keeps the engine awake while its server answers, and for a
// restart's time after; not once the server is gone.
func TestPreviewOfAServerThatEndedLetsTheEngineSleep(t *testing.T) {
	m, _, r, _ := codexReady(t)
	server, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer server.Close()
	p := &Preview{ID: "p", target: &url.URL{Scheme: "http", Host: server.Addr().String()}, down: time.Now().Add(-time.Hour)}
	m.mu.Lock()
	r.previews["p"] = p
	m.mu.Unlock()
	if !sweptAwake(m, r, time.Hour) {
		t.Fatal("slept although the server answers")
	}
	_ = server.Close()
	if !sweptAwake(m, r, time.Hour) {
		t.Fatal("slept at the first refused connection")
	}
	m.mu.Lock()
	p.down = p.down.Add(-previewDown)
	m.mu.Unlock()
	if sweptAwake(m, r, time.Hour) {
		t.Fatal("a server that is gone kept the engine awake")
	}
}

// A turn Codex refuses leaves the queue paused, as a failed turn does: the
// messages wait for the user and the engine can sleep.
func TestRefusedTurnPausesTheQueue(t *testing.T) {
	m, _, r, _ := codexReady(t)
	id := r.session.ID
	m.mu.Lock()
	m.beginTurn(r)
	r.queue = []queued{{ID: "q1", Text: "next"}}
	m.mu.Unlock()
	m.receive(id, r.generation, map[string]any{"id": "turn:1", "error": map[string]any{"message": "refused"}})
	m.mu.Lock()
	paused := r.queuePaused
	m.mu.Unlock()
	if !paused {
		t.Fatal("the queue was left waiting for nothing")
	}
	if sweptAwake(m, r, time.Hour) {
		t.Fatal("stayed awake")
	}
	if len(r.queue) != 1 {
		t.Fatal("the message was lost")
	}
}

// Another request Codex refuses during a turn is not the turn's failure: its
// queue goes on.
func TestOtherRefusalLeavesTheQueue(t *testing.T) {
	m, _, r, _ := codexReady(t)
	m.mu.Lock()
	m.beginTurn(r)
	r.queue = []queued{{ID: "q1", Text: "next"}}
	m.mu.Unlock()
	m.receive(r.session.ID, r.generation, map[string]any{"id": "name", "error": map[string]any{"message": "refused"}})
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.queuePaused {
		t.Fatal("the queue was paused")
	}
}

// A new turn may start a preview's server again: how long it was gone before
// no longer counts.
func TestTurnForgetsThatAPreviewWasDown(t *testing.T) {
	m, _, r, _ := codexReady(t)
	m.mu.Lock()
	defer m.mu.Unlock()
	r.previews["p"] = &Preview{ID: "p", target: &url.URL{Scheme: "http", Host: "127.0.0.1:1"}, down: time.Now().Add(-time.Hour)}
	m.beginTurn(r)
	if !hasServicePreviews(r) {
		t.Fatal("still counted as gone")
	}
}

// Log lines and notices about no thread do not start the idle time again.
func TestLogLinesAreNotActivity(t *testing.T) {
	m, _, r, _ := codexReady(t)
	for _, c := range []struct {
		record map[string]any
		counts bool
	}{
		{map[string]any{"type": "stderr", "text": "still here"}, false},
		{map[string]any{"method": "skills/changed", "params": map[string]any{}}, false},
		{map[string]any{"method": "thread/name/updated", "params": map[string]any{"threadId": "th", "threadName": "a"}}, true},
	} {
		m.mu.Lock()
		r.last = time.Now().Add(-time.Hour)
		m.mu.Unlock()
		m.receive(r.session.ID, r.generation, c.record)
		m.mu.Lock()
		counted := time.Since(r.last) < time.Minute
		m.mu.Unlock()
		if counted != c.counts {
			t.Errorf("%v: counted as activity %v", c.record, counted)
		}
	}
}
