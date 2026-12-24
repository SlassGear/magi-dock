package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// How the manager runs a dsh engine, through dshConn (dsh_conn.go).

// startEngine launches an agent's engine; dsh's behind its adapter.
func (m *Manager) startEngine(s Session, onMessage func(map[string]any), onExit func(error)) (Process, error) {
	if s.Agent != "dsh" {
		return m.launch(s, onMessage, onExit)
	}
	c := newDshConn(onMessage)
	// What dsh says first waits until the adapter can answer.
	c.mu.Lock()
	defer c.mu.Unlock()
	proc, err := m.launch(s, c.receive, onExit)
	if err != nil {
		return nil, err
	}
	c.proc = proc
	return c, nil
}

func dshRequest(id, method string, params map[string]any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}
}

func dshInitializeRequest() map[string]any {
	return dshRequest("init", "initialize", map[string]any{})
}

// dshPromptBlocks encodes a user message: the images, then the text.
func dshPromptBlocks(text string, pics []pasted) []any {
	blocks := []any{}
	for _, p := range pics {
		blocks = append(blocks, map[string]any{"type": "image", "mediaType": p.Mime, "data": p.Base64})
	}
	if strings.TrimSpace(text) != "" || len(pics) == 0 {
		blocks = append(blocks, map[string]any{"type": "text", "text": text})
	}
	return blocks
}

// dshMessage is what sends text: a command for dsh to run, or a prompt.
func dshMessage(text string, pics []pasted) map[string]any {
	if isCommand(text) && len(pics) == 0 {
		return dshRequest("command:"+token(), "session/command", map[string]any{"line": strings.TrimSpace(text), "prompt": dshPromptBlocks(text, nil)})
	}
	if t := strings.TrimLeft(text, " \t\n"); strings.HasPrefix(t, "//") {
		text = t[1:]
	}
	return dshRequest("turn:"+token(), "session/prompt", map[string]any{"prompt": dshPromptBlocks(text, pics)})
}

// dshFail puts a session that cannot go on in the error state (m.mu held).
func (m *Manager) dshFail(r *runtime, message string) {
	m.emit(r.session.ID, "error", map[string]any{"message": message})
	r.turn, r.dshTurn = false, false
	m.status(r, "error")
}

// dshReceive takes a message from dsh's adapter (m.mu held).
func (m *Manager) dshReceive(r *runtime, v map[string]any) {
	id, method, p := str(v["id"]), str(v["method"]), obj(v["params"])
	if method == "" {
		m.dshAnswered(r, id, v)
		return
	}
	switch method {
	case "session/request_permission", "dsh/questions", "dsh/plan":
		r.pending[id] = v
		m.emit(r.session.ID, "approval", m.approvalData(r, id, v))
		m.status(r, "waiting")
		m.afterPending(r, id, v)
	case "dsh/resolved":
		key := str(p["id"])
		if _, ok := r.pending[key]; !ok {
			return
		}
		delete(r.pending, key)
		m.forwarded.dropFor(r, key)
		m.emit(r.session.ID, "approval_resolved", map[string]any{"id": key})
		m.status(r, dshStatus(r))
	case "dsh/turn":
		if p["state"] == "started" {
			// dsh starts turns itself to pursue a goal and to take in what
			// a subagent reports.
			if !r.turn {
				m.beginTurn(r)
				// Not the goal's turn while it is paused.
				r.selfTurn = !r.dshGoal || r.goal != nil && r.goal.Status != "active"
			}
			r.dshTurn, r.dshGoal = true, false
			return
		}
		m.dshTurnEnded(r, p)
	case "dsh/state":
		m.dshStateChanged(r, obj(p["values"]))
		if _, goal := obj(p["values"])["goal"]; goal {
			r.goalRead = p["opened"] != true
		}
	case "dsh/notice":
		m.flushDelta(r)
		m.emit(r.session.ID, "notice", p)
	case "dsh/child":
		if r.children == nil {
			r.children, r.childBusy = map[string]string{}, map[string]bool{}
		}
		child := str(p["id"])
		if name := str(p["name"]); name != "" || r.children[child] == "" {
			r.children[child] = name
		}
		if p["name_only"] == true {
			if t := r.tasks["agent:"+child]; t != nil {
				t.Description = r.children[child]
			}
			return
		}
		if p["run"] == true {
			if r.dshRuns == nil {
				r.dshRuns = map[string]bool{}
			}
			r.dshRuns[child] = true
			r.last = time.Now()
			return
		}
		r.childBusy[child] = p["busy"] == true
		m.dshAgent(r, child, str(p["reason"]))
		m.syncAttention(r)
	case "dsh/changes":
		m.flushDelta(r)
		m.emit(r.session.ID, "changes", p["changes"])
	case "dsh/schedules":
		m.dshScheduled(r, asList(p["tasks"]))
	case "dsh/jobs":
		m.dshJobs(r, asList(p["jobs"]))
		m.syncAttention(r)
	case "dsh/lost":
		m.dshFail(r, "The connection to dsh was lost: "+str(p["message"]))
	case "session/update":
		if u := obj(p["update"]); r.turn && str(p["sessionId"]) == r.session.NativeID {
			switch str(u["sessionUpdate"]) {
			case "agent_message_chunk":
				r.reply += str(obj(u["content"])["text"])
			case "reply_dropped":
				r.reply = strings.TrimSuffix(r.reply, str(u["text"]))
			}
		}
	}
}

