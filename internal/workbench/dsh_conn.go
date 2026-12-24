package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// dshConn is a dsh engine as the manager drives it: requests in JSON-RPC, as
// to an ACP agent, answered the same way, with the transcript as
// session/update. Beyond ACP it sends
//
//	dsh/turn      {state: started|ended, reason, error, usage}
//	dsh/state     {values, opened}: the session's settings, goal and
//	              context; opened, as its record had them
//	dsh/notice    {id, text, tone}
//	dsh/questions, dsh/plan   requests for the user
//	dsh/resolved  {id}: a request no longer waits
//	dsh/child     {id, name, busy, reason}: a subagent, and how it ended
//	              or, with run, a conversation a scheduled task started
//	dsh/schedules {tasks}: the scheduled tasks, all of them
//	dsh/changes   {changes}: what a turn changed, as a "changes" event
//	dsh/jobs      {jobs}: the commands in the background, all of them
//
// dsh numbers a turn itself and starts some on its own (a goal's rounds, a
// subagent's report), so turns follow its events, not the prompts sent.
type dshConn struct {
	proc Process
	out  func(map[string]any)

	mu     sync.Mutex
	ready  bool
	init   any // the id of an initialize waiting for ready
	client string
	next   int
	calls  map[string]func(value any, err map[string]any) []map[string]any

	session string
	// The folder the session works in now, "" while it is unknown or on
	// another computer.
	dir, host string
	view      *dshTranscript
	usage     map[string]float64
	// Tool calls of the turn, for the approvals that name them.
	tools map[string]dshCall
	// Requests waiting for the user, by the id the manager knows.
	asks map[string]dshAsk
	// Subagents being followed, by native id.
	children map[string]*dshTranscript
	// Side chats, by native id.
	sides map[string]*dshSide
	// The replies being streamed, by attempt.
	attempts map[string]*dshAttempt
	// The output of commands in the background being read, by stream.
	outputs map[string]*dshJobOutput
	// The bridge has the session's scheduled tasks; they are being read, and
	// changed meanwhile.
	schedules, reading, reread bool
	// The bridge tells what a turn changed (dsh_changes.go).
	changes bool
	// Conversations scheduled tasks started, by native id.
	runs map[string]bool
}

// dshSide is a side chat: a fork of the session's, in the same process.
type dshSide struct {
	view *dshTranscript
	// The manager's request that ends with the running answer.
	waiting any
	// dsh ended its stream: followed again with the next question.
	// unseen: the answer it was lost in has not ended, as far as is known.
	lost, unseen bool
}

type dshCall struct {
	name string
	args map[string]any
}

type dshJobOutput struct {
	id    any // the manager's request
	total float64
	text  strings.Builder
}

type dshAttempt struct {
	turn, step float64
	keys       []string // the blocks streamed
	text       string   // the reply's, without the thinking
}

type dshAsk struct {
	event string // dsh's id for the request
	agent string
	kind  string // approval, questions, plan
	// An approval held back until its tool call is known.
	held      map[string]any
	call      string
	questions []any
}

// dshAskWait is how long an approval waits for the tool call it is about:
// they come on two streams.
var dshAskWait = 500 * time.Millisecond

func newDshConn(out func(map[string]any)) *dshConn {
	return &dshConn{
		out:      out,
		calls:    map[string]func(any, map[string]any) []map[string]any{},
		tools:    map[string]dshCall{},
		asks:     map[string]dshAsk{},
		children: map[string]*dshTranscript{},
		sides:    map[string]*dshSide{},
		attempts: map[string]*dshAttempt{},
		outputs:  map[string]*dshJobOutput{},
		runs:     map[string]bool{},
	}
}

func (c *dshConn) Stop() error { return c.proc.Stop() }

func (c *dshConn) MarkReady() {
	if p, ok := c.proc.(interface{ MarkReady() }); ok {
		p.MarkReady()
	}
}

func (c *dshConn) Owns(pid int) bool {
	o, ok := c.proc.(processOwner)
	return ok && o.Owns(pid)
}

// Busy, ExtraPIDs and RootPID: what the commands dsh ran left behind.
func (c *dshConn) Busy() bool { return processBusy(c.proc) }

func (c *dshConn) ExtraPIDs() []int {
	if l, ok := c.proc.(extraLister); ok {
		return l.ExtraPIDs()
	}
	return nil
}

