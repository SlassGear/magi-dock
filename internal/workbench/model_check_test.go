package workbench

import (
	"strings"
	"testing"
	"time"
)

type checkRig struct {
	t *testing.T
	m *Manager
	p *fakeProcess
	r *runtime
}

// checkReady is a Codex session whose thread runs on model at high effort.
func checkReady(t *testing.T, on bool, model string) *checkRig {
	t.Helper()
	wait := modelCheckWait
	modelCheckWait = time.Millisecond
	t.Cleanup(func() { modelCheckWait = wait })
	m, p, r, _ := codexReady(t)
	prefs := m.Preferences()
	prefs.ModelCheck = on
	if err := m.SetPreferences(prefs); err != nil {
		t.Fatal(err)
	}
	c := &checkRig{t, m, p, r}
	c.do(func() { r.effective.Model, r.effective.Effort = model, "high" })
	return c
}

func (c *checkRig) do(f func()) {
	c.m.mu.Lock()
	defer c.m.mu.Unlock()
	f()
}

func (c *checkRig) get(v map[string]any) { c.m.receive(c.r.session.ID, c.r.generation, v) }

func (c *checkRig) note(method string, params map[string]any) {
	c.get(map[string]any{"method": method, "params": params})
}

func (c *checkRig) sent(method string) []map[string]any {
	c.p.mu.Lock()
	defer c.p.mu.Unlock()
	var out []map[string]any
	for _, v := range c.p.in {
		if v["method"] == method {
			out = append(out, v)
		}
	}
	return out
}

// await returns the nth request of a method.
func (c *checkRig) await(method string, n int) map[string]any {
	c.t.Helper()
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if s := c.sent(method); len(s) >= n {
			return s[n-1]
		}
	}
	c.t.Fatalf("%s was not sent %d times", method, n)
	return nil
}

func (c *checkRig) never(method string, n int) {
	c.t.Helper()
	time.Sleep(60 * time.Millisecond)
	if s := c.sent(method); len(s) != n {
		c.t.Fatalf("%s sent %d times, want %d", method, len(s), n)
	}
}

func (c *checkRig) end(status string) {
	c.note("turn/completed", map[string]any{"turn": map[string]any{"status": status}})
}

// compacted runs a user's turn in which the context was compacted.
func (c *checkRig) compacted() {
	c.t.Helper()
	if err := c.m.Send(c.r.session.ID, "work"); err != nil {
		c.t.Fatal(err)
	}
	turn := c.await("turn/start", 1)
	c.get(map[string]any{"id": turn["id"], "result": map[string]any{}})
	c.note("turn/started", map[string]any{"turn": map[string]any{"id": "t1"}})
	c.note("item/completed", map[string]any{"item": map[string]any{"type": "contextCompaction", "id": "c"}})
	c.end("completed")
}

// answer plays a turn of the check.
func (c *checkRig) answer(turn map[string]any, id, text string) {
	c.get(map[string]any{"id": turn["id"], "result": map[string]any{}})
	c.note("turn/started", map[string]any{"turn": map[string]any{"id": id}})
	c.note("item/completed", map[string]any{"item": map[string]any{"type": "agentMessage", "id": "m" + id, "text": text}})
	c.end("completed")
}

func wantTurn(t *testing.T, v map[string]any, model, effort string) {
	t.Helper()
	p := obj(v["params"])
	if p["model"] != model || p["effort"] != effort || p["permissions"] != nil {
		t.Fatalf("turn on %v at %v (permissions %v), want %s at %s", p["model"], p["effort"], p["permissions"], model, effort)
	}
}

func (c *checkRig) settled() {
	c.t.Helper()
	c.do(func() {
		var left Options
		c.m.store.readSetting(modelCheckKey(c.r.session.ID), &left)
		if c.r.check.keep != nil || c.r.check.asking != "" || c.r.turn || left.Model != "" {
			c.t.Fatalf("not settled: %+v turn %v stored %+v", c.r.check, c.r.turn, left)
		}
		if c.r.effective.Model != checkModel || c.r.effective.Effort != "high" {
			c.t.Fatalf("left on %+v", c.r.effective)
		}
	})
}

func TestModelCheckAfterCompaction(t *testing.T) {
	c := checkReady(t, true, checkModel)
	c.compacted()
	sol := c.await("turn/start", 2)
	wantTurn(t, sol, checkVia, "low")
	// A message during the check waits for its end, even one to steer.
	res, err := c.m.Steer(c.r.session.ID, "next task")
	if err != nil || !res.Queued {
		t.Fatalf("steered into the check: %+v %v", res, err)
	}
	c.answer(sol, "t2", "gpt-6.2-sol")
	astra := c.await("turn/start", 3)
	wantTurn(t, astra, checkModel, "high")
	c.answer(astra, "t3", "gpt-6.3-astra")
	next := c.await("turn/start", 4)
	if str(obj(asList(obj(next["params"])["input"])[0])["text"]) != "next task" {
		t.Fatalf("queued message: %v", next)
	}
	c.get(map[string]any{"id": next["id"], "result": map[string]any{}})
	c.end("completed")
	c.settled()
	if mark := c.m.Telemetry(c.r.session.ID).ModelMark; mark != nil {
		t.Fatalf("mark %+v", mark)
	}
	// Once per compaction.
	c.never("turn/start", 4)
}