// dshAgent lists a subagent as background work while it works (m.mu held).
func (m *Manager) dshAgent(r *runtime, child, reason string) {
	key := "agent:" + child
	if !r.childBusy[child] {
		if t := r.tasks[key]; t != nil {
			status := map[string]string{"completed": "completed", "error": "failed"}[reason]
			if status == "" {
				status = "stopped"
			}
			m.endTask(r, t, status, "")
		}
		return
	}
	t := r.task(key)
	t.Source, t.Kind, t.thread, t.Session = "dsh", "agent", child, nativeKey("dsh", child)
	t.Description = r.children[child]
	t.Status, t.Ended = "running", ""
}

// dshJobs replaces the commands in the background with dsh's list of them
// (m.mu held).
func (m *Manager) dshJobs(r *runtime, jobs []any) {
	listed := map[string]bool{}
	for _, raw := range jobs {
		j := obj(raw)
		id, status := str(j["id"]), str(j["status"])
		listed[id] = true
		live := status == "running" || status == "stopping"
		t := r.tasks[id]
		if t == nil && !live {
			continue
		}
		if t == nil {
			t = r.task(id)
			t.Source, t.Kind, t.Description = "dsh", "task", str(j["label"])
			if j["kind"] == "bash" {
				t.Kind = "shell"
			}
			if at := num(j["startedAt"]); at > 0 {
				t.Started = time.UnixMilli(int64(at)).UTC().Format(time.RFC3339)
			}
		}
		if live {
			t.Progress = str(j["progress"])
			continue
		}
		t.Progress = ""
		ended := map[string]string{"completed": "completed", "killed": "stopped"}[status]
		if ended == "" || ended == "completed" && num(j["exitCode"]) != 0 {
			ended = "failed"
		}
		m.endTask(r, t, ended, str(j["detail"]))
	}
	// One that ended and was dropped between two lists.
	for id, t := range r.tasks {
		if t.Source == "dsh" && t.Kind != "agent" && !listed[id] {
			m.endTask(r, t, "ended", "")
		}
	}
}

// dshStatus is what a session does once a request is out of the way.
func dshStatus(r *runtime) string {
	if len(r.pending) == 0 && r.turn {
		return "running"
	}
	return restingStatus(r)
}

