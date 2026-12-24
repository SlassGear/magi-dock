package workbench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func dshCatalogEntry(id, title, status string, at time.Time) map[string]any {
	return map[string]any{"id": id, "title": title, "status": status, "scheduledAt": at.UTC().Format(time.RFC3339)}
}

// The tasks an engine reports are listed while it sleeps too, those that
// ended are not, and none is left once the last is gone.
func TestDshSchedulesListed(t *testing.T) {
	m, r, _ := dshTestManager(t)
	r.scheduleKey = "s1"
	at := time.Now().Add(time.Hour)
	report := func(entries ...any) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.dshScheduled(r, entries)
	}
	report(dshCatalogEntry("t2", "Later", "active", at.Add(time.Hour)), dshCatalogEntry("t3", "Off", "paused", at), dshCatalogEntry("t1", "Soon", "active", at), dshCatalogEntry("t0", "Done", "completed", at))
	r.proc = nil
	again, err := NewManager(m.store, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range []*Manager{m, again} {
		rows := m.dshScheduleRows("dsh:s1")
		if len(rows) != 3 || rows[0].ID != "schedule:t1" || rows[0].Status != "scheduled" || rows[1].ID != "schedule:t2" || rows[2].Status != "paused" || rows[2].Next != "" {
			t.Errorf("rows %+v", rows)
		}
		if got := m.dshSchedules["dsh:s1"].next(); got.Unix() != at.Unix() {
			t.Errorf("next %v, want %v", got, at)
		}
	}
	report()
	if raw := ""; m.store.db.QueryRow(`SELECT value FROM settings WHERE key='schedules:dsh:s1'`).Scan(&raw) == nil {
		t.Errorf("still kept: %s", raw)
	}
	if rows := m.dshScheduleRows("dsh:s1"); len(rows) != 0 {
		t.Errorf("rows %+v", rows)
	}
}

// Each session's engine gets a table of its own, the same one each time.
func TestDshScheduleFolders(t *testing.T) {
	m, _, _ := dshTestManager(t)
	folder := func(s Session) string {
		run := agentRun{Env: []string{"A=b"}}
		m.dshScheduleEnv(&run, s)
		if s.Agent != "dsh" {
			if len(run.Env) != 1 {
				t.Errorf("%s got %v", s.Agent, run.Env)
			}
			return ""
		}
		return run.Env[len(run.Env)-1]
	}
	folder(Session{ID: "x", Agent: "claude"})
	base := envDshSchedules + "=" + filepath.Join(m.store.dir, "dsh", "schedules")
	if got := folder(Session{ID: "first", Agent: "dsh"}); got != filepath.Join(base, "first") {
		t.Error(got)
	}
	if got := folder(Session{ID: "dsh:s2", NativeID: "s2", Agent: "dsh"}); got != filepath.Join(base, "s2") {
		t.Error(got)
	}
	m.dshSchedules["dsh:s2"] = &dshTasks{Key: "first"}
	if got := folder(Session{ID: "dsh:s2", NativeID: "s2", Agent: "dsh"}); got != filepath.Join(base, "first") {
		t.Error(got)
	}
}

// A due task wakes its engine once, and not again at every look when the
// engine does not start; a paused or later one, or a closing workbench, does
// not wake any.
func TestDshSchedulesWake(t *testing.T) {
	now := time.Now()
	for name, c := range map[string]struct {
		task    dshTask
		awake   bool
		closing bool
		archive bool
		want    int
	}{
		"due":      {task: dshTask{ID: "t", Next: now.UTC().Format(time.RFC3339)}, want: 1},
		"missed":   {task: dshTask{ID: "t", Next: now.Add(-48 * time.Hour).UTC().Format(time.RFC3339)}, want: 1},
		"later":    {task: dshTask{ID: "t", Next: now.Add(time.Hour).UTC().Format(time.RFC3339)}},
		"paused":   {task: dshTask{ID: "t", Next: now.UTC().Format(time.RFC3339), Paused: true}},
		"awake":    {task: dshTask{ID: "t", Next: now.UTC().Format(time.RFC3339)}, awake: true},
		"closing":  {task: dshTask{ID: "t", Next: now.UTC().Format(time.RFC3339)}, closing: true},
		"archived": {task: dshTask{ID: "t", Next: now.UTC().Format(time.RFC3339)}, archive: true},
	} {
		t.Run(name, func(t *testing.T) {
			m, r, p := dshTestManager(t)
			starts := 0
			m.launch = func(Session, func(map[string]any), func(error)) (Process, error) {
				starts++
				return nil, os.ErrNotExist
			}
			r.proc = nil
			if c.awake {
				r.proc = p
			}
			r.session.Archived, m.closing = c.archive, c.closing
			m.dshSchedules["dsh:s1"] = &dshTasks{Key: "s1", Tasks: []dshTask{c.task}}
			m.wakeDshSchedules(now)
			m.wakeDshSchedules(now.Add(15 * time.Second))
			if starts != c.want {
				t.Errorf("started %d times, want %d", starts, c.want)
			}
		})
	}
}

