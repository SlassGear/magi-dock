package workbench

import (
	"fmt"
	"os"
	"reflect"
	"regexp"
	"slices"
	"strconv"
)

// TeamTask is a task on the board that a dsh session shares with its
// subagents while its agent team is on (Options.Team).
type TeamTask struct {
	ID      string `json:"id"`
	Subject string `json:"subject"`
	// pending, in_progress or completed.
	Status string `json:"status"`
	Owner  string `json:"owner,omitempty"`
	// The owner's session, when that is a subagent.
	Session string `json:"session,omitempty"`
	// The unfinished tasks it waits for.
	WaitsFor []string `json:"waitsFor,omitempty"`
	// Files another task in progress also means to write.
	Overlaps []string `json:"overlaps,omitempty"`
}

var dshTaskID = regexp.MustCompile(`\btask-\d+\b`)

// dshTeam reads dsh's agentTeam projection.
func dshTeam(v any, root string) []TeamTask {
	raw := asList(obj(v)["tasks"])
	names, open := map[string]string{}, map[string]bool{}
	for _, x := range raw {
		t := obj(x)
		id := str(t["id"])
		names[id], open[id] = str(t["subject"]), str(t["status"]) != "completed"
	}
	var out []TeamTask
	for _, x := range raw {
		t := obj(x)
		task := TeamTask{ID: str(t["id"]), Subject: str(t["subject"]), Status: str(t["status"]), Owner: str(t["ownerName"])}
		if owner := str(t["ownerId"]); owner != "" && owner != root {
			task.Session = nativeKey("dsh", owner)
			if task.Owner == "" {
				task.Owner = "subagent"
			}
		} else if owner != "" && task.Owner == "" {
			task.Owner = "lead"
		}
		if task.Status != "completed" {
			for _, id := range asList(t["blockedBy"]) {
				if open[str(id)] {
					task.WaitsFor = append(task.WaitsFor, names[str(id)])
				}
			}
			for _, w := range asList(t["writeScopeWarnings"]) {
				// dsh names the other task by its id.
				task.Overlaps = append(task.Overlaps, dshTaskID.ReplaceAllStringFunc(str(w), func(id string) string {
					if names[id] == "" {
						return id
					}
					return strconv.Quote(names[id])
				}))
			}
		}
		out = append(out, task)
	}
	return out
}

// setTeam keeps the board for the page, also while the engine sleeps
// (m.mu held).
func (m *Manager) setTeam(r *runtime, tasks []TeamTask) {
	key := "team:" + r.session.ID
	var was []TeamTask
	m.store.readSetting(key, &was)
	if slices.EqualFunc(was, tasks, func(a, b TeamTask) bool { return reflect.DeepEqual(a, b) }) {
		return
	}
	var err error
	if len(tasks) == 0 {
		err = m.store.deleteSetting(key)
	} else {
		err = m.store.setting(key, tasks)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "save team tasks:", err)
	}
	m.changes.Broadcast()
}