// dshAnswered takes dsh's answer to a request of the manager's own.
func (m *Manager) dshAnswered(r *runtime, id string, v map[string]any) {
	failure := ""
	if v["error"] != nil {
		failure = rpcErrorText(v["error"])
	}
	switch {
	case id == "init":
		if failure != "" {
			m.dshFail(r, failure)
			return
		}
		method, params := "session/new", map[string]any{"cwd": r.session.Cwd}
		if r.session.NativeID != "" {
			method, params["sessionId"] = "session/resume", r.session.NativeID
		} else if r.fork != nil {
			method, params["sessionId"] = "session/fork", r.fork.From
			if at, err := strconv.Atoi(r.fork.At); err == nil {
				params["atSeq"] = at
			}
		}
		if err := r.proc.Input(dshRequest("session", method, params)); err != nil {
			m.dshFail(r, err.Error())
		}
	case id == "session":
		if failure != "" {
			m.dshFail(r, failure)
			return
		}
		m.dshOpened(r, obj(v["result"]))
	case strings.HasPrefix(id, "command:"):
		if obj(v["result"])["prompted"] == true {
			return
		}
		m.flushDelta(r)
		if failure != "" {
			r.dshGoal = false
			m.emit(r.session.ID, "error", map[string]any{"message": failure})
		}
		// A command that made dsh work (/goal) ends with that turn.
		if r.turn && !r.dshTurn && id == r.dshPrompt {
			m.dshTurnEnded(r, map[string]any{"reason": map[bool]string{true: "completed", false: "error"}[failure == ""]})
		}
	case strings.HasPrefix(id, "turn:"):
		steer, steered := r.agySteers[id]
		delete(r.agySteers, id)
		if failure == "" {
			return
		}
		if steered {
			m.unsteeredTag(r, steer.item.Routine)
			m.emit(r.session.ID, "retract", map[string]any{"text": steer.shown})
			r.queue = append([]queued{steer.item}, r.queue...)
			switch {
			case r.turn || r.queuePaused || r.dispatching:
				// It goes out after the turn, or when the queue goes on.
			case r.dshStopped || r.configuring || len(r.pending) > 0:
				r.queuePaused = true
			default:
				defer m.dispatchQueued(r)
			}
			m.emitQueue(r)
			m.emit(r.session.ID, "error", map[string]any{"message": "dsh did not take the message sent during its turn (" + failure + "); it waits in the queue."})
			return
		}
		m.emit(r.session.ID, "error", map[string]any{"message": failure})
		if !r.dshTurn && id == r.dshPrompt {
			m.dshTurnEnded(r, map[string]any{"reason": "error"})
		}
	case failure != "":
		m.emit(r.session.ID, "error", map[string]any{"message": failure})
	}
}

// dshOpened makes the engine's session the runtime's.
func (m *Manager) dshOpened(r *runtime, res map[string]any) {
	native := str(res["sessionId"])
	if native == "" {
		m.dshFail(r, "missing native session ID")
		return
	}
	created := r.session.NativeID == ""
	if goal, ok := obj(res["values"])["goal"]; ok {
		m.setGoal(r, dshGoal(goal))
	}
	r.dshGoal, r.dshStopped = false, false
	r.effective = dshOptions(Options{Mode: "default"}, obj(res["values"]))
	r.applied = Options{}
	r.dshTurn, r.agySteers = false, nil
	oldID := r.session.ID
	r.session.NativeID = native
	r.session.ID = nativeKey("dsh", native)
	if oldID != r.session.ID {
		m.moveSessionRows(oldID, r.session.ID)
	}
	m.forked(r, oldID)
	if created && r.session.ExplicitName && r.session.Title != "" {
		_ = r.proc.Input(dshRequest("name", "session/rename", map[string]any{"title": r.session.Title}))
	}
	if r.session.Updated == "" {
		r.session.Updated = time.Now().UTC().Format(time.RFC3339)
	}
	r.ready = true
	if p, ok := r.proc.(interface{ MarkReady() }); ok {
		p.MarkReady()
	}
	m.status(r, "idle")
	proc, sync := r.proc, m.options(r.session.ID) != (Options{})
	id := r.session.ID
	go func() {
		if sync {
			m.dshSyncOptions(id)
		}
		// Only now may dsh send a task that is due: seen here, and under the
		// settings chosen while the engine slept.
		_ = proc.Input(dshRequest("attach", "schedule/attach", nil))
	}()
}

