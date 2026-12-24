package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Antigravity CLI (agy) engine protocol over ACP (Agent Client Protocol,
// JSON-RPC 2.0 on stdio via `agy acp --disable-telemetry`).

func agyInitializeRequest() map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      "init",
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": 1,
			// With form elicitation, agy asks its questions (ask_question,
			// teamwork interviews) as elicitation/create instead of as text.
			"clientCapabilities": map[string]any{"elicitation": map[string]any{"form": map[string]any{}}},
			"clientInfo":         map[string]any{"name": "magi_dock", "version": Version},
		},
	}
}

// agyPromptBlocks encodes a user turn for ACP session/prompt.
func agyPromptBlocks(text string, pics []pasted) []any {
	blocks := []any{}
	for _, p := range pics {
		blocks = append(blocks, map[string]any{
			"type":     "image",
			"data":     p.Base64,
			"mimeType": p.Mime,
		})
	}
	if strings.TrimSpace(text) != "" || len(pics) == 0 {
		blocks = append(blocks, map[string]any{
			"type": "text",
			"text": text,
		})
	}
	return blocks
}

// agyPermissionOptions splits an ACP mode id into the workbench's Mode and
// Permissions settings.
func agyPermissionOptions(modeID string) (string, string) {
	switch modeID {
	case "plan":
		return "plan", "manual"
	case "accept-edits", "acceptEdits":
		return "default", "accept-edits"
	case "auto":
		return "default", "auto"
	case "", "default", "manual":
		return "default", "manual"
	}
	return "default", modeID
}

// agyAllowsItself names why the workbench answers a permission request
// itself, "" when the user does (m.mu held). Full access, which agy's ACP
// has no mode for (it runs in auto mode), allows every plain tool request
// (agyPlainPermission), in Plan too; agy's questions always wait.
// ACP has one mode, so Plan replaces the chosen permissions, and agy's plan
// mode asks before every command, even "ls": with Auto chosen, every plain
// request but a file change is allowed, as in auto mode.
func (m *Manager) agyAllowsItself(r *runtime, request map[string]any) string {
	if !agyPlainPermission(request) {
		return ""
	}
	o := m.options(r.session.ID)
	if o.Permissions == agyFullAccess {
		return AgyFullAccessRule
	}
	if o.Mode != "plan" || o.Permissions != "auto" {
		return ""
	}
	switch str(obj(obj(request["params"])["toolCall"])["kind"]) {
	case "edit", "delete", "move":
		return ""
	}
	return AgyPlanAutoRule
}

// agyPlainPermission: a session/request_permission offering only allow and
// reject (at least one allow), the only kind the workbench answers by itself.
// Anything else (agy's questions, a choice among other options) waits for
// the user, whatever the session's permissions.
func agyPlainPermission(request map[string]any) bool {
	if str(request["method"]) != "session/request_permission" {
		return false
	}
	allow := false
	for _, raw := range asList(obj(request["params"])["options"]) {
		switch str(obj(raw)["kind"]) {
		case "allow_once", "allow_always":
			allow = true
		case "reject_once", "reject_always":
		default:
			return false
		}
	}
	return allow
}

// agyUnanswered counts the fields of agy's questions (elicitation/create) an
// accept leaves empty. agy reads a missing one as "User Skipped" and goes
// on, so the workbench sends only a form with every question answered,
// by an option or by the question's free-form qN_other.
func agyUnanswered(request, answers map[string]any) int {
	props := obj(obj(obj(request["params"])["requestedSchema"])["properties"])
	filled := func(v any) bool {
		switch x := v.(type) {
		case nil:
			return false
		case string:
			return strings.TrimSpace(x) != ""
		case []any:
			return len(x) > 0
		}
		return true
	}
	n := 0
	for name := range props {
		if base, ok := strings.CutSuffix(name, "_other"); ok && props[base] != nil {
			continue
		}
		if !filled(answers[name]) && !filled(answers[name+"_other"]) {
			n++
		}
	}
	return n
}

