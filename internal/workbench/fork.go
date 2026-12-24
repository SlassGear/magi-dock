package workbench

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// forkSource is where a forked session's conversation comes from, until
// its own native session exists. Codex forks the thread as the new
// session's engine starts (thread/fork); Claude forks with --resume
// --fork-session, which writes the new record with its first message, so
// the source is kept ("fork:<id>") until then, and Session is the id the
// fork will have.
type forkSource struct {
	From    string `json:"from"`
	Session string `json:"session,omitempty"`
	// The conversation up to and with this reply, or all of it: Claude's
	// record, Codex's turn, Antigravity's message, or dsh's event number.
	At string `json:"at,omitempty"`
}

// Fork starts a new session from this one's conversation so far, run by
// its own engine: the source keeps running untouched (a fork made in the
// source's engine stays loaded there, and so read-only, until that engine
// sleeps). It returns the session to open.
//
// at, from the page, names the last reply to take along (Block.cut in
// web/src/transcript); "" takes everything.
func (m *Manager) Fork(id, at string) (string, error) {
	m.mu.Lock()
	r := m.find(id)
	src := r.session
	m.mu.Unlock()
	if src.NativeID == "" {
		return "", errors.New("nothing to fork yet: this session has no conversation")
	}
	if at != "" {
		var err error
		if at, err = m.catalog.forkCut(src, at); err != nil {
			return "", err
		}
	}
	title := src.Title
	if title == "" {
		title = "Session"
	}
	// Marked at the start, where a long title is not cut off.
	s, err := m.CreateSession(src.Agent, src.Cwd, "Fork: "+title, "")
	if err != nil {
		return "", err
	}
	_ = m.store.setting("options:"+s.ID, m.options(src.ID))
	f := &forkSource{From: src.NativeID, At: at}
	if src.Agent == "claude" {
		f.Session = uuid.NewString()
		if err := m.store.setting("fork:"+s.ID, f); err != nil {
			_ = m.forgetDeleted(s.ID)
			return "", err
		}
	}
	m.mu.Lock()
	m.find(s.ID).fork = f
	m.mu.Unlock()
	if src.Agent == "claude" {
		m.notice(id, "Forked into a new session.")
		return s.ID, nil
	}
	if err := m.Start(s.ID); err != nil {
		_ = m.forgetDeleted(s.ID)
		return "", err
	}
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(25 * time.Millisecond) {
		m.mu.Lock()
		nr := m.find(s.ID)
		var native, status string
		live := nr != nil && nr.proc != nil
		if nr != nil {
			native, status = nr.session.NativeID, nr.session.Status
		}
		created := ""
		if nr != nil {
			created = nr.session.ID
		}
		m.mu.Unlock()
		if native != "" {
			m.catalog.mu.Lock()
			m.catalog.updated = time.Time{}
			m.catalog.mu.Unlock()
			m.notice(id, "Forked into a new session.")
			return created, nil
		}
		if !live || status == "error" || time.Now().After(deadline) {
			// Ended, not put to sleep: an engine still starting counts as
			// busy, and one left behind would hold a late fork.
			_ = m.Stop(s.ID, false)
			_ = m.forgetDeleted(s.ID)
			return "", errors.New(agentNames[src.Agent] + " did not fork the session; see its errors")
		}
	}
}

// forkable is whether the session can be forked from the page.
func (m *Manager) forkable(id string) error {
	if err := m.Attach(id); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if s := m.find(id).session; s.ReadOnly || s.Archived || s.ParentID != "" {
		return errors.New("this session cannot be forked")
	}
	return nil
}

// loadFork reads a fork that waits for its first message (m.mu held).
func (m *Manager) loadFork(r *runtime) {
	if r.fork != nil || r.session.NativeID != "" {
		return
	}
	var f forkSource
	m.store.readSetting("fork:"+r.session.ID, &f)
	if f.From != "" {
		r.fork = &f
	}
}

// forked forgets the source once the fork has its own native session.
func (m *Manager) forked(r *runtime, oldID string) {
	if r.fork == nil {
		return
	}
	r.fork = nil
	_ = m.store.deleteSetting("fork:" + oldID)
	_ = m.store.deleteSetting("fork:" + r.session.ID)
}

// pendingForkHistory is what a Claude fork starts with, read from its
// source: Claude writes the fork's own record with its first message.
func (c *NativeCatalog) pendingForkHistory(s Session, f forkSource, before string, limit int) (HistoryPage, error) {
	if _, err := c.List(); err != nil {
		return HistoryPage{}, err
	}
	c.mu.Lock()
	path := c.paths[nativeKey("claude", f.From)]
	c.mu.Unlock()
	if path == "" {
		return HistoryPage{}, errNoTranscript
	}
	return readClaudeHistoryTo(path, s, f.At, before, limit)
}

// checkPendingFork looks for a Claude fork's reply again as its engine
// starts: the source may have been compacted or rewound past it since.
func (m *Manager) checkPendingFork(id string) error {
	m.mu.Lock()
	var f forkSource
	r := m.find(id)
	if r != nil && r.fork != nil && r.proc == nil && r.session.Agent == "claude" && r.session.NativeID == "" {
		f = *r.fork
	}
	m.mu.Unlock()
	if f.At == "" {
		return nil
	}
	src := Session{ID: nativeKey("claude", f.From), Agent: "claude", NativeID: f.From}
	if _, err := m.catalog.forkCut(src, f.At); err != nil {
		return fmt.Errorf("this fork can no longer start from the reply you chose, as its source went on (%w); fork again from a later reply", err)
	}
	return nil
}

// attachPendingFork gives a Claude fork waiting for its first message a
// runtime again, after a restart or after an idle runtime was dropped
// (m.mu held).
func (m *Manager) attachPendingFork(id string) bool {
	var f forkSource
	m.store.readSetting("fork:"+id, &f)
	if f.From == "" {
		return false
	}
	s, ok := m.store.session(id)
	if !ok || s.NativeID != "" {
		return false
	}
	// A fork's title is its own ("Fork: <source>").
	s.Status, s.ExplicitName = "sleeping", true
	m.sessions[id] = &runtime{session: s, pending: map[string]any{}, previews: map[string]*Preview{}, last: time.Now(), fork: &f}
	return true
}

// attachPendingForks lists the forks waiting for their first message
// (m.mu held).
func (m *Manager) attachPendingForks() {
	rows, err := m.store.db.Query(`SELECT substr(key, 6) FROM settings WHERE key LIKE 'fork:%'`)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if m.find(id) == nil {
			m.attachPendingFork(id)
		}
	}
}

// pendingFork is whether the session is a Claude fork waiting for its first
// message.
func (m *Manager) pendingFork(id string) bool {
	if m.Attach(id) != nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	return r != nil && r.fork != nil && r.session.NativeID == ""
}

// forkedAs waits for a fork's first message to make it a native session and
// returns the session it now is (still id if that has not happened yet).
func (m *Manager) forkedAs(id string) string {
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(25 * time.Millisecond) {
		m.mu.Lock()
		r := m.find(id)
		now, native := id, ""
		if r != nil {
			now, native = r.session.ID, r.session.NativeID
		}
		m.mu.Unlock()
		if native != "" || r == nil || time.Now().After(deadline) {
			return now
		}
	}
}
