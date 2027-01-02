package workbench

import (
	"log"
	"strings"
	"time"
)

// Model check after compaction (Preferences.ModelCheck, off unless turned
// on; docs/architecture.md#model-check-after-compaction). Codex tells a
// model its version only in a line it adds when the model changes, and a
// compaction drops that line. In a session set to checkModel, once the
// session is idle after a compaction, the workbench asks on checkVia which
// model it is and then on checkModel again, as the user would by hand.
//
// It cannot tell which model the server ran, and says so: an answer is the
// model's own word, and only model/rerouted is the server's.

const (
	checkModel    = "gpt-6.3-astra"
	checkVia      = "gpt-6.2-sol"
	checkQuestion = "Which model are you? Answer with the exact model ID only. Don't use tools and don't continue earlier work."
)

// modelCheckWait is how long a session is idle before its check starts, so
// that a user about to write goes first.
var modelCheckWait = 10 * time.Second

// ModelMark is what made a session's model doubtful, for the page.
type ModelMark struct {
	// Reported: the model the server said it ran instead.
	Reported string `json:"reported,omitempty"`
	// Answered: what checkModel answered when it did not name itself.
	Answered string `json:"answered,omitempty"`
}

// modelCheck is a Codex session's part in this (under m.mu).
type modelCheck struct {
	// A compaction happened since the last check.
	due bool
	// The model whose turn of the check runs; "" when none does.
	asking string
	// The model and effort to go back to, from the moment the check leaves
	// them until Codex has taken them again. Also in the store, so a
	// restart in between does not leave the session on checkVia.
	keep *Options
	mark *ModelMark
}

func modelCheckKey(id string) string { return "modelCheck:" + id }

// checkOptions are the session's chosen settings, with the model and effort
// the check must give back where the user chose none (m.mu held).
func checkOptions(r *runtime, chosen Options) Options {
	if r.check.keep == nil {
		return chosen
	}
	return mergeOptions(*r.check.keep, chosen)
}

// modelChecked says whether the session is one to check: a Codex session
// set to checkModel, with the preference on (m.mu held).
func (m *Manager) modelChecked(r *runtime) bool {
	if r.session.Agent != "codex" || !m.Preferences().ModelCheck {
		return false
	}
	model := checkOptions(r, m.options(r.session.ID)).Model
	if model == "" {
		model = r.effective.Model
	}
	return model == checkModel
}

// noteModel follows the session's own records before they are tracked
// (m.mu held). It reports whether the server ran another model, in which
// case the session's setting must not follow it.
func (m *Manager) noteModel(r *runtime, v map[string]any) (rerouted bool) {
	p := obj(v["params"])
	switch str(v["method"]) {
	case "turn/started":
		if r.check.mark != nil && r.check.mark.Reported != "" {
			r.check.mark = nil
		}
	case "item/completed":
		if str(obj(p["item"])["type"]) == "contextCompaction" && r.check.asking == "" && !r.check.due {
			r.check.due = m.modelChecked(r)
		}
	case "model/rerouted":
		if str(p["fromModel"]) == checkModel && m.modelChecked(r) {
			r.check.mark = &ModelMark{Reported: str(p["toModel"])}
			return true
		}
	}
	return false
}

// modelCheckLater starts a due check once the session has stayed idle
// (m.mu held, after a turn that completed).
func (m *Manager) modelCheckLater(r *runtime) {
	if !r.check.due {
		return
	}
	id, generation, began := r.session.ID, r.generation, r.began
	time.AfterFunc(modelCheckWait, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		// A turn since then schedules its own.
		if r := m.find(id); r != nil && r.generation == generation && r.began.Equal(began) {
			m.startModelCheck(r)
		}
	})
}

// startModelCheck asks checkVia, unless the session is busy, waits for the
// user or pursues a goal; the check then stays due (m.mu held).
func (m *Manager) startModelCheck(r *runtime) {
	if !r.check.due || m.closing || r.proc == nil || !r.ready || r.session.ReadOnly || r.session.Archived ||
		r.turn || r.configuring || r.dispatching || len(r.pending) > 0 || len(r.queue) > 0 || attentionOf(r) != "" ||
		r.goal != nil && r.goal.Status == "active" {
		return
	}
	if !m.modelChecked(r) {
		r.check.due = false
		return
	}
	now := mergeOptions(r.effective, checkOptions(r, m.options(r.session.ID)))
	keep := Options{Model: checkModel, Effort: now.Effort}
	if err := m.store.setting(modelCheckKey(r.session.ID), keep); err != nil {
		log.Printf("model check %s: %v", r.session.ID, err)
		return
	}
	r.check = modelCheck{keep: &keep}
	m.emit(r.session.ID, "notice", map[string]any{"text": "Context was compacted: checking the model on " + checkVia + ", then back on " + checkModel + "."})
	m.askModel(r, checkVia)
}