// agyAllowWaiting allows the permission requests waiting for the user when
// the session is switched to Full access (m.mu held); agy's questions still
// wait.
func (m *Manager) agyAllowWaiting(r *runtime) {
	for key, v := range r.pending {
		req, _ := v.(map[string]any)
		if req == nil || !agyPlainPermission(req) {
			continue
		}
		if m.replyLocked(r, key, "allow", "", nil, nil, "") == nil {
			d := describeAgyRequest(req)
			m.store.logApproval(ApprovalLog{Session: r.session.ID, Agent: "agy", Rule: AgyFullAccessRule, Kind: "tool", Tool: d.tool, Detail: requestSummary(d), Cwd: r.session.Cwd})
		}
	}
}

// agyShowFullAccess: agy reports Full access as its auto mode (or plan),
// which the session shows as Full access while chosen (m.mu held).
func (m *Manager) agyShowFullAccess(r *runtime) {
	if (r.effective.Permissions == "auto" || r.effective.Mode == "plan") && m.options(r.session.ID).Permissions == agyFullAccess {
		r.effective.Permissions = agyFullAccess
	}
}

// agyPermissionChoices are the permissions an agy session offers: the
// workbench's list, not agy's, so capabilities kept from an older build get
// the current one (readMetadata).
func agyPermissionChoices() []any {
	var out []any
	for _, p := range []struct{ id, name string }{
		{"manual", "Ask"},
		{"accept-edits", "Accept edits"},
		{"auto", "Auto"},
		{agyFullAccess, "Full access"},
	} {
		out = append(out, map[string]any{"id": p.id, "name": p.name})
	}
	return out
}

// agyFullAccess is the workbench's permission choice that allows every agy
// request (agyAllowsItself).
const agyFullAccess = "full-access"

// agyModeID maps workbench Mode and Permissions to an ACP mode id.
func agyModeID(o Options) string {
	if o.Mode == "plan" {
		return "plan"
	}
	switch o.Permissions {
	case "accept-edits", "acceptEdits":
		return "accept-edits"
	case "auto", agyFullAccess:
		return "auto"
	case "manual", "default":
		return "default"
	case "":
		if o.Mode == "default" {
			return "default"
		}
		return ""
	}
	return o.Permissions
}

// agySplitModelEffort separates an agy model id like "gemini-4-neon-high"
// into its base model ("gemini-4-neon") and effort ("high"), if it carries a
// known effort suffix.
func agySplitModelEffort(modelID string) (model, effort string) {
	for _, suffix := range []string{"-xhigh", "-high", "-medium", "-low", "-max"} {
		if strings.HasSuffix(modelID, suffix) {
			return strings.TrimSuffix(modelID, suffix), strings.TrimPrefix(suffix, "-")
		}
	}
	return modelID, ""
}

// agySessionOptions reads effective model, effort, mode and permissions from
// an ACP session/new, session/resume or session/fork result.
func agySessionOptions(result map[string]any) Options {
	var o Options
	if m := obj(result["models"]); str(m["currentModelId"]) != "" {
		o.Model, o.Effort = agySplitModelEffort(str(m["currentModelId"]))
	}
	if m := obj(result["modes"]); str(m["currentModeId"]) != "" {
		o.Mode, o.Permissions = agyPermissionOptions(str(m["currentModeId"]))
	}
	o = agyConfigOptionsApply(o, asList(result["configOptions"]))
	if o.Mode == "" {
		o.Mode = "default"
	}
	return o
}

func agyConfigOptionsApply(o Options, opts []any) Options {
	for _, raw := range opts {
		c := obj(raw)
		id := str(c["id"])
		cat := str(c["category"])
		val := str(c["currentValue"])
		if val == "" {
			continue
		}
		switch {
		case id == "model" || cat == "model":
			o.Model = val
		case id == "thought_level" || cat == "thought_level":
			o.Effort = val
		case id == "mode" || cat == "mode":
			o.Mode, o.Permissions = agyPermissionOptions(val)
		}
	}
	return o
}

// agySettingsDefaults reads effective defaults from ~/.gemini/antigravity-cli/settings.json.
func agySettingsDefaults(home, cwd string) Options {
	var model, effort, mode string
	for _, path := range []string{
		filepath.Join(home, "settings.json"),
		filepath.Join(cwd, ".gemini", "settings.json"),
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var v map[string]any
		if json.Unmarshal(b, &v) != nil {
			continue
		}
		if s := str(v["model"]); s != "" {
			model = s
		}
		if s := str(v["effort"]); s != "" {
			effort = s
		} else if s := str(v["reasoningEffort"]); s != "" {
			effort = s
		}
		if s := str(v["mode"]); s != "" {
			mode = s
		} else if s := str(v["permissionMode"]); s != "" {
			mode = s
		}
	}
	if model != "" && effort == "" {
		m, e := agySplitModelEffort(model)
		if e != "" {
			model, effort = m, e
		}
	}
	o := Options{Model: model, Effort: effort}
	o.Mode, o.Permissions = agyPermissionOptions(mode)
	return o
}

