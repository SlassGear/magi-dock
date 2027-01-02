package workbench

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"
)

type Options struct {
	Model       string `json:"model,omitempty"`
	Effort      string `json:"effort,omitempty"`
	Speed       string `json:"speed,omitempty"`
	Mode        string `json:"mode,omitempty"`
	Permissions string `json:"permissions,omitempty"`
	// dsh's agent team: "on" or "off"; empty leaves the session as it is.
	Team string `json:"team,omitempty"`
	// Claude's auto-compact window in tokens; empty is Claude's own choice.
	// Read as the engine starts, so a change waits for the next start.
	Compact string `json:"compact,omitempty"`
}
type Telemetry struct {
	Options   Options        `json:"options"`
	Effective Options        `json:"effective"`
	Pending   bool           `json:"pending"`
	Total     map[string]any `json:"total,omitempty"`
	Last      map[string]any `json:"last,omitempty"`
	Context   map[string]any `json:"context,omitempty"`
	Speed     float64        `json:"speed"`
	// While a turn runs: estimated output tokens so far and what the agent
	// is doing (thinking, responding, tool, requesting, compacting).
	TurnTokens float64 `json:"turnTokens,omitempty"`
	Phase      string  `json:"phase,omitempty"`
	// What the turn waits on, in words (an API retry, a hook, a check).
	Detail string `json:"detail,omitempty"`
	// Since when a Codex turn waits to reconnect to the model; it can be
	// tried at once by steering.
	RetrySince string `json:"retrySince,omitempty"`
	// While a message waits for MCP servers (phase "mcp"): how many are up.
	McpDone  int `json:"mcpDone,omitempty"`
	McpTotal int `json:"mcpTotal,omitempty"`
	// Which are not up yet.
	McpWaiting []string `json:"mcpWaiting,omitempty"`
	Average    float64  `json:"average,omitempty"`
	Estimated  bool     `json:"estimated"`
	Updated    string   `json:"updated"`
	Scope      string   `json:"scope"`
	// The usage is being read from a compressed record; it follows.
	Reading bool `json:"reading,omitempty"`
	// The session's /goal, if any (goal.go).
	Goal *Goal `json:"goal,omitempty"`
	// The task board of a dsh agent team, while it is on.
	Team []TeamTask `json:"team,omitempty"`
	// What runs outside the turns, and recently ended (background.go).
	Background []BackgroundTask `json:"background,omitempty"`
	// What the user would likely type next (suggest.go).
	Suggestion string `json:"suggestion,omitempty"`
	// Why the session's model is in doubt (model_check.go).
	ModelMark *ModelMark `json:"modelMark,omitempty"`
}
type metadata struct {
	Models      []any          `json:"models"`
	Permissions []any          `json:"permissions"`
	Modes       []any          `json:"modes"`
	Usage       map[string]any `json:"usage"`
	UsageError  string         `json:"usageError,omitempty"`
	Defaults    Options        `json:"defaults"` // used where the user set no override
	// Commands the CLI runs itself (Claude), and skills for "$" (both).
	Commands []any `json:"commands,omitempty"`
	Skills   []any `json:"skills,omitempty"`
	// The auto-compact window can be chosen (Claude).
	Compact bool `json:"compact,omitempty"`
	// Claude commands that only work in its terminal UI.
	TerminalCommands []string `json:"terminalCommands,omitempty"`
	Updated          string   `json:"updated"`
	Error            string   `json:"error,omitempty"`
	// Another place's capabilities, while this one's are read.
	Stale bool `json:"stale,omitempty"`
	at    time.Time
}

func (s *Store) setting(key string, v any) error {
	b, _ := json.Marshal(v)
	_, err := s.db.Exec("INSERT INTO settings(key,value) VALUES(?,?) ON CONFLICT(key) DO UPDATE SET value=excluded.value", key, string(b))
	return err
}
func (s *Store) readSetting(key string, v any) {
	var raw string
	if s.db.QueryRow("SELECT value FROM settings WHERE key=?", key).Scan(&raw) == nil {
		_ = json.Unmarshal([]byte(raw), v)
	}
}
func (m *Manager) options(id string) Options {
	var o Options
	m.store.readSetting("options:"+id, &o)
	return o
}
func (m *Manager) SetOptions(id string, o Options) error {
	_, err := m.changeOptions(id, func(now *Options) { *now = o }, true)
	return err
}

// changeOptions changes the session's settings and returns those now kept,
// one change at a time: reading dsh's defaults takes a while, and a later
// choice must start from the earlier one's result. A running Codex engine
// gets them at once (see codexSyncSettings); with pursue, an active goal
// held back by Plan mode starts when the mode leaves Plan, which Codex does
// not do by itself. "/default <task>" sends a task instead, after which
// Codex goes on with the goal anyway.
func (m *Manager) changeOptions(id string, change func(*Options), pursue bool) (Options, error) {
	if err := m.Attach(id); err != nil {
		return Options{}, err
	}
	m.mu.Lock()
	r := m.find(id)
	m.mu.Unlock()
	r.optionsMu.Lock()
	defer r.optionsMu.Unlock()
	m.mu.Lock()
	was := m.options(r.session.ID)
	m.mu.Unlock()
	o := was
	change(&o)
	kept := o.Mode == was.Mode
	o, err := m.dshCleared(id, was, o)
	if err != nil {
		return was, err
	}
	m.mu.Lock()
	if now := m.options(r.session.ID); kept && now.Mode != was.Mode {
		// dsh left plan mode meanwhile.
		o.Mode = now.Mode
	}
	if r.session.ReadOnly || m.catalog.Busy(r.session) && r.proc == nil {
		m.mu.Unlock()
		return was, errors.New("session is active in another client; read-only")
	}
	if err := m.store.setting("options:"+r.session.ID, o); err != nil {
		m.mu.Unlock()
		return was, err
	}
	if r.session.Agent == "agy" && o.Permissions == agyFullAccess {
		m.agyAllowWaiting(r)
	}
	liveCodex := r.session.Agent == "codex" && r.proc != nil && r.ready
	liveAgy := r.session.Agent == "agy" && r.proc != nil && r.ready
	liveDsh := r.session.Agent == "dsh" && r.proc != nil && r.ready
	key, thread := r.session.ID, r.session.NativeID
	m.mu.Unlock()
	if liveCodex {
		go m.codexApplyOptions(key, thread, pursue)
	} else if liveAgy {
		go m.agySyncOptions(key, thread)
	} else if liveDsh {
		go m.dshSyncOptions(key)
	}
	return o, nil
}

