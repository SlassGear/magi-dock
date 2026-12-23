package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two Codex sessions, ready: "codex:na" asks "codex:nb".
func messagePair(t *testing.T) (*Manager, *fakeProcess, func(thread string) []string, func(id, text, status string)) {
	t.Helper()
	m, p := fixture(t)
	for _, n := range []string{"na", "nb"} {
		s, _ := m.Create("codex", t.TempDir(), n)
		if err := m.Start(s.ID); err != nil {
			t.Fatal(err)
		}
		gen := m.sessions[s.ID].generation
		m.receive(s.ID, gen, map[string]any{"id": "init", "result": map[string]any{}})
		m.receive(s.ID, gen, map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": n}}})
	}
	sent := func(thread string) []string {
		p.mu.Lock()
		defer p.mu.Unlock()
		var out []string
		for _, in := range p.in {
			params := obj(in["params"])
			if in["method"] == "turn/start" && params["threadId"] == thread {
				out = append(out, str(obj(params["input"].([]any)[0])["text"]))
			}
		}
		return out
	}
	// The session's turn says text and ends with status.
	end := func(id, text, status string) {
		m.mu.Lock()
		gen := m.find(id).generation
		m.mu.Unlock()
		if text != "" {
			m.receive(id, gen, map[string]any{"method": "item/completed", "params": map[string]any{"item": map[string]any{"type": "agentMessage", "text": text}}})
		}
		m.receive(id, gen, map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": status}}})
	}
	return m, p, sent, end
}

func msgWait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out: %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// fallbackAfterIdle runs the fallback twice, a minute apart, as its loop
// would: once to see the receiver idle, once when it has been long enough.
func fallbackAfterIdle(m *Manager) {
	at := time.Now()
	m.messageFallback(at)
	m.messageFallback(at.Add(messageIdleWait))
}

// A message expects a reply, sent with reply: the turn's last words are not
// one. A receiver gone idle without replying has them forwarded once,
// marked automatic; a reply it sends later still goes back.
func TestTheTurnsLastWordsAreNotAReply(t *testing.T) {
	m, _, sent, end := messagePair(t)
	res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "What is the build status?"})
	if err != nil {
		t.Fatal(err)
	}
	id := res.Message.ID
	msgWait(t, "the message reached nb", func() bool { return len(sent("nb")) == 1 })
	got := sent("nb")[0]
	if !strings.Contains(got, "· message "+id+"]") || !strings.Contains(got, "What is the build status?") || !strings.Contains(got, "reply "+id) || !strings.Contains(got, "always send the final result") || strings.Contains(got, "reply expected") {
		t.Fatalf("receiver got %q", got)
	}
	msgWait(t, "working", func() bool { v, _ := m.store.message(id); return v.Status == "working" })
	end("codex:nb", "Upload running in the background.", "completed")
	msgWait(t, "last words kept", func() bool { v, _ := m.store.message(id); return v.LastWords == "Upload running in the background." })
	time.Sleep(50 * time.Millisecond)
	if n := len(sent("na")); n != 0 {
		t.Fatalf("the turn's end answered: %q", sent("na"))
	}
	// Idle, but not for long enough yet.
	m.messageFallback(time.Now())
	if v, _ := m.store.message(id); v.Status != "working" {
		t.Fatalf("forwarded at once: %+v", v)
	}
	m.messageFallback(time.Now().Add(messageIdleWait))
	msgWait(t, "the last words reached na", func() bool { return len(sent("na")) == 1 })
	back := sent("na")[0]
	if !strings.HasPrefix(back, "[Reply from ") || !strings.Contains(back, "to your message "+id+" · automatic]") || !strings.Contains(back, "Upload running in the background.") || !strings.Contains(back, "went idle without replying") {
		t.Fatalf("sender got %q", back)
	}
	v, _ := m.AgentMessageNow(id)
	if v.Status != "answered" || !v.Auto || v.ToSession != "codex:nb" {
		t.Fatalf("message %+v", v)
	}
	// Once only.
	fallbackAfterIdle(m)
	end("codex:na", "", "completed")
	time.Sleep(50 * time.Millisecond)
	if n := len(sent("na")); n != 1 {
		t.Fatalf("forwarded again: %d", n)
	}
	// The result, replied later, still goes back.
	if _, err := m.AgentReply("codex:nb", id, "Uploaded."); err != nil {
		t.Fatal(err)
	}
	msgWait(t, "the late reply", func() bool { return len(sent("na")) == 2 })
	if got := sent("na")[1]; !strings.HasSuffix(got, "Uploaded.") || strings.Contains(got, "automatic") {
		t.Fatalf("late reply %q", got)
	}
	// A reply is not itself replied to.
	end("codex:na", "Thanks.", "completed")
	time.Sleep(50 * time.Millisecond)
	if n := len(sent("nb")); n != 1 {
		t.Fatalf("nb got %d messages", n)
	}
}