// agyPermissionReply builds the ACP JSON-RPC response for session/request_permission.
func agyPermissionReply(request map[string]any, decision string) (map[string]any, error) {
	if decision == "cancel" {
		return map[string]any{
			"jsonrpc": "2.0",
			"id":      request["id"],
			"result":  map[string]any{"outcome": map[string]any{"outcome": "cancelled"}},
		}, nil
	}
	options := asList(obj(request["params"])["options"])
	pick := func(kinds ...string) string {
		for _, want := range kinds {
			for _, raw := range options {
				o := obj(raw)
				if str(o["kind"]) == want && str(o["optionId"]) != "" {
					return str(o["optionId"])
				}
			}
		}
		return ""
	}
	// Only an option agy offered: an id it doesn't know could be read as
	// another choice.
	var optionID string
	switch decision {
	case "allow":
		optionID = pick("allow_once", "allow_always")
	case "allowAlways":
		optionID = pick("allow_always", "allow_once")
	case "deny":
		optionID = pick("reject_once", "reject_always")
	default:
		return nil, errors.New("decision must be allow, allowAlways, deny or cancel")
	}
	if optionID == "" {
		if decision == "deny" {
			return agyPermissionReply(request, "cancel")
		}
		return nil, errors.New("the agent offered no option to allow this; deny or cancel it")
	}
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      request["id"],
		"result": map[string]any{
			"outcome": map[string]any{
				"outcome":  "selected",
				"optionId": optionID,
			},
		},
	}, nil
}

// agyRejectClosedFork returns true when an ACP notification or server request
// belongs to a side-chat fork session this runtime already closed. Other
// non-main sessionIds (such as subagent or workflow agent permission prompts
// forwarded by agy acp) are not filtered so they still reach the approval card.
func agyRejectClosedFork(r *runtime, v map[string]any) bool {
	if len(r.closedForks) == 0 {
		return false
	}
	sid := str(obj(v["params"])["sessionId"])
	if sid == "" || !r.closedForks[sid] {
		return false
	}
	method := str(v["method"])
	if v["id"] != nil && method != "" {
		if method == "session/request_permission" {
			_ = r.proc.Input(map[string]any{
				"jsonrpc": "2.0",
				"id":      v["id"],
				"result":  map[string]any{"outcome": map[string]any{"outcome": "cancelled"}},
			})
		} else if method == "elicitation/create" {
			_ = r.proc.Input(map[string]any{"jsonrpc": "2.0", "id": v["id"], "result": map[string]any{"action": "cancel"}})
		} else {
			_ = r.proc.Input(map[string]any{
				"jsonrpc": "2.0",
				"id":      v["id"],
				"error":   map[string]any{"code": -32601, "message": "Session closed"},
			})
		}
	}
	return true
}

