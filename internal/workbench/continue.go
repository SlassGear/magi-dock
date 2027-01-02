package workbench

import (
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Continue sessions after an update (Preferences.ContinueAfterUpdate, off
// unless turned on): `magi-dock install`, which `update` and Install and
// restart run too, says it is about to restart the workbench. The sessions
// at work are noted, and told to go on once the new one is up.
//
// They are noted before the stop, not in Shutdown: systemd stops the engines
// bound to the workbench's unit first, and by then no turn is left to see.

// continueText is what a session gets. English, as the CLIs' own notes are;
// the agent answers in the conversation's language. It starts as every
// message of the workbench's own does (welcome.go), so nobody takes it for
// one the user typed.
const continueText = "[Magi Dock: Continue after an update]\n\nMagi Dock was just restarted for an update or install. This stopped the work in this session, including background tasks and any request that was waiting for me. Check what was finished, then continue where you left off, following the same plan. If something was waiting for my approval or answer, or you are unsure how to go on, ask me before going on."

const (
	continueKey = "continueAfterUpdate"
	// A note older than this is dropped: an install that failed must not set
	// sessions to work when the workbench starts much later.
	continueWithin = 15 * time.Minute
	// Engines started at once.
	continueAtOnce = 3
)

// continued is a session to tell, with what its turn was for: the turn that
// goes on stands for it, so what waits for that turn's end still gets it.
type continued struct {
	ID string `json:"id"`
	// The turn's tag: a routine's run, or an agent's message.
	Tag     string   `json:"tag,omitempty"`
	Steered []string `json:"steered,omitempty"`
	// The engine's own turn, or work in the background (runtime.selfTurn).
	Self bool `json:"self,omitempty"`
}

type continueNote struct {
	At       time.Time   `json:"at"`
	Sessions []continued `json:"sessions"`
}

func (n continueNote) fresh(now time.Time) bool {
	age := now.Sub(n.At)
	return age >= 0 && age < continueWithin
}

func (n *continueNote) add(c continued) {
	if !slices.ContainsFunc(n.Sessions, func(x continued) bool { return x.ID == c.ID }) {
		n.Sessions = append(n.Sessions, c)
	}
}

// continuing is what is left to do of a note, from the start on (m.mu).
type continuing struct {
	loaded bool
	// Still to be told: what the stored note holds, but while restarting.
	left continueNote
	// Being told: the engine starts, the message is not in yet.
	telling map[string]continued
	// A restart was announced (noteAtWork), the announced-th: until it comes
	// nobody is told, and the stored note is the one for after it.
	restarting bool
	announced  int
}

// atWork is whether a restart cuts the session's work short, and what the
// work is for: a turn, a request waiting for the user, or work in the
// background (m.mu held).
func atWork(r *runtime, now time.Time) (continued, bool) {
	s := r.session
	c := continued{ID: s.ID}
	if s.NativeID == "" || s.ReadOnly || s.Archived || s.Status == "stopped" || r.interrupted {
		return c, false
	}
	if r.proc != nil && r.turn && r.check.asking != "" {
		// Only the workbench's own model check (model_check.go).
		return c, false
	}
	if r.proc != nil && r.turn {
		c.Tag, c.Steered, c.Self = r.routineRun, slices.Clone(r.steeredTags), r.selfTurn
		return c, true
	}
	c.Self = r.proc != nil && (backgroundOf(r) > 0 || inProcessWork(r) || scheduledWork(r, now))
	// A question or a plan waits for the user while the engine sleeps too.
	return c, c.Self || r.asking || r.planReady || r.proc != nil && (len(r.pending) > 0 || attentionOf(r) != "")
}

func routineTag(tag string) bool {
	return tag != "" && !strings.HasPrefix(tag, msgTag) && !strings.HasPrefix(tag, repTag)
}

// noteAtWork keeps which sessions to continue after the restart about to
// happen. An update that is rolled back restarts twice in a row: those not
// told since the first time stay noted.
func (m *Manager) noteAtWork(now time.Time) error {
	if !m.Preferences().ContinueAfterUpdate {
		return nil
	}
	// Sent into a Claude turn that has not taken them in: lost with the
	// engine, so they go out again after the start.
	var waiting []string
	defer func() {
		for _, tag := range waiting {
			m.messageRequeued(tag)
		}
	}()
	m.mu.Lock()
	defer m.mu.Unlock()
	note := continueNote{At: now}
	var stored continueNote
	if !m.continuing.loaded || m.continuing.restarting {
		m.store.readSetting(continueKey, &stored)
	}
	for _, left := range []continueNote{m.continuing.left, stored} {
		if left.fresh(now) {
			for _, c := range left.Sessions {
				note.add(c)
			}
		}
	}
	for _, c := range m.continuing.telling {
		note.add(c)
	}
	for _, r := range m.sessions {
		c, ok := atWork(r, now)
		if !ok {
			continue
		}
		c.Steered = slices.DeleteFunc(c.Steered, func(tag string) bool {
			if !claudeSteerWaiting(r, tag) {
				return false
			}
			waiting = append(waiting, tag)
			return true
		})
		note.add(c)
	}
	for _, c := range note.Sessions {
		if routineTag(c.Tag) && m.runsKept[c.Tag] == nil {
			if m.runsKept == nil {
				m.runsKept = map[string]*keptRun{}
			}
			m.runsKept[c.Tag] = &keptRun{}
		}
	}
	m.continuing.restarting = true
	m.continuing.announced++
	announced := m.continuing.announced
	time.AfterFunc(restartWithin, func() { m.notRestarted(announced) })
	if len(note.Sessions) == 0 {
		return m.store.deleteSetting(continueKey)
	}
	return m.store.setting(continueKey, note)
}

// restartWithin is how long after it was announced a restart is awaited.
var restartWithin = 2 * time.Minute

// keptRun is a run whose turn the restart cuts short: it stays open, and
// its failure, if any, is kept back.
type keptRun struct{ session, reason string }

// holdFailure keeps back the failure of a run that is kept.
func (m *Manager) holdFailure(run, session, reason string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	k := m.runsKept[run]
	if k == nil || !m.continuing.restarting {
		return false
	}
	k.session, k.reason = session, reason
	return true
}

// notRestarted: the restart announced did not come (the stop failed). The
// failures kept back count after all, and the telling goes on.
func (m *Manager) notRestarted(announced int) {
	m.mu.Lock()
	if m.closing || !m.continuing.restarting || m.continuing.announced != announced {
		m.mu.Unlock()
		return
	}
	m.continuing.restarting = false
	_ = m.storeLeft()
	failed := map[string]keptRun{}
	for run, k := range m.runsKept {
		if k.reason != "" {
			failed[run] = *k
		}
	}
	m.mu.Unlock()
	for run, k := range failed {
		m.routineTurnEnded(run, k.session, true, k.reason, "")
	}
	m.mu.Lock()
	if !m.continuing.restarting {
		m.runsKept = nil
	}
	m.mu.Unlock()
	m.continueSessions()
}

// storeLeft keeps the note as what is left to do (m.mu held).
func (m *Manager) storeLeft() error {
	if m.continuing.restarting {
		return nil
	}
	if len(m.continuing.left.Sessions) == 0 {
		return m.store.deleteSetting(continueKey)
	}
	return m.store.setting(continueKey, m.continuing.left)
}

// loadContinuing reads the note at start. From then on its sessions count
// as at work until they are told: their runs stay open, and the messages
// they were working on are not given up.
func (m *Manager) loadContinuing(now time.Time) {
	on := m.Preferences().ContinueAfterUpdate
	m.mu.Lock()
	defer m.mu.Unlock()
	m.continuing = continuing{loaded: true, telling: map[string]continued{}}
	m.store.readSetting(continueKey, &m.continuing.left)
	if on && m.continuing.left.fresh(now) {
		return
	}
	m.continuing.left = continueNote{}
	_ = m.store.deleteSetting(continueKey)
}

// toContinue is whether a session is still to be told (m.mu held).
func (m *Manager) toContinue(match func(continued) bool) bool {
	for _, c := range m.continuing.telling {
		if match(c) {
			return true
		}
	}
	return slices.ContainsFunc(m.continuing.left.Sessions, match)
}

// runGoesOn is whether a run waits for its session to go on (m.mu held).
func (m *Manager) runGoesOn(run string) bool {
	return m.runsKept[run] != nil || m.toContinue(func(c continued) bool { return c.Tag == run })
}

// nextToContinue takes a session from the note, which is stored without it
// first: a session is told once at most, also if the workbench dies.
func (m *Manager) nextToContinue() (continued, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	left := &m.continuing.left
	// Stopping: the rest stays noted for the next start.
	if m.closing || m.continuing.restarting || len(left.Sessions) == 0 {
		return continued{}, false
	}
	c := left.Sessions[0]
	left.Sessions = left.Sessions[1:]
	if err := m.storeLeft(); err != nil {
		log.Printf("sessions not continued after the update: %v", err)
		rest := append([]continued{c}, left.Sessions...)
		left.Sessions = nil
		for _, c := range rest {
			m.notContinued(c)
		}
		return continued{}, false
	}
	m.continuing.telling[c.ID] = c
	return c, true
}

// notContinued ends the run a session will not go on with.
func (m *Manager) notContinued(c continued) {
	if routineTag(c.Tag) {
		go m.routineTurnEnded(c.Tag, c.ID, true, "Magi Dock restarted before it ended", "")
	}
}

// unnote takes a session off the note for after the restart announced: its
// work ended before the restart came (m.mu held).
func (m *Manager) unnote(id string) {
	if !m.continuing.restarting {
		return
	}
	var note continueNote
	m.store.readSetting(continueKey, &note)
	n := len(note.Sessions)
	note.Sessions = slices.DeleteFunc(note.Sessions, func(c continued) bool { return c.ID == id })
	if len(note.Sessions) < n {
		_ = m.store.setting(continueKey, note)
	}
}

// setAside: the user wrote to a session still to be told, or stopped it,
// and so decided how it goes on (m.mu held).
func (m *Manager) setAside(id string) {
	c, ok := m.continuing.telling[id]
	delete(m.continuing.telling, id)
	left := &m.continuing.left
	if i := slices.IndexFunc(left.Sessions, func(c continued) bool { return c.ID == id }); i >= 0 {
		c, ok = left.Sessions[i], true
		left.Sessions = slices.Delete(slices.Clone(left.Sessions), i, i+1)
		_ = m.storeLeft()
	}
	m.unnote(id)
	if ok {
		m.notContinued(c)
	}
}

// continueSessions tells the noted sessions to go on, and returns once each
// has the message.
func (m *Manager) continueSessions() {
	slots := make(chan struct{}, continueAtOnce)
	var all sync.WaitGroup
	defer all.Wait()
	for {
		slots <- struct{}{}
		c, ok := m.nextToContinue()
		if !ok {
			return
		}
		all.Add(1)
		go func() {
			defer func() { <-slots; all.Done() }()
			err := m.send(c.ID, continueText, nil, c.Tag)
			if errors.Is(err, errSessionBusy) && m.behind(c) {
				_, err = m.enqueue(c.ID, continueText, nil, c.Tag)
			}
			m.told(c, err)
		}()
	}
}

// itsOwnTurn: the session is at work again by itself (Codex resumes an
// active goal): that turn stands for the one cut short (m.mu held).
func itsOwnTurn(r *runtime) bool {
	return r != nil && r.turn && r.selfTurn && r.routineRun == ""
}

// behind is whether the message waits in the queue of its busy session:
// another message, a routine's or an agent's, came first.
func (m *Manager) behind(c continued) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, telling := m.continuing.telling[c.ID]
	return telling && !m.closing && !m.continuing.restarting && !itsOwnTurn(m.find(c.ID))
}

// told ends the telling of a session, which failed with err.
func (m *Manager) told(c continued, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.continuing.telling[c.ID]; !ok {
		return // set aside
	}
	delete(m.continuing.telling, c.ID)
	if err == nil {
		return
	}
	r := m.find(c.ID)
	if errors.Is(err, errSessionBusy) && itsOwnTurn(r) {
		r.routineRun = c.Tag
		r.steeredTags = append(r.steeredTags, c.Steered...)
		return
	}
	if m.closing || m.continuing.restarting {
		// Stopped on the way: after the next start, then.
		m.continuing.left.add(c)
		_ = m.storeLeft()
		return
	}
	log.Printf("%s: not continued after the update: %v", c.ID, err)
	if r != nil {
		m.emit(r.session.ID, "error", map[string]any{"message": "Not continued after the update: " + err.Error()})
	}
	m.notContinued(c)
}

// goesOn gives the turn that goes on what the one cut short was for, next
// to its tag (m.mu held, after beginTurn).
func (m *Manager) goesOn(r *runtime, text, tag string) {
	id := r.session.ID
	if text != continueText {
		if tag == "" {
			m.setAside(id)
		}
		return
	}
	if c, ok := m.continuing.telling[id]; ok {
		r.steeredTags, r.selfTurn = c.Steered, c.Self
	}
}

// localBeforeRestart: POST /api/local/before-restart, from `magi-dock
// install` just before it stops this workbench.
func (s *Server) localBeforeRestart(w http.ResponseWriter, r *http.Request) {
	if !s.fromCommand(w, r) {
		return
	}
	if err := s.Manager.noteAtWork(time.Now()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
