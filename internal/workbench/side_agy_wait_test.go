package workbench

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

// shortLimit is the control limit of these tests' managers.
const shortLimit = 100 * time.Millisecond

// agySide is a side chat of a fake agy that answers a prompt only when told.
type agySide struct {
	*testing.T
	m      *Manager
	parent string
	id     string
	mu     sync.Mutex
	// The ids of the prompts sent, and how many cancellations.
	prompts []any
	cancels int
	// onCancel, when set, answers session/cancel.
	onCancel func(prompt any)
}

// newAgySide opens it with a control limit short enough to pass in a test.
func newAgySide(t *testing.T) *agySide {
	t.Helper()
	m, p, parent := sideFixture(t, "agy")
	m.mu.Lock()
	m.rpcLimit = shortLimit
	m.mu.Unlock()
	m.agyClean = func([]string) error { return nil }
	a := &agySide{T: t, m: m, parent: parent}
	p.reply = func(v map[string]any) {
		switch str(v["method"]) {
		case "session/fork":
			a.receive(map[string]any{"id": v["id"], "result": map[string]any{"sessionId": "fork"}})
		case "session/close":
			a.receive(map[string]any{"id": v["id"], "result": map[string]any{}})
		case "session/prompt":
			a.mu.Lock()
			a.prompts = append(a.prompts, v["id"])
			a.mu.Unlock()
		case "session/cancel":
			a.mu.Lock()
			a.cancels++
			answer, prompt := a.onCancel, a.prompts[len(a.prompts)-1]
			a.mu.Unlock()
			if answer != nil {
				answer(prompt)
			}
		}
	}
	sc, err := m.OpenSide(parent)
	if err != nil {
		t.Fatal(err)
	}
	a.id = sc.ID
	return a
}

func (a *agySide) receive(v map[string]any) {
	v["jsonrpc"] = "2.0"
	a.m.receive(a.parent, 1, v)
}

// ask sends the nth question and returns the id of its prompt.
func (a *agySide) ask(n int) any {
	a.Helper()
	if _, err := a.m.SendSide(a.id, "question", token()); err != nil {
		a.Fatalf("question %d: %v", n, err)
	}
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		a.mu.Lock()
		if len(a.prompts) == n {
			defer a.mu.Unlock()
			return a.prompts[n-1]
		}
		a.mu.Unlock()
		if time.Now().After(deadline) {
			a.Fatalf("prompt %d never sent", n)
		}
	}
}