// Each reply goes back on its own, and a message replied to is left alone
// by the fallback. While the receiver works in the background it is not
// idle; a failed last turn is said; a message that never reached its
// receiver tells the sender.
func TestRepliesBackgroundWorkAndFailures(t *testing.T) {
	m, _, sent, end := messagePair(t)
	res, _ := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Upload it"})
	id := res.Message.ID
	msgWait(t, "message", func() bool { return len(sent("nb")) == 1 })
	if _, err := m.AgentReply("codex:nb", id, "Started; about two hours."); err != nil {
		t.Fatal(err)
	}
	msgWait(t, "progress", func() bool { return len(sent("na")) == 1 })
	end("codex:na", "", "completed")
	if _, err := m.AgentReply("codex:nb", id, "Done: 52 GB uploaded."); err != nil {
		t.Fatal(err)
	}
	end("codex:nb", "Done with that.", "completed")
	msgWait(t, "result", func() bool { return len(sent("na")) == 2 })
	end("codex:na", "", "completed")
	if got := sent("na"); !strings.HasSuffix(got[0], "Started; about two hours.") || !strings.HasSuffix(got[1], "Done: 52 GB uploaded.") || strings.Contains(got[1], "Started") {
		t.Fatalf("sender got %q", got)
	}
	if v, _ := m.store.message(id); v.Status != "answered" || v.Auto || v.Reply != "Started; about two hours.\n\nDone: 52 GB uploaded." {
		t.Fatalf("message %+v", v)
	}
	fallbackAfterIdle(m)
	time.Sleep(50 * time.Millisecond)
	if n := len(sent("na")); n != 2 {
		t.Fatalf("a replied message was forwarded: %d", n)
	}

	// Background work keeps the receiver busy; its failed turn is said.
	res, _ = m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Two?"})
	id = res.Message.ID
	msgWait(t, "second message", func() bool { return len(sent("nb")) == 2 })
	m.mu.Lock()
	r := m.find("codex:nb")
	if r.tasks == nil {
		r.tasks = map[string]*BackgroundTask{}
	}
	r.tasks["upload"] = &BackgroundTask{ID: "upload", Source: "codex", Kind: "terminal", Status: "running"}
	m.mu.Unlock()
	end("codex:nb", "", "failed")
	msgWait(t, "turn end kept", func() bool { v, _ := m.store.message(id); return v.LastEnd == "the turn failed" })
	fallbackAfterIdle(m)
	if v, _ := m.store.message(id); v.Status != "working" {
		t.Fatalf("forwarded while background work ran: %+v", v)
	}
	m.mu.Lock()
	r.tasks["upload"].Status = "completed"
	m.mu.Unlock()
	fallbackAfterIdle(m)
	msgWait(t, "said nothing", func() bool { return len(sent("na")) == 3 })
	if got := sent("na")[2]; !strings.Contains(got, "· automatic]") || !strings.Contains(got, "went idle without replying and said nothing. Its last turn: the turn failed.") {
		t.Fatalf("note %q", got)
	}
	end("codex:na", "", "completed")

	// Never delivered: removed from the queue.
	queued := AgentMessage{ID: "m-q1", Kind: "ask", From: "codex:na", FromLabel: "na", To: "codex:nb", ToLabel: "nb", Status: "queued", Created: time.Now().UTC().Format(time.RFC3339Nano)}
	m.store.saveMessage(queued)
	m.endTagged(msgTag+"m-q1", "codex:nb", "the user removed it from the queue")
	if v, _ := m.store.message("m-q1"); v.Status != "failed" || !strings.Contains(v.Reply, "not delivered: the user removed it from the queue") {
		t.Fatalf("not delivered: %+v", v)
	}
}