func TestModelCheckLeavesOtherSessionsAlone(t *testing.T) {
	for name, c := range map[string]*checkRig{
		"off":         checkReady(t, false, checkModel),
		"other model": checkReady(t, true, "gpt-6.1-terra"),
	} {
		c.compacted()
		c.never("turn/start", 1)
		c.never("thread/settings/update", 0)
		if c.r.check != (modelCheck{}) {
			t.Fatalf("%s: %+v", name, c.r.check)
		}
	}
}

func TestModelCheckWaitsForTheUser(t *testing.T) {
	c := checkReady(t, true, checkModel)
	c.do(func() { c.r.goal = &Goal{Status: "active"} })
	c.compacted()
	c.never("turn/start", 1)
	c.do(func() { c.r.goal, c.r.asking = nil, true; c.m.startModelCheck(c.r) })
	c.never("turn/start", 1)
	c.do(func() { c.r.asking = false; c.m.startModelCheck(c.r) })
	wantTurn(t, c.await("turn/start", 2), checkVia, "low")
}

// However the turn on checkVia ends, the thread gets its model back.
func TestModelCheckGivesTheModelBack(t *testing.T) {
	for name, stop := range map[string]func(*checkRig, map[string]any){
		"refused": func(c *checkRig, turn map[string]any) {
			c.get(map[string]any{"id": turn["id"], "error": map[string]any{"message": "no such model"}})
		},
		"failed": func(c *checkRig, turn map[string]any) {
			c.get(map[string]any{"id": turn["id"], "result": map[string]any{}})
			c.end("failed")
		},
		"stopped by the user": func(c *checkRig, turn map[string]any) {
			c.get(map[string]any{"id": turn["id"], "result": map[string]any{}})
			c.note("turn/started", map[string]any{"turn": map[string]any{"id": "t2"}})
			if err := c.m.Interrupt(c.r.session.ID); err != nil {
				c.t.Fatal(err)
			}
			c.end("interrupted")
		},
		"turned off": func(c *checkRig, turn map[string]any) {
			_ = c.m.SetPreferences(Preferences{})
			c.answer(turn, "t2", "gpt-6.2-sol")
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := checkReady(t, true, checkModel)
			c.compacted()
			stop(c, c.await("turn/start", 2))
			back := c.await("thread/settings/update", 1)
			wantTurn(t, back, checkModel, "high")
			c.get(map[string]any{"id": back["id"], "result": map[string]any{}})
			for i := 0; i < 200; i++ {
				c.m.mu.Lock()
				done := c.r.check.keep == nil
				c.m.mu.Unlock()
				if done {
					break
				}
				time.Sleep(2 * time.Millisecond)
			}
			c.settled()
			c.never("turn/start", 2)
		})
	}
}

// The engine ended on checkVia: the next one gives the model back, and a
// message that goes first carries it.
func TestModelCheckSurvivesARestart(t *testing.T) {
	c := checkReady(t, true, checkModel)
	id := c.r.session.ID
	if err := c.m.store.setting(modelCheckKey(id), Options{Model: checkModel, Effort: "high"}); err != nil {
		t.Fatal(err)
	}
	c.get(map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": "th"}, "model": checkVia, "reasoningEffort": "low"}})
	wantTurn(t, c.await("thread/settings/update", 1), checkModel, "high")
	if err := c.m.Send(id, "go on"); err != nil {
		t.Fatal(err)
	}
	turn := c.await("turn/start", 1)
	wantTurn(t, turn, checkModel, "high")
	c.get(map[string]any{"id": turn["id"], "result": map[string]any{}})
	c.end("completed")
	c.settled()
}

func TestModelMarks(t *testing.T) {
	reroute := map[string]any{"fromModel": checkModel, "toModel": "gpt-6-luna", "reason": "highRiskCyberActivity"}
	c := checkReady(t, true, checkModel)
	id := c.r.session.ID
	c.note("model/rerouted", reroute)
	if mark := c.m.Telemetry(id).ModelMark; mark == nil || mark.Reported != "gpt-6-luna" || c.r.effective.Model != checkModel {
		t.Fatalf("reported: %+v on %s", mark, c.r.effective.Model)
	}
	c.compacted()
	sol := c.await("turn/start", 2)
	c.answer(sol, "t2", "gpt-6.2-sol")
	c.answer(c.await("turn/start", 3), "t3", "GPT-6")
	mark := c.m.Telemetry(id).ModelMark
	if mark == nil || mark.Answered != "GPT-6" || mark.Reported != "" {
		t.Fatalf("answered: %+v", mark)
	}
	c.settled()

	// Off, a reroute does what it did before.
	c = checkReady(t, false, checkModel)
	c.note("model/rerouted", reroute)
	if mark := c.m.Telemetry(c.r.session.ID).ModelMark; mark != nil || c.r.effective.Model != "gpt-6-luna" {
		t.Fatalf("off: %+v on %s", mark, c.r.effective.Model)
	}
}

func TestModelCheckTurnIsNotWorkToContinue(t *testing.T) {
	c := checkReady(t, true, checkModel)
	c.compacted()
	c.await("turn/start", 2)
	c.do(func() {
		if _, ok := atWork(c.r, time.Now()); ok {
			t.Fatal("the check would be continued after an update")
		}
	})
	if got := strings.Join(notices(t, c.m, c.r.session.ID), "|"); !strings.Contains(got, "checking the model on "+checkVia) {
		t.Fatalf("notices %q", got)
	}
}