func (c *dshConn) RootPID() int {
	if l, ok := c.proc.(extraLister); ok {
		return l.RootPID()
	}
	return 0
}

// call asks dsh (c.mu held); then says what to tell the manager.
func (c *dshConn) call(method string, args map[string]any, then func(value any, err map[string]any) []map[string]any) error {
	c.next++
	id := fmt.Sprintf("c%d", c.next)
	c.calls[id] = then
	err := c.proc.Input(map[string]any{"id": id, "call": method, "args": args})
	if err != nil {
		delete(c.calls, id)
	}
	return err
}

// answer passes dsh's answer to the manager's request id.
func (c *dshConn) answer(id any, result func(value any) map[string]any) func(any, map[string]any) []map[string]any {
	return func(value any, err map[string]any) []map[string]any {
		if err != nil {
			return []map[string]any{{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": err["code"], "message": dshErrorText(err)}}}
		}
		out := map[string]any{}
		if result != nil {
			out = result(value)
		}
		return []map[string]any{{"jsonrpc": "2.0", "id": id, "result": out}}
	}
}

func dshErrorText(err map[string]any) string {
	switch str(err["code"]) {
	case "session/writer-held":
		return "another program is using this session"
	case "session/migration-required":
		return "this session is in an older dsh format; open it in dsh once to convert it"
	}
	return dshFailure(err)
}

// Input takes a message from the manager (its lock is held, so nothing is
// told back from here on the same goroutine).
func (c *dshConn) Input(v any) error {
	msg, ok := v.(map[string]any)
	if !ok {
		return errors.New("unsupported message")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	id, p := msg["id"], obj(msg["params"])
	session := map[string]any{"sessionId": c.session}
	request := func(more map[string]any) map[string]any {
		r := map[string]any{"sessionId": c.session}
		for k, x := range more {
			r[k] = x
		}
		return map[string]any{"request": r}
	}
	switch str(msg["method"]) {
	case "":
		return c.reply(str(id), msg)
	case "initialize":
		if !c.ready || c.client == "" {
			c.init = id
			return nil
		}
		go c.out(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		return nil
	case "session/new":
		return c.call("session/create", map[string]any{"request": map[string]any{"cwd": p["cwd"]}}, c.opened(id))
	case "session/resume":
		// session/create would make another session of one with a turn.
		// Asking for its commands makes dsh load the one there is, so a
		// session that cannot be opened says so now, not with a message.
		return c.call("commands/list", map[string]any{"agentId": p["sessionId"]}, func(_ any, err map[string]any) []map[string]any {
			return c.opened(id)(p, err)
		})
	case "session/fork":
		from := map[string]any{"sessionId": p["sessionId"]}
		if p["atSeq"] != nil {
			from["atSeq"] = p["atSeq"]
		}
		return c.call("session/fork", map[string]any{"request": from}, c.opened(id))
	case "session/prompt":
		mode := "queue"
		if p["steer"] == true {
			mode = "steer"
		}
		return c.call("session/prompt", request(map[string]any{"requestId": id, "mode": mode, "content": p["prompt"]}), c.answer(id, nil))
	case "side/open":
		return c.call("session/fork", map[string]any{"request": map[string]any{"sessionId": c.session, "origin": "side"}}, c.sideOpened(id))
	case "side/prompt":
		return c.sidePrompt(id, p)
	case "side/cancel":
		return c.call("session/cancel", map[string]any{"request": map[string]any{"sessionId": p["sessionId"]}}, func(any, map[string]any) []map[string]any { return nil })
	case "side/close":
		side := str(p["sessionId"])
		delete(c.sides, side)
		_ = c.proc.Input(map[string]any{"cancel": "side:" + side})
		return c.call("session/cancel", map[string]any{"request": map[string]any{"sessionId": side}}, c.answer(id, nil))
	case "job/kill":
		return c.call("job/kill", request(map[string]any{"jobId": p["jobId"]}), c.answer(id, nil))
	case "subagent/stop":
		if child := str(p["sessionId"]); c.runs[child] {
			// A conversation of its own, which a scheduled task started.
			return c.call("session/cancel", map[string]any{"request": map[string]any{"sessionId": child}}, c.answer(id, nil))
		}
		return c.call("subagents/interruptByUser", map[string]any{"childSessionId": p["sessionId"]}, c.answer(id, nil))
	case "job/output":
		stream := "output:" + str(id)
		c.outputs[stream] = &dshJobOutput{id: id}
		return c.proc.Input(map[string]any{"id": stream, "open": "job/follow", "args": request(map[string]any{"jobId": p["jobId"]})})
	case "session/cancel":
		return c.call("session/cancel", request(nil), func(any, map[string]any) []map[string]any { return nil })
	case "session/command":
		return c.command(id, p, request)
	case "session/set_model":
		provider, model, _ := strings.Cut(str(p["model"]), "/")
		sel := map[string]any{"provider": provider, "model": model}
		if e := str(p["effort"]); e != "" {
			sel["reasoningEffort"] = e
		}
		return c.call("session/selectModel", request(sel), c.answer(id, nil))
	case "session/set_permissions":
		return c.call("permissionPresets/set", request(map[string]any{"preset": p["preset"]}), c.answer(id, nil))
	case "session/set_team":
		return c.call("agentTeams/setEnabled", map[string]any{"agentId": c.session, "enabled": p["enabled"]}, c.answer(id, nil))
	case "schedule/attach":
		if !c.schedules {
			return nil
		}
		c.readSchedules()
		return c.proc.Input(map[string]any{"attached": true})
	case "schedule/run", "schedule/edit":
		return c.call(str(msg["method"]), p, c.answer(id, nil))
	case "session/rename":
		return c.call("session/rename", request(map[string]any{"title": p["title"]}), c.answer(id, nil))
	case "models/catalog", "permissionPresets/catalog", "account/getState":
		return c.call(str(msg["method"]), map[string]any{}, c.answer(id, obj))
	case "account/getBalance":
		// What dsh tells DeepSeek of the asking page.
		client := map[string]any{"version": "0.3", "locale": "en", "timezoneOffsetSeconds": 0}
		return c.call("account/getBalance", map[string]any{"client": client}, c.answer(id, obj))
	case "commands/list":
		return c.call("commands/list", map[string]any{"agentId": c.session}, c.answer(id, func(v any) map[string]any { return map[string]any{"commands": v} }))
	case "skills/list":
		return c.call("skills/list", map[string]any{"request": session}, c.answer(id, obj))
	}
	return errors.New("unsupported request: " + str(msg["method"]))
}

// command runs a "/" line. dsh answers null to one it has no command for:
// with a prompt given, the line is sent to the model instead, where dsh reads
// "/name" as a skill to use.
func (c *dshConn) command(id any, p map[string]any, request func(map[string]any) map[string]any) error {
	args := map[string]any{"agentId": c.session, "line": p["line"], "submittedAttachments": []any{}}
	done := c.answer(id, func(v any) map[string]any { return obj(obj(v)["result"]) })
	return c.call("commands/execute", args, func(value any, err map[string]any) []map[string]any {
		if err != nil || value != nil || p["prompt"] == nil {
			return done(value, err)
		}
		sent := c.answer(id, func(any) map[string]any { return map[string]any{"prompted": true} })
		if e := c.call("session/prompt", request(map[string]any{"requestId": id, "mode": "queue", "content": p["prompt"]}), sent); e != nil {
			return sent(nil, map[string]any{"message": e.Error()})
		}
		return nil
	})
}

// opened follows the session a create or fork answered with; its first
// snapshot answers the manager.
func (c *dshConn) opened(id any) func(any, map[string]any) []map[string]any {
	return func(value any, err map[string]any) []map[string]any {
		if err != nil {
			return c.answer(id, nil)(nil, err)
		}
		c.session = str(obj(value)["sessionId"])
		c.view = newDshTranscript(c.session)
		c.init = id
		_ = c.proc.Input(map[string]any{"id": "control", "open": "session/control", "args": map[string]any{}})
		_ = c.follow("session", map[string]any{"kind": "session", "sessionId": c.session})
		_ = c.proc.Input(map[string]any{"id": "jobs", "open": "job/list", "args": map[string]any{"request": map[string]any{"sessionId": c.session}}})
		return nil
	}
}

func (c *dshConn) sideOpened(id any) func(any, map[string]any) []map[string]any {
	return c.answer(id, func(value any) map[string]any {
		side := str(obj(value)["sessionId"])
		c.sides[side] = &dshSide{view: newDshTranscript(side)}
		_ = c.follow("side:"+side, map[string]any{"kind": "session", "sessionId": side})
		return map[string]any{"sessionId": side}
	})
}

// sidePrompt asks in a side chat; the answer to it comes when dsh has
// finished. With steer, the text goes into the answer being given.
func (c *dshConn) sidePrompt(id any, p map[string]any) error {
	side := str(p["sessionId"])
	s := c.sides[side]
	if s == nil {
		return errors.New("the side chat is closed")
	}
	if s.lost {
		s.lost = false
		if err := c.follow("side:"+side, map[string]any{"kind": "session", "sessionId": side}); err != nil {
			return err
		}
	}
	mode := "queue"
	if p["steer"] == true {
		mode = "steer"
	} else {
		s.waiting = id
	}
	req := map[string]any{"sessionId": side, "requestId": id, "mode": mode, "content": p["prompt"]}
	return c.call("session/prompt", map[string]any{"request": req}, func(value any, err map[string]any) []map[string]any {
		if err == nil && mode == "queue" {
			return nil
		}
		if s.waiting == id {
			s.waiting = nil
		}
		return c.answer(id, nil)(value, err)
	})
}

// sideFollowed takes an item of a side chat's stream.
func (c *dshConn) sideFollowed(side string, item map[string]any) []map[string]any {
	s := c.sides[side]
	if s == nil {
		return nil
	}
	if str(item["type"]) == "assistant-stream" {
		return c.stream(s.view, obj(item["frame"]))
	}
	if str(item["type"]) != "event" {
		return nil
	}
	e := obj(item["event"])
	out := dshLive(s.view.show(e))
	for _, msg := range out {
		// The manager tells side chats apart by their session.
		obj(msg["params"])["sessionId"] = side
	}
	switch str(e["type"]) {
	case "turn/start":
		s.unseen = false
	case "tool/call":
		out = append(out, c.toolCalled(obj(e["data"]))...)
	case "tool/result":
		c.toolDone(obj(e["data"]))
	case "turn/end":
		clear(s.view.streamed)
		if s.unseen {
			// Of the answer before.
			s.unseen = false
		} else if id := s.waiting; id != nil {
			s.waiting = nil
			out = append(out, map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
		}
	}
	return out
}

// outputRead gathers what a command in the background has written so far;
// dsh would go on with what it writes next.
func (c *dshConn) outputRead(stream string, item map[string]any) []map[string]any {
	o := c.outputs[stream]
	if o == nil {
		return nil
	}
	done := false
	switch str(item["type"]) {
	case "opened":
		o.total = num(obj(obj(item["job"])["output"])["total"])
		done = num(item["from"]) >= o.total
	case "output":
		for _, chunk := range asList(item["chunks"]) {
			o.text.WriteString(str(obj(chunk)["text"]))
		}
		done = num(item["next"]) >= o.total
	case "status":
		done = true
	}
	if !done {
		return nil
	}
	delete(c.outputs, stream)
	_ = c.proc.Input(map[string]any{"cancel": stream})
	return []map[string]any{{"jsonrpc": "2.0", "id": o.id, "result": map[string]any{"text": o.text.String()}}}
}

// readSchedules asks for the scheduled tasks, again if they change meanwhile
// (c.mu held).
func (c *dshConn) readSchedules() {
	if c.reading {
		c.reread = true
		return
	}
	c.reading = c.call("schedule/catalog", map[string]any{}, func(value any, err map[string]any) []map[string]any {
		c.reading = false
		if c.reread {
			c.reread = false
			c.readSchedules()
			return nil
		}
		if err != nil {
			return nil
		}
		out := []map[string]any{{"method": "dsh/schedules", "params": map[string]any{"tasks": value}}}
		// A conversation a task started is known by the task's name.
		for _, raw := range asList(value) {
			e := obj(raw)
			if to := str(obj(e["lastDelivery"])["targetSessionId"]); c.runs[to] && c.children[to] != nil {
				named := dshChild(to, str(e["title"]), true)
				obj(named["params"])["name_only"] = true
				out = append(out, named)
			}
		}
		return out
	}) == nil
}

// ran follows the conversation a scheduled task goes to, unless it is this
// session.
func (c *dshConn) ran(session string) []map[string]any {
	if session == c.session {
		return nil
	}
	if c.children[session] == nil {
		c.children[session] = newDshTranscript(session)
		_ = c.follow("child:"+session, map[string]any{"kind": "session", "sessionId": session})
	}
	c.runs[session] = true
	// Whether it works is told by its own turns: dsh also names the last run's
	// conversation here, only to look at it, before it starts the next.
	run := dshChild(session, "", false)
	obj(run["params"])["run"] = true
	return []map[string]any{run}
}

func (c *dshConn) follow(id string, address map[string]any) error {
	return c.proc.Input(map[string]any{"id": id, "open": "session/follow", "args": map[string]any{"request": map[string]any{"address": address, "assistantStream": true, "maxMessages": 1}}})
}

// receive takes a frame from dsh. Frames come one at a time.
func (c *dshConn) receive(v map[string]any) {
	c.mu.Lock()
	out := c.frame(v)
	c.mu.Unlock()
	for _, msg := range out {
		c.out(msg)
	}
}

func (c *dshConn) frame(v map[string]any) []map[string]any {
	if v["type"] == "stderr" {
		return []map[string]any{v}
	}
	if v["ready"] == true {
		c.ready, c.schedules, c.changes = true, v["schedules"] == true, v["changes"] == true
		_ = c.proc.Input(map[string]any{"id": "events", "open": "$events", "args": map[string]any{}})
		return nil
	}
	if v["tasks"] == true {
		c.readSchedules()
		return nil
	}
	if run := str(v["run"]); run != "" {
		return c.ran(run)
	}
	id := str(v["id"])
	if then := c.calls[id]; then != nil {
		delete(c.calls, id)
		var failed map[string]any
		if v["error"] != nil {
			failed = obj(v["error"])
		}
		return then(v["value"], failed)
	}
	if v["end"] == true {
		if o := c.outputs[id]; o != nil {
			delete(c.outputs, id)
			if v["error"] == nil {
				return []map[string]any{{"jsonrpc": "2.0", "id": o.id, "result": map[string]any{"text": o.text.String()}}}
			}
			return c.answer(o.id, nil)(nil, obj(v["error"]))
		}
		// Nothing more is heard of a subagent or a side chat whose stream
		// ended: they must not look at work for good.
		if child := strings.TrimPrefix(id, "child:"); child != id && c.children[child] != nil {
			delete(c.children, child)
			return []map[string]any{dshChild(child, "", false)}
		}
		if s := c.sides[strings.TrimPrefix(id, "side:")]; s != nil && strings.HasPrefix(id, "side:") {
			waiting := s.waiting
			s.waiting, s.lost = nil, true
			if waiting != nil {
				// Nobody would see the rest of the answer.
				s.unseen = true
				_ = c.call("session/cancel", map[string]any{"request": map[string]any{"sessionId": strings.TrimPrefix(id, "side:")}}, func(any, map[string]any) []map[string]any { return nil })
				return c.answer(waiting, nil)(nil, map[string]any{"message": "dsh ended the answer"})
			}
		}
		if e := v["error"]; e != nil && id == "session" && c.init != nil {
			init := c.init
			c.init = nil
			return c.answer(init, nil)(nil, obj(e))
		} else if e != nil && (id == "session" || id == "events") {
			// Without its stream the session would look stuck.
			return []map[string]any{{"method": "dsh/lost", "params": map[string]any{"message": dshErrorText(obj(e))}}}
		}
		return nil
	}
	item := obj(v["item"])
	switch {
	case id == "events":
		return c.event(item)
	case id == "control":
		if str(item["type"]) != "projection" || str(item["sessionId"]) != c.session {
			return nil
		}
		values := map[string]any{}
		for _, raw := range asList(item["changes"]) {
			values[str(obj(raw)["key"])] = obj(raw)["val"]
		}
		return dshState(values)
	case id == "session":
		return c.followed(item)
	case id == "jobs":
		return []map[string]any{{"method": "dsh/jobs", "params": map[string]any{"jobs": item["jobs"]}}}
	case strings.HasPrefix(id, "output:"):
		return c.outputRead(id, item)
	case strings.HasPrefix(id, "child:"):
		return c.childFollowed(strings.TrimPrefix(id, "child:"), item)
	case strings.HasPrefix(id, "side:"):
		return c.sideFollowed(strings.TrimPrefix(id, "side:"), item)
	}
	return nil
}

// dshStateKeys are the projections the workbench shows.
var dshStateKeys = []string{"modelSelection", "permissions", "plan", "goal", "title", "contextPressure", "tokenUsage", "agentTeam"}

func dshState(values map[string]any) []map[string]any {
	kept := map[string]any{}
	for _, k := range dshStateKeys {
		if v, ok := values[k]; ok {
			kept[k] = v
		}
	}
	if len(kept) == 0 {
		return nil
	}
	return []map[string]any{{"method": "dsh/state", "params": map[string]any{"values": kept}}}
}

// dshLive is transcript rows as messages for the manager, which has shown the
// user's own already.
func dshLive(rows []dshShown) []map[string]any {
	var out []map[string]any
	for _, s := range rows {
		if str(obj(obj(s.data["params"])["update"])["sessionUpdate"]) == "user_message_chunk" {
			continue
		}
		if s.kind == "changes" {
			// Asked for, and told once they are there.
			continue
		}
		if s.kind == "notice" {
			out = append(out, map[string]any{"method": "dsh/notice", "params": s.data})
		} else {
			out = append(out, s.data)
		}
	}
	return out
}

// followed takes an item of the session's own stream.
func (c *dshConn) followed(item map[string]any) []map[string]any {
	switch str(item["type"]) {
	case "snapshot":
		if c.init == nil {
			return nil
		}
		id := c.init
		c.init = nil
		values := obj(obj(item["projections"])["values"])
		c.dir, c.host = str(values["workingDirectory"]), str(obj(values["workingDirectoryHost"])["id"])
		out := []map[string]any{{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": c.session, "values": values}}}
		state := dshState(values)
		for _, s := range state {
			obj(s["params"])["opened"] = true
		}
		return append(out, state...)
	case "assistant-stream":
		return c.stream(c.view, obj(item["frame"]))
	case "event":
		return c.happened(obj(item["event"]))
	}
	return nil
}

func (c *dshConn) stream(view *dshTranscript, f map[string]any) []map[string]any {
	id := str(f["attemptId"])
	at := c.attempts[id]
	switch str(f["type"]) {
	case "start":
		c.attempts[id] = &dshAttempt{turn: num(f["turn"]), step: num(f["step"])}
	case "end":
		delete(c.attempts, id)
		// An attempt that failed is not part of the session: dsh tries
		// the step again, and its history has no trace of the text.
		if at == nil || len(at.keys) == 0 || str(obj(f["outcome"])["eventType"]) == "assistant/message" {
			return nil
		}
		for _, key := range at.keys {
			delete(view.streamed, key)
		}
		return []map[string]any{view.update(map[string]any{"sessionUpdate": "reply_dropped", "itemIds": at.keys, "text": at.text})}
	case "chunk":
		chunk := obj(f["chunk"])
		kind := map[string]string{"text-delta": "agent_message_chunk", "reasoning-delta": "agent_thought_chunk"}[str(chunk["type"])]
		text := str(chunk["text"])
		if at == nil || kind == "" || text == "" {
			return nil
		}
		key := dshBlockKey(view.session, at.turn, at.step, int(num(chunk["index"])))
		view.streamed[key] = true
		if !slices.Contains(at.keys, key) {
			at.keys = append(at.keys, key)
		}
		if kind == "agent_message_chunk" {
			at.text += text
		}
		return []map[string]any{view.update(map[string]any{"sessionUpdate": kind, "itemId": key, "content": map[string]any{"type": "text", "text": text}})}
	}
	return nil
}

// happened takes one event of the session.
func (c *dshConn) happened(e map[string]any) []map[string]any {
	d := obj(e["data"])
	var before, after []map[string]any
	switch str(e["type"]) {
	case "workspace-root/change":
		c.dir, c.host = str(d["cwd"]), str(obj(d["host"])["id"])
	case "turn/start":
		c.usage = nil
		before = append(before, map[string]any{"method": "dsh/turn", "params": map[string]any{"state": "started"}})
	case "turn/end":
		reason := obj(d["reason"])
		params := map[string]any{"state": "ended", "reason": reason["kind"], "usage": dshUsage(c.usage)}
		if reason["kind"] == "error" {
			params["error"] = dshFailure(reason["error"])
		}
		c.usage = nil
		clear(c.view.streamed)
		after = append(after, map[string]any{"method": "dsh/turn", "params": params})
	case "assistant/message":
		if c.usage == nil {
			c.usage = map[string]float64{}
		}
		for k, n := range obj(d["usage"]) {
			c.usage[k] += num(n)
		}
	case "tool/call":
		after = append(after, c.toolCalled(d)...)
	case "tool/result":
		c.toolDone(d)
	case "workspace/changes":
		c.changed(e)
	case "subagent/catalog":
		if child := str(d["childId"]); child != "" && c.children[child] == nil {
			c.children[child] = newDshTranscript(child)
			_ = c.follow("child:"+child, map[string]any{"kind": "subagent", "parentSessionId": c.session, "childSessionId": child, "mode": d["mode"]})
			name := str(d["label"])
			if name == "" {
				name = str(d["name"])
			}
			after = append(after, dshChild(child, name, true))
		}
	}
	return append(append(before, dshLive(c.view.show(e))...), after...)
}

// toolCalled remembers a call's arguments and lets an approval waiting for
// them go on.
func (c *dshConn) toolCalled(d map[string]any) []map[string]any {
	id := str(d["callId"])
	c.tools[id] = dshCall{str(d["name"]), dshArguments(d["arguments"])}
	for key, a := range c.asks {
		if a.held != nil && a.call == id {
			return c.release(key)
		}
	}
	return nil
}

func (c *dshConn) toolDone(d map[string]any) {
	delete(c.tools, str(obj(d["message"])["toolCallId"]))
}

// dshChild says whether a subagent is at work.
func dshChild(child, name string, busy bool) map[string]any {
	return map[string]any{"method": "dsh/child", "params": map[string]any{"id": child, "name": name, "busy": busy}}
}

func dshUsage(u map[string]float64) map[string]any {
	if u == nil {
		return nil
	}
	// inputTokens leaves out what the cache served.
	return map[string]any{"inputTokens": u["inputTokens"], "outputTokens": u["outputTokens"], "cachedReadTokens": u["cacheReadTokens"], "cachedWriteTokens": u["cacheWriteTokens"]}
}

// childFollowed shows a subagent's tool calls as lines under the row that
// started it. Its replies stay in its own session.
func (c *dshConn) childFollowed(child string, item map[string]any) []map[string]any {
	view := c.children[child]
	if view == nil {
		return nil
	}
	var events []any
	switch str(item["type"]) {
	case "snapshot":
		events = asList(item["records"])
	case "event":
		events = []any{item}
	}
	var out []map[string]any
	for _, raw := range events {
		e := obj(obj(raw)["event"])
		var after []map[string]any
		switch str(e["type"]) {
		case "tool/call":
			after = c.toolCalled(obj(e["data"]))
		case "tool/result":
			c.toolDone(obj(e["data"]))
		case "turn/start":
			after = append(after, dshChild(child, "", true))
		case "turn/end":
			ended := dshChild(child, "", false)
			obj(ended["params"])["reason"] = obj(obj(e["data"])["reason"])["kind"]
			after = append(after, ended)
		}
		for _, s := range view.show(e) {
			if u := dshChildLine(s, c.view.starts[child]); u != nil {
				out = append(out, u)
			}
		}
		out = append(out, after...)
	}
	return out
}

// dshChildLine is a subagent's row as a line under its call, nil for rows
// that have no line.
func dshChildLine(s dshShown, call string) map[string]any {
	u := obj(obj(s.data["params"])["update"])
	if s.kind != "native" || call == "" || !strings.HasPrefix(str(u["sessionUpdate"]), "tool_call") {
		return nil
	}
	line := map[string]any{"parentToolCallId": call}
	for _, k := range []string{"sessionUpdate", "toolCallId", "name", "title", "status", "exitCode"} {
		if u[k] != nil {
			line[k] = u[k]
		}
	}
	if args := u["args"]; args != nil {
		line["args"] = slimValue(args, 0)
	}
	return map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": obj(s.data["params"])["sessionId"], "update": line}}
}

// event takes an item of dsh's client events: what it asks the user.
func (c *dshConn) event(item map[string]any) []map[string]any {
	switch str(item["type"]) {
	case "ready":
		c.client = str(item["clientId"])
		if c.init != nil && c.session == "" {
			id := c.init
			c.init = nil
			return []map[string]any{{"jsonrpc": "2.0", "id": id, "result": map[string]any{}}}
		}
	case "waterfall":
		return c.asked(item)
	case "cancel":
		key := "ask:" + str(item["eventId"])
		if a, ok := c.asks[key]; ok {
			delete(c.asks, key)
			return []map[string]any{{"method": "dsh/resolved", "params": map[string]any{"id": key, "sessionId": a.agent}}}
		}
	}
	return nil
}

func (c *dshConn) asked(item map[string]any) []map[string]any {
	req, agent := obj(item["request"]), str(item["agentId"])
	event := str(item["eventId"])
	key := "ask:" + event
	ask := func(a dshAsk, method string, params map[string]any) map[string]any {
		a.event, a.agent = event, agent
		c.asks[key] = a
		params["sessionId"] = agent
		return map[string]any{"jsonrpc": "2.0", "id": key, "method": method, "params": params}
	}
	switch str(item["event"]) {
	case "approval/request":
		call := str(req["callId"])
		reason := str(obj(req["displayReason"])["en"])
		if reason == "" {
			reason = str(req["reason"])
		}
		msg := ask(dshAsk{kind: "approval", call: call}, "session/request_permission", map[string]any{
			"reason":   reason,
			"toolCall": map[string]any{"toolCallId": call, "name": req["toolName"], "title": req["toolName"]},
			"options": []any{
				map[string]any{"optionId": "allowed-once", "kind": "allow_once", "name": "Allow once"},
				map[string]any{"optionId": "rejected", "kind": "reject_once", "name": "Reject"},
			},
		})
		a := c.asks[key]
		a.held = msg
		c.asks[key] = a
		if _, known := c.tools[call]; known || call == "" {
			return c.release(key)
		}
		time.AfterFunc(dshAskWait, func() {
			c.mu.Lock()
			out := c.release(key)
			c.mu.Unlock()
			for _, m := range out {
				c.out(m)
			}
		})
		return nil
	case "user-questions/request":
		questions := asList(req["questions"])
		if len(questions) == 1 {
			q := obj(questions[0])
			if in := obj(q["intent"]); str(in["kind"]) == "plan-review" {
				return []map[string]any{ask(dshAsk{kind: "plan", questions: questions}, "dsh/plan", map[string]any{"plan": q["detail"]})}
			}
		}
		return []map[string]any{ask(dshAsk{kind: "questions", questions: questions}, "dsh/questions", map[string]any{"questions": questions})}
	}
	return nil
}

// release sends an approval that was held back, with what is known of its
// tool call.
func (c *dshConn) release(key string) []map[string]any {
	a, ok := c.asks[key]
	if !ok || a.held == nil {
		return nil
	}
	msg := a.held
	a.held = nil
	c.asks[key] = a
	if t, ok := c.tools[a.call]; ok {
		tc := obj(obj(msg["params"])["toolCall"])
		tc["name"], tc["title"], tc["rawInput"], tc["kind"] = dshToolName(t.name), t.name, t.args, dshToolKind(t.name)
	}
	if a.agent == c.session && c.host == "" && c.dir != "" {
		obj(msg["params"])["cwd"] = c.dir
	}
	return []map[string]any{msg}
}

func dshToolKind(name string) string {
	switch dshToolName(name) {
	case "Shell":
		return "execute"
	case "Edit", "Write":
		return "edit"
	case "Read":
		return "read"
	}
	return ""
}

// reply answers a request of dsh's with the manager's response to it.
func (c *dshConn) reply(key string, msg map[string]any) error {
	a, ok := c.asks[key]
	if !ok {
		return errors.New("the request is no longer waiting")
	}
	result := obj(msg["result"])
	var value any
	switch a.kind {
	case "approval":
		value = "cancelled"
		if o := str(obj(result["outcome"])["optionId"]); o != "" {
			value = o
		}
	default:
		value = map[string]any{"answers": result["answers"]}
	}
	outcome := map[string]any{"kind": "result", "value": value}
	if err := c.call("$events/result", map[string]any{"clientId": c.client, "eventId": a.event, "outcome": outcome}, func(any, map[string]any) []map[string]any { return nil }); err != nil {
		return err
	}
	delete(c.asks, key)
	return nil
}

// dshDecode reads a frame's JSON, for tests and recorded frames.
func dshDecode(b []byte) (map[string]any, error) {
	var v map[string]any
	err := json.Unmarshal(b, &v)
	return v, err
}
