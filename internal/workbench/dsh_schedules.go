package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// dsh's scheduled tasks. Every dsh process loads its whole table of tasks and
// sends each when it is due, so a table shared by the engines would run a
// task several times, and in another session's engine. Each session therefore
// has a table of its own (dsh/schedules/<key>/schedule.json, which the bridge
// plugin gives dsh). The engine sleeps as usual; the workbench keeps the
// times and wakes it when one comes, and dsh sends the task itself, the
// latest one if several were missed.

// envDshSchedules names the folder of the engine's table to the bridge.
const envDshSchedules = "MAGI_DOCK_DSH_SCHEDULES"

const (
	// A task due this soon keeps its engine, rather than stop and start it.
	dshScheduleSoon = time.Minute
	// How early an engine is woken: it takes a second or two to start.
	dshScheduleLead = 10 * time.Second
	// Before an engine that did not take its task is woken again.
	dshScheduleRetry = 10 * time.Minute
)

// dshTask is a scheduled task as the page shows it.
type dshTask struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Next   string `json:"next,omitempty"`
	Paused bool   `json:"paused,omitempty"`
}

// dshTasks are a session's, kept as "schedules:<id>" while it has any.
type dshTasks struct {
	// The table's folder: the session's first id, which its native one
	// replaces.
	Key   string    `json:"key"`
	Tasks []dshTask `json:"tasks"`
	// Not to be woken before.
	wait time.Time
}

func dshScheduleDir(dataDir, key string) string {
	return filepath.Join(dataDir, "dsh", "schedules", key)
}

// next is when the first of them is due; zero when none is.
func (t *dshTasks) next() time.Time {
	var first time.Time
	if t == nil {
		return first
	}
	for _, task := range t.Tasks {
		at, err := time.Parse(time.RFC3339, task.Next)
		if err == nil && !task.Paused && (first.IsZero() || at.Before(first)) {
			first = at
		}
	}
	return first
}

// dshScheduleEnv points an engine at its session's table (m.mu held).
func (m *Manager) dshScheduleEnv(run *agentRun, s Session) {
	if s.Agent != "dsh" {
		return
	}
	run.Env = withEnv(run.Env, envDshSchedules, dshScheduleDir(m.store.dir, m.dshScheduleKey(s)))
}

func (m *Manager) dshScheduleKey(s Session) string {
	if t := m.dshSchedules[s.ID]; t != nil {
		return t.Key
	}
	if dshSessionID.MatchString(s.NativeID) {
		return s.NativeID
	}
	return s.ID
}

// loadDshSchedules reads the tasks kept, as the workbench starts.
func (m *Manager) loadDshSchedules() {
	m.dshSchedules = map[string]*dshTasks{}
	if err := m.splitDshSchedules(); err != nil {
		fmt.Fprintln(os.Stderr, "dsh schedules:", err)
	}
	// dsh makes the folder of every session's table; without tasks it is
	// empty, and goes here, where no engine runs yet.
	if made, err := os.ReadDir(filepath.Join(m.store.dir, "dsh", "schedules")); err == nil {
		for _, dir := range made {
			_ = os.Remove(dshScheduleDir(m.store.dir, dir.Name()))
		}
	}
	rows, err := m.store.db.Query(`SELECT substr(key, 11), value FROM settings WHERE key LIKE 'schedules:%'`)
	if err != nil {
		return
	}
	defer rows.Close()
	for rows.Next() {
		var id, raw string
		t := &dshTasks{}
		if rows.Scan(&id, &raw) == nil && json.Unmarshal([]byte(raw), t) == nil && dshSessionID.MatchString(t.Key) {
			m.dshSchedules[id] = t
		}
	}
}

// dshTasksOf reads dsh's list of tasks: those that ended are left out.
func dshTasksOf(entries []any) []dshTask {
	var out []dshTask
	for _, raw := range entries {
		e := obj(raw)
		status := str(e["status"])
		if str(e["id"]) == "" || status != "active" && status != "paused" {
			continue
		}
		out = append(out, dshTask{ID: str(e["id"]), Title: clip(str(e["title"]), 200), Next: str(e["scheduledAt"]), Paused: status == "paused"})
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Paused != out[j].Paused {
			return out[j].Paused
		}
		return out[i].Next < out[j].Next
	})
	return out
}