// codexApplyOptions gives a running Codex engine the chosen settings and,
// with pursue, starts a goal that waited in Plan mode. One at a time per
// session, each with the latest choice, so the thread ends with the last.
func (m *Manager) codexApplyOptions(id, thread string, pursue bool) {
	m.mu.Lock()
	r := m.find(id)
	m.mu.Unlock()
	if r == nil {
		return
	}
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	if _, leftPlan := m.codexSyncSettings(id, thread); leftPlan && pursue {
		m.codexPursueGoal(id, thread)
	}
}

// codexSyncSettings gives a Codex thread the settings chosen on the page now
// rather than with the next message. Codex keeps them on the thread (also
// across a restart) and runs a goal in the thread's own mode: it does not
// pursue a goal in Plan mode, so a goal set after switching Plan to Default
// on the page would otherwise wait for the next message. It returns the
// thread's mode from now on, and whether that left Plan mode. An engine
// that cannot apply them (an older CLI) still gets them with the next turn.
func (m *Manager) codexSyncSettings(id, thread string) (mode string, leftPlan bool) {
	m.mu.Lock()
	r := m.find(id)
	if r == nil || r.proc == nil || !r.ready {
		m.mu.Unlock()
		return "", false
	}
	chosen := checkOptions(r, m.options(r.session.ID))
	if chosen.Mode != "" && chosen.Model == "" {
		chosen.Model = r.effective.Model
	}
	was := r.effective.Mode
	m.mu.Unlock()
	params := map[string]any{"threadId": thread}
	codexOptions(params, chosen)
	if len(params) == 1 {
		return was, false
	}
	if _, err := m.rpc(id, "thread/settings/update", params); err != nil {
		log.Printf("codex %s: settings wait for the next turn: %v", id, err)
		return was, false
	}
	// In effect now; thread/settings/updated says the same, maybe later.
	m.mu.Lock()
	r.effective = mergeOptions(r.effective, chosen)
	m.mu.Unlock()
	if chosen.Mode == "" {
		return was, false
	}
	return chosen.Mode, was == "plan" && chosen.Mode != "plan"
}

// codexPursueGoal starts an active goal that waited while the thread was in
// Plan mode, as "/goal resume" does, if the session is idle.
func (m *Manager) codexPursueGoal(id, thread string) {
	idle := false
	// Woken, the goal is read just after the thread is ready.
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		m.mu.Lock()
		r := m.find(id)
		read := r != nil && r.goalRead
		// Not while a message is on its way (phase): its turn comes
		// first, and Codex goes on with the goal after it.
		idle = read && r.proc != nil && r.goal != nil && r.goal.Status == "active" && !r.turn && r.phase == "" && len(r.pending) == 0
		m.mu.Unlock()
		if read || time.Now().After(deadline) {
			break
		}
	}
	if !idle {
		return
	}
	if _, err := m.rpc(id, "thread/goal/set", map[string]any{"threadId": thread, "status": "active", "origin": "user"}); err != nil {
		log.Printf("codex %s: goal not resumed after leaving Plan mode: %v", id, err)
		return
	}
	m.notice(id, "Out of Plan mode: Codex is pursuing the goal.")
}