// Asks in a chain stop at the depth limit; targets are checked.
func TestAsksAreLimited(t *testing.T) {
	m, _, sent, _ := messagePair(t)
	deep := AgentMessage{ID: "m-deep", Kind: "ask", Depth: messageDepthMax, Created: time.Now().UTC().Format(time.RFC3339Nano), Status: "working"}
	m.store.saveMessage(deep)
	m.mu.Lock()
	m.find("codex:nb").routineRun = msgTag + "m-deep"
	m.mu.Unlock()
	if _, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:nb", To: "codex:na", Text: "And you?"}); err == nil || !strings.Contains(err.Error(), "agents in a row") {
		t.Fatalf("a deep ask: %v", err)
	}
	long := AgentMessage{ID: "m-long", Kind: "ask", Rounds: messageRoundsMax, Created: time.Now().UTC().Format(time.RFC3339Nano), Status: "answered"}
	m.store.saveMessage(long)
	m.mu.Lock()
	m.find("codex:nb").routineRun = repTag + "m-long"
	m.mu.Unlock()
	if _, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:nb", To: "codex:na", Text: "Next?"}); err == nil || !strings.Contains(err.Error(), "each after an answer") || !strings.Contains(err.Error(), "the user, who can tell you to go on") {
		t.Fatalf("a long run of asks: %v", err)
	}
	// However the asks went, no more than messageTreeMax come of one.
	now := time.Now().UTC().Format(time.RFC3339Nano)
	m.store.saveMessage(AgentMessage{ID: "m-root", Kind: "ask", Created: now, Status: "answered"})
	for i := 1; i < messageTreeMax; i++ {
		m.store.saveMessage(AgentMessage{ID: fmt.Sprintf("m-t%d", i), Kind: "ask", Root: "m-root", Depth: 1, Created: now, Status: "answered"})
	}
	m.mu.Lock()
	m.find("codex:nb").routineRun = msgTag + "m-t1"
	m.mu.Unlock()
	if _, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:nb", To: "codex:na", Text: "More?"}); err == nil || !strings.Contains(err.Error(), "already came of one message") {
		t.Fatalf("a large tree of asks: %v", err)
	}
	m.mu.Lock()
	m.find("codex:nb").routineRun = ""
	m.mu.Unlock()
	for _, to := range []string{"", "nobody", "codex:n", "codex:na"} {
		if _, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: to, Text: "x"}); err == nil {
			t.Errorf("target %q accepted", to)
		}
	}
	if len(sent("na")) != 0 {
		t.Fatal("a refused message was sent")
	}
}

// An agent working through steps with another, asking the next one as
// each answer comes, stays at one level: more rounds than the depth limit
// go through. Asking back while handling an ask is a level deeper.
func TestAsksAfterAnswersAreRounds(t *testing.T) {
	m, _, sent, end := messagePair(t)
	var first, last string
	for i := 0; i < 6; i++ {
		if i > 0 {
			msgWait(t, "the answer is being handled", func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return m.find("codex:na").routineRun == repTag+last
			})
		}
		res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: fmt.Sprintf("Step %d?", i+1)})
		if err != nil {
			t.Fatalf("step %d: %v", i+1, err)
		}
		if i == 0 {
			first = res.Message.ID
		}
		if v := res.Message; v.Depth != 0 || v.Rounds != i || v.Root != first {
			t.Fatalf("step %d: depth %d, rounds %d, root %s", i+1, v.Depth, v.Rounds, v.Root)
		}
		last = res.Message.ID
		if i > 0 {
			end("codex:na", "", "completed")
		}
		msgWait(t, "the step reached nb", func() bool { return len(sent("nb")) == i+1 })
		if i == 5 {
			break
		}
		if _, err := m.AgentReply("codex:nb", last, fmt.Sprintf("Step %d done.", i+1)); err != nil {
			t.Fatal(err)
		}
		end("codex:nb", "", "completed")
		msgWait(t, "the answer reached na", func() bool { return len(sent("na")) == i+1 })
	}
	msgWait(t, "nb handles the last step", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.find("codex:nb").routineRun == msgTag+last
	})
	res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:nb", To: "codex:na", Text: "Which build?"})
	if err != nil {
		t.Fatal(err)
	}
	if v := res.Message; v.Depth != 1 || v.Rounds != 0 || v.Root != first {
		t.Fatalf("an ask back: depth %d, rounds %d, root %s", v.Depth, v.Rounds, v.Root)
	}
	// A turn of the user's starts again.
	msgWait(t, "na handles the ask back", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.find("codex:na").routineRun == msgTag+res.Message.ID
	})
	end("codex:na", "The main build.", "completed")
	msgWait(t, "na's turn ended", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.find("codex:na").routineRun == ""
	})
	res, err = m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Anew"})
	if err != nil {
		t.Fatal(err)
	}
	if v := res.Message; v.Depth != 0 || v.Rounds != 0 || v.Root != v.ID {
		t.Fatalf("a user's turn: %+v", v)
	}
}