// agyReceive handles one message from an `agy acp` engine (m.mu held).
func (m *Manager) agyReceive(r *runtime, v map[string]any) {
	id := str(v["id"])
	method := str(v["method"])
	params := obj(v["params"])

	// Response to our own lifecycle requests (init, session, turn:*).
	if id != "" && method == "" {
		switch {
		case id == "init":
			if v["error"] != nil {
				m.emit(r.session.ID, "error", v["error"])
				m.status(r, "error")
				return
			}
			reqMethod := "session/new"
			reqParams := map[string]any{"cwd": r.session.Cwd, "mcpServers": []any{}}
			if r.session.NativeID != "" {
				reqMethod = "session/resume"
				reqParams["sessionId"] = r.session.NativeID
			} else if r.fork != nil {
				reqMethod = "session/fork"
				reqParams["sessionId"] = r.fork.From
				if r.fork.At != "" {
					reqParams["_meta"] = map[string]any{"jetbrains": map[string]any{"air": map[string]any{"fork": map[string]any{"messageId": r.fork.At}}}}
				}
			}
			_ = r.proc.Input(map[string]any{"jsonrpc": "2.0", "id": "session", "method": reqMethod, "params": reqParams})
			return
		case id == "session":
			if v["error"] != nil {
				m.emit(r.session.ID, "error", v["error"])
				m.status(r, "error")
				return
			}
			res := obj(v["result"])
			sid := str(res["sessionId"])
			if sid == "" {
				sid = r.session.NativeID
			}
			if sid == "" {
				m.emit(r.session.ID, "error", map[string]any{"message": "missing native session ID"})
				m.status(r, "error")
				return
			}
			r.effective = agySessionOptions(res)
			m.agyShowFullAccess(r)
			// A new agy process (a start, or a wake from sleep) has only
			// what it reports: options applied to the last one are sent
			// again where they differ (agySyncOptions).
			r.applied = r.effective
			oldID := r.session.ID
			r.session.NativeID = sid
			r.session.ID = nativeKey(r.session.Agent, sid)
			if oldID != r.session.ID {
				m.moveSessionRows(oldID, r.session.ID)
			}
			m.forked(r, oldID)
			if r.session.Updated == "" {
				r.session.Updated = time.Now().UTC().Format(time.RFC3339)
			}
			r.ready = true
			if p, ok := r.proc.(interface{ MarkReady() }); ok {
				p.MarkReady()
			}
			m.status(r, "idle")
			chosen := m.options(r.session.ID)
			if chosen != (Options{}) {
				go m.agySyncOptions(r.session.ID, r.session.NativeID)
			}
			return
		case strings.HasPrefix(id, "turn:"):
			if !m.agyPromptSettled(r, id, v) {
				return
			}
			r.agyPrompts, r.agySteers = nil, nil
			r.agyDeltaChan = ""
			m.flushDelta(r)
			failed := false
			if v["error"] != nil {
				failed = true
				if !r.interrupted {
					m.emit(r.session.ID, "error", v["error"])
				}
			} else {
				res := obj(v["result"])
				stopReason := str(res["stopReason"])
				if stopReason == "cancelled" || stopReason == "error" || stopReason == "refusal" {
					failed = true
				}
				m.recordAgyTurnUsageLocked(r, obj(res["usage"]))
			}
			m.agyGoalTurnEnded(r, obj(obj(v["result"])["usage"]))
			agyPlanTurnEnded(r, failed)
			r.turn = false
			// The prompt's own requests end with it; a teamwork subagent's
			// (another ACP session) still waits for an answer.
			for key, req := range r.pending {
				if sid := str(obj(obj(req)["params"])["sessionId"]); sid == "" || sid == r.session.NativeID {
					delete(r.pending, key)
				}
			}
			r.phase = ""
			r.detail, r.detailKind = "", ""
			if !r.began.IsZero() {
				out, _ := r.usage["output_tokens"].(float64)
				if out == 0 {
					out = r.turnOut
				}
				if out > 0 {
					r.average = out / time.Since(r.began).Seconds()
				}
			}
			m.saveAgyTelemetryLocked(r)
			m.status(r, restingStatus(r))
			m.turnEnded(r, failed)
			return
		}
		if v["error"] != nil {
			m.emit(r.session.ID, "error", v["error"])
		}
		return
	}

	// Agent-to-client requests (approvals and questions).
	if v["id"] != nil && method != "" {
		if rule := m.agyAllowsItself(r, v); method == "session/request_permission" && rule != "" {
			if rep, err := agyPermissionReply(v, "allow"); err == nil {
				if r.proc.Input(rep) == nil {
					d := describeAgyRequest(v)
					m.store.logApproval(ApprovalLog{Session: r.session.ID, Agent: "agy", Rule: rule, Kind: "tool", Tool: d.tool, Detail: requestSummary(d), Cwd: r.session.Cwd})
				}
				return
			}
		}
		if method == "session/request_permission" || method == "elicitation/create" {
			key := fmt.Sprint(v["id"])
			r.pending[key] = v
			m.emit(r.session.ID, "approval", m.approvalData(r, key, v))
			m.status(r, "waiting")
			return
		}
		// Decline unknown client-capability requests cleanly so ACP never stalls.
		_ = r.proc.Input(map[string]any{
			"jsonrpc": "2.0",
			"id":      v["id"],
			"error":   map[string]any{"code": -32601, "message": "Method not supported by Magi Dock: " + method},
		})
		return
	}

	// Server notifications (`session/update`).
	if method == "session/update" {
		update := obj(params["update"])
		switch str(update["sessionUpdate"]) {
		case "tool_call", "tool_call_update":
			if r.turn && agyPlanHandback(update) {
				r.agyPlanHandedBack = true
			}
		case "agent_message_chunk":
			if r.turn {
				if txt := str(obj(update["content"])["text"]); txt != "" {
					r.reply += txt
				}
			}
		case "session_info_update":
			if sid := str(params["sessionId"]); sid == "" || r.session.NativeID == "" || sid == r.session.NativeID {
				if title := str(update["title"]); title != "" {
					m.renamed(r, title)
				}
			}
		case "config_option_update":
			r.effective = agyConfigOptionsApply(r.effective, asList(update["configOptions"]))
			m.agyShowFullAccess(r)
		case "current_mode_update":
			if mode := str(update["currentModeId"]); mode != "" {
				r.effective.Mode, r.effective.Permissions = agyPermissionOptions(mode)
				m.agyShowFullAccess(r)
			}
		case "usage_update":
			used, _ := update["used"].(float64)
			size, _ := update["size"].(float64)
			if used > 0 || size > 0 {
				ctx := map[string]any{"used": used, "estimated": false}
				if size > 0 {
					ctx["window"] = size
					if r.effective.Model != "" {
						m.store.setting("context-window:"+r.effective.Model, size)
					}
				}
				r.context = ctx
			}
			if !r.turn {
				r.agyDeltaChan = ""
				m.flushDelta(r)
				m.saveAgyTelemetryLocked(r)
			}
		case "available_commands_update":
			cmds := asList(update["availableCommands"])
			if len(cmds) > 0 {
				m.store.cacheSet(m.agyCommandsKey(r.session.Cwd), cmds)
				// The latest list from any project, for projects agy has not run in yet.
				m.store.cacheSet(m.agyCommandsKey(""), cmds)
			}
		}
		if !r.turn && len(r.pending) == 0 && r.session.Status == "waiting" {
			m.status(r, "idle")
		}
	}
}