// An engine stays for a task due in a moment, and goes once the
// conversations its tasks started have ended.
func TestDshSchedulesSleep(t *testing.T) {
	m, r, _ := dshTestManager(t)
	now := time.Now()
	for at, want := range map[time.Duration]bool{30 * time.Second: true, 10 * time.Minute: false, -10 * time.Minute: false} {
		m.dshSchedules["dsh:s1"] = &dshTasks{Tasks: []dshTask{{ID: "t", Next: now.Add(at).UTC().Format(time.RFC3339)}}}
		if got := m.dshDueSoon(r, now); got != want {
			t.Errorf("due in %v: %v", at, got)
		}
	}
	r.last = now.Add(-time.Minute)
	if dshRunsDone(r) {
		t.Error("an engine without such conversations")
	}
	r.dshRuns, r.childBusy = map[string]bool{"c": true}, map[string]bool{"c": true}
	if dshRunsDone(r) {
		t.Error("stopped while one runs")
	}
	r.childBusy["c"] = false
	if !dshRunsDone(r) {
		t.Error("holds a conversation that ended")
	}
}

// Only a task this session has can be changed, in the ways the page offers.
func TestChangeDshSchedule(t *testing.T) {
	m, r, p := dshTestManager(t)
	m.dshSchedules["dsh:s1"] = &dshTasks{Key: "s1", Tasks: []dshTask{{ID: "t1"}}}
	for _, c := range [][2]string{{"schedule:other", "run"}, {"schedule:t1", "explode"}} {
		if err := m.ChangeSchedule("dsh:s1", c[0], c[1]); err == nil {
			t.Errorf("%v was taken", c)
		}
	}
	r.session.ReadOnly = true
	if err := m.ChangeSchedule("dsh:s1", "schedule:t1", "delete"); err == nil {
		t.Error("changed in a read-only session")
	}
	if len(p.sent) != 0 {
		t.Errorf("sent %v", p.sent)
	}
}

// dsh refuses with a code in an answer that is no error.
func TestDshScheduleRefusal(t *testing.T) {
	var told []map[string]any
	p := &dshInputs{}
	conn := newDshConn(func(v map[string]any) { told = append(told, v) })
	conn.proc, conn.session, conn.ready, conn.client = p, "s1", true, "c"
	if err := conn.Input(dshRequest("run", "schedule/run", map[string]any{"request": map[string]any{"id": "t1"}})); err != nil || len(p.sent) != 1 {
		t.Fatalf("sent %v %v", p.sent, err)
	}
	conn.receive(map[string]any{"id": p.sent[0]["id"], "value": map[string]any{"id": "t1", "code": "schedule_execution_pending"}})
	if len(told) != 1 || dshScheduleRefusal("run", obj(told[0]["result"])) == nil {
		t.Errorf("the refusal did not come through: %v", told)
	}
	for _, c := range []struct{ action, code, want string }{
		{"run", "", ""},
		{"run", "schedule_execution_pending", "a minute"},
		{"pause", "schedule_not_found", "no longer scheduled"},
		{"delete", "schedule_not_found", ""},
		{"resume", "schedule_conflict", "schedule_conflict"},
	} {
		err := dshScheduleRefusal(c.action, map[string]any{"id": "t1", "code": c.code})
		if (err == nil) != (c.want == "") || err != nil && !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %q: %v", c.action, c.code, err)
		}
	}
}

// dsh may send tasks only once the session is open; the list is read again
// when it changed meanwhile; a conversation a task starts is followed.
func TestDshConnSchedules(t *testing.T) {
	var told []map[string]any
	p := &dshInputs{}
	c := newDshConn(func(v map[string]any) { told = append(told, v) })
	c.proc, c.session = p, "s1"
	c.receive(map[string]any{"ready": true, "schedules": true})
	p.sent = nil
	if err := c.Input(dshRequest("attach", "schedule/attach", nil)); err != nil {
		t.Fatal(err)
	}
	if len(p.sent) != 2 || p.sent[0]["call"] != "schedule/catalog" || p.sent[1]["attached"] != true {
		t.Fatalf("sent %v", p.sent)
	}
	c.receive(map[string]any{"tasks": true})
	if len(p.sent) != 2 {
		t.Fatalf("asked twice at once: %v", p.sent)
	}
	c.receive(map[string]any{"id": p.sent[0]["id"], "value": []any{}})
	if len(told) != 0 || len(p.sent) != 3 {
		t.Fatalf("an old list was told %v, sent %v", told, p.sent)
	}
	c.receive(map[string]any{"run": "s1"})
	c.receive(map[string]any{"run": "s9"})
	if len(told) != 1 || obj(told[0]["params"])["id"] != "s9" || obj(told[0]["params"])["busy"] == true || p.sent[len(p.sent)-1]["open"] != "session/follow" {
		t.Fatalf("told %v, sent %v", told, p.sent)
	}
	told = nil
	c.receive(map[string]any{"id": p.sent[2]["id"], "value": []any{map[string]any{"id": "t", "title": "Nightly", "lastDelivery": map[string]any{"targetSessionId": "s9"}}}})
	if len(told) != 2 || told[0]["method"] != "dsh/schedules" || obj(told[1]["params"])["name"] != "Nightly" {
		t.Errorf("told %v", told)
	}
	// Stop ends its turn; it is no subagent.
	if err := c.Input(dshRequest("stop", "subagent/stop", map[string]any{"sessionId": "s9"})); err != nil {
		t.Fatal(err)
	}
	if last := p.sent[len(p.sent)-1]; last["call"] != "session/cancel" || obj(obj(last["args"])["request"])["sessionId"] != "s9" {
		t.Errorf("sent %v", last)
	}
}