func (a *agySide) says(text string) {
	a.receive(map[string]any{"method": "session/update", "params": map[string]any{"sessionId": "fork", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": text}}}})
}

func (a *agySide) ends(prompt any, reason string) {
	a.receive(map[string]any{"id": prompt, "result": map[string]any{"stopReason": reason}})
}

// transcript is the side chat's events as text.
func (a *agySide) transcript() string {
	a.Helper()
	events, err := a.m.sideHistory(a.id, 0)
	if err != nil {
		a.Fatal(err)
	}
	var b strings.Builder
	for _, e := range events {
		b.WriteString(e.Kind + " " + string(e.Data) + "\n")
	}
	return b.String()
}

// waiting counts the control replies still waited on.
func (a *agySide) waiting() int {
	a.m.mu.Lock()
	defer a.m.mu.Unlock()
	return len(a.m.find(a.parent).rpc)
}

// settled waits until no control reply is waited on.
func (a *agySide) settled() {
	a.Helper()
	for deadline := time.Now().Add(2 * time.Second); a.waiting() > 0; time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			a.Fatal("still waiting on a reply")
		}
	}
}

// An agy answer longer than the control limit, with an approval on the way,
// goes on to its end, and the next question follows. It used to end in "CLI
// control timed out" while agy went on answering.
func TestLongAgySideAnswerOutlivesTheControlLimit(t *testing.T) {
	a := newAgySide(t)
	prompt := a.ask(1)
	a.says("first part")
	time.Sleep(3 * shortLimit)
	if s, _ := a.m.Side(a.id); s.Status != "running" || s.Error != "" {
		a.says(", late part")
		time.Sleep(60 * time.Millisecond)
		a.ask(2)
		t.Fatalf("past the control limit: %+v; a second prompt went out beside the first\n%s", s, a.transcript())
	}
	a.receive(map[string]any{"id": 7, "method": "session/request_permission", "params": map[string]any{"sessionId": "fork", "options": []any{map[string]any{"optionId": "yes", "kind": "allow_once"}}}})
	time.Sleep(2 * shortLimit)
	if err := a.m.ReplySide(a.id, "7", "allow", nil); err != nil {
		t.Fatal(err)
	}
	a.says("last part")
	a.ends(prompt, "end_turn")
	awaitSide(t, a.m, a.id, "idle")
	if s, _ := a.m.Side(a.id); s.Error != "" {
		t.Fatalf("error: %q", s.Error)
	}
	if h := a.transcript(); !strings.Contains(h, "first part") || !strings.Contains(h, "last part") || strings.Contains(h, "error ") {
		t.Fatalf("transcript:\n%s", h)
	}
	a.ends(a.ask(2), "end_turn")
	awaitSide(t, a.m, a.id, "idle")
	a.m.CloseSide(a.id, true)
	awaitSide(t, a.m, a.id, "closed")
}

// A stop past the control limit ends the wait with agy's reply, and the side
// chat takes the next question.
func TestStopEndsALongAgySideAnswer(t *testing.T) {
	a := newAgySide(t)
	a.onCancel = func(prompt any) { a.ends(prompt, "cancelled") }
	a.ask(1)
	time.Sleep(2 * shortLimit)
	start := time.Now()
	if err := a.m.InterruptSide(a.id); err != nil {
		t.Fatal(err)
	}
	awaitSide(t, a.m, a.id, "idle")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("stop took %s", d)
	}
	if s, _ := a.m.Side(a.id); s.Error != "" {
		t.Fatalf("error: %q", s.Error)
	}
	a.ends(a.ask(2), "end_turn")
	awaitSide(t, a.m, a.id, "idle")
	a.m.CloseSide(a.id, true)
	awaitSide(t, a.m, a.id, "closed")
}

// A close does not wait for agy to answer the cancelled prompt.
func TestCloseEndsALongAgySideAnswer(t *testing.T) {
	a := newAgySide(t)
	a.ask(1)
	time.Sleep(2 * shortLimit)
	start := time.Now()
	if err := a.m.CloseSide(a.id, true); err != nil {
		t.Fatal(err)
	}
	awaitSide(t, a.m, a.id, "closed")
	if d := time.Since(start); d > time.Second {
		t.Fatalf("close took %s", d)
	}
	a.settled()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.cancels != 1 {
		t.Fatalf("%d cancellations sent", a.cancels)
	}
}

// An engine that exits while it answers takes the wait with it.
func TestEngineExitEndsALongAgySideAnswer(t *testing.T) {
	a := newAgySide(t)
	a.ask(1)
	time.Sleep(2 * shortLimit)
	a.m.mu.Lock()
	sc := a.m.sides[a.id]
	a.m.mu.Unlock()
	a.m.exited(a.parent, 1, errors.New("crashed"))
	select {
	case <-sc.done:
	case <-time.After(time.Second):
		t.Fatal("the answer is still waited on")
	}
	a.settled()
	if s, _ := a.m.Side(a.id); s.Status != "interrupted" {
		t.Fatalf("after the exit: %+v", s)
	}
}

// Only replies that end with an answer wait longer than the control limit.
func TestControlLimits(t *testing.T) {
	for method, want := range map[string]time.Duration{
		"session/prompt":         24 * time.Hour,
		"side_question":          12 * time.Minute,
		"thread/settings/update": 5 * time.Second,
		"session/fork":           20 * time.Second,
		"session/close":          20 * time.Second,
		"turn/start":             20 * time.Second,
		"set_model":              20 * time.Second,
	} {
		if got := rpcTimeout(method); got != want {
			t.Errorf("%s: %s, want %s", method, got, want)
		}
	}
}