// After a restart, a queued message goes out again; one the receiver was
// working on is left to the fallback, which says the workbench restarted.
func TestMessagesAfterARestart(t *testing.T) {
	m, _, sent, _ := messagePair(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	m.store.saveMessage(AgentMessage{ID: "m-q", Kind: "ask", From: "codex:na", FromLabel: "na", To: "codex:nb", ToLabel: "nb", Text: "Queued before", Status: "queued", Created: now})
	m.store.saveMessage(AgentMessage{ID: "m-w", Kind: "ask", From: "codex:na", FromLabel: "na", To: "codex:nb", ToLabel: "nb", ToSession: "codex:gone", Text: "Half done", Status: "working", LastWords: "Halfway.", Created: now})
	m.started = time.Now().Add(time.Second)
	m.recoverMessages(m.messagesLeft())
	msgWait(t, "re-sent", func() bool { return len(sent("nb")) == 1 })
	if !strings.Contains(sent("nb")[0], "Queued before") {
		t.Fatalf("re-sent %q", sent("nb")[0])
	}
	if len(sent("na")) != 0 {
		t.Fatalf("sender told at once: %q", sent("na"))
	}
	fallbackAfterIdle(m)
	msgWait(t, "told", func() bool { return len(sent("na")) == 1 })
	if got := sent("na")[0]; !strings.Contains(got, "Halfway.") || !strings.Contains(got, "Magi Dock restarted while it worked on this") {
		t.Fatalf("sender told %q", got)
	}
}

// An answer whose sender's session is gone, and not an assistant's, is
// kept with the message.
func TestAnswersWithoutTheirSender(t *testing.T) {
	m, _, _, _ := messagePair(t)
	m.store.saveMessage(AgentMessage{ID: "m-x", Kind: "ask", From: "codex:gone", FromLabel: "gone", To: "codex:nb", Status: "working", Created: time.Now().UTC().Format(time.RFC3339Nano)})
	v, err := m.AgentReply("codex:nb", "m-x", "Here.")
	if err != nil {
		t.Fatal(err)
	}
	if v.ReplyStatus != "undeliverable" || v.Reply != "Here." || v.Status != "answered" {
		t.Fatalf("%+v", v)
	}
}

// A session an agent's message (or the user's "%name" one) starts is named
// after what it says, not its header.
func TestSessionsStartedByMessagesAreNamed(t *testing.T) {
	for text, want := range map[string]string{
		"[From another session: Moss: Today · message m-1]\n\nCheck the build\nplease":                  "From Moss: Today: Check the build",
		"[From another session: Moss: Today · message m-1 · reply expected]\n\nCheck the build\nplease": "From Moss: Today: Check the build",
		"[Reply from Mail · session ab · to your message m-2]\n\nTwo mails":                             "Answer from Mail: Two mails",
		"[From the user, sent from \"Fix login\"]\n\nRemember Friday":                                   "Fix login → Remember Friday",
		"plain": "",
	} {
		if got := messageTitleOf(text); got != want {
			t.Errorf("%q: %q", text, got)
		}
	}
}

// A request in the mailbox that cannot be made into one is answered as
// such; it never takes the workbench down. One that can is served with
// the token checked.
func TestTheMailboxAnswersEveryRequest(t *testing.T) {
	m, _ := fixture(t)
	s := &Server{Manager: m, agentToken: "tok"}
	dir := t.TempDir()
	read := func(id string) MailboxResponse {
		var r MailboxResponse
		b, err := os.ReadFile(filepath.Join(dir, id+".res"))
		if err != nil {
			t.Fatalf("%s: no answer", id)
		}
		json.Unmarshal(b, &r)
		return r
	}
	for id, req := range map[string]string{
		"bad-path":   `{"method":"POST","path":"messages/m-1 2/reply","token":"tok"}`,
		"bad-escape": `{"method":"GET","path":"messages/%zz","token":"tok"}`,
		"bad-method": `{"method":"G T","path":"targets","token":"tok"}`,
		"not-json":   `{`,
	} {
		s.answerMailbox(dir, id, []byte(req))
		if r := read(id); r.Status < 400 {
			t.Errorf("%s: %+v", id, r)
		}
	}
	s.answerMailbox(dir, "no-token", []byte(`{"method":"GET","path":"targets","token":"nope"}`))
	if r := read("no-token"); r.Status != 403 {
		t.Fatalf("without the token: %+v", r)
	}
	s.answerMailbox(dir, "ok", []byte(`{"method":"GET","path":"targets","token":"tok"}`))
	if r := read("ok"); r.Status != 200 {
		t.Fatalf("with the token: %+v", r)
	}
}

// steerInputs are the texts a Codex thread got with turn/steer; each
// turn/steer is answered as accepted.
func steerInputs(m *Manager, p *fakeProcess, id string) []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	var out []string
	for _, in := range p.in {
		if in["method"] == "turn/steer" {
			input := list(obj(in["params"])["input"])
			out = append(out, str(obj(input[len(input)-1])["text"]))
		}
	}
	return out
}

