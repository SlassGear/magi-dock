package workbench

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	goneClaude = "aaaaaaaa-1111-4111-8111-111111111111"
	keptClaude = "bbbbbbbb-2222-4222-8222-222222222222"
)

// claudeHomeWith writes what Claude keeps for two sessions, one of them
// recorded under two projects.
func claudeHomeWith(t *testing.T, m *Manager) string {
	t.Helper()
	home := t.TempDir()
	m.catalog.ClaudeHome, m.catalog.CodexHome = home, t.TempDir()
	line := `{"type":"user","uuid":"u","cwd":"/work/app","message":{"content":"hello"}}` + "\n"
	for _, p := range []string{"history.jsonl", "plans/a.md", "projects/app/memory/MEMORY.md"} {
		writeFileAt(t, filepath.Join(home, p), "kept")
	}
	for _, id := range []string{goneClaude, keptClaude} {
		for _, p := range []string{"projects/app/" + id + ".jsonl", "projects/app/" + id + "/subagents/agent-1.jsonl"} {
			writeFileAt(t, filepath.Join(home, p), line)
		}
		for _, p := range []string{"projects/app/" + id + "/tool-results/1.txt", "file-history/" + id + "/x@v1", "tasks/" + id + "/1.json", "session-env/" + id + "/hook.sh"} {
			writeFileAt(t, filepath.Join(home, p), "x")
		}
	}
	writeFileAt(t, filepath.Join(home, "projects/moved/"+goneClaude+".jsonl"), line)
	return home
}

// inFolder has the transcripts say they were made in dir, which exists.
func inFolder(t *testing.T, home, dir string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(home, "projects", "*", "*.jsonl"))
	for _, f := range files {
		line, _ := json.Marshal(map[string]any{"type": "user", "uuid": "u", "cwd": dir, "message": map[string]any{"content": "hello"}})
		writeFileAt(t, f, string(line)+"\n")
	}
}