func (m *Manager) dshTurnEnded(r *runtime, p map[string]any) {
	m.flushDelta(r)
	r.dshTurn = false
	if !r.turn {
		return
	}
	// A message sent into the turn as it ended may still be refused, and is
	// kept until dsh answers.
	reason := str(p["reason"])
	r.dshStopped = reason != "completed" || r.interrupted
	if u := obj(p["usage"]); len(u) > 0 {
		r.usage = map[string]any{
			"input_tokens":                u["inputTokens"],
			"output_tokens":               u["outputTokens"],
			"cache_read_input_tokens":     u["cachedReadTokens"],
			"cache_creation_input_tokens": u["cachedWriteTokens"],
		}
		if out := num(u["outputTokens"]); out > 0 && !r.began.IsZero() {
			r.average = out / time.Since(r.began).Seconds()
		}
	}
	r.turn = false
	// Requests of the session's own end with the turn; a subagent's wait on.
	for key, req := range r.pending {
		if str(obj(obj(req)["params"])["sessionId"]) == r.session.NativeID {
			delete(r.pending, key)
			m.emit(r.session.ID, "approval_resolved", map[string]any{"id": key})
		}
	}
	r.phase, r.detail, r.detailKind = "", "", ""
	m.saveAgyTelemetryLocked(r)
	m.status(r, restingStatus(r))
	m.turnEnded(r, reason != "completed")
}

// dshStateChanged follows what dsh says of the session: settings, goal,
// title and how full its context is.
func (m *Manager) dshStateChanged(r *runtime, values map[string]any) {
	was, team := r.effective.Mode, r.effective.Team
	r.effective = dshOptions(r.effective, values)
	if r.effective.Team != team {
		// Its board comes and goes.
		m.changes.Broadcast()
	}
	// An approved plan takes dsh out of plan mode by itself: the setting kept
	// for the session follows, or the next message would plan again.
	if o := m.options(r.session.ID); was != r.effective.Mode && o.Mode == was {
		o.Mode, r.applied.Mode = r.effective.Mode, r.effective.Mode
		_ = m.store.setting("options:"+r.session.ID, o)
	}
	if team, ok := values["agentTeam"]; ok {
		m.setTeam(r, dshTeam(team, r.session.NativeID))
	}
	if goal, ok := values["goal"]; ok {
		m.setGoal(r, dshGoal(goal))
	}
	if title := str(values["title"]); title != "" {
		m.renamed(r, title)
	}
	if c := obj(values["contextPressure"]); len(c) > 0 {
		used, window := num(c["pressureTokens"]), num(c["contextWindow"])
		if window > 0 && r.effective.Model != "" {
			m.store.setting("context-window:"+r.effective.Model, window)
		}
		if used > 0 {
			r.context = map[string]any{"used": used, "estimated": false}
			if window > 0 {
				r.context["window"] = window
			}
		}
	}
	if u := obj(values["tokenUsage"]); num(u["outputTokens"]) > 0 {
		r.total = map[string]any{
			"input_tokens":                u["uncachedInputTokens"],
			"output_tokens":               u["outputTokens"],
			"cache_read_input_tokens":     u["cacheReadTokens"],
			"cache_creation_input_tokens": u["cacheWriteTokens"],
		}
	}
	if !r.turn {
		m.saveAgyTelemetryLocked(r)
	}
}

// dshSyncOptions applies the settings chosen while an engine runs, one
// change at a time, and says so when dsh refuses one.
func (m *Manager) dshSyncOptions(id string) {
	m.mu.Lock()
	r := m.find(id)
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	if err := m.dshApplyOptions(id); err != nil {
		m.mu.Lock()
		defer m.mu.Unlock()
		if live := m.find(id); live != nil && live.proc != nil {
			m.emit(live.session.ID, "error", map[string]any{"message": err.Error()})
		}
	}
}

// dshCleared replaces settings given back to dsh ("Default"; old are those
// before) by dsh's own defaults. dsh keeps what a session was set to, so
// leaving the setting empty would leave, say, full access on. Other agents'
// settings stay as they are. Reading the defaults can take a while.
func (m *Manager) dshCleared(id string, old, o Options) (Options, error) {
	m.mu.Lock()
	r := m.find(id)
	if r == nil || r.session.Agent != "dsh" {
		m.mu.Unlock()
		return o, nil
	}
	model, cwd := r.effective.Model, r.session.Cwd
	m.mu.Unlock()
	gone := func(was, is string) bool { return was != "" && is == "" }
	if gone(old.Mode, o.Mode) {
		o.Mode = "default"
	}
	noModel, noEffort, noPermissions := gone(old.Model, o.Model), gone(old.Effort, o.Effort), gone(old.Permissions, o.Permissions)
	if !noModel && !noEffort && !noPermissions {
		return o, nil
	}
	meta := m.Metadata("dsh", cwd)
	own := meta.Defaults
	if noModel && own.Model == "" || noPermissions && own.Permissions == "" {
		return o, errors.New("dsh did not say what its defaults are, so the setting stays; try again")
	}
	if noPermissions {
		o.Permissions = own.Permissions
	}
	if noModel {
		o.Model = own.Model
	}
	if o.Model != "" {
		model = o.Model
	}
	if o.Effort == "" && (noModel || noEffort) {
		if model == own.Model {
			o.Effort = own.Effort
		}
		for _, raw := range meta.Models {
			if c := obj(raw); o.Effort == "" && str(c["id"]) == model {
				o.Effort = str(c["defaultReasoningEffort"])
			}
		}
	}
	return o, nil
}