// acceptSteers answers the next turn/steer the session sends.
func acceptSteers(t *testing.T, m *Manager, p *fakeProcess, id string) {
	t.Helper()
	before := len(steerInputs(m, p, id))
	go func() {
		var v map[string]any
		for deadline := time.Now().Add(15 * time.Second); v == nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			p.mu.Lock()
			n := 0
			for _, in := range p.in {
				if in["method"] == "turn/steer" {
					if n == before {
						v = in
					}
					n++
				}
			}
			p.mu.Unlock()
		}
		if v != nil {
			m.mu.Lock()
			gen := m.find(id).generation
			m.mu.Unlock()
			m.receive(id, gen, map[string]any{"id": v["id"], "result": map[string]any{"turnId": "t-1"}})
		}
	}()
}

// A message goes into the receiver's running turn (no flag needed) and
// asks it to reply first; that turn's end does not answer it, and the
// turn's own work is left alone.
func TestMessagesSteerIntoTheRunningTurn(t *testing.T) {
	m, p, sent, end := messagePair(t)
	if err := m.Send("codex:nb", "Long task"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	gen := m.find("codex:nb").generation
	m.mu.Unlock()
	m.receive("codex:nb", gen, map[string]any{"method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": "t-1"}}})
	acceptSteers(t, m, p, "codex:nb")
	res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Which branch?"})
	if err != nil || res.State != "steered" {
		t.Fatalf("ask --now: %+v %v", res, err)
	}
	id := res.Message.ID
	if got := steerInputs(m, p, "codex:nb"); len(got) != 1 || !strings.Contains(got[0], "· message "+res.Message.ID+"]") || !strings.Contains(got[0], "in the middle of other work") || !strings.Contains(got[0], "Which branch?") {
		t.Fatalf("steered %q", got)
	}
	if n := len(sent("nb")); n != 1 {
		t.Fatalf("a new turn was started for it: %d", n)
	}
	msgWait(t, "working", func() bool { v, _ := m.store.message(id); return v.Status == "working" })
	m.mu.Lock()
	handled := m.find("codex:nb").steeredTags
	m.mu.Unlock()
	if len(handled) != 1 || handled[0] != msgTag+id {
		t.Fatalf("the turn handles %v", handled)
	}
	if _, err := m.AgentReply("codex:nb", id, "main"); err != nil {
		t.Fatal(err)
	}
	end("codex:nb", "The task is done.", "completed")
	msgWait(t, "the reply reached na", func() bool { return len(sent("na")) == 1 })
	time.Sleep(50 * time.Millisecond)
	if back := sent("na"); len(back) != 1 || !strings.HasSuffix(back[0], "main") {
		t.Fatalf("sender got %q", back)
	}
	m.mu.Lock()
	left := m.find("codex:nb").steeredTags
	m.mu.Unlock()
	if len(left) != 0 {
		t.Fatalf("tags left: %v", left)
	}
}

