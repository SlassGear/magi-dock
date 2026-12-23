package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// M1: experimental DeepSeek Harness support over its standard ACP profile.
// The real protocol contract is captured in testdata/dsh/acp and described in
// ../.tools/docs/research/adr-0001-dsh-acp.md (workspace-external).

const dshExperimentalEnv = "MAGI_DOCK_EXPERIMENTAL_DSH"

// dshEnabled is the M1 opt-in gate. The flag is intentionally not persisted:
// M4 replaces this with the documented experimental setting.
func dshEnabled() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(dshExperimentalEnv))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// activeAgents is the settings/about list. dsh stays invisible unless enabled.
func activeAgents() []string {
	out := append([]string{}, allAgents...)
	if dshEnabled() {
		out = append(out, "dsh")
	}
	return out
}

func dshInitializeRequest() map[string]any {
	return map[string]any{
		"jsonrpc": "2.0",
		"id":      "init",
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion":    1,
			"clientCapabilities": map[string]any{"fs": map[string]any{"readTextFile": false, "writeTextFile": false}, "terminal": false},
			"clientInfo":         map[string]any{"name": "magi_dock", "version": Version},
		},
	}
}

// dshPromptBlocks encodes the M1 text-only prompt (DSH ACP reported no image
// prompt capability on the verified route). Images are rejected before send.
func dshPromptBlocks(text string) []any {
	return []any{map[string]any{"type": "text", "text": text}}
}

// dshProbePatchYAML redirects the two DSH roots that persist a session and
// its query/projection cache. Credentials and the profile still come from
// the real DSH_HOME; only this short-lived metadata child writes elsewhere.
func dshProbePatchYAML(dir string) []byte {
	root := func(name string) string {
		p := filepath.ToSlash(filepath.Join(dir, name))
		return "'" + strings.ReplaceAll(p, "'", "''") + "'"
	}
	return []byte("- id: session-persistence-jsonl\n  config:\n    root: " + root("sessions") +
		"\n- id: storage-json\n  config:\n    root: " + root("storages") + "\n")
}

// dshConfigOptions maps the opaque public select values of configOptions to
// the workbench's settings. Values are never parsed: DSH owns their meaning.
func dshConfigOptions(opts []any) Options {
	var o Options
	for _, raw := range opts {
		c := obj(raw)
		id, cat, val := str(c["id"]), str(c["category"]), str(c["currentValue"])
		if val == "" {
			continue
		}
		switch {
		case id == "model" || cat == "model":
			o.Model = val
		case id == "reasoning_effort" || cat == "thought_level":
			o.Effort = val
		}
	}
	return o
}

// dshModelsFromConfig flattens DSH's grouped select options into the model
// entries the existing agent selectors understand. Each model inherits the
// reasoning-effort choices published by the same session configuration.
func dshModelsFromConfig(opts []any) []any {
	var modelCfg, effortCfg map[string]any
	for _, raw := range opts {
		c := obj(raw)
		switch {
		case str(c["id"]) == "model" || str(c["category"]) == "model":
			modelCfg = c
		case str(c["id"]) == "reasoning_effort" || str(c["category"]) == "thought_level":
			effortCfg = c
		}
	}
	if modelCfg == nil {
		return nil
	}
	levels := []string{}
	for _, raw := range asList(effortCfg["options"]) {
		if level := str(obj(raw)["value"]); level != "" {
			levels = append(levels, level)
		}
	}
	currentModel := str(modelCfg["currentValue"])
	currentEffort := str(effortCfg["currentValue"])
	out := []any{}
	add := func(raw any) {
		o := obj(raw)
		id := str(o["value"])
		if id == "" {
			return
		}
		name := str(o["name"])
		if name == "" {
			name = id
		}
		m := map[string]any{
			"id":          id,
			"displayName": name,
			"isDefault":   id == currentModel,
		}
		if len(levels) > 0 {
			m["supportedEffortLevels"] = append([]string{}, levels...)
		}
		if currentEffort != "" {
			m["defaultReasoningEffort"] = currentEffort
		}
		out = append(out, m)
	}
	for _, raw := range asList(modelCfg["options"]) {
		if group, ok := obj(raw)["options"].([]any); ok {
			for _, leaf := range group {
				add(leaf)
			}
		} else {
			add(raw)
		}
	}
	return out
}