// askModel sends one turn of the check (m.mu held).
func (m *Manager) askModel(r *runtime, model string) {
	o := Options{Model: model, Mode: m.options(r.session.ID).Mode}
	if o.Effort = checkOptions(r, m.options(r.session.ID)).Effort; model == checkVia && o.Effort != "" {
		// Known, so it can be given back.
		o.Effort = "low"
	}
	params := map[string]any{"threadId": r.session.NativeID, "input": codexInput(nil, checkQuestion, nil)}
	codexOptions(params, o)
	r.check.asking = model
	m.beginTurn(r)
	m.emit(r.session.ID, "user", userShown(checkQuestion, nil, nil))
	if err := r.proc.Input(map[string]any{"id": "check:" + token(), "method": "turn/start", "params": params}); err != nil {
		m.modelCheckRefused(r, err.Error())
	}
}

// modelCheckAnswer takes Codex's answer to a turn/start of the check, and
// says whether v was one (m.mu held).
func (m *Manager) modelCheckAnswer(r *runtime, v map[string]any) bool {
	if r.session.Agent != "codex" || v["method"] != nil || !strings.HasPrefix(str(v["id"]), "check:") {
		return false
	}
	if v["error"] != nil {
		m.modelCheckRefused(r, str(obj(v["error"])["message"]))
	} else if r.check.asking == checkModel {
		// Codex keeps a turn's settings for the next ones.
		m.modelGivenBack(r)
	}
	return true
}

// modelCheckRefused: a turn of the check did not start (m.mu held).
func (m *Manager) modelCheckRefused(r *runtime, reason string) {
	m.emit(r.session.ID, "diagnostic", map[string]any{"text": "model check stopped: " + reason})
	r.turn, r.turnID, r.phase = false, "", ""
	m.status(r, "idle")
	m.endModelCheck(r)
	m.turnEnded(r, false)
}

// modelCheckTurnEnded goes on with the check after one of its turns, and
// says whether another turn has begun (m.mu held).
func (m *Manager) modelCheckTurnEnded(r *runtime, failed bool) bool {
	asked, reply := r.check.asking, strings.TrimSpace(r.reply)
	// Not the session's work: no last words, no report.
	r.reply = ""
	if asked == checkVia && !failed && !r.interrupted && m.modelChecked(r) {
		m.askModel(r, checkModel)
		return true
	}
	if asked == checkModel && !failed && !r.interrupted && reply != "" && !namesCheckModel(reply) {
		r.check.mark = &ModelMark{Answered: clip(reply, 80)}
	}
	m.endModelCheck(r)
	return false
}

// endModelCheck leaves the check, giving back the model if a turn on it has
// not (m.mu held).
func (m *Manager) endModelCheck(r *runtime) {
	r.check.asking = ""
	if r.check.keep != nil {
		go m.giveModelBack(r.session.ID)
	}
}

// giveModelBack sets the thread's model and effort without a turn. Until it
// succeeds, every message carries them (checkOptions).
func (m *Manager) giveModelBack(id string) {
	m.mu.Lock()
	r := m.find(id)
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	m.mu.Lock()
	if r.check.keep == nil || r.check.asking != "" {
		m.mu.Unlock()
		return
	}
	o, thread := checkOptions(r, m.options(r.session.ID)), r.session.NativeID
	m.mu.Unlock()
	o = Options{Model: o.Model, Effort: o.Effort, Mode: o.Mode}
	params := map[string]any{"threadId": thread}
	codexOptions(params, o)
	if _, err := m.rpc(id, "thread/settings/update", params); err != nil {
		log.Printf("model check %s: the model goes back with the next message: %v", id, err)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r.effective = mergeOptions(r.effective, o)
	m.modelGivenBack(r)
}

// modelGivenBack: Codex has the session's own model again (m.mu held).
func (m *Manager) modelGivenBack(r *runtime) {
	if r.check.keep == nil {
		return
	}
	r.effective = mergeOptions(r.effective, *r.check.keep)
	r.effective = mergeOptions(r.effective, m.options(r.session.ID))
	r.check.keep = nil
	if err := m.store.deleteSetting(modelCheckKey(r.session.ID)); err != nil {
		log.Printf("model check %s: %v", r.session.ID, err)
	}
}

// resumeModelCheck: an engine started. A check its predecessor did not end
// is over, and the model it left is given back (m.mu held).
func (m *Manager) resumeModelCheck(r *runtime) {
	r.check = modelCheck{due: r.check.due, mark: r.check.mark}
	var keep Options
	if m.store.readSetting(modelCheckKey(r.session.ID), &keep); keep.Model == "" {
		return
	}
	r.check.keep = &keep
	m.endModelCheck(r)
}

// namesCheckModel: "gpt-6.3-astra", "GPT-6.3 Astra", …
func namesCheckModel(reply string) bool {
	s := strings.ToLower(reply)
	return strings.Contains(s, "6.3") && strings.Contains(s, "astra")
}