func writeFileAt(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func filesUnder(t *testing.T, dir string) (out []string) {
	t.Helper()
	filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && !info.IsDir() {
			rel, _ := filepath.Rel(dir, p)
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	return out
}

func TestDeleteClaudeSession(t *testing.T) {
	m, _ := fixture(t)
	home := claudeHomeWith(t, m)
	outside := filepath.Join(t.TempDir(), "mine.txt")
	writeFileAt(t, outside, "mine")
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(home, "projects/app", goneClaude, "link")); err != nil {
		t.Log("no links here:", err)
	}
	// A subagent's transcript is not deleted alone.
	if err := m.Delete("claude:" + goneClaude + ":agent-1"); err == nil {
		t.Fatal("a subagent was deleted")
	}
	before := len(filesUnder(t, home))
	if err := m.Delete("claude:" + goneClaude); err != nil {
		t.Fatal(err)
	}
	left := filesUnder(t, home)
	if strings.Contains(strings.Join(left, "\n"), goneClaude) {
		t.Fatalf("left: %v", left)
	}
	// Seven files of its own, and the link.
	if n := before - len(left); n != 7 && n != 8 {
		t.Fatalf("%d files gone, left %v", n, left)
	}
	if _, err := os.Stat(outside); err != nil {
		t.Fatal("what a link points at was deleted")
	}
	for _, d := range []string{"file-history", "tasks", "session-env"} {
		if _, err := os.Stat(filepath.Join(home, d, goneClaude)); !os.IsNotExist(err) {
			t.Errorf("%s kept its folder", d)
		}
	}
	list, err := m.NativeList()
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range list {
		if strings.Contains(s.ID, goneClaude) {
			t.Fatalf("still listed: %+v", s)
		}
	}
	if len(list) != 2 {
		t.Fatalf("the other session and its subagent: %+v", list)
	}
}

func TestDeleteClaudeRecordRefusesOtherIDs(t *testing.T) {
	m, _ := fixture(t)
	home := claudeHomeWith(t, m)
	before := len(filesUnder(t, home))
	for _, id := range []string{"", ".", "..", "*", "../app", "memory", keptClaude + "/..", keptClaude + ":agent-1", keptClaude[:35] + "*"} {
		if err := m.catalog.deleteClaudeRecord(Session{Agent: "claude", NativeID: id}); err == nil {
			t.Errorf("%q was accepted", id)
		}
	}
	if len(filesUnder(t, home)) != before {
		t.Fatal("something was deleted")
	}
}

// What cannot be removed leaves the session in the list, to delete again.
func TestDeleteClaudeKeepsTheTranscriptOnFailure(t *testing.T) {
	posixOnly(t)
	if os.Geteuid() == 0 {
		t.Skip("root can delete anything")
	}
	m, _ := fixture(t)
	home := claudeHomeWith(t, m)
	locked := filepath.Join(home, "file-history", goneClaude)
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(locked, 0o700)
	if err := m.Delete("claude:" + goneClaude); err == nil {
		t.Fatal("no error")
	}
	if _, err := os.Stat(filepath.Join(home, "projects/app", goneClaude+".jsonl")); err != nil {
		t.Fatal("the transcript went first")
	}
	os.Chmod(locked, 0o700)
	if err := m.Delete("claude:" + goneClaude); err != nil {
		t.Fatal(err)
	}
}

// Another Claude process holds the session.
func TestDeleteClaudeOpenElsewhere(t *testing.T) {
	posixOnly(t)
	m, _ := fixture(t)
	home := claudeHomeWith(t, m)
	writeFileAt(t, filepath.Join(home, "sessions", "1.json"), fmt.Sprintf(`{"pid":%d,"procStart":"any","sessionId":%q}`, os.Getpid(), goneClaude))
	before := len(filesUnder(t, home))
	if err := m.Delete("claude:" + goneClaude); err == nil || !strings.Contains(err.Error(), "another client") {
		t.Fatalf("deleted: %v", err)
	}
	res, err := m.FolderSessions("/work/app", "delete", false)
	if err != nil || len(res.Skipped) != 1 || res.Claude != 1 {
		t.Fatalf("folder: %+v %v", res, err)
	}
	if left := filesUnder(t, home); before-len(left) != 6 || strings.Contains(strings.Join(left, " "), keptClaude) {
		t.Fatalf("left %v", left)
	}
}

// The engine of an idle session is stopped before its record goes.
func TestDeleteClaudeStopsItsEngine(t *testing.T) {
	m, p := fixture(t)
	claudeHomeWith(t, m)
	id := "claude:" + goneClaude
	if err := m.Start(id); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[id]
	r.last, r.childBusy = time.Now(), map[string]bool{"sub": true}
	if err := m.Delete(id); err == nil || p.stopped {
		t.Fatalf("a subagent at work in the background: %v, stopped %v", err, p.stopped)
	}
	r.childBusy = nil
	// Created here, it is kept under its first id.
	delete(m.sessions, id)
	m.sessions["first-id"] = r
	if err := m.Delete(id); err != nil || !p.stopped {
		t.Fatalf("%v, stopped %v", err, p.stopped)
	}
	if err := m.Attach(id); err == nil {
		t.Fatal("still known")
	}
}

func TestDeleteClaudeWithAnUnsentFork(t *testing.T) {
	m, _ := fixture(t)
	inFolder(t, claudeHomeWith(t, m), t.TempDir())
	id := "claude:" + goneClaude
	if err := m.Attach(id); err != nil {
		t.Fatal(err)
	}
	fork, err := m.Fork(id, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(id); err == nil || !strings.Contains(err.Error(), "fork") {
		t.Fatalf("its fork needs it: %v", err)
	}
	if err := m.Delete(fork); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(id); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteClaudeFolder(t *testing.T) {
	posixOnly(t)
	saved := temporaryRoots
	temporaryRoots = []string{"/nonexistent-temporary-root"}
	t.Cleanup(func() { temporaryRoots = saved })
	m, _ := fixture(t)
	home, app := claudeHomeWith(t, m), realTempDir(t)
	inFolder(t, home, app)
	id := "claude:" + goneClaude
	// Its other copy belongs to another folder.
	line := `{"type":"user","uuid":"u","cwd":"/work/moved","message":{"content":"hello"}}` + "\n"
	writeFileAt(t, filepath.Join(home, "projects/-work-moved", goneClaude+".jsonl"), line)
	os.Remove(filepath.Join(home, "projects/moved", goneClaude+".jsonl"))
	res, err := m.FolderSessions(app, "delete", true)
	if err != nil || res.Claude != 1 || len(res.Skipped) != 1 || res.Skipped[0].ID != id {
		t.Fatalf("a copy elsewhere: %+v %v", res, err)
	}
	os.RemoveAll(filepath.Join(home, "projects/-work-moved"))
	m.catalog.updated = time.Time{}
	if err := m.Attach(id); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Fork(id, ""); err != nil {
		t.Fatal(err)
	}
	// Both sessions and the fork, which goes before its source.
	res, err = m.FolderSessions(app, "delete", false)
	if err != nil || res.Claude != 3 || len(res.Failed)+len(res.Skipped) != 0 {
		t.Fatalf("folder: %+v %v", res, err)
	}
}

func TestDeleteClaudeJob(t *testing.T) {
	m, _ := fixture(t)
	home := claudeHomeWith(t, m)
	for name, state := range map[string]string{
		"mine":   `{"sessionId":"` + goneClaude + `","intent":"x"}`,
		"tree":   `{"sessionId":"` + goneClaude + `","worktreePath":"/w"}`,
		"others": `{"sessionId":"` + keptClaude + `"}`,
	} {
		writeFileAt(t, filepath.Join(home, "jobs", name, "state.json"), state)
	}
	if err := m.Delete("claude:" + goneClaude); err != nil {
		t.Fatal(err)
	}
	left, _ := os.ReadDir(filepath.Join(home, "jobs"))
	if len(left) != 2 || left[0].Name() != "others" || left[1].Name() != "tree" {
		t.Fatalf("left %v", left)
	}
}

// After /clear the runtime found under the first conversation's id runs
// another: deleting the first leaves that one alone.
func TestDeleteClaudeAfterClear(t *testing.T) {
	m, p := fixture(t)
	home := claudeHomeWith(t, m)
	id := "claude:" + goneClaude
	if err := m.Start(id); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[id]
	r.session.NativeID, r.session.ID, r.turn = keptClaude, "claude:"+keptClaude, true
	if err := m.Delete(id); err != nil {
		t.Fatal(err)
	}
	left := strings.Join(filesUnder(t, home), " ")
	if strings.Contains(left, goneClaude) || strings.Count(left, keptClaude) != 6 {
		t.Fatalf("left %s", left)
	}
	if p.stopped || m.find("claude:"+keptClaude) != r || r.proc == nil {
		t.Fatal("the running conversation was touched")
	}
}