// agyCommandsKey caches agy's slash commands per project; cwd "" is the
// latest list from any project.
func (m *Manager) agyCommandsKey(cwd string) string {
	if cwd == "" {
		cwd = "*"
	}
	return "agy-commands:" + m.cacheKey("agy") + ":" + cwd
}

// agyDeltaItem assigns a per-segment item id ("delta:agy:<n>") to Antigravity
// streaming deltas so channel transitions (thinking -> reply -> thinking) and
// interleaved tool calls create separate blocks in chronological order while
// preserving the "delta:" key prefix expected by history reconciliation.
func agyDeltaItem(r *runtime, d delta) delta {
	if r == nil || r.session.Agent != "agy" || d.Item != "" {
		return d
	}
	if r.agyDeltaChan != d.Channel {
		r.agyDeltaSeg++
		r.agyDeltaChan = d.Channel
	}
	d.Item = fmt.Sprintf("delta:agy:%d", r.agyDeltaSeg)
	return d
}

// recordAgyTurnUsageLocked records token counts returned by ACP session/prompt
// using the same keys as Claude/native agy usage scans (m.mu held).
func (m *Manager) recordAgyTurnUsageLocked(r *runtime, u map[string]any) {
	if len(u) == 0 {
		return
	}
	in := num(u["inputTokens"])
	out := num(u["outputTokens"])
	cacheRead := num(u["cachedReadTokens"])
	cacheWrite := num(u["cachedWriteTokens"])
	thought := num(u["thoughtTokens"])
	if in == 0 && out == 0 && cacheRead == 0 && cacheWrite == 0 && thought == 0 {
		return
	}
	turnUsage := map[string]any{
		"input_tokens":            in,
		"output_tokens":           out,
		"cache_read_input_tokens": cacheRead,
	}
	if cacheWrite > 0 {
		turnUsage["cache_creation_input_tokens"] = cacheWrite
	}
	if thought > 0 {
		turnUsage["thought_tokens"] = thought
	}
	r.usage = turnUsage
	if r.total == nil {
		r.total = map[string]any{}
		var saved Telemetry
		m.store.readSetting("telemetry:"+r.session.ID, &saved)
		for k, val := range saved.Total {
			r.total[k] = val
		}
	}
	add := func(k string, n float64) {
		if n == 0 {
			return
		}
		old, _ := r.total[k].(float64)
		r.total[k] = old + n
	}
	add("input_tokens", in)
	add("output_tokens", out)
	add("cache_read_input_tokens", cacheRead)
	add("cache_creation_input_tokens", cacheWrite)
	add("thought_tokens", thought)
	if r.context == nil {
		if used := in + cacheRead + cacheWrite; used > 0 {
			r.context = map[string]any{"used": used, "estimated": false}
		}
	}
}

