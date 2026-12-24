package workbench

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Claude Code cannot delete one session: `claude purge` takes a whole
// project's, and `claude rm` keeps the conversation. So its files go here.

var claudeSessionID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

// What Claude keeps for a session outside its project's folder, each in a
// folder named after the session. Plans and the typed history
// (history.jsonl) are shared between sessions and stay, and so does what is
// in the system's temporary folder.
var claudeSessionDirs = []string{"file-history", "tasks", "session-env"}

// deleteClaudeRecord removes everything Claude keeps for one session, its
// subagents' transcripts included. The transcript itself goes last: until
// then the session stays in the list, to delete again if something failed.
// A session Claude has not written yet has nothing to remove.
func (c *NativeCatalog) deleteClaudeRecord(s Session) error {
	// Ids of subagents, patterns and paths are none.
	if !claudeSessionID.MatchString(s.NativeID) {
		return errors.New("unexpected id for a Claude session; not deleted")
	}
	c.mu.Lock()
	home := c.ClaudeHome
	c.mu.Unlock()
	projects, err := os.ReadDir(filepath.Join(home, "projects"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var paths, transcripts []string
	for _, p := range projects {
		if p.IsDir() {
			dir := filepath.Join(home, "projects", p.Name())
			paths = append(paths, filepath.Join(dir, s.NativeID))
			transcripts = append(transcripts, filepath.Join(dir, s.NativeID+".jsonl"))
		}
	}
	for _, d := range claudeSessionDirs {
		paths = append(paths, filepath.Join(home, d, s.NativeID))
	}
	paths = append(paths, claudeJobs(home, s.NativeID)...)
	defer func() {
		c.mu.Lock()
		c.updated = time.Time{}
		c.mu.Unlock()
	}()
	// RemoveAll takes a link itself, not what it points at.
	for _, p := range append(paths, transcripts...) {
		if err := os.RemoveAll(p); err != nil {
			return err
		}
	}
	return nil
}

// claudeJobs are the folders of the background jobs (claude --bg) that ran
// the session. One with a worktree stays: `claude rm` needs it to remove
// that.
func claudeJobs(home, id string) (out []string) {
	files, _ := filepath.Glob(filepath.Join(home, "jobs", "*", "state.json"))
	for _, f := range files {
		var state map[string]any
		if b, err := os.ReadFile(f); err != nil || json.Unmarshal(b, &state) != nil || str(state["sessionId"]) != id {
			continue
		}
		worktree := false
		for k, v := range state {
			worktree = worktree || strings.Contains(strings.ToLower(k), "worktree") && v != nil && v != ""
		}
		if !worktree {
			out = append(out, filepath.Dir(f))
		}
	}
	return out
}

// claudeAtWork is whether deleting a session would end work, in the
// background too (m.mu held).
func claudeAtWork(r *runtime) bool {
	return r.turn || len(r.pending) > 0 || len(r.queue) > 0 ||
		r.proc != nil && (backgroundOf(r) > 0 || inProcessWork(r) || processBusy(r.proc) || scheduledWork(r, time.Now()))
}

// unsentFork is whether a fork still waits for its first message: only then
// does Claude copy the conversation from its source.
func (m *Manager) unsentFork(native string) (bool, error) {
	n := 0
	err := m.store.db.QueryRow(`SELECT count(*) FROM settings WHERE key LIKE 'fork:%' AND json_extract(value,'$.from')=?`, native).Scan(&n)
	return n > 0, err
}

// runtimeOf is find for a deletion: after /clear a runtime runs another
// conversation and is still found under the first one's id, which must not
// have the new one deleted (m.mu held).
func (m *Manager) runtimeOf(id string) *runtime {
	r := m.find(id)
	if r == nil || r.session.NativeID == "" || r.session.ID == id {
		return r
	}
	if native, ok := strings.CutPrefix(id, "claude:"); ok && claudeSessionID.MatchString(native) {
		return nil
	}
	return r
}

// deleteClaude removes a Claude session that is not at work.
func (m *Manager) deleteClaude(s Session) error {
	if s.ParentID != "" {
		return errors.New("a subagent's transcript goes with the session that started it")
	}
	m.mu.Lock()
	r := m.runtimeOf(s.ID)
	busy := r != nil && claudeAtWork(r)
	live := r != nil && (r.proc != nil || len(r.previews) > 0)
	if r != nil && s.NativeID == "" {
		s = r.session // named since it was listed
	}
	m.mu.Unlock()
	if busy {
		return errors.New("finish or stop its current turn and background work first")
	}
	if s.NativeID != "" && m.isExternal(s) {
		return errors.New("session is active in another client")
	}
	if s.NativeID != "" {
		if fork, err := m.unsentFork(s.NativeID); err != nil {
			return err
		} else if fork {
			return errors.New("a fork of it still needs this conversation; send a message in the fork, or delete the fork first")
		}
	}
	if live {
		if err := m.Stop(s.ID, false); err != nil {
			return err
		}
		// Another Claude can have taken it up meanwhile.
		if s.NativeID != "" && m.isExternal(s) {
			return errors.New("session is active in another client")
		}
	}
	if s.NativeID == "" {
		return nil // never started: Claude keeps nothing
	}
	return m.catalog.deleteClaudeRecord(s)
}