// An engine that could not open the session is started again for its task.
func TestDshSchedulesWakeStuck(t *testing.T) {
	m, r, _ := dshTestManager(t)
	starts, now := 0, time.Now()
	m.launch = func(Session, func(map[string]any), func(error)) (Process, error) {
		starts++
		return nil, os.ErrNotExist
	}
	m.dshSchedules["dsh:s1"] = &dshTasks{Key: "s1", Tasks: []dshTask{{ID: "t", Next: now.UTC().Format(time.RFC3339)}}}
	r.ready = false
	m.wakeDshSchedules(now)
	if starts != 0 {
		t.Error("stopped an engine that is starting")
	}
	r.session.Status = "error"
	m.wakeDshSchedules(now)
	if starts != 1 {
		t.Errorf("started %d times", starts)
	}
}

// The one table of v0.13.0 is split by session, and kept as a backup.
func TestSplitDshSchedules(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	dir := filepath.Join(store.dir, "dsh", "storages")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	task := func(id, title string, target map[string]any, from ...any) map[string]any {
		return map[string]any{"record": map[string]any{"id": id, "title": title, "scheduledAt": "2027-01-01T08:00:00Z"}, "status": "active", "target": target, "involvedSessionIds": from}
	}
	b, _ := json.Marshal(map[string]any{"unit": map[string]any{"name": "schedule", "version": 2}, "global": nil, "tables": map[string]any{"tasks": map[string]any{
		"a": task("a", "Same", map[string]any{"kind": "session", "sessionId": "s1"}, "s1"),
		"b": task("b", "New", map[string]any{"kind": "new"}, "s2"),
		"c": task("c", "Bad", map[string]any{"kind": "session", "sessionId": "../../x"}),
	}}})
	shared := filepath.Join(dir, "schedule.json")
	if err := os.WriteFile(shared, b, 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManager(store, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for session, id := range map[string]string{"s1": "a", "s2": "b"} {
		var got struct {
			Unit   map[string]any
			Tables map[string]map[string]any
		}
		raw, err := os.ReadFile(filepath.Join(dshScheduleDir(store.dir, session), "schedule.json"))
		if err != nil || json.Unmarshal(raw, &got) != nil {
			t.Fatal(err)
		}
		if got.Unit["name"] != "schedule" || len(got.Tables["tasks"]) != 1 || got.Tables["tasks"][id] == nil {
			t.Errorf("%s has %s", session, raw)
		}
		if rows := m.dshScheduleRows("dsh:" + session); len(rows) != 1 || rows[0].ID != "schedule:"+id {
			t.Errorf("%s lists %+v", session, rows)
		}
	}
	if len(m.dshSchedules) != 2 {
		t.Errorf("tasks of %d sessions", len(m.dshSchedules))
	}
	if kept, err := os.ReadFile(filepath.Join(dir, "schedule.shared-backup.json")); err != nil || string(kept) != string(b) {
		t.Errorf("backup %v", err)
	}
	if _, err := os.Stat(shared); !os.IsNotExist(err) {
		t.Error("the shared table is still in use")
	}

	// Deleting a session deletes its tasks.
	m.deleteDshSchedules(Session{ID: "dsh:s1", NativeID: "s1", Agent: "dsh"})
	if _, err := os.Stat(dshScheduleDir(store.dir, "s1")); !os.IsNotExist(err) || len(m.dshScheduleRows("dsh:s1")) != 0 {
		t.Error("tasks of a deleted session stayed")
	}
}

// A task's message to the model is shown as what it asks.
func TestDshReminders(t *testing.T) {
	text := "[SCHEDULE REMINDER BATCH]\nThis is a scheduled message from the user\nreminders_json: [{\"schedule_id\":\"a\",\"reminder_prompt\":\"check [the] build\"},{\"schedule_id\":\"b\",\"reminder_prompt\":\"say hi\"}]"
	got := dshReminders([]any{map[string]any{"type": "text", "text": text}})
	if len(got) != 2 || got[0] != "check [the] build" || got[1] != "say hi" {
		t.Errorf("%q", got)
	}
	if got := dshReminders([]any{map[string]any{"type": "text", "text": "another form"}}); len(got) != 1 {
		t.Errorf("%q", got)
	}
}
