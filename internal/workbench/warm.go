package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sync"
	"time"
)

// Engines started while a message is being written (docs/architecture.md#warm-start).
// Antigravity signs in and reads its models on the first session request of
// each process (about 3 s), and Codex starts its MCP servers with the
// thread: done while the user types, the message need not wait for them. dsh
// takes a second to come up.
// Claude is ready in a few hundred milliseconds and is left alone.

// warmIdle is how long a spare engine waits for its message after the last
// sign of writing.
var warmIdle = 2 * time.Minute

func warms(agent string) bool { return agent != "claude" }

// spare is an engine for a session that does not exist yet: started with the
// folder and settings of the box being written in, never listed, and handed
// to the session its message creates. What it says before that is kept and
// given to the session, so the session sees a start like any other.
type spare struct {
	id          string // the first id of the session it becomes
	agent, cwd  string
	permissions string
	run         agentRun
	proc        Process
	expiry      *time.Timer // under Manager.mu

	// mu is taken before Manager.mu, never after it.
	mu     sync.Mutex
	heard  []map[string]any
	target func(map[string]any)
	exit   func(error)
	ended  bool
	err    error
}

func (sp *spare) message(v map[string]any) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	switch str(v["id"]) {
	case "init":
		if v["error"] == nil {
			sp.initialized()
		}
	case "warm":
		// The answer to the warm-up is nobody else's.
		return
	}
	if sp.target != nil {
		sp.target(v)
		return
	}
	sp.heard = append(sp.heard, v)
}

// initialized goes on to what takes the time (sp.mu held).
func (sp *spare) initialized() {
	if sp.agent == "codex" {
		_ = sp.proc.Input(map[string]any{"method": "initialized"})
		_ = sp.proc.Input(map[string]any{"id": "thread", "method": "thread/start", "params": codexThreadParams(sp.cwd, sp.permissions)})
	} else if sp.agent == "agy" && sp.target == nil {
		// Any session request makes agy sign in; this one leaves no
		// conversation behind if the message is never sent.
		_ = sp.proc.Input(map[string]any{"jsonrpc": "2.0", "id": "warm", "method": "session/list", "params": map[string]any{}})
	}
}

func (sp *spare) exited(err error) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	sp.ended, sp.err = true, err
	if sp.exit != nil {
		sp.exit(err)
	}
}

// attach gives the session what the engine said so far, then what it says.
func (sp *spare) attach(target func(map[string]any), exit func(error)) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	for _, v := range sp.heard {
		target(v)
	}
	sp.heard, sp.target, sp.exit = nil, target, exit
	if sp.ended {
		exit(sp.err)
	}
}

// codexThreadParams are a Codex thread's settings from its start.
func codexThreadParams(cwd, permissions string) map[string]any {
	params := map[string]any{"cwd": cwd, "approvalPolicy": "on-request", "sandbox": "workspace-write"}
	// The reviewer from the start, so turns Codex starts itself (a goal)
	// already have it.
	if permissions == codexAutoReview {
		params["approvalsReviewer"] = "auto_review"
	} else if permissions != "" {
		params["approvalsReviewer"] = "user"
	}
	return params
}

func codexInitializeRequest() map[string]any {
	return map[string]any{"id": "init", "method": "initialize", "params": map[string]any{"clientInfo": map[string]any{"name": "magi_dock", "title": "Magi Dock", "version": "0.1.0"}, "capabilities": map[string]any{"experimentalApi": true}}}
}

// sessionFolder is a session's folder as the CLIs record it.
func sessionFolder(cwd string) (string, error) {
	abs, err := filepath.Abs(expandHome(cwd))
	if err != nil {
		return "", err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return "", err
	}
	if info, err := os.Stat(abs); err != nil || !info.IsDir() {
		return "", errors.New("working directory does not exist")
	}
	return abs, nil
}

// WarmNew starts an engine for a new session being written, or keeps the one
// there is. One at most: another folder, agent or permission replaces it.
func (m *Manager) WarmNew(agent, cwd string, chosen *Options) error {
	if !warms(agent) {
		return nil
	}
	abs, err := sessionFolder(cwd)
	if err != nil {
		return err
	}
	options := m.newSessionDefaults(agent)
	if chosen != nil {
		options = *chosen
	}
	run, err := m.cli(agent)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return nil
	}
	if sp := m.spare; sp != nil && sp.fits(agent, abs, options.Permissions, run) {
		sp.expiry.Reset(warmIdle)
		return nil
	}
	m.dropSpare(m.spare)
	m.agentFilesFor(abs)
	sp := &spare{id: token()[:24], agent: agent, cwd: abs, permissions: options.Permissions, run: run}
	launched := Session{ID: sp.id, Agent: agent, Cwd: abs, Workspace: workspaceNamespace(abs), Status: "sleeping", run: run}
	launched.run.Env = m.engineEnv(run.Env, sp.id)
	m.dshScheduleEnv(&launched.run, launched)
	if sp.proc, err = m.startEngine(launched, sp.message, func(err error) {
		sp.exited(err)
		m.spareEnded(sp)
	}); err != nil {
		return err
	}
	m.spare = sp
	sp.expiry = time.AfterFunc(warmIdle, func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.dropSpare(sp)
	})
	first := codexInitializeRequest()
	switch agent {
	case "agy":
		first = agyInitializeRequest()
	case "dsh":
		first = dshInitializeRequest()
	}
	if err := sp.proc.Input(first); err != nil {
		m.dropSpare(sp)
		return err
	}
	return nil
}