// dshApplyOptions gives the engine the chosen settings it does not have.
func (m *Manager) dshApplyOptions(id string) error {
	m.mu.Lock()
	r := m.find(id)
	if r == nil || r.proc == nil || !r.ready {
		m.mu.Unlock()
		return nil
	}
	want, have := m.options(r.session.ID), r.effective
	m.mu.Unlock()
	model, effort := want.Model, want.Effort
	if model == "" {
		model = have.Model
	}
	if model != "" && (model != have.Model || effort != "" && effort != have.Effort) {
		if _, err := m.rpc(id, "session/set_model", map[string]any{"model": model, "effort": effort}); err != nil {
			return err
		}
	}
	if want.Permissions != "" && want.Permissions != have.Permissions {
		if _, err := m.rpc(id, "session/set_permissions", map[string]any{"preset": want.Permissions}); err != nil {
			return err
		}
	}
	if want.Mode != "" && want.Mode != have.Mode {
		line := "/plan off"
		if want.Mode == "plan" {
			line = "/plan"
		}
		if err := m.dshCommand(id, line); err != nil {
			return err
		}
	}
	if want.Team != "" && want.Team != have.Team && (want.Team == "on" || have.Team != "") {
		if _, err := m.rpc(id, "session/set_team", map[string]any{"enabled": want.Team == "on"}); err != nil {
			return err
		}
	}
	m.mu.Lock()
	r.applied = want
	r.effective = mergeOptions(r.effective, want)
	m.mu.Unlock()
	return nil
}

// dshGoalControl is whether "/goal …" changes or shows the goal there is,
// rather than setting one, as dsh reads it.
func dshGoalControl(args string) bool {
	words := strings.Fields(strings.ToLower(args))
	switch {
	case len(words) == 0 || words[0] == "edit":
		return true
	case len(words) == 1:
		return words[0] == "clear" || words[0] == "pause" || words[0] == "resume"
	}
	return false
}

// dshSetGoal sets a goal. Over an unfinished one, which dsh does not replace
// by itself, and during a turn, it is a command dsh runs at once; else it is
// sent like a message. replaces is the objective the user agreed to replace.
func (m *Manager) dshSetGoal(id, line, replaces string) (sent bool, err error) {
	// The engine knows of a goal changed in dsh itself.
	if _, err := m.readyEngine(id); err != nil {
		return false, err
	}
	m.mu.Lock()
	r := m.find(id)
	if r == nil {
		m.mu.Unlock()
		return false, errors.New("session not found")
	}
	unfinished, working := r.goal != nil && r.goal.Status != "complete", r.turn
	if unfinished && replaces != r.goal.Objective {
		// Say, set in dsh itself: the page did not know to ask.
		defer m.mu.Unlock()
		return false, fmt.Errorf("the session already has a goal: %q. Send the new one again to replace it", r.goal.Objective)
	}
	// The turn dsh starts for it is the user's.
	r.dshGoal = true
	m.mu.Unlock()
	defer func() {
		if err != nil {
			m.mu.Lock()
			r.dshGoal = false
			m.mu.Unlock()
		}
	}()
	if !unfinished && !working {
		return true, m.Send(id, line)
	}
	// The goal's first turn starts with what is chosen on the page.
	r.syncMu.Lock()
	err = m.dshApplyOptions(id)
	r.syncMu.Unlock()
	if err != nil {
		return false, err
	}
	if unfinished {
		if err = m.dshCommand(id, "/goal clear"); err != nil {
			return false, err
		}
	}
	m.mu.Lock()
	m.emit(r.session.ID, "user", userShown(line, nil, nil))
	m.mu.Unlock()
	return false, m.dshCommand(id, line)
}