// dshMergeModels keeps model labels that an earlier probe learned when a
// later DSH session/new only publishes a subset of its routes (observed while
// another DSH engine is alive). Fresh entries win; older entries fill only
// IDs the fresh response omitted, so a saved model never renders as its
// opaque JSON option value.
func dshMergeModels(previous, fresh []any, current string) []any {
	out := []any{}
	seen := map[string]bool{}
	add := func(raw any) {
		o := obj(raw)
		id := str(o["id"])
		if id == "" || seen[id] {
			return
		}
		seen[id] = true
		copy := make(map[string]any, len(o))
		for k, v := range o {
			copy[k] = v
		}
		if current != "" {
			copy["isDefault"] = id == current
		}
		out = append(out, copy)
	}
	for _, raw := range fresh {
		add(raw)
	}
	for _, raw := range previous {
		add(raw)
	}
	return out
}

// dshApplyOptions sends only settings the live ACP session does not already
// have. The M1 wire mapping is model -> "model" and effort -> "reasoning_effort".
func (m *Manager) dshApplyOptions(id, native string) error {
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
			"sessionId": native, "configId": "model", "value": o.Model,
		})
		if err != nil {
			return err
		}
		if opts := asList(res["configOptions"]); len(opts) > 0 {
			m.mu.Lock()
			if live := m.find(id); live != nil {
				live.effective = dshConfigOptions(opts)
			}
			m.mu.Unlock()
		}
	}
	if o.Effort != "" && o.Effort != prev.Effort {
		res, err := m.rpc(id, "session/set_config_option", map[string]any{
			"sessionId": native, "configId": "reasoning_effort", "value": o.Effort,
		})
		if err != nil {
			return err
		}
		if opts := asList(res["configOptions"]); len(opts) > 0 {
			m.mu.Lock()
			if live := m.find(id); live != nil {
				live.effective = dshConfigOptions(opts)
			}
			m.mu.Unlock()
		}
	}
	m.mu.Lock()
	if live := m.find(id); live != nil {
		live.applied = Options{Model: o.Model, Effort: o.Effort}
	}
	m.mu.Unlock()
	return nil
}

func dshServerError(v any) string {
	e := obj(v)
	if msg := str(e["message"]); msg != "" {
		if data := obj(e["data"]); str(data["details"]) != "" {
			return msg + ": " + str(data["details"])
		}
		return msg
	}
	return fmt.Sprint(v)
}

// dshHistory is the M1 history source for a managed DSH session: the
// workbench's own persisted live events (status/user/delta). DSH ACP has no
// transcript replay, but the event cache lets a page opened or refreshed
// while the engine is alive reconstruct this session's turn. It is not the
// native history: retention still applies and M3 replaces this with an owned
// durable transcript.
func (m *Manager) dshHistory(s Session, before string, limit int) (HistoryPage, error) {
	if limit <= 0 || limit > eventsPerSession {
		limit = 200
	}
	events, err := m.store.Events(s.ID, 0, eventsPerSession)
	if err != nil {
		return HistoryPage{}, err
	}
	end := len(events)
	if before != "" {
		if cursor, err := strconv.ParseInt(before, 10, 64); err == nil {
			for i, e := range events {
				if e.Seq >= cursor {
					end = i
					break
				}
			}
		}
	}
	start := end - limit
	if start < 0 {
		start = 0
	}
	page := HistoryPage{Events: append([]Event{}, events[start:end]...), HasMore: start > 0}
	if start > 0 {
		page.Before = strconv.FormatInt(events[start].Seq, 10)
	}
	return page, nil
}

