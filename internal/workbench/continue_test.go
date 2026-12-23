package workbench

import (
	"errors"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func continueOn(t *testing.T, m *Manager) {
	t.Helper()
	p := m.Preferences()
	p.ContinueAfterUpdate = true
	if err := m.SetPreferences(p); err != nil {
		t.Fatal(err)
	}
}

func noted(m *Manager) []string {
	var n continueNote
	m.store.readSetting(continueKey, &n)
	var ids []string
	for _, c := range n.Sessions {
		ids = append(ids, c.ID)
	}
	slices.Sort(ids)
	return ids
}

// Off unless turned on, and then only what the restart cuts short.
func TestNoteSessionsAtWork(t *testing.T) {
	m, p := fixture(t)
	add := func(name string, change func(*runtime)) {
		r := &runtime{session: Session{ID: "codex:" + name, NativeID: name, Agent: "codex", Status: "idle"}, pending: map[string]any{}, proc: p, ready: true}
		change(r)
		m.sessions[r.session.ID] = r
	}
	add("turn", func(r *runtime) { r.turn = true })
	add("approval", func(r *runtime) {
		r.turn, r.pending["1"] = true, map[string]any{"method": "item/commandExecution/requestApproval"}
	})
	add("question", func(r *runtime) { r.asking = true })
	add("background", func(r *runtime) {
		r.last, r.childBusy = time.Now(), map[string]bool{"sub": true}
	})
	add("idle", func(*runtime) {})
	add("asleep", func(r *runtime) { r.proc = nil })
	add("asleep-asking", func(r *runtime) { r.proc, r.asking = nil, true })
	add("stopped", func(r *runtime) { r.turn, r.interrupted = true, true })
	add("ended", func(r *runtime) { r.proc, r.planReady, r.session.Status = nil, true, "stopped" })
	add("elsewhere", func(r *runtime) { r.turn, r.session.ReadOnly = true, true })
	add("unborn", func(r *runtime) { r.turn, r.session.NativeID = true, "" })

	now := time.Now()
	if m.Preferences().ContinueAfterUpdate {
		t.Fatal("on by default")
	}
	if err := m.noteAtWork(now); err != nil || len(noted(m)) != 0 {
		t.Fatalf("off, noted %v %v", noted(m), err)
	}
	continueOn(t, m)
	if err := m.noteAtWork(now); err != nil {
		t.Fatal(err)
	}
	want := []string{"codex:approval", "codex:asleep-asking", "codex:background", "codex:question", "codex:turn"}
	if got := noted(m); !slices.Equal(got, want) {
		t.Fatalf("noted %v", got)
	}
	// Put back by a second install before any was told: they stay noted.
	clear(m.sessions)
	add("late", func(r *runtime) { r.turn = true })
	_ = m.noteAtWork(now.Add(time.Minute))
	if got := noted(m); len(got) != 6 {
		t.Fatalf("second install: %v", got)
	}
	// Long after, only what works then.
	_ = m.noteAtWork(now.Add(time.Hour))
	if got := noted(m); !slices.Equal(got, []string{"codex:late"}) {
		t.Fatalf("an hour later: %v", got)
	}
}

func note(t *testing.T, m *Manager, at time.Time, list ...continued) {
	t.Helper()
	if err := m.store.setting(continueKey, continueNote{At: at, Sessions: list}); err != nil {
		t.Fatal(err)
	}
}

func TestContinueSessions(t *testing.T) {
	m, _, sent, end := messagePair(t)
	na, nb, gone := continued{ID: "codex:na"}, continued{ID: "codex:nb"}, continued{ID: "codex:gone"}
	run := func() { m.loadContinuing(time.Now()); m.continueSessions() }
	// Turned off since, or too old: dropped.
	note(t, m, time.Now(), na)
	run()
	continueOn(t, m)
	note(t, m, time.Now().Add(-continueWithin), na)
	run()
	if len(sent("na")) != 0 || len(noted(m)) != 0 {
		t.Fatalf("sent %v, noted %v", sent("na"), noted(m))
	}
	// One at work on another message gets it after that.
	m.mu.Lock()
	m.find("codex:nb").turn = true
	m.mu.Unlock()
	note(t, m, time.Now(), na, nb, gone)
	run()
	if got := sent("na"); len(got) != 1 || got[0] != continueText || routineLabelOf(got[0]) == "" {
		t.Fatalf("sent %q", got)
	}
	m.mu.Lock()
	queue := m.find("codex:nb").queue
	m.mu.Unlock()
	if len(sent("nb")) != 0 || len(queue) != 1 || queue[0].Text != continueText {
		t.Fatalf("the busy one got %v, waiting %v", sent("nb"), queue)
	}
	// Once only.
	end("codex:na", "Done.", "completed")
	run()
	if len(sent("na")) != 1 {
		t.Fatalf("again: %v", sent("na"))
	}
}

// A restart while sessions are being told: those not told yet stay noted,
// and no engine starts any more.
func TestContinueCutShort(t *testing.T) {
	m, _, sent, _ := messagePair(t)
	continueOn(t, m)
	now := time.Now()
	note(t, m, now, continued{ID: "codex:na"}, continued{ID: "codex:nb", Tag: "msg:m-1"})
	m.loadContinuing(now)
	if c, ok := m.nextToContinue(); !ok || c.ID != "codex:na" {
		t.Fatalf("next %v %v", c, ok)
	}
	if m.receiverIdle("codex:na") || m.receiverIdle("codex:nb") {
		t.Fatal("idle before it was told")
	}
	if err := m.noteAtWork(now); err != nil || len(noted(m)) != 2 {
		t.Fatalf("noted %v %v", noted(m), err)
	}
	// Its engine is stopped before the workbench is.
	m.told(continued{ID: "codex:na"}, errors.New("agent exited during startup"))
	m.continueSessions()
	if len(noted(m)) != 2 || len(sent("nb")) != 0 {
		t.Fatalf("announced: noted %v, sent %v", noted(m), sent("nb"))
	}
	m.mu.Lock()
	m.closing = true
	m.mu.Unlock()
	m.continueSessions()
	if len(noted(m)) != 2 || len(sent("na"))+len(sent("nb")) != 0 {
		t.Fatalf("closing: noted %v, sent %v %v", noted(m), sent("na"), sent("nb"))
	}
}

func TestBeforeRestartNeedsTheToken(t *testing.T) {
	m, p := fixture(t)
	continueOn(t, m)
	m.sessions["codex:a"] = &runtime{session: Session{ID: "codex:a", NativeID: "a", Agent: "codex"}, pending: map[string]any{}, proc: p, turn: true}
	s := NewServer(m, nil, "magi.localhost:17880", "")
	s.stopToken, s.stop = "secret", func() { t.Error("stopped") }
	for _, c := range []struct {
		remote, token string
		want          int
	}{{"203.0.113.9:4000", "secret", 403}, {"127.0.0.1:4000", "wrong", 403}, {"127.0.0.1:4000", "secret", 204}} {
		r := httptest.NewRequest("POST", "http://127.0.0.1:17880/api/local/before-restart", nil)
		r.RemoteAddr = c.remote
		r.Header.Set(stopHeader, c.token)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != c.want || (len(noted(m)) == 1) != (c.want == 204) {
			t.Fatalf("%+v: %d %s, noted %v", c, w.Code, strings.TrimSpace(w.Body.String()), noted(m))
		}
	}
}

// restart is what the update does to a session at work, as far as the
// runtime sees it.
func restart(m *Manager, id string) {
	m.mu.Lock()
	r := m.find(id)
	r.turn, r.routineRun, r.steeredTags, r.selfTurn, m.runsKept = false, "", nil, false, nil
	m.mu.Unlock()
	m.loadRoutines()
}

// A routine's turn cut short by an update keeps its run open, and in its
// lane, until the turn that goes on ends.
func TestContinuedRoutineRun(t *testing.T) {
	m, _, sent, end := messagePair(t)
	continueOn(t, m)
	now := time.Now()
	old := now.Add(-time.Hour).UTC().Format(time.RFC3339Nano)
	for _, v := range []RoutineRun{
		// It waited in the session's queue first.
		{ID: "run-1", Routine: "r", Name: "check", Status: "queued", Assistant: "main", Sent: old, Session: "codex:na"},
		{ID: "run-2", Routine: "r", Name: "other", Status: "sent", Session: "codex:nb"},
	} {
		if err := m.store.saveRun(v); err != nil {
			t.Fatal(err)
		}
	}
	status := func(id string) string { v, _ := m.store.run(id); return v.Status }
	m.mu.Lock()
	r := m.find("codex:na")
	r.turn, r.routineRun = true, "run-1"
	m.mu.Unlock()
	if err := m.noteAtWork(now); err != nil {
		t.Fatal(err)
	}
	m.routineTurnEnded("run-1", "codex:na", true, "its session was stopped", "")
	restart(m, "codex:na")
	m.tickLanes(now)
	if status("run-1") != "queued" || status("run-2") != "failed" {
		t.Fatalf("after the start: %s, %s", status("run-1"), status("run-2"))
	}
	m.continueSessions()
	msgWait(t, "told", func() bool { return len(sent("na")) == 1 })
	end("codex:na", "All good.", "completed")
	msgWait(t, "the run's end", func() bool { return status("run-1") == "done" })
	if v, _ := m.store.run("run-1"); !strings.Contains(v.Report, "All good.") {
		t.Fatalf("report %q", v.Report)
	}
}

// Its session cannot go on, or the restart does not come: the run fails.
func TestContinuedRunFails(t *testing.T) {
	defer func(d time.Duration) { restartWithin = d }(restartWithin)
	restartWithin = 200 * time.Millisecond
	m, p := fixture(t)
	continueOn(t, m)
	open := func(id string) {
		t.Helper()
		if err := m.store.saveRun(RoutineRun{ID: id, Routine: "r", Name: "check", Status: "sent"}); err != nil {
			t.Fatal(err)
		}
	}
	open("run-1")
	reason := func(id string) string { v, _ := m.store.run(id); return v.Status + " " + v.Error }
	note(t, m, time.Now(), continued{ID: "codex:gone", Tag: "run-1"})
	m.loadRoutines()
	m.continueSessions()
	msgWait(t, "its session is gone", func() bool { return reason("run-1") == "failed Magi Dock restarted before it ended" })
	open("run-2")
	m.sessions["codex:x"] = &runtime{session: Session{ID: "codex:x", NativeID: "x", Agent: "codex", Status: "running"}, pending: map[string]any{}, proc: p, turn: true, routineRun: "run-2"}
	if err := m.noteAtWork(time.Now()); err != nil {
		t.Fatal(err)
	}
	m.routineTurnEnded("run-2", "codex:x", true, "the turn failed", "")
	if got := reason("run-2"); got != "sent " {
		t.Fatalf("about to restart: %s", got)
	}
	msgWait(t, "no restart", func() bool { return reason("run-2") == "failed the turn failed" && len(noted(m)) == 0 })
}

// The turn that goes on stands for the one cut short: its last words are
// for the message that one handled, and not for others.
func TestContinuedAsk(t *testing.T) {
	m, _, sent, end := messagePair(t)
	continueOn(t, m)
	now := time.Now()
	for _, id := range []string{"m-handled", "m-steered", "m-other"} {
		m.store.saveMessage(AgentMessage{ID: id, Kind: "ask", From: "codex:na", FromLabel: "na", To: "codex:nb", ToLabel: "nb", ToSession: "codex:nb", Text: "Do it", Status: "working", Created: now.UTC().Format(time.RFC3339Nano)})
	}
	m.mu.Lock()
	r := m.find("codex:nb")
	r.turn, r.routineRun, r.steeredTags = true, "msg:m-handled", []string{"msg:m-steered"}
	m.mu.Unlock()
	if err := m.noteAtWork(now); err != nil {
		t.Fatal(err)
	}
	restart(m, "codex:nb")
	m.continueSessions()
	msgWait(t, "told", func() bool { return len(sent("nb")) == 1 })
	if got := m.handlingMessages("codex:nb"); len(got) != 2 {
		t.Fatalf("handles %v", got)
	}
	end("codex:nb", "It is done.", "completed")
	words := func(id string) string { v, _ := m.store.message(id); return v.LastWords }
	msgWait(t, "kept", func() bool { return words("m-handled") == "It is done." && words("m-steered") == "It is done." })
	if words("m-other") != "" {
		t.Fatalf("another message got %q", words("m-other"))
	}
}

// What the session itself or the user started first decides how it goes on.
func TestContinueOvertaken(t *testing.T) {
	m, _, sent, end := messagePair(t)
	continueOn(t, m)
	for id, session := range map[string]string{"run-a": "codex:na", "run-b": "codex:nb"} {
		if err := m.store.saveRun(RoutineRun{ID: id, Routine: "r", Name: "check", Status: "sent", Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	status := func(id string) string { v, _ := m.store.run(id); return v.Status }
	note(t, m, time.Now(), continued{ID: "codex:na", Tag: "run-a"}, continued{ID: "codex:nb", Tag: "run-b"})
	m.loadRoutines()
	// The user writes to one before it is told.
	if err := m.SendWith("codex:nb", "Drop that plan", nil); err != nil {
		t.Fatal(err)
	}
	end("codex:nb", "Dropped.", "completed")
	msgWait(t, "its run fails", func() bool { return status("run-b") == "failed" })
	// The other's engine resumes its goal.
	m.mu.Lock()
	r := m.find("codex:na")
	m.beginTurn(r)
	r.selfTurn = true
	m.mu.Unlock()
	m.continueSessions()
	if len(sent("na")) != 0 || len(sent("nb")) != 1 || len(noted(m)) != 0 {
		t.Fatalf("sent %v %v, noted %v", sent("na"), sent("nb"), noted(m))
	}
	if status("run-a") != "sent" {
		t.Fatalf("at work again: %s", status("run-a"))
	}
	end("codex:na", "All good.", "completed")
	msgWait(t, "its run ends", func() bool { return status("run-a") == "done" })
}

// A reply sent while sessions are being told is not sent again.
func TestRecoverSkipsWhatMovedOn(t *testing.T) {
	m, _, sent, _ := messagePair(t)
	m.started = time.Now()
	v := AgentMessage{ID: "m-q", Kind: "ask", From: "codex:na", FromLabel: "na", To: "codex:nb", ToLabel: "nb", ToSession: "codex:nb", Text: "Do it", Status: "working", Created: m.started.Add(-time.Minute).UTC().Format(time.RFC3339Nano)}
	m.store.saveMessage(v)
	v.ID, v.Status, v.Reply, v.ReplyStatus = "m-r", "answered", "Done", "queued"
	m.store.saveMessage(v)
	left := m.messagesLeft()
	m.updateMessage("m-q", func(x *AgentMessage) { x.Status, x.Reply, x.ReplyStatus = "answered", "Done", "sending" })
	m.updateMessage("m-r", func(x *AgentMessage) { x.ReplyStatus = "delivered" })
	m.recoverMessages(left)
	if len(left) != 1 || len(sent("na")) != 0 {
		t.Fatalf("left %v, sent %v", left, sent("na"))
	}
	// A later reply does not stand for the one still missing.
	left[0].Outgoing = "First"
	m.updateMessage("m-r", func(x *AgentMessage) { x.Outgoing = "Second" })
	m.recoverMessages(left)
	msgWait(t, "the first reply", func() bool { return len(sent("na")) == 1 && strings.HasPrefix(sent("na")[0], "First") })
}

// What ends between the announcement and the stop is not told to go on.
func TestContinueNotNeeded(t *testing.T) {
	m, _, _, end := messagePair(t)
	continueOn(t, m)
	for _, id := range []string{"codex:na", "codex:nb"} {
		m.mu.Lock()
		m.beginTurn(m.find(id))
		m.mu.Unlock()
	}
	m.loadContinuing(time.Now())
	if err := m.noteAtWork(time.Now()); err != nil || len(noted(m)) != 2 {
		t.Fatalf("noted %v %v", noted(m), err)
	}
	end("codex:na", "Done.", "completed")
	// The engine, stopped, says so itself: that one goes on.
	end("codex:nb", "", "interrupted")
	if got := noted(m); !slices.Equal(got, []string{"codex:nb"}) {
		t.Fatalf("noted %v", got)
	}
	m.mu.Lock()
	m.beginTurn(m.find("codex:nb"))
	m.mu.Unlock()
	if err := m.Interrupt("codex:nb"); err != nil || len(noted(m)) != 0 {
		t.Fatalf("stopped by the user: %v %v", noted(m), err)
	}
}

// An agent's message Claude has not taken in goes out again; the turn that
// goes on does not answer it.
func TestContinueSteerWaiting(t *testing.T) {
	m, _, _, _ := messagePair(t)
	continueOn(t, m)
	m.store.saveMessage(AgentMessage{ID: "m-s", Kind: "ask", To: "codex:nb", ToSession: "codex:nb", Status: "working", Created: nowStamp()})
	m.mu.Lock()
	r := m.find("codex:nb")
	r.turn, r.steeredTags = true, []string{"msg:m-s"}
	r.steering = map[string]*steered{"u": {routine: "msg:m-s"}}
	m.mu.Unlock()
	if err := m.noteAtWork(time.Now()); err != nil {
		t.Fatal(err)
	}
	var n continueNote
	m.store.readSetting(continueKey, &n)
	if v, _ := m.store.message("m-s"); v.Status != "queued" || len(n.Sessions) != 1 || len(n.Sessions[0].Steered) != 0 {
		t.Fatalf("message %s, noted %+v", v.Status, n.Sessions)
	}
}