// dshCommand runs a "/" line without a turn of the session's.
func (m *Manager) dshCommand(id, line string) error {
	if _, err := m.readyEngine(id); err != nil {
		return err
	}
	res, err := m.rpc(id, "session/command", map[string]any{"line": line})
	if err != nil {
		return err
	}
	if kind := str(res["kind"]); kind != "" && kind != "success" {
		return errors.New(str(res["text"]))
	}
	return nil
}

// steerDsh sends the message into the running turn, which takes it in at its
// next step. One that comes as the turn ends starts the next.
func (m *Manager) steerDsh(id, text, prepared, tag string, images []string, pics []pasted) (SteerResult, error) {
	m.mu.Lock()
	r, reason := m.steerable(id)
	if reason == "" && !r.dshTurn {
		reason = "the turn has not started yet"
	}
	if reason != "" {
		m.mu.Unlock()
		return m.queueInstead(id, text, images, tag, reason)
	}
	msg := dshMessage(prepared, pics)
	obj(msg["params"])["steer"] = true
	key := str(msg["id"])
	if err := r.proc.Input(msg); err != nil {
		m.mu.Unlock()
		return m.queueInstead(id, text, images, tag, "dsh did not take it ("+err.Error()+")")
	}
	if r.agySteers == nil {
		r.agySteers = map[string]agySteer{}
	}
	r.agySteers[key] = agySteer{item: queued{ID: token()[:12], Text: text, Images: images, Routine: tag}, shown: prepared}
	m.emit(r.session.ID, "user", userShown(prepared, pics, map[string]any{"steered": true}))
	m.steeredTag(r, tag)
	userActed(r)
	m.syncAttention(r)
	m.mu.Unlock()
	return SteerResult{Steered: true}, nil
}

// dshReply is the answer to a request of dsh's. feedback is what the user
// wrote with a refusal, for requests whose answer has no room for it.
func dshReply(request map[string]any, decision, message string, answers map[string]any) (reply map[string]any, feedback string, err error) {
	allow := decision == "allow" || decision == "allowAlways"
	p := obj(request["params"])
	respond := func(list []any) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": request["id"], "result": map[string]any{"answers": list}}
	}
	switch str(request["method"]) {
	case "session/request_permission":
		reply, err = agyPermissionReply(request, decision)
		if decision == "deny" {
			feedback = strings.TrimSpace(message)
		}
		return reply, feedback, err
	case "dsh/plan":
		choice := map[string]any{"id": "plan-review", "selected": []any{"Keep planning"}}
		if allow {
			choice["selected"] = []any{"Approve"}
		} else if t := strings.TrimSpace(message); t != "" {
			choice["custom"] = t
		}
		return respond([]any{choice}), "", nil
	case "dsh/questions":
		if !allow {
			return nil, "", errors.New("provide answers or interrupt the turn")
		}
		list, err := dshAnswers(asList(p["questions"]), answers)
		return respond(list), "", err
	}
	return nil, "", errors.New("unsupported agent request; interrupt the turn instead")
}

// dshAnswers puts the page's answers ({question id: {answers: [text]}}) in
// dsh's form: the options picked, and what the user wrote instead.
func dshAnswers(questions []any, answers map[string]any) ([]any, error) {
	out := []any{}
	for _, raw := range questions {
		q := obj(raw)
		var labels, selected []string
		for _, o := range asList(q["options"]) {
			labels = append(labels, str(obj(o)["label"]))
		}
		var custom []string
		for _, a := range asList(obj(answers[str(q["id"])])["answers"]) {
			if text := strings.TrimSpace(fmt.Sprint(a)); slices.Contains(labels, fmt.Sprint(a)) {
				selected = append(selected, fmt.Sprint(a))
			} else if text != "" {
				custom = append(custom, text)
			}
		}
		if len(selected) == 0 && len(custom) == 0 {
			return nil, errors.New("answer every question, or interrupt the turn")
		}
		answer := map[string]any{"id": q["id"], "selected": selected}
		if selected == nil {
			answer["selected"] = []string{}
		}
		if len(custom) > 0 {
			answer["custom"] = strings.Join(custom, "\n")
		}
		out = append(out, answer)
	}
	return out, nil
}