// Control connections do not create threads, send prompts or start MCP servers.
func probe(run agentRun, agent, cwd string) (*exec.Cmd, func(string, any) (map[string]any, error), func(), error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	args := []string{"app-server"}
	if agent == "claude" {
		args = []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`}
	}
	cmd := run.command(args...)
	cmd.Dir = cwd
	in, e := cmd.StdinPipe()
	if e != nil {
		cancel()
		return nil, nil, nil, e
	}
	out, e := cmd.StdoutPipe()
	if e != nil {
		cancel()
		return nil, nil, nil, e
	}
	group, e := startGroup(cmd)
	if e != nil {
		cancel()
		return nil, nil, nil, e
	}
	unwatch := group.killOn(ctx)
	close := func() {
		in.Close()
		unwatch()
		group.Kill(group.PIDs())
		_ = cmd.Wait()
		group.Release()
		cancel()
	}
	enc := json.NewEncoder(in)
	scan := newLineReader(out)
	call := func(method string, params any) (map[string]any, error) {
		id := token()
		var req any = map[string]any{"id": id, "method": method, "params": params}
		if agent == "claude" {
			p := obj(params)
			p["subtype"] = method
			req = map[string]any{"type": "control_request", "request_id": id, "request": p}
		}
		if e := enc.Encode(req); e != nil {
			return nil, e
		}
		for scan.Scan() {
			var v map[string]any
			if json.Unmarshal(scan.Bytes(), &v) != nil {
				continue
			}
			if agent == "claude" {
				r := obj(v["response"])
				if str(r["request_id"]) != id {
					continue
				}
				if r["subtype"] == "error" {
					return nil, fmt.Errorf("CLI control: %v", r["error"])
				}
				return obj(r["response"]), nil
			}
			if str(v["id"]) == id {
				if v["error"] != nil {
					return nil, fmt.Errorf("CLI RPC: %v", v["error"])
				}
				return obj(v["result"]), nil
			}
		}
		return nil, errors.New("metadata query timed out or CLI exited")
	}
	return cmd, call, close, nil
}
func (m *Manager) Metadata(agent, cwd string) metadata {
	return m.readMetadata(agent, cwd, false, false)
}

// probeMetadata asks the agent's CLI what it offers in cwd: models,
// permissions, modes, defaults, commands and skills, or with usageOnly its
// quotas. It starts the CLI and may wait on the network (seconds); see
// readMetadata for when it runs.
func (m *Manager) probeMetadata(agent, cwd string, usageOnly bool) metadata {
	result := metadata{Models: []any{}, Permissions: []any{}, Modes: []any{}, at: time.Now(), Updated: time.Now().UTC().Format(time.RFC3339)}
	run, e := m.cli(agent)
	if e != nil {
		result.Error = e.Error()
		return result
	}
	if agent == "dsh" {
		if usageOnly {
			usage, err := m.dshBalance(cwd)
			if err != nil {
				result.UsageError = err.Error()
			}
			result.Usage = usage
			return result
		}
		offered, err := m.probeDsh(cwd)
		if err != nil {
			result.Error = err.Error()
			return result
		}
		result.Models, result.Permissions, result.Modes = offered.Models, offered.Permissions, offered.Modes
		result.Defaults, result.Commands, result.Skills = offered.Defaults, offered.Commands, offered.Skills
		return result
	}
	if agent == "agy" {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if !usageOnly {
			models, err := probeAgyModels(ctx, run, cwd)
			if err != nil {
				e = err
			} else {
				result.Models = models
			}
			result.Permissions = agyPermissionChoices()
			result.Modes = []any{
				map[string]any{"mode": "default", "name": "Execute"},
				map[string]any{"mode": "plan", "name": "Plan"},
			}
			result.Defaults = agySettingsDefaults(m.catalog.AgyHome, cwd)
			if result.Defaults.Model == "" && len(result.Models) > 0 {
				result.Defaults.Model = str(obj(result.Models[0])["id"])
			}
			if result.Defaults.Effort == "" {
				result.Defaults.Effort = agyDefaultEffort(result.Models, result.Defaults.Model)
			}
			var cmds []any
			// agy only reports its commands inside a session, so a project it
			// has not run in yet borrows the list from another one.
			if m.store.cacheGet(m.agyCommandsKey(cwd), &cmds) || m.store.cacheGet(m.agyCommandsKey(""), &cmds) {
				result.Commands = cmds
			}
		}
		if usageOnly {
			var usageErr error
			result.Usage, usageErr = probeAgyUsage(ctx, run, cwd)
			if usageErr != nil {
				result.UsageError = usageErr.Error()
			}
		}
		if e != nil {
			result.Error = e.Error()
		}
		return result
	}
	_, call, close, e := probe(run, agent, cwd)
	if e != nil {
		result.Error = e.Error()
		return result
	}
	defer close()
	if agent == "claude" && !usageOnly {
		result.Compact = len(claudeTakes(run.Binary, claudeCompactFlag)) > 0
	}
	if agent == "codex" {
		_, e = call("initialize", map[string]any{"clientInfo": map[string]any{"name": "workbench_metadata", "version": "0.1.0"}, "capabilities": map[string]any{"experimentalApi": true}})
		if e == nil {
			if !usageOnly {
				v, err := call("model/list", map[string]any{"limit": 100})
				if err != nil {
					e = err
				} else {
					result.Models, _ = v["data"].([]any)
				}
				v, _ = call("permissionProfile/list", map[string]any{"cwd": cwd, "limit": 100})
				result.Permissions = withAutoReview(asList(v["data"]))
				v, _ = call("collaborationMode/list", map[string]any{})
				result.Modes, _ = v["data"].([]any)
			}
			if usageOnly {
				var usageErr error
				result.Usage, usageErr = call("account/rateLimits/read", map[string]any{})
				if usageErr != nil {
					result.UsageError = usageErr.Error()
				}
			} else {
				config, _ := call("config/read", map[string]any{"cwd": cwd})
				result.Defaults = codexDefaults(obj(config["config"]), result.Models)
				listed, _ := call("skills/list", map[string]any{"cwds": []any{cwd}})
				result.Skills = codexSkills(listed)
			}
		}
	} else {
		v, err := call("initialize", map[string]any{})
		e = err
		result.Models, _ = v["models"].([]any)
		result.Commands, _ = v["commands"].([]any)
		if !usageOnly {
			init := m.claudeInit(cwd)
			for _, name := range init.Skills {
				result.Skills = append(result.Skills, map[string]any{"name": name})
			}
			result.TerminalCommands = init.Terminal
		}
		for _, p := range []string{"manual", "acceptEdits", "auto", "dontAsk", "bypassPermissions"} {
			result.Permissions = append(result.Permissions, map[string]any{"id": p, "name": p})
		}
		result.Modes = []any{map[string]any{"mode": "default", "name": "Execute"}, map[string]any{"mode": "plan", "name": "Plan"}}
		result.Defaults = claudeSettingsDefaults(m.catalog.ClaudeHome, cwd)
		if e == nil && usageOnly {
			var usageErr error
			result.Usage, usageErr = call("get_usage", map[string]any{})
			if usageErr != nil {
				result.UsageError = usageErr.Error()
			}
			m.mu.Lock()
			liveID := ""
			for _, r := range m.sessions {
				if r.session.Agent == agent && r.proc != nil && r.ready {
					liveID = r.session.ID
					break
				}
			}
			m.mu.Unlock()
			if liveID != "" {
				if usage, err := m.rpc(liveID, "get_usage", map[string]any{}); err == nil {
					result.Usage = usage
					result.UsageError = ""
				}
			}
		}
	}
	if e != nil {
		result.Error = e.Error()
	}
	return result
}
func (m *Manager) rpc(id, method string, params map[string]any) (map[string]any, error) {
	return m.rpcContext(context.Background(), id, method, params, nil)
}

func (m *Manager) rpcContext(ctx context.Context, id, method string, params map[string]any, capture func(string)) (map[string]any, error) {
	m.mu.Lock()
	if err := ctx.Err(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	r := m.find(id)
	if r == nil || r.proc == nil {
		m.mu.Unlock()
		return nil, errors.New("engine is sleeping")
	}
	key := "control:" + token()
	ch := make(chan map[string]any, 1)
	if r.rpc == nil {
		r.rpc = map[string]chan map[string]any{}
	}
	r.rpc[key] = ch
	if capture != nil {
		capture(key)
	}
	var v any = map[string]any{"id": key, "method": method, "params": params}
	switch r.session.Agent {
	case "claude":
		params["subtype"] = method
		v = map[string]any{"type": "control_request", "request_id": key, "request": params}
	case "agy":
		v = map[string]any{"jsonrpc": "2.0", "id": key, "method": method, "params": params}
	case "dsh":
		v = map[string]any{"jsonrpc": "2.0", "id": key, "method": method, "params": params}
	}
	limit := rpcTimeout(method)
	if limit == rpcLimit && m.rpcLimit > 0 {
		limit = m.rpcLimit
	}
	err := r.proc.Input(v)
	m.mu.Unlock()
	defer func() { m.mu.Lock(); delete(r.rpc, key); m.mu.Unlock() }()
	if err != nil {
		return nil, err
	}
	select {
	case v := <-ch:
		if v["error"] != nil {
			return nil, fmt.Errorf("CLI control: %v", v["error"])
		}
		return obj(v["result"]), nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(limit):
		return nil, errors.New("CLI control timed out")
	}
}
func (m *Manager) applyOptions(id string) error {
	m.mu.Lock()
	r := m.find(id)
	o := m.options(r.session.ID)
	agent := r.session.Agent
	previous := r.applied
	m.mu.Unlock()
	if agent == "codex" {
		return nil
	}
	if agent == "agy" {
		return m.agyApplyOptions(id, "")
	}
	if agent == "dsh" {
		return m.dshApplyOptions(id)
	}
	if agent == "claude" {
		if o.Model == "" && previous.Model != "" {
			if _, e := m.rpc(id, "set_model", map[string]any{"model": "default"}); e != nil {
				return e
			}
		}
		if o.Model != "" {
			if _, e := m.rpc(id, "set_model", map[string]any{"model": o.Model}); e != nil {
				return e
			}
		}
		settings := map[string]any{}
		if previous.Effort != "" && o.Effort == "" {
			settings["effortLevel"] = nil
		}
		if previous.Speed != "" && o.Speed == "" {
			settings["fastMode"] = nil
		}
		if o.Effort != "" {
			settings["effortLevel"] = o.Effort
		}
		if o.Speed != "" {
			settings["fastMode"] = o.Speed == "fast"
		}
		if len(settings) > 0 {
			if _, e := m.rpc(id, "apply_flag_settings", map[string]any{"settings": settings}); e != nil {
				return e
			}
		}
		if p := claudePermissionMode(o); p != "" {
			m.mu.Lock()
			r.requestedMode = p
			m.mu.Unlock()
			if _, e := m.rpc(id, "set_permission_mode", map[string]any{"mode": p}); e != nil {
				if p != "auto" {
					return e
				}
				// Auto mode depends on the model, the plan, fast mode and
				// settings; without it, approvals ask.
				m.mu.Lock()
				r.requestedMode = "default"
				m.mu.Unlock()
				if _, e2 := m.rpc(id, "set_permission_mode", map[string]any{"mode": "default"}); e2 != nil {
					return e
				}
				o.Permissions = "manual"
				m.mu.Lock()
				_ = m.store.setting("options:"+r.session.ID, o)
				m.mu.Unlock()
				m.notice(id, "Auto mode isn't available here ("+strings.TrimPrefix(e.Error(), "CLI control: ")+"); approvals will ask you.")
			}
		}
	}
	m.mu.Lock()
	r.applied = o
	compact := r.effective.Compact
	r.effective = claudeApplied(r.effective, previous, o)
	r.effective.Compact = compact
	m.mu.Unlock()
	return nil
}

// optionsPending is whether a choice waits for the next turn.
func optionsPending(chosen, applied Options) bool {
	applied.Compact = chosen.Compact
	return chosen != applied
}
func (m *Manager) Telemetry(id string) Telemetry {
	t := m.telemetry(id)
	if t.Context != nil && t.Context["window"] == nil && t.Effective.Model != "" {
		var w float64
		m.store.readSetting("context-window:"+t.Effective.Model, &w)
		if w > 0 {
			t.Context = withWindow(t.Context, w)
		}
	}
	t.Goal = nil
	m.store.readSetting("goal:"+id, &t.Goal)
	t.Team = nil
	if t.Effective.Team == "" {
		// Asleep: a record read for its usage does not say.
		t.Effective.Team = t.Options.Team
	}
	if t.Effective.Team == "on" {
		m.store.readSetting("team:"+id, &t.Team)
	}
	m.mu.Lock()
	if r := m.find(id); r != nil && r.proc != nil {
		t.Background = tasksOf(r)
		t.Suggestion = suggestionOf(r)
		if r.check.mark != nil && m.modelChecked(r) {
			t.ModelMark = r.check.mark
		}
	}
	t.Background = append(t.Background, m.dshScheduleRows(id)...)
	m.mu.Unlock()
	// Asks to other agents it waits for (docs/architecture.md#agent-messages), with Open on the
	// session that has it.
	for _, a := range m.PendingAsks(id) {
		v, _ := m.AgentMessageNow(a.ID)
		task := BackgroundTask{ID: a.ID, Source: "workbench", Kind: "ask", Description: "Waiting for " + a.ToLabel, Status: "running", Started: a.Created, Session: a.ToSession, NoStop: true}
		if v.Held {
			task.Progress = "its queue is paused: it waits for the user"
		}
		t.Background = append(t.Background, task)
	}
	return t
}
func (m *Manager) telemetry(id string) Telemetry {
	o := m.options(id)
	t := Telemetry{Options: o, Estimated: true, Scope: "Native CLI session totals; subagent inclusion follows the provider"}
	m.store.readSetting("telemetry:"+id, &t)
	m.mu.Lock()
	r := m.find(id)
	live := r != nil && r.proc != nil
	m.mu.Unlock()
	if !live {
		native := m.nativeUsage(id)
		if native.Reading {
			t.Reading = true
		} else if native.Total != nil && native.Updated > t.Updated {
			saved := t
			t = native
			// The record names the context used, not the model's window.
			t.Context = keepWindow(t.Context, saved, t.Effective.Model)
		}
	}
	t.Options = o
	saved := t
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		if r.proc == nil && t.Updated > r.last.UTC().Format(time.RFC3339) {
			t.Pending = optionsPending(o, r.applied)
			return t
		}
		if r.effective != (Options{}) {
			t.Effective = r.effective
		}
		t.Pending = optionsPending(o, r.applied)
		if r.total != nil {
			t.Total = r.total
		}
		if r.usage != nil {
			t.Last = r.usage
		}
		if r.context != nil {
			// The window is named by a turn's result; until then, the last known.
			t.Context = keepWindow(r.context, saved, r.effective.Model)
		}
		t.Updated = r.last.UTC().Format(time.RFC3339)
		t.Average = r.average
		if r.turn {
			t.TurnTokens, t.Phase, t.Detail = r.turnOut, r.phase, r.detail
			if r.detailKind == "retry" && r.session.Agent == "codex" && !r.retrySince.IsZero() {
				t.RetrySince = r.retrySince.UTC().Format(time.RFC3339)
			}
		} else if r.phase == "mcp" {
			t.Phase = r.phase
			t.McpDone, t.McpTotal = mcpProgress(r)
			t.McpWaiting = mcpWaiting(r)
		}
		now := time.Now()
		for _, sample := range r.samples {
			if now.Sub(sample.at) <= 5*time.Second {
				t.Speed += sample.tokens / 5
			}
		}
	}
	return t
}

type sample struct {
	at     time.Time
	tokens float64
}

func estimate(text string) float64 {
	n := 0.0
	for _, r := range text {
		if r > 127 {
			n++
		} else {
			n += .25
		}
	}
	return n
}
func (m *Manager) track(r *runtime, v map[string]any) {
	p := obj(v["params"])
	if v["method"] == "model/rerouted" {
		r.effective.Model = str(p["toModel"])
	}
	if str(v["method"]) == "thread/tokenUsage/updated" {
		u := obj(p["tokenUsage"])
		r.total = obj(u["total"])
		r.usage = obj(u["last"])
		r.context = map[string]any{"used": r.usage["inputTokens"], "window": u["modelContextWindow"], "estimated": false}
	}
	trackProgress(r, v)
	trackDetail(r, v)
	if r.session.Agent == "claude" {
		trackSchedules(r, v, time.Now())
	}
	if v["type"] == "system" && v["subtype"] == "status" && str(v["permissionMode"]) != "" {
		m.claudeModeReported(r, str(v["permissionMode"]))
	}
	if v["type"] == "system" && v["subtype"] == "init" {
		r.effective = claudeInitOptions(r.effective, v)
		// Skills and terminal-only commands for the "$" and "/" menus.
		m.store.cacheSet(m.claudeInitKey(r.session.Cwd), claudeInitInfo{Skills: strs(v["skills"]), Terminal: strs(v["terminal_slash_commands"])})
	}
	if v["type"] == "assistant" {
		msg := obj(v["message"])
		model := str(msg["model"])
		if model != "" {
			r.effective.Model = model
		}
		// Each reply of the main conversation says how much context it was
		// given, so the figure follows the turn; a subagent's replies have
		// their own context.
		if used, ok := claudeContextUsed(msg); ok && v["parent_tool_use_id"] == nil {
			r.context = map[string]any{"used": used, "window": r.context["window"], "estimated": false}
		}
	}
	if v["type"] == "result" {
		r.usage = obj(v["usage"])
		models := obj(v["modelUsage"])
		if w := claudeWindow(models, r.effective.Model); w > 0 {
			if r.context != nil {
				r.context = withWindow(r.context, w)
			}
			// For sessions of this model whose window is not known yet: one
			// another client runs, or one that has not finished a turn here.
			if r.effective.Model != "" {
				m.store.setting("context-window:"+r.effective.Model, w)
			}
		}
		if len(models) > 0 {
			total := map[string]any{}
			for _, value := range models {
				for k, n := range obj(value) {
					if x, ok := n.(float64); ok && (k == "inputTokens" || k == "outputTokens" || k == "cacheReadInputTokens" || k == "cacheCreationInputTokens") {
						old, _ := total[k].(float64)
						total[k] = old + x
					}
				}
			}
			r.total = total
		}
	}
	for len(r.samples) > 4096 || len(r.samples) > 0 && time.Since(r.samples[0].at) > 5*time.Second {
		r.samples = r.samples[1:]
	}
	if v["type"] == "result" || v["method"] == "turn/completed" {
		out, _ := r.usage["outputTokens"].(float64)
		if v["method"] == "turn/completed" {
			if total, ok := r.total["outputTokens"].(float64); ok {
				out = total - r.baseline
			}
		}
		if out == 0 {
			out, _ = r.usage["output_tokens"].(float64)
		}
		if !r.began.IsZero() {
			r.average = out / time.Since(r.began).Seconds()
		}
		ctx := r.context
		if ctx == nil {
			// Not known in this run yet: keep the last figure saved.
			var saved Telemetry
			m.store.readSetting("telemetry:"+r.session.ID, &saved)
			ctx = saved.Context
		}
		m.store.setting("telemetry:"+r.session.ID, Telemetry{Total: r.total, Last: r.usage, Context: ctx, Effective: r.effective, Average: r.average, Updated: time.Now().UTC().Format(time.RFC3339), Scope: "Native CLI session totals"})
	}
}
func codexOptions(params map[string]any, o Options) {
	if o.Model != "" {
		params["model"] = o.Model
	}
	if o.Effort != "" {
		params["effort"] = o.Effort
	}
	if o.Speed != "" {
		params["serviceTier"] = o.Speed
	}
	if o.Permissions != "" {
		delete(params, "sandbox")
		// Codex keeps a turn's reviewer for later turns, so every choice names
		// its reviewer.
		params["permissions"], params["approvalsReviewer"] = o.Permissions, "user"
		if o.Permissions == codexAutoReview {
			params["permissions"], params["approvalsReviewer"] = ":workspace", "auto_review"
		}
	}
	if o.Mode != "" {
		params["collaborationMode"] = map[string]any{"mode": o.Mode, "settings": map[string]any{"model": o.Model, "reasoning_effort": nil, "developer_instructions": nil}}
		settings := obj(obj(params["collaborationMode"])["settings"])
		if o.Effort != "" {
			settings["reasoning_effort"] = o.Effort
		}
	}
}

// withAutoReview adds the auto-review choice after the workspace profile, as
// the Codex TUI offers "Approve for me" next to its default permissions.
func withAutoReview(profiles []any) []any {
	out := []any{}
	for _, raw := range profiles {
		out = append(out, raw)
		if p := obj(raw); str(p["id"]) == ":workspace" {
			out = append(out, map[string]any{"id": codexAutoReview, "allowed": p["allowed"] != false, "description": "Workspace, with approval requests reviewed by Codex's auto-review instead of you"})
		}
	}
	return out
}

func (m *Manager) ContextUsage(id string) {
	m.mu.Lock()
	r := m.find(id)
	live := r != nil && r.proc != nil && r.ready && !r.turn
	agent := ""
	if r != nil {
		agent = r.session.Agent
	}
	m.mu.Unlock()
	if live && agent == "claude" {
		if v, e := m.rpc(id, "get_context_usage", map[string]any{"detail": "summary"}); e == nil {
			m.mu.Lock()
			r.context = map[string]any{"used": v["totalTokens"], "window": v["maxTokens"], "estimated": true, "categories": v["categories"], "autoCompactThreshold": v["autoCompactThreshold"]}
			model := r.effective.Model
			m.mu.Unlock()
			if w, ok := v["maxTokens"].(float64); ok && w > 0 && model != "" {
				m.store.setting("context-window:"+model, w)
			}
		}
	}
}

// claudeContextUsed is the context a Claude reply was given: its input,
// cache read and cache write tokens. A reply the CLI writes itself (a local
// command's output, an interruption) names none.
func claudeContextUsed(msg map[string]any) (float64, bool) {
	if str(msg["model"]) == "<synthetic>" {
		return 0, false
	}
	u := obj(msg["usage"])
	in, ok := u["input_tokens"].(float64)
	if !ok {
		return 0, false
	}
	read, _ := u["cache_read_input_tokens"].(float64)
	write, _ := u["cache_creation_input_tokens"].(float64)
	return in + read + write, in+read+write > 0
}

// claudeWindow is the context window a result's modelUsage names for the
// model in use, or the largest one named.
func claudeWindow(models map[string]any, model string) float64 {
	if w, ok := obj(models[model])["contextWindow"].(float64); ok && w > 0 {
		return w
	}
	best := 0.0
	for _, m := range models {
		if w, ok := obj(m)["contextWindow"].(float64); ok && w > best {
			best = w
		}
	}
	return best
}

// keepWindow gives a context figure without a window the one saved before,
// if that was for the same model.
func keepWindow(c map[string]any, saved Telemetry, model string) map[string]any {
	if c == nil || c["window"] != nil || saved.Context == nil {
		return c
	}
	if model != "" && saved.Effective.Model != "" && model != saved.Effective.Model {
		return c
	}
	return withWindow(c, saved.Context["window"])
}

// withWindow is a copy of a context figure with its window.
func withWindow(c map[string]any, window any) map[string]any {
	out := make(map[string]any, len(c)+1)
	for k, v := range c {
		out[k] = v
	}
	if window != nil {
		out["window"] = window
	}
	return out
}

// usageScan accumulates usage from a native record as it grows.
type usageScan struct {
	mu     sync.Mutex
	offset int64
	t      Telemetry
	// Claude: each reply's input, output, cache read and cache write
	// tokens, by message id (a reply is recorded more than once).
	seen map[string][4]float64
	// Last read; the least recently read scan goes first.
	used time.Time
	// The file stamp last read and its result.
	stamp string
	last  Telemetry
}

// scan reads complete records after the last offset. Only lines that can
// carry usage are decoded, so a large rollout is mostly skipped byte-wise.
func (u *usageScan) scan(f *os.File, agent string) error {
	if _, err := f.Seek(u.offset, io.SeekStart); err != nil {
		return err
	}
	reader := bufio.NewReaderSize(f, 1<<20)
	for {
		line, err := reader.ReadBytes('\n')
		if err == io.EOF {
			// A trailing line without a newline may still be being written.
			return nil
		}
		if err != nil {
			return err
		}
		u.offset += int64(len(line))
		u.add(line, agent)
	}
}

var usageKeys = [4]string{"input_tokens", "output_tokens", "cache_read_input_tokens", "cache_creation_input_tokens"}

// usageLine is whether a record line can carry usage.
func usageLine(line []byte, agent string) bool {
	switch agent {
	case "codex":
		return bytes.Contains(line, []byte(`"token_count"`)) || bytes.Contains(line, []byte(`"turn_context"`))
	case "agy":
		return agyUsageLine(line)
	default:
		return bytes.Contains(line, []byte(`"assistant"`))
	}
}

func (u *usageScan) add(line []byte, agent string) {
	if agent == "agy" {
		u.addAgy(line)
		return
	}
	if !usageLine(line, agent) {
		return
	}
	var v map[string]any
	if json.Unmarshal(line, &v) != nil {
		return
	}
	t := &u.t
	p := obj(v["payload"])
	if v["type"] == "turn_context" {
		// The settings Codex used for the latest turn.
		t.Effective = codexTurnOptions(p)
	}
	if p["type"] == "token_count" {
		info := obj(p["info"])
		t.Total = obj(info["total_token_usage"])
		t.Last = obj(info["last_token_usage"])
		t.Context = map[string]any{"used": t.Last["input_tokens"], "window": info["model_context_window"], "estimated": false}
	}
	if agent == "claude" && v["type"] == "assistant" && v["isSidechain"] != true {
		msg := obj(v["message"])
		if key := str(msg["id"]); key != "" {
			usage := obj(msg["usage"])
			var counts [4]float64
			for i, k := range usageKeys {
				counts[i], _ = usage[k].(float64)
			}
			u.seen[key] = counts
			t.Effective.Model = str(msg["model"])
			t.Last = obj(msg["usage"])
			if used, ok := claudeContextUsed(msg); ok {
				t.Context = map[string]any{"used": used, "estimated": false}
			}
		}
	}
}

func (u *usageScan) result() Telemetry {
	t := u.t
	t.Scope = "Main conversation (native history)"
	if len(u.seen) > 0 {
		var sum [4]float64
		for _, counts := range u.seen {
			for i := range sum {
				sum[i] += counts[i]
			}
		}
		t.Total = map[string]any{}
		for i, k := range usageKeys {
			t.Total[k] = sum[i]
		}
	}
	return t
}

// nativeUsage reads usage from the native record. Results are cached by file
// size and time; a record that grows (another client is writing it) is read
// incrementally.
func (m *Manager) nativeUsage(id string) Telemetry {
	t := Telemetry{Scope: "Main conversation (native history)", Estimated: false}
	s, ok := m.catalog.Find(id)
	if !ok {
		return t
	}
	if s.Agent == "dsh" {
		if usage, err := m.catalog.dshUsage(s); err == nil {
			return usage
		}
		return t
	}
	file, ok := m.catalog.record(id)
	if !ok {
		return t
	}
	path := file.Path
	info, e := os.Stat(path)
	if e != nil {
		return t
	}
	key := "history_usage:" + id
	// The version prefix invalidates summaries cached by older builds.
	stamp := fmt.Sprintf("v2:%d:%d", info.Size(), info.ModTime().UnixNano())
	if file.Zstd {
		stamp = "z" + stamp
	}
	m.usageMu.Lock()
	u := m.usage[id]
	m.usageMu.Unlock()
	if u == nil {
		var cached struct {
			Stamp string
			Data  Telemetry
		}
		m.store.cacheGet(key, &cached)
		if cached.Stamp == stamp {
			return cached.Data
		}
		if file.Zstd {
			return m.compressedUsage(id, s.Agent, file, info.ModTime(), stamp, key)
		}
		m.usageMu.Lock()
		if m.usage == nil {
			m.usage = map[string]*usageScan{}
		}
		if u = m.usage[id]; u == nil {
			// A few sessions are followed at once: the least recently
			// read gives way.
			if len(m.usage) >= maxUsageScans {
				oldest := ""
				for k, v := range m.usage {
					if oldest == "" || v.used.Before(m.usage[oldest].used) {
						oldest = k
					}
				}
				delete(m.usage, oldest)
			}
			u = &usageScan{seen: map[string][4]float64{}}
			m.usage[id] = u
		}
		m.usageMu.Unlock()
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	u.used = time.Now()
	if u.stamp == stamp {
		return u.last
	}
	if info.Size() < u.offset {
		// Rewritten or truncated: start over.
		u.offset, u.t, u.seen = 0, Telemetry{}, map[string][4]float64{}
	}
	f, e := os.Open(path)
	if e != nil {
		return t
	}
	defer f.Close()
	if u.scan(f, s.Agent) != nil {
		return t
	}
	t = u.result()
	t.Updated = info.ModTime().UTC().Format(time.RFC3339)
	u.stamp, u.last = stamp, t
	m.store.cacheSet(key, struct {
		Stamp string
		Data  Telemetry
	}{stamp, t})
	return t
}

// One compressed record is read at a time: the largest decompress to
// gigabytes.
var compressedReads = make(chan struct{}, 1)

// Sessions whose usage is read from their records as they grow.
const maxUsageScans = 8

// compressedUsage reads usage from a compressed record in the background,
// once: it does not change, so the summary is kept until it does. Until
// then the telemetry says it is being read.
func (m *Manager) compressedUsage(id, agent string, file recordFile, mod time.Time, stamp, key string) Telemetry {
	m.usageMu.Lock()
	if m.usageReading == nil {
		m.usageReading = map[string]time.Time{}
	}
	busy := !m.usageReading[id].IsZero()
	// When the page last asked: a read nobody waits for any more is
	// skipped when its turn comes (the next look asks again).
	m.usageReading[id] = time.Now()
	m.usageMu.Unlock()
	if !busy {
		go func() {
			defer func() {
				m.usageMu.Lock()
				delete(m.usageReading, id)
				m.usageMu.Unlock()
			}()
			compressedReads <- struct{}{}
			defer func() { <-compressedReads }()
			m.usageMu.Lock()
			asked := m.usageReading[id]
			m.usageMu.Unlock()
			if time.Since(asked) > 30*time.Second {
				return
			}
			r, err := file.open()
			if err != nil {
				return
			}
			defer r.Close()
			u := &usageScan{seen: map[string][4]float64{}}
			if _, err := eachRecordLine(r, true, func(line []byte) bool { return usageLine(line, agent) }, func(line []byte) { u.add(line, agent) }); err != nil {
				return
			}
			t := u.result()
			t.Updated = mod.UTC().Format(time.RFC3339)
			m.store.cacheSet(key, struct {
				Stamp string
				Data  Telemetry
			}{stamp, t})
		}()
	}
	return Telemetry{Scope: "Main conversation (native history)", Reading: true}
}

// claudeInitInfo is what Claude's system/init lists for one directory.
type claudeInitInfo struct {
	Skills   []string `json:"skills"`
	Terminal []string `json:"terminal"`
}

// claudeInit returns the skills Claude lists for cwd: from the last managed
// turn there, or else from a probe that runs the local /context command
// without saving a session (no model call: verified cost 0, no transcript).
func (m *Manager) claudeInit(cwd string) claudeInitInfo {
	var info claudeInitInfo
	key := m.claudeInitKey(cwd)
	m.store.cacheGet(key, &info)
	if info.Skills != nil {
		return info
	}
	run, err := m.cli("claude")
	if err != nil {
		return info
	}
	if probed, err := probeClaudeInit(run, cwd); err == nil {
		info = probed
		m.store.cacheSet(key, info)
	}
	return info
}

// claudeInitKey keeps what Claude lists per directory, and per program and
// home when Settings chose them: skills and commands come from the home.
func (m *Manager) claudeInitKey(cwd string) string {
	if k := m.cacheKey("claude"); k != "" {
		return "claude-init:" + k + ":" + cwd
	}
	return "claude-init:" + cwd
}

func probeClaudeInit(run agentRun, cwd string) (claudeInitInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := run.command("-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--no-session-persistence", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`)
	cmd.Dir = cwd
	in, err := cmd.StdinPipe()
	if err != nil {
		return claudeInitInfo{}, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return claudeInitInfo{}, err
	}
	group, err := startGroup(cmd)
	if err != nil {
		return claudeInitInfo{}, err
	}
	unwatch := group.killOn(ctx)
	defer func() { in.Close(); unwatch(); group.Kill(group.PIDs()); _ = cmd.Wait(); group.Release() }()
	enc := json.NewEncoder(in)
	_ = enc.Encode(map[string]any{"type": "control_request", "request_id": "init", "request": map[string]any{"subtype": "initialize"}})
	_ = enc.Encode(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "/context"}, "parent_tool_use_id": nil, "session_id": ""})
	scan := newLineReader(out)
	for scan.Scan() {
		var v map[string]any
		if json.Unmarshal(scan.Bytes(), &v) == nil && v["type"] == "system" && v["subtype"] == "init" {
			return claudeInitInfo{Skills: strs(v["skills"]), Terminal: strs(v["terminal_slash_commands"])}, nil
		}
	}
	return claudeInitInfo{}, errors.New("claude did not report its skills")
}