// With no turn running, --now sends as usual; while a request waits for the
// user, it queues and reaches the receiver after; a session stopped with
// one in its turn leaves it to the fallback, which says so.
func TestNowFallsBackAndEnds(t *testing.T) {
	m, p, sent, end := messagePair(t)
	res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Idle?"})
	if err != nil || res.State != "sent" || len(sent("nb")) != 1 {
		t.Fatalf("idle: %+v %v %d", res, err, len(sent("nb")))
	}
	m.AgentReply("codex:nb", res.Message.ID, "Yes.")
	end("codex:nb", "", "completed")
	msgWait(t, "first reply", func() bool { return len(sent("na")) == 1 })

	// A turn waiting for the user's approval: queued, the tag kept.
	if err := m.Send("codex:nb", "Deploy"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	r := m.find("codex:nb")
	gen := r.generation
	m.mu.Unlock()
	m.receive("codex:nb", gen, map[string]any{"method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": "t-2"}}})
	m.receive("codex:nb", gen, map[string]any{"id": "req-1", "method": "item/commandExecution/requestApproval", "params": map[string]any{"command": "deploy"}})
	res, err = m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Status?"})
	if err != nil || res.State != "queued" {
		t.Fatalf("waiting: %+v %v", res, err)
	}
	queuedID := res.Message.ID
	m.mu.Lock()
	delete(r.pending, "req-1")
	m.mu.Unlock()
	end("codex:nb", "Deployed.", "completed")
	msgWait(t, "the queued message sent", func() bool { return len(sent("nb")) == 3 })
	msgWait(t, "it reached nb", func() bool { v, _ := m.store.message(queuedID); return v.Status == "working" })
	m.AgentReply("codex:nb", queuedID, "All good.")
	end("codex:nb", "", "completed")
	msgWait(t, "its reply", func() bool {
		v, _ := m.store.message(queuedID)
		return v.Status == "answered" && v.Reply == "All good."
	})

	// The session is stopped with a message sent --now in its turn.
	if err := m.Send("codex:nb", "Another"); err != nil {
		t.Fatal(err)
	}
	m.receive("codex:nb", gen, map[string]any{"method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": "t-3"}}})
	acceptSteers(t, m, p, "codex:nb")
	res, err = m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Still there?"})
	if err != nil || res.State != "steered" {
		t.Fatalf("ask --now: %+v %v", res, err)
	}
	msgWait(t, "working", func() bool { v, _ := m.store.message(res.Message.ID); return v.Status == "working" })
	if err := m.Stop("codex:nb", false); err != nil {
		t.Fatal(err)
	}
	msgWait(t, "the stop kept", func() bool { v, _ := m.store.message(res.Message.ID); return v.LastEnd == "its session was stopped" })
	fallbackAfterIdle(m)
	msgWait(t, "the sender told", func() bool {
		v, _ := m.store.message(res.Message.ID)
		return v.Status == "answered" && v.Auto && strings.Contains(v.Reply, "its session was stopped")
	})
}

// onSteer waits for the session's nth turn/steer, runs first, then answers
// it with answer (a result or an error).
func onSteer(m *Manager, p *fakeProcess, id string, nth int, first func(), answer map[string]any) {
	go func() {
		var v map[string]any
		for deadline := time.Now().Add(15 * time.Second); v == nil && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			p.mu.Lock()
			n := 0
			for _, in := range p.in {
				if in["method"] == "turn/steer" {
					if n == nth {
						v = in
					}
					n++
				}
			}
			p.mu.Unlock()
		}
		if v == nil {
			return
		}
		first()
		m.mu.Lock()
		gen := m.find(id).generation
		m.mu.Unlock()
		answer["id"] = v["id"]
		m.receive(id, gen, answer)
	}()
}

// The turn ends while turn/steer has not answered: taken, the message has
// reached the receiver; refused, it goes to the queue and its own turn
// takes it. An agent that dies with a message in its turn leaves it to
// the fallback, which says so.
func TestNowSteerRacesTheTurnEnd(t *testing.T) {
	m, p, sent, end := messagePair(t)
	turn := func(text, turnID string) {
		t.Helper()
		if err := m.Send("codex:nb", text); err != nil {
			t.Fatal(err)
		}
		m.mu.Lock()
		gen := m.find("codex:nb").generation
		m.mu.Unlock()
		m.receive("codex:nb", gen, map[string]any{"method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": turnID}}})
	}
	endedMeanwhile := func(reply string) func() {
		return func() {
			end("codex:nb", reply, "completed")
			msgWait(t, "turn ended", func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				return !m.find("codex:nb").turn
			})
		}
	}

	turn("First", "t-1")
	onSteer(m, p, "codex:nb", 0, endedMeanwhile("main"), map[string]any{"result": map[string]any{"turnId": "t-1"}})
	res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Which branch?"})
	if err != nil || res.State != "steered" {
		t.Fatalf("taken: %+v %v", res, err)
	}
	msgWait(t, "reached nb", func() bool { v, _ := m.store.message(res.Message.ID); return v.Status == "working" })

	turn("Second", "t-2")
	onSteer(m, p, "codex:nb", 1, endedMeanwhile("Unrelated"), map[string]any{"error": map[string]any{"message": "no active turn"}})
	res, err = m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Status?"})
	if err != nil || res.State == "steered" {
		t.Fatalf("refused: %+v %v", res, err)
	}
	msgWait(t, "sent as a turn of its own", func() bool { return len(sent("nb")) == 3 })
	msgWait(t, "its own turn took it", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.find("codex:nb").routineRun == msgTag+res.Message.ID
	})
	end("codex:nb", "All good.", "completed")

	turn("Third", "t-3")
	acceptSteers(t, m, p, "codex:nb")
	res, err = m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Alive?"})
	if err != nil || res.State != "steered" {
		t.Fatalf("third: %+v %v", res, err)
	}
	msgWait(t, "working", func() bool { v, _ := m.store.message(res.Message.ID); return v.Status == "working" })
	m.mu.Lock()
	gen := m.find("codex:nb").generation
	m.mu.Unlock()
	m.exited("codex:nb", gen, errors.New("crashed"))
	msgWait(t, "the exit kept", func() bool {
		v, _ := m.store.message(res.Message.ID)
		return v.LastEnd == "its agent stopped before the turn ended"
	})
	m.mu.Lock()
	left := m.find("codex:nb").steeredTags
	m.mu.Unlock()
	if len(left) != 0 {
		t.Fatalf("left: %v", left)
	}
}