// dshBalanceKept is how long a balance stands while no dsh runs here: nothing
// here spends it then, and asking takes a dsh of its own.
const dshBalanceKept = 30 * time.Minute

// forgetDshBalance has the next dshBalance ask again.
func (m *Manager) forgetDshBalance() {
	m.mu.Lock()
	m.dshUsage, m.dshUsageAt = nil, time.Time{}
	m.mu.Unlock()
}

// dshBalance is what is left on the DeepSeek account dsh is signed in to, as
// usage for the page; empty with an API key or no sign-in.
func (m *Manager) dshBalance(cwd string) (map[string]any, error) {
	m.mu.Lock()
	running := ""
	for _, r := range m.sessions {
		if r.session.Agent == "dsh" && r.proc != nil && r.ready {
			running = r.session.ID
			break
		}
	}
	last, at := m.dshUsage, m.dshUsageAt
	m.mu.Unlock()
	var out map[string]any
	read := func(ask dshAsker) error {
		state, err := ask("account/getState", nil)
		if err != nil || str(state["status"]) != "credential-stored" {
			return err
		}
		b, err := ask("account/getBalance", nil)
		if err != nil {
			return err
		}
		if str(b["status"]) != "ready" {
			return errors.New("DeepSeek did not report the account's balance")
		}
		out = map[string]any{"balance": b["value"], "bonus": b["bonusWallets"]}
		return nil
	}
	var err error
	switch {
	case running != "":
		err = read(func(method string, params map[string]any) (map[string]any, error) {
			return m.rpc(running, method, params)
		})
	case time.Since(at) < dshBalanceKept:
		return last, nil
	default:
		err = m.withDsh(cwd, 25*time.Second, read)
	}
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	m.dshUsage, m.dshUsageAt = out, time.Now()
	m.mu.Unlock()
	return out, nil
}

// probeDsh asks dsh what it offers in a folder, through a session of its own
// that is kept apart from the user's and deleted.
func (m *Manager) probeDsh(cwd string) (metadata, error) {
	var out metadata
	err := m.withDsh(cwd, 25*time.Second, func(ask dshAsker) error {
		models, err := ask("models/catalog", nil)
		if err != nil {
			return err
		}
		out.Models = dshModels(models)
		presets, err := ask("permissionPresets/catalog", nil)
		if err != nil {
			return err
		}
		out.Defaults = dshOptions(Options{Mode: "default"}, map[string]any{"modelSelection": map[string]any{"next": models["default"]}})
		out.Defaults.Permissions = str(presets["defaultPreset"])
		out.Permissions = dshPermissions(presets)
		out.Modes = []any{map[string]any{"mode": "default", "name": "Execute"}, map[string]any{"mode": "plan", "name": "Plan"}}
		opened, err := ask("session/new", map[string]any{"cwd": cwd})
		if err != nil || str(opened["sessionId"]) == "" {
			// The models are what matters; menus come with the next probe.
			return nil
		}
		if res, err := ask("commands/list", nil); err == nil {
			for _, raw := range asList(res["commands"]) {
				c := maps.Clone(obj(raw))
				if name := str(c["name"]); !dshHiddenCommands[name] && name != "export" {
					// "/export" has dsh's own page download a file.
					out.Commands = append(out.Commands, c)
				}
			}
		}
		if res, err := ask("skills/list", nil); err == nil {
			out.Skills = asList(res["skills"])
		}
		return nil
	})
	return out, err
}

// dshAsker sends a request to a dsh started for it and waits for the answer.
type dshAsker func(method string, params map[string]any) (map[string]any, error)

// dshPipe is a dsh process spoken to directly, outside any session.
type dshPipe struct{ enc *json.Encoder }

func (p dshPipe) Input(v any) error { return p.enc.Encode(v) }
func (p dshPipe) Stop() error       { return nil }