// dshScheduled takes the engine's list of tasks (m.mu held).
func (m *Manager) dshScheduled(r *runtime, entries []any) {
	id := r.session.ID
	tasks := dshTasksOf(entries)
	if len(tasks) == 0 {
		if m.dshSchedules[id] == nil {
			return
		}
		// Its table stays the same one while the engine runs.
		m.dshSchedules[id].Tasks = nil
		_ = m.store.deleteSetting("schedules:" + id)
	} else {
		t := &dshTasks{Key: r.scheduleKey, Tasks: tasks}
		if old := m.dshSchedules[id]; old != nil && old.next().Equal(t.next()) {
			t.wait = old.wait
		}
		if err := m.store.setting("schedules:"+id, t); err != nil {
			fmt.Fprintln(os.Stderr, "dsh schedules:", err)
		}
		m.dshSchedules[id] = t
	}
	m.changes.Broadcast()
}

// dshScheduleRows lists a session's tasks for the page, also while its
// engine sleeps (m.mu held).
func (m *Manager) dshScheduleRows(id string) []BackgroundTask {
	var out []BackgroundTask
	if t := m.dshSchedules[id]; t != nil {
		for _, task := range t.Tasks {
			row := BackgroundTask{ID: "schedule:" + task.ID, Source: "dsh", Kind: "schedule", Description: task.Title, Status: "scheduled", Next: task.Next}
			if task.Paused {
				row.Status, row.Next = "paused", ""
			}
			out = append(out, row)
		}
	}
	return out
}

// dshDueSoon is whether a task is due so soon that sleep is not worth it
// (m.mu held).
func (m *Manager) dshDueSoon(r *runtime, now time.Time) bool {
	next := m.dshSchedules[r.session.ID].next()
	return !next.IsZero() && next.Before(now.Add(dshScheduleSoon)) && next.After(now.Add(-dshScheduleSoon))
}

// dshRunsDone is whether the engine only holds conversations its tasks
// started and that have ended: dsh keeps each locked while the engine runs,
// so nobody could go on with them (m.mu held).
func dshRunsDone(r *runtime) bool {
	return dshRunsEnded(r) && time.Since(r.last) > 5*time.Second
}

func dshRunsEnded(r *runtime) bool {
	for run := range r.dshRuns {
		if r.childBusy[run] {
			return false
		}
	}
	return len(r.dshRuns) > 0
}

// releaseDshRun stops the engine that holds this conversation because one of
// its scheduled tasks started it, so that it can go on in its own.
func (m *Manager) releaseDshRun(id string) {
	m.mu.Lock()
	holder := ""
	if r := m.find(id); r != nil && r.session.Agent == "dsh" && r.proc == nil {
		for _, other := range m.sessions {
			if other != r && other.proc != nil && !other.turn && len(other.pending) == 0 && other.dshRuns[r.session.NativeID] && dshRunsEnded(other) {
				holder = other.session.ID
			}
		}
	}
	m.mu.Unlock()
	if holder != "" {
		_ = m.Stop(holder, true)
	}
}

// wakeDshSchedules starts the sleeping engines a task is due in.
func (m *Manager) wakeDshSchedules(now time.Time) {
	m.mu.Lock()
	var due, stuck []string
	for id, t := range m.dshSchedules {
		next := t.next()
		if m.closing || next.IsZero() || next.After(now.Add(dshScheduleLead)) || now.Before(t.wait) {
			continue
		}
		if r := m.find(id); r != nil && r.proc != nil {
			if r.ready || r.session.Status != "error" {
				continue
			}
			stuck = append(stuck, r.session.ID)
		}
		t.wait = now.Add(dshScheduleRetry)
		due = append(due, id)
	}
	m.mu.Unlock()
	// dsh runs but could not open the session: it is asked again.
	for _, id := range stuck {
		_ = m.Stop(id, true)
	}
	for _, id := range due {
		if err := m.Attach(id); err != nil {
			continue
		}
		m.mu.Lock()
		r := m.find(id)
		off := r == nil || r.session.Archived || r.session.ReadOnly
		m.mu.Unlock()
		if off {
			continue
		}
		if err := m.start(id, true); err != nil {
			fmt.Fprintln(os.Stderr, "wake for a scheduled task:", err)
		}
	}
}