func (m *Manager) saveAgyTelemetryLocked(r *runtime) {
	var saved Telemetry
	m.store.readSetting("telemetry:"+r.session.ID, &saved)
	ctx := r.context
	if ctx == nil {
		ctx = saved.Context
	}
	total := r.total
	last := r.usage
	updated := saved.Updated
	if total != nil {
		updated = time.Now().UTC().Format(time.RFC3339)
	} else {
		total = saved.Total
		if last == nil {
			last = saved.Last
		}
	}
	m.store.setting("telemetry:"+r.session.ID, Telemetry{
		Total:     total,
		Last:      last,
		Context:   ctx,
		Effective: r.effective,
		Average:   r.average,
		Updated:   updated,
		Scope:     "Native CLI session totals",
	})
}

// agySyncOptions applies the session's chosen model, effort and mode to a
// running ACP engine. Runs one at a time per session (r.syncMu).
func (m *Manager) agySyncOptions(id, native string) {
	m.mu.Lock()
	r := m.find(id)
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	_ = m.agyApplyOptions(id, native)
}

func (m *Manager) agyApplyOptions(id, native string) error {
	m.mu.Lock()
	r := m.find(id)
	if r == nil || r.proc == nil || !r.ready {
		m.mu.Unlock()
		return nil
	}
	o := m.options(r.session.ID)
	prev := r.applied
	if native == "" {
		native = r.session.NativeID
	}
	m.mu.Unlock()
	if native == "" {
		return nil
	}
	if o.Model != "" && o.Model != prev.Model {
		res, err := m.rpc(id, "session/set_config_option", map[string]any{
			"sessionId": native,
			"configId":  "model",
			"value":     o.Model,
		})
		if err != nil {
			// Fall back to session/set_model if the server expects a full modelId.
			if _, err2 := m.rpc(id, "session/set_model", map[string]any{
				"sessionId": native,
				"modelId":   o.Model,
			}); err2 != nil {
				return err
			}
		} else if opts := asList(res["configOptions"]); len(opts) > 0 {
			m.mu.Lock()
			r.effective = agyConfigOptionsApply(r.effective, opts)
			m.mu.Unlock()
		}
	}
	if o.Effort != "" && o.Effort != prev.Effort {
		res, err := m.rpc(id, "session/set_config_option", map[string]any{
			"sessionId": native,
			"configId":  "thought_level",
			"value":     o.Effort,
		})
		if err != nil {
			return err
		}
		if opts := asList(res["configOptions"]); len(opts) > 0 {
			m.mu.Lock()
			r.effective = agyConfigOptionsApply(r.effective, opts)
			m.mu.Unlock()
		}
	}
	if modeID := agyModeID(o); modeID != "" && modeID != agyModeID(prev) {
		if _, err := m.rpc(id, "session/set_mode", map[string]any{
			"sessionId": native,
			"modeId":    modeID,
		}); err != nil {
			return err
		}
	}
	m.mu.Lock()
	r.applied = o
	if modeID := agyModeID(o); modeID != "" {
		r.effective.Mode, r.effective.Permissions = agyPermissionOptions(modeID)
	}
	r.effective = mergeOptions(r.effective, o)
	m.mu.Unlock()
	return nil
}

// agySideNativeIDs returns native conversation IDs currently held by active
// agy side chats so the main sidebar hides them while they live.
func (m *Manager) agySideNativeIDs() map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := map[string]bool{}
	for _, sc := range m.sides {
		if sc.Agent != "agy" || sc.Status == "closed" {
			continue
		}
		if sc.native != "" {
			out[sc.native] = true
		}
		for id, active := range sc.threads {
			if active && id != "" {
				out[id] = true
			}
		}
	}
	return out
}
