package workbench

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"
)

const dshTestBoard = `{"enabled":true,"tasks":[
	{"id":"task-1","subject":"Read","status":"completed","ownerId":"s1","ownerName":"lead","blockedBy":[],"writeScopeWarnings":[]},
	{"id":"task-2","subject":"Fix","status":"in_progress","ownerId":"c1","ownerName":"tester","blockedBy":["task-1"],"writeScopeWarnings":["write scopes overlap with task-3"]},
	{"id":"task-3","subject":"Write","status":"pending","blockedBy":["task-1","task-2"],"writeScopeWarnings":[]},
	{"id":"task-4","subject":"Old","status":"pending","ownerId":"c2","blockedBy":[],"writeScopeWarnings":["overlaps task-44"]}]}`

func dshTestBoardValue(t *testing.T) any {
	var v any
	if err := json.Unmarshal([]byte(dshTestBoard), &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestDshTeamBoard(t *testing.T) {
	want := []TeamTask{
		{ID: "task-1", Subject: "Read", Status: "completed", Owner: "lead"},
		{ID: "task-2", Subject: "Fix", Status: "in_progress", Owner: "tester", Session: "dsh:c1", Overlaps: []string{`write scopes overlap with "Write"`}},
		{ID: "task-3", Subject: "Write", Status: "pending", WaitsFor: []string{"Fix"}},
		{ID: "task-4", Subject: "Old", Status: "pending", Owner: "subagent", Session: "dsh:c2", Overlaps: []string{"overlaps task-44"}},
	}
	if got := dshTeam(dshTestBoardValue(t), "s1"); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v", got)
	}
}

// The board is there while the team is on, also once the engine sleeps, and
// goes with the session.
func TestDshTeamKept(t *testing.T) {
	m, r, _ := dshTestManager(t)
	m.mu.Lock()
	m.dshStateChanged(r, map[string]any{"agentTeam": dshTestBoardValue(t)})
	m.mu.Unlock()
	if v := m.Telemetry("dsh:s1"); v.Effective.Team != "on" || len(v.Team) != 4 {
		t.Fatalf("%+v %+v", v.Effective, v.Team)
	}
	_ = m.store.setting("options:dsh:s1", Options{Team: "on"})
	m.mu.Lock()
	r.proc, r.effective = nil, Options{}
	m.mu.Unlock()
	if v := m.Telemetry("dsh:s1"); len(v.Team) != 4 {
		t.Errorf("asleep: %+v", v.Team)
	}
	m.mu.Lock()
	m.dshStateChanged(r, map[string]any{"agentTeam": map[string]any{"enabled": false, "tasks": obj(dshTestBoardValue(t))["tasks"]}})
	m.mu.Unlock()
	if v := m.Telemetry("dsh:s1"); v.Effective.Team != "off" || v.Team != nil {
		t.Errorf("off: %+v %+v", v.Effective, v.Team)
	}
	if err := m.store.Forget("dsh:s1"); err != nil {
		t.Fatal(err)
	}
	var left []TeamTask
	m.store.readSetting("team:dsh:s1", &left)
	if left != nil {
		t.Errorf("left after deleting: %+v", left)
	}
}

// dsh is told before a message goes out, and only of a change.
func TestDshTeamApplied(t *testing.T) {
	m, r, p := dshTestManager(t)
	for _, c := range []struct {
		want, have string
		sent       any
	}{{"on", "off", true}, {"off", "on", false}, {"on", "on", nil}, {"", "on", nil}, {"off", "", nil}} {
		_ = m.store.setting("options:dsh:s1", Options{Team: c.want})
		m.mu.Lock()
		r.effective, p.sent = Options{Team: c.have}, nil
		m.mu.Unlock()
		done := make(chan error, 1)
		go func() { done <- m.dshApplyOptions("dsh:s1") }()
		if c.sent != nil {
			var id string
			dshEventually(t, "the request", func() bool {
				m.mu.Lock()
				defer m.mu.Unlock()
				if len(p.sent) == 0 {
					return false
				}
				id = str(p.sent[0]["id"])
				return true
			})
			if p.sent[0]["method"] != "session/set_team" || obj(p.sent[0]["params"])["enabled"] != c.sent {
				t.Errorf("%+v: sent %v", c, p.sent[0])
			}
			m.receive("dsh:s1", r.generation, map[string]any{"id": id, "result": map[string]any{}})
		}
		select {
		case err := <-done:
			if err != nil {
				t.Errorf("%+v: %v", c, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%+v: no end", c)
		}
		if c.sent == nil && len(p.sent) > 0 {
			t.Errorf("%+v: sent %v", c, p.sent)
		}
	}
}

func TestTeamCommandOnlyForDsh(t *testing.T) {
	for agent, want := range map[string]bool{"dsh": true, "claude": false, "codex": false, "agy": false} {
		if _, ok := lookupCommand(agent, "team"); ok != want {
			t.Errorf("%s: %v", agent, ok)
		}
	}
}