// Last words come from the turns that handled the message and from turns
// the engine started itself (a background task ended), never from a turn
// of the user's. Last words never follow a reply that came meanwhile.
func TestLastWordsComeFromTheMessagesTurns(t *testing.T) {
	m, _, sent, end := messagePair(t)
	res, _ := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Upload it"})
	id := res.Message.ID
	msgWait(t, "message", func() bool { return len(sent("nb")) == 1 })
	end("codex:nb", "Uploading in the background.", "completed")
	msgWait(t, "kept", func() bool { v, _ := m.store.message(id); return v.LastWords == "Uploading in the background." })

	// The user's own turn: not for the sender.
	if err := m.Send("codex:nb", "Something private"); err != nil {
		t.Fatal(err)
	}
	end("codex:nb", "PRIVATE", "completed")
	time.Sleep(50 * time.Millisecond)
	if v, _ := m.store.message(id); v.LastWords != "Uploading in the background." {
		t.Fatalf("a user's turn was kept: %q", v.LastWords)
	}

	// A turn the engine started itself.
	m.mu.Lock()
	gen := m.find("codex:nb").generation
	m.mu.Unlock()
	m.receive("codex:nb", gen, map[string]any{"method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": "t-self"}}})
	end("codex:nb", "Uploaded: 52 GB.", "completed")
	msgWait(t, "kept", func() bool { v, _ := m.store.message(id); return v.LastWords == "Uploaded: 52 GB." })

	// A reply lands while the fallback is on its way: the automatic one is
	// dropped.
	stale, _ := m.store.message(id)
	if _, err := m.AgentReply("codex:nb", id, "Done."); err != nil {
		t.Fatal(err)
	}
	msgWait(t, "reply", func() bool { return len(sent("na")) == 1 })
	m.forwardLastWords(stale)
	time.Sleep(50 * time.Millisecond)
	if v, _ := m.store.message(id); len(sent("na")) != 1 || v.Auto {
		t.Fatalf("forwarded after a reply: %d %+v", len(sent("na")), v)
	}
}

// After a restart only the reply that was on its way goes again, as it was.
func TestARestartSendsOnlyTheReplyOnItsWay(t *testing.T) {
	m, _, sent, _ := messagePair(t)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	out := "[Reply from nb · session nb · to your message m-r]\n\nSecond."
	m.store.saveMessage(AgentMessage{ID: "m-r", Kind: "ask", From: "codex:na", FromLabel: "na", To: "codex:nb", ToLabel: "nb", ToSession: "codex:nb", Status: "answered", Auto: true, Reply: "First.\n\nSecond.", ReplyStatus: "queued", Outgoing: out, Created: now})
	m.started = time.Now().Add(time.Second)
	m.recoverMessages(m.messagesLeft())
	msgWait(t, "re-sent", func() bool { return len(sent("na")) == 1 })
	if got := sent("na")[0]; got != out {
		t.Fatalf("re-sent %q", got)
	}
	if v, _ := m.store.message("m-r"); v.Reply != "First.\n\nSecond." {
		t.Fatalf("record %q", v.Reply)
	}
}