// dshReceive is the M1 ACP state machine for DSH. M1 supports initialize,
// new/resume, model/effort selection, one text prompt at a time, committed
// assistant text/thinking and usage. Tools, permissions, steer and richer
// native events are deliberately left to M2.
func (m *Manager) dshReceive(r *runtime, v map[string]any) {
	id, method := str(v["id"]), str(v["method"])
	params := obj(v["params"])

	if id != "" && method == "" {
		switch {
		case id == "init":
			if v["error"] != nil {
				m.emit(r.session.ID, "error", map[string]any{"message": dshServerError(v["error"])})
				m.status(r, "error")
				return
			}
			req := map[string]any{
				"jsonrpc": "2.0", "id": "session",
				"params": map[string]any{"cwd": r.session.Cwd, "mcpServers": []any{}},
			}
			if r.session.NativeID != "" {
				req["method"] = "session/resume"
				obj(req["params"])["sessionId"] = r.session.NativeID
			} else {
				req["method"] = "session/new"
			}
			if err := r.proc.Input(req); err != nil {
				m.emit(r.session.ID, "error", map[string]any{"message": err.Error()})
				m.status(r, "error")
			}
			return
		case id == "session":
			if v["error"] != nil {
				m.emit(r.session.ID, "error", map[string]any{"message": dshServerError(v["error"])})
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
			r.effective = dshConfigOptions(asList(res["configOptions"]))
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
			return
		case strings.HasPrefix(id, "turn:"):
			failed := false
			if v["error"] != nil {
				failed = true
				if !r.interrupted {
					m.emit(r.session.ID, "error", map[string]any{"message": dshServerError(v["error"])})
				}
			} else {
				switch stop := str(obj(v["result"])["stopReason"]); stop {
				case "end_turn":
				case "cancelled", "error", "refusal":
					failed = true
				}
			}
			r.turn = false
			r.phase = ""
			r.pending = map[string]any{}
			m.flushDelta(r)
			m.status(r, "idle")
			m.turnEnded(r, failed)
			return
		}
		if v["error"] != nil {
			m.emit(r.session.ID, "error", map[string]any{"message": dshServerError(v["error"])})
		}
		return
	}

	// M1 has no approval/question UI for DSH yet. Answer server requests with a
	// protocol error rather than leaving the runtime waiting forever.
	if v["id"] != nil && method != "" {
		_ = r.proc.Input(map[string]any{
			"jsonrpc": "2.0", "id": v["id"],
			"error": map[string]any{"code": -32601, "message": "Method not supported by Magi Dock DSH M1: " + method},
		})
		return
	}

	if method == "session/update" {
		update := obj(params["update"])
		switch str(update["sessionUpdate"]) {
		case "agent_message_chunk":
			if r.turn {
				if txt := str(obj(update["content"])["text"]); txt != "" {
					r.reply += txt
				}
			}
		case "agent_thought_chunk":
			// The generic delta coalescer already sends this chunk to the page.
		case "usage_update":
			used, size := num(update["used"]), num(update["size"])
			if used > 0 || size > 0 {
				ctx := map[string]any{"used": used, "estimated": false}
				if size > 0 {
					ctx["window"] = size
				}
				r.context = ctx
			}
		}
	}
}

// probeDshConfigOptions starts a short-lived DSH ACP profile, performs the
// configuration discovery (initialize + session/new), and returns the
// published configOptions. ACP has no metadata-only endpoint, so session/new
// still runs; a temporary --patch redirects session/storage persistence to a
// directory removed with the child, keeping the user's DSH home clean.
func probeDshConfigOptions(ctx context.Context, run agentRun, cwd string) ([]any, error) {
	probeDir, err := os.MkdirTemp("", "magi-dock-dsh-probe-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(probeDir)
	for _, sub := range []string{"sessions", "storages"} {
		if err := os.MkdirAll(filepath.Join(probeDir, sub), 0o700); err != nil {
			return nil, err
		}
	}
	patchPath := filepath.Join(probeDir, "probe.patch.yml")
	if err := os.WriteFile(patchPath, dshProbePatchYAML(probeDir), 0o600); err != nil {
		return nil, err
	}
	cmd := run.commandContext(ctx, "--patch", patchPath, "--profile", "acp")
	cmd.Dir = cwd
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	group, err := startGroup(cmd)
	if err != nil {
		return nil, err
	}
	defer func() {
		_ = in.Close()
		group.Kill(group.PIDs())
		_ = cmd.Wait()
		group.Release()
	}()
	enc := json.NewEncoder(in)
	scan := newLineReader(out)
	call := func(id, method string, params any) (map[string]any, error) {
		if err := enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
			return nil, err
		}
		for scan.Scan() {
			var v map[string]any
			if json.Unmarshal(scan.Bytes(), &v) != nil {
				continue
			}
			if str(v["id"]) != id || v["method"] != nil {
				continue
			}
			if v["error"] != nil {
				return nil, errors.New(dshServerError(v["error"]))
			}
			return obj(v["result"]), nil
		}
		if err := scan.Err(); err != nil {
			return nil, err
		}
		return nil, errors.New("dsh acp exited during metadata probe")
	}
	if _, err := call("init", "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": "workbench_metadata", "version": Version},
	}); err != nil {
		return nil, err
	}
	res, err := call("meta", "session/new", map[string]any{"cwd": cwd, "mcpServers": []any{}})
	if err != nil {
		return nil, err
	}
	sid := str(res["sessionId"])
	if sid != "" {
		_, _ = call("close", "session/close", map[string]any{"sessionId": sid})
	}
	return asList(res["configOptions"]), nil
}