// codexSkills keeps the enabled skills from a skills/list result.
func codexSkills(listed map[string]any) []any {
	out := []any{}
	for _, entry := range asList(listed["data"]) {
		for _, raw := range asList(obj(entry)["skills"]) {
			sk := obj(raw)
			if sk["enabled"] == false || str(sk["name"]) == "" {
				continue
			}
			out = append(out, map[string]any{"name": sk["name"], "description": sk["description"], "path": sk["path"]})
		}
	}
	return out
}

func strs(v any) []string {
	out := []string{}
	for _, x := range asList(v) {
		if s, ok := x.(string); ok {
			out = append(out, s)
		}
	}
	return out
}

// claudeModeReported follows a permission mode Claude Code reports. When it
// leaves auto mode on its own (the model, plan, fast mode or a failing safety
// check no longer allow it), the session's setting follows, so the next turn
// does not ask for auto mode again (m.mu held).
func (m *Manager) claudeModeReported(r *runtime, mode string) {
	r.effective.Mode, r.effective.Permissions = claudePermissionOptions(mode)
	if mode == r.requestedMode || mode == "auto" || mode == "plan" || r.applied.Permissions != "auto" || r.applied.Mode == "plan" {
		return
	}
	_, permissions := claudePermissionOptions(mode)
	o := m.options(r.session.ID)
	o.Permissions = permissions
	_ = m.store.setting("options:"+r.session.ID, o)
	r.applied.Permissions = permissions
	m.emit(r.session.ID, "notice", map[string]any{"text": "Claude Code left auto mode; approvals will ask you."})
}

// rpcLimit bounds the wait for a control reply that should come at once.
const rpcLimit = 20 * time.Second

func rpcTimeout(method string) time.Duration {
	if method == "side_question" {
		return 12 * time.Minute
	}
	// Answered when the side answer ends, which no clock decides (side.go):
	// dsh's and agy's.
	if method == "side/prompt" || method == "session/prompt" {
		return 24 * time.Hour
	}
	// Only an early start for settings the next turn carries anyway; a CLI
	// that does not answer must not hold up /goal.
	if method == "thread/settings/update" {
		return 5 * time.Second
	}
	return rpcLimit
}