func (sp *spare) fits(agent, cwd, permissions string, run agentRun) bool {
	return sp.agent == agent && sp.cwd == cwd && (agent != "codex" || sp.permissions == permissions) && reflect.DeepEqual(sp.run, run)
}

// takeSpare hands over the engine started for this session, if there is one.
func (m *Manager) takeSpare(agent, cwd, permissions string) *spare {
	if !warms(agent) {
		return nil
	}
	abs, err := sessionFolder(cwd)
	if err != nil {
		return nil
	}
	run, err := m.cli(agent)
	if err != nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	sp := m.spare
	if sp == nil || !sp.fits(agent, abs, permissions, run) {
		return nil
	}
	sp.expiry.Stop()
	m.spare = nil
	return sp
}

// dropSpare stops a spare engine that is still waiting (m.mu held).
func (m *Manager) dropSpare(sp *spare) {
	if sp == nil || m.spare != sp {
		return
	}
	m.spare = nil
	if sp.expiry != nil {
		sp.expiry.Stop()
	}
	go sp.proc.Stop()
}

// spareEnded forgets a spare whose engine exited by itself.
func (m *Manager) spareEnded(sp *spare) {
	// Not on the caller's goroutine: a launch that fails at once may report
	// it while m.mu is held.
	go func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.spare == sp {
			m.spare = nil
			if sp.expiry != nil {
				sp.expiry.Stop()
			}
		}
	}()
}

// releaseSpare stops the spare a session was given but never started with.
func (m *Manager) releaseSpare(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil && r.spare != nil {
		go r.spare.proc.Stop()
		r.spare = nil
	}
}

// Warm wakes a sleeping session's engine while a message to it is written.
// Quietly: the session shows as asleep until the engine is ready, and
// nothing is said when it cannot be woken (sending says why).
func (m *Manager) Warm(id string) {
	if m.findUnlocked(id) == nil && m.Attach(id) != nil {
		return
	}
	m.mu.Lock()
	r := m.find(id)
	if r == nil || !warms(r.session.Agent) || r.session.NativeID == "" || r.session.Status == "error" {
		m.mu.Unlock()
		return
	}
	if r.proc != nil {
		// Writing keeps it awake.
		r.last = time.Now()
		m.mu.Unlock()
		return
	}
	// Codex goes on with an active goal as soon as it wakes: only a message
	// may do that.
	var g *Goal
	m.store.readSetting("goal:"+r.session.ID, &g)
	m.mu.Unlock()
	if g != nil && g.Status == "active" {
		return
	}
	_ = m.start(id, true)
}

// EngineStart is how far the engine of a session being created is.
type EngineStart struct {
	// "starting", "mcp" (Codex's MCP servers) or "" (no such engine).
	Phase      string   `json:"phase"`
	McpDone    int      `json:"mcpDone,omitempty"`
	McpTotal   int      `json:"mcpTotal,omitempty"`
	McpWaiting []string `json:"mcpWaiting,omitempty"`
}

// EngineStarting reports on the newest session starting in a folder: the
// page that creates one has no id for it until the engine is up.
func (m *Manager) EngineStarting(agent, cwd string) EngineStart {
	var out EngineStart
	abs, err := sessionFolder(cwd)
	if err != nil {
		return out
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	var last time.Time
	for _, r := range m.sessions {
		if r.proc == nil || r.turn || r.session.Agent != agent || r.session.Cwd != abs || r.session.Status != "starting" || r.last.Before(last) {
			continue
		}
		last, out = r.last, EngineStart{Phase: "starting"}
		if r.phase == "mcp" {
			out.Phase = "mcp"
			out.McpDone, out.McpTotal = mcpProgress(r)
			out.McpWaiting = mcpWaiting(r)
		}
	}
	return out
}

// mcpWaiting names the MCP servers still starting.
func mcpWaiting(r *runtime) []string {
	var names []string
	for name, status := range r.mcp {
		if status == "starting" {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}