// A reply goes into the sender's running turn too, rather than waiting
// for it to end.
func TestRepliesSteerIntoTheSendersTurn(t *testing.T) {
	m, p, sent, _ := messagePair(t)
	res, _ := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "codex:nb", Text: "Build status?"})
	msgWait(t, "message", func() bool { return len(sent("nb")) == 1 })
	if err := m.Send("codex:na", "Other work"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	gen := m.find("codex:na").generation
	m.mu.Unlock()
	m.receive("codex:na", gen, map[string]any{"method": "turn/started", "params": map[string]any{"turn": map[string]any{"id": "t-a"}}})
	acceptSteers(t, m, p, "codex:na")
	if _, err := m.AgentReply("codex:nb", res.Message.ID, "Green."); err != nil {
		t.Fatal(err)
	}
	if got := steerInputs(m, p, "codex:na"); len(got) != 1 || !strings.HasPrefix(got[0], "[Reply from ") || !strings.HasSuffix(got[0], "Green.") {
		t.Fatalf("steered %q", got)
	}
	if n := len(sent("na")); n != 1 {
		t.Fatalf("a turn was started for the reply: %d", n)
	}
	msgWait(t, "delivered", func() bool { v, _ := m.store.message(res.Message.ID); return v.ReplyStatus == "delivered" })
}

// To an assistant with a session per request, a sender's later asks go on
// in the session its earlier one started; --new, an archived session or
// another sender start afresh.
func TestAsksToAPerTaskAssistantStayInOneSession(t *testing.T) {
	m, _, sent, _ := messagePair(t)
	root := t.TempDir()
	_ = m.store.setting("assistants", assistantsSetting{Root: root})
	writeToml(t, filepath.Join(root, "video", "assistant.toml"), "name = \"Video\"\nagent = \"codex\"\nsessions = \"per-task\"")
	// The session na's first ask to Video started (thread nv).
	work, _ := m.Create("codex", filepath.Join(root, "video"), "v")
	if err := m.Start(work.ID); err != nil {
		t.Fatal(err)
	}
	gen := m.sessions[work.ID].generation
	m.receive(work.ID, gen, map[string]any{"id": "init", "result": map[string]any{}})
	m.receive(work.ID, gen, map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": "nv"}}})
	at := func(ago time.Duration) string { return time.Now().Add(-ago).UTC().Format(time.RFC3339Nano) }
	for _, v := range []AgentMessage{
		// An older session of Video's that na asked first, still there.
		{ID: "m-older", From: "codex:na", To: "video", ToDir: "video", ToSession: "codex:old", Created: at(2 * time.Hour)},
		{ID: "m-first", From: "codex:na", To: "video", ToDir: "video", ToSession: "codex:nv", Created: at(time.Hour)},
		// Later, na asked a session by its id (a question back, say): that
		// does not move its conversation with Video.
		{ID: "m-byid", From: "codex:na", To: "codex:old", ToSession: "codex:old", Created: at(time.Minute)},
		// nb's message went to a session in Video's folder, but to another
		// assistant's name: not nb's conversation with Video.
		{ID: "m-nb", From: "codex:nb", To: "mail", ToDir: "mail", ToSession: "codex:nv", Created: at(time.Minute)},
	} {
		v.Kind, v.Status = "ask", "answered"
		if err := m.store.saveMessage(v); err != nil {
			t.Fatal(err)
		}
	}
	archived := false
	m.as.lookup = func(id string) (Session, bool) {
		switch id {
		case "codex:nv":
			return Session{ID: id, Title: "Storyboard", Cwd: filepath.Join(root, "video"), Archived: archived}, true
		case "codex:old":
			return Session{ID: id, Title: "Older", Cwd: filepath.Join(root, "video")}, true
		case "codex:na", "codex:nb":
			return Session{ID: id, Cwd: t.TempDir()}, true
		}
		return Session{}, false
	}
	res, err := m.AgentAsk(AgentMessageRequest{Caller: "codex:na", To: "video", Text: "Also the cover"})
	if err != nil || !res.Continued || res.Started || res.Message.ToSession != "codex:nv" || res.Message.ToLabel != "Video: Storyboard" || res.Message.ToDir != "video" {
		t.Fatalf("follow-up: %+v %v", res, err)
	}
	if got := sent("nv"); len(got) != 1 || !strings.Contains(got[0], "Also the cover") {
		t.Fatalf("nv got %q", got)
	}
	// Not with --new, nor for another sender, nor once it is archived.
	video := messageTarget{dir: "video", label: "Video"}
	if got, ok := m.followUp("codex:na", video, true); ok || got != video {
		t.Fatalf("--new: %+v", got)
	}
	if got, ok := m.followUp("codex:nb", video, false); ok || got != video {
		t.Fatalf("another sender: %+v", got)
	}
	// Archived: the one before it that is still there.
	archived = true
	if got, ok := m.followUp("codex:na", video, false); !ok || got.session != "codex:old" {
		t.Fatalf("with the newest archived: %+v", got)
	}
}