// withDsh runs fn with a dsh of its own, whose sessions go to a folder
// deleted with it.
func (m *Manager) withDsh(cwd string, timeout time.Duration, fn func(dshAsker) error) error {
	run, err := m.cli("dsh")
	if err != nil {
		return err
	}
	dir, err := os.MkdirTemp("", "magi-dock-dsh-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	if run.Env == nil {
		run.Env = os.Environ()
	}
	// Not a session's: it must not send anyone's scheduled tasks.
	run.Env = withEnv(run.Env, envDshSchedules, filepath.Join(dir, "schedules"))
	overlay, err := os.ReadFile(run.Patch)
	if err != nil {
		return err
	}
	sessions := strings.ReplaceAll(filepath.ToSlash(filepath.Join(dir, "sessions")), "'", "''")
	overlay = append(overlay, "- id: session-persistence-jsonl\n  config:\n    root: '"+sessions+"'\n"...)
	patch := filepath.Join(dir, "patch.yml")
	if err := os.WriteFile(patch, overlay, 0o600); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := run.commandContext(ctx, dshArgs(patch)...)
	cmd.Dir = cwd
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	group, err := startGroup(cmd)
	if err != nil {
		return err
	}
	defer func() {
		_ = in.Close()
		group.Kill(group.PIDs())
		_ = cmd.Wait()
		group.Release()
	}()
	answers := make(chan map[string]any, 64)
	conn := newDshConn(func(v map[string]any) {
		if str(v["id"]) != "" && v["method"] == nil {
			select {
			case answers <- v:
			case <-ctx.Done():
			}
		}
	})
	conn.proc = dshPipe{json.NewEncoder(in)}
	go func() {
		defer cancel()
		for scan := newLineReader(out); scan.Scan(); {
			if v, err := dshDecode(scan.Bytes()); err == nil {
				conn.receive(v)
			}
		}
	}()
	ask := func(method string, params map[string]any) (map[string]any, error) {
		id := token()
		if err := conn.Input(dshRequest(id, method, params)); err != nil {
			return nil, err
		}
		for {
			select {
			case v := <-answers:
				if str(v["id"]) != id {
					continue
				}
				if v["error"] != nil {
					return nil, errors.New(rpcErrorText(v["error"]))
				}
				return obj(v["result"]), nil
			case <-ctx.Done():
				return nil, errors.New("dsh did not answer; run it in a terminal to see why")
			}
		}
	}
	if _, err := ask("initialize", nil); err != nil {
		return err
	}
	return fn(ask)
}

// dshPermissions are dsh's permission presets, which plugins can add to.
func dshPermissions(catalog map[string]any) []any {
	names := map[string]string{"read-only": "Read only", "workspace-write": "Ask outside the folder", "danger-full-access": "Full access"}
	out := []any{}
	for _, raw := range asList(catalog["options"]) {
		p := obj(raw)
		id := str(p["value"])
		if id == "" {
			id = str(p["id"])
		}
		if id == "" {
			continue
		}
		name := names[id]
		if name == "" {
			if name = str(p["name"]); name == "" {
				name = id
			}
		}
		out = append(out, map[string]any{"id": id, "name": name})
	}
	return out
}

// deleteDsh removes a session that is not at work, and the subagents it
// started.
func (m *Manager) deleteDsh(s Session) error {
	m.mu.Lock()
	r := m.find(s.ID)
	busy := r != nil && (r.turn || len(r.pending) > 0 || len(r.queue) > 0)
	live := r != nil && r.proc != nil
	m.mu.Unlock()
	if busy {
		return errors.New("finish or interrupt the current turn first")
	}
	if m.isExternal(s) {
		return errors.New("session is active in another client")
	}
	if live {
		if err := m.Stop(s.ID, false); err != nil {
			return err
		}
	}
	list, err := m.catalog.List()
	if err != nil {
		return err
	}
	if err := m.catalog.deleteDshRecord(s); err != nil {
		return err
	}
	m.deleteDshSchedules(s)
	_ = os.Remove(filepath.Join(dshCheckpoints(m.store.dir), s.NativeID+".json"))
	for _, child := range list {
		if child.ParentID == s.ID {
			// One left behind is only a transcript without its session.
			_ = m.catalog.deleteDshRecord(child)
			_ = os.Remove(filepath.Join(dshCheckpoints(m.store.dir), child.NativeID+".json"))
		}
	}
	return nil
}