// ChangeSchedule runs, pauses, resumes or deletes one of a dsh session's
// tasks, in its engine, which is woken for it.
func (m *Manager) ChangeSchedule(id, task, action string) error {
	if err := m.Attach(id); err != nil {
		return err
	}
	task = strings.TrimPrefix(task, "schedule:")
	m.mu.Lock()
	r := m.find(id)
	key, known := r.session.ID, false
	if t := m.dshSchedules[key]; t != nil {
		for _, have := range t.Tasks {
			known = known || have.ID == task
		}
	}
	off := r.session.ReadOnly || r.session.Archived
	m.mu.Unlock()
	if off {
		return errors.New("this session is read-only")
	}
	if !known {
		return errors.New("this task is no longer scheduled")
	}
	method, request := "schedule/edit", map[string]any{"id": task, "action": "update"}
	switch action {
	case "run":
		method, request = "schedule/run", map[string]any{"id": task}
	case "pause":
		request["patch"] = map[string]any{"active": false}
	case "resume":
		request["patch"] = map[string]any{"active": true}
	case "delete":
		request["action"] = "delete"
	default:
		return errors.New("unknown action")
	}
	if _, err := m.readyEngine(key); err != nil {
		return err
	}
	result, err := m.rpc(key, method, map[string]any{"request": request})
	if err != nil {
		return err
	}
	return dshScheduleRefusal(action, result)
}

// dshScheduleRefusal is why dsh left a task as it was: it answers with a
// code then, not with an error.
func dshScheduleRefusal(action string, result map[string]any) error {
	switch code := str(result["code"]); {
	case code == "", code == "schedule_not_found" && action == "delete":
		return nil
	case code == "schedule_not_found":
		return errors.New("this task is no longer scheduled")
	case code == "schedule_execution_pending":
		return errors.New("this task is running or ran less than a minute ago, and DSH leaves a minute between runs; try again in a moment")
	default:
		return errors.New("DSH did not change the task: " + code)
	}
}

// deleteDshSchedules removes a deleted session's tasks.
func (m *Manager) deleteDshSchedules(s Session) {
	m.mu.Lock()
	key := m.dshScheduleKey(s)
	delete(m.dshSchedules, s.ID)
	m.mu.Unlock()
	_ = m.store.deleteSetting("schedules:" + s.ID)
	if dshSessionID.MatchString(key) {
		_ = os.RemoveAll(dshScheduleDir(m.store.dir, key))
	}
}

// splitDshSchedules gives each session its own of the tasks v0.13.0 kept in
// one table for all. The table stays, renamed, as a backup.
func (m *Manager) splitDshSchedules() error {
	shared := filepath.Join(m.store.dir, "dsh", "storages", "schedule.json")
	raw, err := os.ReadFile(shared)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	var table struct {
		Unit   json.RawMessage                       `json:"unit"`
		Global json.RawMessage                       `json:"global"`
		Tables map[string]map[string]json.RawMessage `json:"tables"`
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		return fmt.Errorf("the shared table is not readable, and left as it is: %w", err)
	}
	split := map[string]map[string]json.RawMessage{}
	for id, task := range table.Tables["tasks"] {
		var t map[string]any
		_ = json.Unmarshal(task, &t)
		// The session it writes to; for one that starts a new conversation
		// each time, the session it was made in.
		target := obj(t["target"])
		session := str(target["sessionId"])
		if session == "" {
			session = str(t["sessionId"])
		}
		if session == "" || str(target["kind"]) == "new_once" {
			if from := strs(t["involvedSessionIds"]); len(from) > 0 {
				session = from[0]
			}
		}
		if !dshSessionID.MatchString(session) {
			fmt.Fprintln(os.Stderr, "dsh schedules: a task without a session stays in the backup only")
			continue
		}
		if split[session] == nil {
			split[session] = map[string]json.RawMessage{}
		}
		split[session][id] = task
	}
	for session, tasks := range split {
		table.Tables = map[string]map[string]json.RawMessage{"tasks": tasks}
		b, err := json.MarshalIndent(table, "", "  ")
		if err != nil {
			return err
		}
		dir := dshScheduleDir(m.store.dir, session)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		if err := writeIfChanged(filepath.Join(dir, "schedule.json"), append(b, '\n')); err != nil {
			return err
		}
		var entries []any
		for _, task := range tasks {
			var t map[string]any
			_ = json.Unmarshal(task, &t)
			rec := obj(t["record"])
			status := str(t["status"])
			if status == "" {
				status = "active"
			}
			entries = append(entries, map[string]any{"id": rec["id"], "title": rec["title"], "scheduledAt": rec["scheduledAt"], "status": status})
		}
		if kept := dshTasksOf(entries); len(kept) > 0 {
			if err := m.store.setting("schedules:"+nativeKey("dsh", session), dshTasks{Key: session, Tasks: kept}); err != nil {
				return err
			}
		}
	}
	return os.Rename(shared, strings.TrimSuffix(shared, ".json")+".shared-backup.json")
}
