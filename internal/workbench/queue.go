package workbench

import (
	"errors"
	"strings"
	"time"
)

// queued is a follow-up typed while a turn was running. The workbench owns the
// queue so both engines behave the same and other browsers see it.
type queued struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Images added in the page, by upload id; read when it is sent.
	Images []string `json:"images,omitempty"`
	// The routine run that sent it (routine.go).
	Routine string `json:"-"`
}

const queueLimit = 20

func (m *Manager) emitQueue(r *runtime) {
	items := append([]queued{}, r.queue...)
	m.emit(r.session.ID, "queue", map[string]any{"items": items, "paused": r.queuePaused})
}

// Enqueue sends immediately when the session can take a turn; otherwise the
// message waits and is sent when the current turn completes. It reports
// whether the message was queued.
func (m *Manager) Enqueue(id, text string) (bool, error) { return m.EnqueueWith(id, text, nil) }

// EnqueueWith is Enqueue for a message with images.
func (m *Manager) EnqueueWith(id, text string, images []string) (bool, error) {
	return m.enqueue(id, text, images, "")
}

// enqueue is EnqueueWith for a message that may come from a routine run.
func (m *Manager) enqueue(id, text string, images []string, routine string) (bool, error) {
	if err := checkMessage(text, images); err != nil {
		return false, err
	}
	m.mu.Lock()
	r := m.find(id)
	busy := r != nil && r.proc != nil && (r.turn || r.configuring || len(r.pending) > 0 || (len(r.queue) > 0 && !r.queuePaused))
	if !busy {
		m.mu.Unlock()
		err := m.send(id, text, images, routine)
		if !errors.Is(err, errSessionBusy) {
			return false, err
		}
		// It became busy while waking: Codex resumed an active goal with a
		// turn of its own. The message waits for that turn like any other.
		m.mu.Lock()
		if r = m.find(id); r == nil {
			m.mu.Unlock()
			return false, err
		}
	}
	defer m.mu.Unlock()
	if len(r.queue) >= queueLimit {
		return false, errors.New("queue is full")
	}
	for _, image := range images {
		if _, ok := m.uploads.Path(image); !ok {
			return false, errors.New("an image is no longer available; add it again")
		}
	}
	r.queue = append(r.queue, queued{ID: token()[:12], Text: text, Images: images, Routine: routine})
	m.emitQueue(r)
	return true, nil
}

// turnEnded runs with m.mu held after a turn settles. Interrupted or failed
// turns pause the queue instead of sending the next message.
func (m *Manager) turnEnded(r *runtime, failed bool) {
	// What the turn left running, once its own processes have exited.
	id := r.session.ID
	time.AfterFunc(time.Second, func() { m.refreshAllOthers(id) })
	interrupted := r.interrupted
	r.interrupted = false
	if interrupted || !failed && backgroundOf(r) == 0 {
		m.unnote(id)
	}
	if used, window := num(r.context["used"]), num(r.context["window"]); window > 0 {
		cwd := r.session.Cwd
		go m.assistantTurnEnded(id, cwd, used, window)
	}
	reason := ""
	if failed {
		reason = "the turn failed"
	} else if interrupted {
		reason = "the turn was interrupted"
	}
	// The messages this turn handled, or every one the session has not
	// replied to when the engine started the turn itself (a background task
	// ended), keep its last words for the fallback (agent_messages.go). A
	// turn of the user's or of another message does not: its words are not
	// for the sender. A Claude steer the CLI has not taken in yet stays for
	// the turn that takes it.
	var handled, keep []string
	for _, tag := range append([]string{r.routineRun}, r.steeredTags...) {
		if !strings.HasPrefix(tag, msgTag) {
			continue
		}
		if claudeSteerWaiting(r, tag) {
			keep = append(keep, tag)
			continue
		}
		handled = append(handled, strings.TrimPrefix(tag, msgTag))
	}
	go m.noteLastWords(id, r.reply, reason, handled, r.selfTurn)
	r.steeredTags, r.selfTurn = keep, false
	if run := r.routineRun; run != "" {
		r.routineRun = ""
		if !strings.HasPrefix(run, msgTag) && !strings.HasPrefix(run, repTag) {
			go m.routineTurnEnded(run, id, failed || interrupted, reason, r.reply)
		}
		if !failed && !interrupted {
			r.messageResumed = false
		}
	}
	r.reply = ""
	if len(r.queue) == 0 {
		return
	}
	if failed || interrupted {
		if !r.queuePaused {
			r.queuePaused = true
			m.emitQueue(r)
		}
		return
	}
	if !r.queuePaused {
		m.dispatchQueued(r)
	}
}

func (m *Manager) dispatchQueued(r *runtime) {
	next := r.queue[0]
	r.dispatching = true
	r.queue = r.queue[1:]
	m.emitQueue(r)
	id := r.session.ID
	go func() {
		err := m.send(id, next.Text, next.Images, next.Routine)
		m.mu.Lock()
		defer m.mu.Unlock()
		r.dispatching = false
		if err != nil {
			if rt := m.find(id); rt != nil {
				rt.queue = append([]queued{next}, rt.queue...)
				rt.queuePaused = true
				m.emit(rt.session.ID, "error", map[string]any{"message": "Queued message not sent: " + err.Error()})
				m.emitQueue(rt)
			}
		}
	}()
}

func (m *Manager) RemoveQueued(id, qid string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil {
		return errors.New("session not found")
	}
	for i, q := range r.queue {
		if q.ID == qid {
			if q.Routine != "" {
				go m.endTagged(q.Routine, id, "the user removed it from the queue")
			}
			r.queue = append(r.queue[:i], r.queue[i+1:]...)
			if len(r.queue) == 0 {
				r.queuePaused = false
			}
			m.emitQueue(r)
			return nil
		}
	}
	return errors.New("queued message not found")
}

// ResumeQueue unpauses the queue and sends the next message if the session is free.
func (m *Manager) ResumeQueue(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil {
		return errors.New("session not found")
	}
	r.queuePaused = false
	if len(r.queue) == 0 {
		m.emitQueue(r)
		return nil
	}
	if !r.turn && !r.configuring && len(r.pending) == 0 {
		m.dispatchQueued(r)
		return nil
	}
	m.emitQueue(r)
	return nil
}
