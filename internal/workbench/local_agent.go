package workbench

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The agents' own commands (docs/architecture.md#routines): an agent in a session runs
// `agent-workbench routine add …` or `assistant send …`, which call
// /api/local/* here. Only this computer may call them, with the token the
// workbench writes to <data dir>/agent-token at every start; the engines
// learn where to find it from the variables below.

const (
	agentTokenFile = "agent-token"
	agentHeader    = "X-Workbench-Agent"
	// What an engine's environment carries for the command.
	EnvBin     = "MAGI_DOCK_BIN"
	EnvDataDir = "MAGI_DOCK_DATA_DIR"
	EnvSession = "MAGI_DOCK_SESSION"
	// Limits on what agents schedule.
	agentRoutinesMax   = 20
	agentMinMinutes    = 15
	agentMessageMax    = 8 << 10
	agentMessagePrefix = "[From another session: "
)

// legacyEnv names the Agent Workbench variable each one replaces. Engines
// still get both, so scripts and assistant rules written before the rename
// keep working; the legacy names are deprecated.
var legacyEnv = map[string]string{
	EnvBin:     "AGENT_WORKBENCH_BIN",
	EnvDataDir: "AGENT_WORKBENCH_DATA_DIR",
	EnvSession: "AGENT_WORKBENCH_SESSION",
	EnvMailbox: "AGENT_WORKBENCH_MAILBOX",
}

// LegacyEnv is the deprecated Agent Workbench name of an Env* variable.
func LegacyEnv(name string) string { return legacyEnv[name] }

// Getenv reads an Env* variable, falling back to its legacy name: an engine
// started by a workbench from before the rename carries only that one.
func Getenv(name string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	if legacy := legacyEnv[name]; legacy != "" {
		return os.Getenv(legacy)
	}
	return ""
}

// withEngineEnv sets an Env* variable under its name and its legacy one.
func withEngineEnv(env []string, name, value string) []string {
	return withEnv(withEnv(env, name, value), legacyEnv[name], value)
}

// engineEnv adds what the magi-dock / agent-workbench command needs to an
// engine's environment.
func (m *Manager) engineEnv(env []string, session string) []string {
	if env == nil {
		env = os.Environ()
	}
	if bin, err := os.Executable(); err == nil {
		env = withEngineEnv(env, EnvBin, bin)
		if dir := m.commandDir(bin); dir != "" {
			env = prependPath(env, dir)
		}
	}
	env = withEngineEnv(env, EnvDataDir, m.store.dir)
	if box := mailboxDir(m.store.dir); box != "" {
		env = withEngineEnv(env, EnvMailbox, box)
	}
	return withEngineEnv(env, EnvSession, session)
}

// commandLink guards the links commandDir keeps up to date.
var commandLink sync.Mutex

// commandDir is a folder holding only magi-dock and its compatibility name
// agent-workbench, both pointing to the running binary, so that either name
// in a session is always this workbench (Claude's allow rules name them,
// claudeMessageRules) without putting the rest of its folder, such as
// ~/.local/bin, ahead of the user's PATH. Links, or hard links where links
// need privileges (Windows); failing both, the binary's own folder when it
// bears one of the names; else nothing.
func (m *Manager) commandDir(bin string) string {
	names := []string{DefaultInstance, LegacyInstance}
	if goruntime.GOOS == "windows" {
		names = []string{DefaultInstance + ".exe", LegacyInstance + ".exe"}
	}
	dir := filepath.Join(m.store.dir, "bin")
	commandLink.Lock()
	defer commandLink.Unlock()
	if os.MkdirAll(dir, 0o755) == nil {
		ok := true
		for _, name := range names {
			link := filepath.Join(dir, name)
			if sameFile(link, bin) {
				continue
			}
			_ = os.Remove(link)
			if os.Symlink(bin, link) != nil && os.Link(bin, link) != nil {
				ok = false
			}
		}
		if ok {
			return dir
		}
	}
	base := filepath.Base(bin)
	for _, name := range names {
		if base == name {
			return filepath.Dir(bin)
		}
	}
	return ""
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// prependPath puts dir first on env's PATH (Path on Windows, whose names
// ignore case).
func prependPath(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	key, value := "PATH", ""
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		if k == "PATH" || goruntime.GOOS == "windows" && strings.EqualFold(k, "PATH") {
			key, value = k, v
			continue
		}
		out = append(out, e)
	}
	if value != "" {
		dir += string(os.PathListSeparator) + value
	}
	return append(out, key+"="+dir)
}

// AgentRoutineRequest is a routine an agent asks for.
type AgentRoutineRequest struct {
	// The session asking (MAGI_DOCK_SESSION); empty from a terminal.
	Caller  string `json:"caller"`
	Name    string `json:"name"`
	Message string `json:"message"`
	// this | an assistant's folder | a session id
	To    string   `json:"to"`
	Daily string   `json:"daily,omitempty"`
	Days  []string `json:"days,omitempty"`
	Every string   `json:"every,omitempty"`
	Cron  string   `json:"cron,omitempty"`
	At    string   `json:"at,omitempty"`
}

// callerSession is the session an id names now: the id it started with is
// replaced by the native one.
func (m *Manager) callerSession(id string) (Session, bool) {
	if id == "" {
		return Session{}, false
	}
	m.mu.Lock()
	r := m.find(id)
	var s Session
	if r != nil {
		s = r.session
	}
	m.mu.Unlock()
	if r != nil {
		return s, true
	}
	return m.sessionNow(id)
}

// agentTarget is where "--to" sends: this session (or, in a continuous
// assistant's folder, that assistant, whose topic changes), an assistant,
// or a session.
func (m *Manager) agentTarget(to, caller string) (*RoutineTarget, error) {
	to = strings.TrimSpace(to)
	if to == "" || to == "this" {
		s, ok := m.callerSession(caller)
		if !ok {
			return nil, errors.New(`--to this works only inside a workbench session; name an assistant or a session id`)
		}
		for _, a := range m.Assistants() {
			if a.Path == s.Cwd && a.Sessions == "continuous" && a.Error == "" {
				return &RoutineTarget{Kind: "assistant", Assistant: a.Dir}, nil
			}
		}
		return &RoutineTarget{Kind: "session", Session: s.ID}, nil
	}
	if a, err := m.assistant(to); err == nil {
		return &RoutineTarget{Kind: "assistant", Assistant: a.Dir}, nil
	}
	if s, ok := m.callerSession(to); ok {
		return &RoutineTarget{Kind: "session", Session: s.ID}, nil
	}
	return nil, fmt.Errorf("--to %q: not an assistant or a session", to)
}

// AgentRoutine makes a message routine an agent asked for. It never runs a
// command, runs at most every agentMinMinutes, and an agent has at most
// agentRoutinesMax switched on.
func (m *Manager) AgentRoutine(req AgentRoutineRequest) (Routine, error) {
	when, err := FileRoutine{Daily: req.Daily, Days: req.Days, Every: req.Every, At: req.At, Cron: req.Cron}.when()
	if err != nil {
		return Routine{}, err
	}
	if when.Kind == "interval" && when.Minutes < agentMinMinutes {
		return Routine{}, fmt.Errorf("--every: at least %d minutes", agentMinMinutes)
	}
	if when.Kind == "cron" {
		if gap, err := cronGap(when.Cron, time.Now()); err != nil || gap < agentMinMinutes*time.Minute {
			return Routine{}, fmt.Errorf("--cron: at most every %d minutes", agentMinMinutes)
		}
	}
	if strings.TrimSpace(req.Message) == "" {
		return Routine{}, errors.New("--message is missing")
	}
	if len(req.Message) > agentMessageMax {
		return Routine{}, fmt.Errorf("--message: at most %d bytes", agentMessageMax)
	}
	target, err := m.agentTarget(req.To, req.Caller)
	if err != nil {
		return Routine{}, err
	}
	by := "agent:cli"
	if s, ok := m.callerSession(req.Caller); ok {
		by = "agent:" + s.ID
	}
	list, err := m.store.routines()
	if err != nil {
		return Routine{}, err
	}
	on := 0
	for _, v := range list {
		if v.CreatedBy == by && v.Enabled {
			on++
		}
	}
	if on >= agentRoutinesMax {
		return Routine{}, fmt.Errorf("this session has %d routines switched on already; remove one first (routine rm)", on)
	}
	return m.SaveRoutine(Routine{Name: strings.TrimSpace(req.Name), Message: req.Message, Enabled: true, When: when, Target: target, CreatedBy: by})
}

// RemoveAgentRoutine deletes a routine an agent made; the others are the
// user's, changed in the page or in their file.
func (m *Manager) RemoveAgentRoutine(id string) error {
	v, err := m.store.routine(id)
	if err != nil {
		return errors.New("no such routine")
	}
	if !strings.HasPrefix(v.CreatedBy, "agent:") {
		return errors.New("only routines an agent made can be removed here; the user changes the others in Settings → Routines")
	}
	return m.DeleteRoutine(id)
}

// AgentSend gives an assistant a message from a session, labelled so the
// receiving agent knows nobody typed it.
func (m *Manager) AgentSend(caller, dir, text string) (Session, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return Session{}, errors.New("the message is empty")
	}
	if len(text) > agentMessageMax {
		return Session{}, fmt.Errorf("the message: at most %d bytes", agentMessageMax)
	}
	res, err := m.AgentAsk(AgentMessageRequest{Caller: caller, To: dir, Text: text})
	if err != nil {
		return Session{}, err
	}
	return Session{ID: res.Message.ToSession}, nil
}

// fromLabel starts a message one session hands another: who sent it, so
// the receiving agent knows nobody typed it.
func (m *Manager) fromLabel(caller string) string {
	from := "a terminal"
	if s, ok := m.callerSession(caller); ok {
		from = s.Title
		for _, a := range m.Assistants() {
			if a.Path == s.Cwd {
				from = a.Name + ": " + s.Title
			}
		}
	}
	return agentMessagePrefix + strings.ReplaceAll(strings.ReplaceAll(from, "]", ")"), "\n", " ") + "]\n\n"
}

// AgentNewSession starts a session the user asked an assistant for (the
// start-session skill, docs/architecture.md#separate-sessions): an ordinary session in dir with the
// user's new-session settings and the assistant's message as its first.
// Only an assistant's session may ask, not a terminal or another session.
func (m *Manager) AgentNewSession(caller, dir, agent, title, text string) (Session, error) {
	from, ok := m.callerSession(caller)
	assistant := false
	if ok {
		for _, a := range m.Assistants() {
			if a.Path == from.Cwd {
				assistant = true
			}
		}
	}
	if !assistant {
		return Session{}, errors.New("only an assistant starts sessions this way, when the user asks it to; start one from the page instead")
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return Session{}, errors.New("the first message is empty")
	}
	if len(text) > agentMessageMax {
		return Session{}, fmt.Errorf("the first message: at most %d bytes", agentMessageMax)
	}
	if strings.TrimSpace(dir) == "" {
		return Session{}, errors.New("--folder is missing")
	}
	if agent == "" {
		agent = from.Agent
	}
	named := strings.TrimSpace(title)
	if named == "" {
		named = text
	}
	return m.createWithMessage(agent, dir, strings.TrimSpace(title), named, m.fromLabel(caller)+text, nil, nil, "")
}

// AgentNewAssistant makes an assistant an agent proposed and the user
// approved (the create-assistant skill): the agent setup would choose and a
// session per request unless given. It never replaces a folder; the agent
// writes its procedure next.
func (m *Manager) AgentNewAssistant(name, dir, agent, sessions string) (Assistant, error) {
	if agent == "" {
		if agent = m.defaultAgent(); agent == "" {
			return Assistant{}, errors.New("no agent is installed")
		}
	}
	if sessions == "" {
		sessions = "per-task"
	}
	return m.NewAssistant(name, dir, agent, sessions)
}

// localAgentAPI serves /api/local/(routines[/{id}] | assistants/{dir}/send |
// sessions)
// to the command on this computer.
func (s *Server) localAgentAPI(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	// A tunnel or proxy on this computer forwards others' requests from
	// loopback; they carry these headers, the command never does.
	forwarded := r.Header.Get("Cf-Connecting-Ip") != "" || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("Forwarded") != "" || r.Header.Get("Origin") != ""
	got := r.Header.Get(agentHeader)
	if !localAddress(net.ParseIP(host)) || forwarded || s.agentToken == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.agentToken)) != 1 {
		http.Error(w, "forbidden", 403)
		return
	}
	m := s.Manager
	rest := strings.TrimPrefix(r.URL.Path, "/api/local/")
	parts := strings.Split(rest, "/")
	switch {
	case rest == "routines" && r.Method == "GET":
		list, err := m.Routines()
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, list)
	case rest == "routines" && r.Method == "POST":
		var req AgentRoutineRequest
		if err := decode(w, r, &req); err != nil {
			bad(w, err)
			return
		}
		v, err := m.AgentRoutine(req)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, v)
	case len(parts) == 2 && parts[0] == "routines" && r.Method == "DELETE":
		if err := m.RemoveAgentRoutine(parts[1]); err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	case rest == "approvals/log" && r.Method == "GET":
		days, _ := strconv.Atoi(r.URL.Query().Get("days"))
		if days <= 0 {
			days = 7
		}
		list, err := m.ApprovalLogSince(days)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, list)
	case rest == "approvals/suggest" && r.Method == "GET":
		list, err := m.SuggestApprovalRules()
		if err != nil {
			bad(w, err)
			return
		}
		text := ""
		for _, rule := range list {
			text += ruleText(rule)
		}
		writeJSON(w, map[string]any{"rules": list, "toml": text})
	case rest == "assistants" && r.Method == "POST":
		var v struct{ Name, Dir, Agent, Sessions string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		a, err := m.AgentNewAssistant(v.Name, v.Dir, v.Agent, v.Sessions)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"assistant": a})
	case rest == "assistants/memory" && r.Method == "POST":
		// The user asked to update memory: from this conversation when it
		// keeps the wiki, else Moss's ongoing one.
		var v struct{ Caller string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		dir, session := "main", ""
		if s, ok := m.callerSession(v.Caller); ok {
			for _, a := range m.Assistants() {
				if a.Path == s.Cwd && a.Memory == "wiki" {
					dir, session = a.Dir, s.ID
				}
			}
		}
		started, err := m.IngestNow(dir, session)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"started": started})
	case rest == "sessions" && r.Method == "POST":
		var v struct{ Caller, Dir, Agent, Title, Text string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		session, err := m.AgentNewSession(v.Caller, v.Dir, v.Agent, v.Title, v.Text)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, session)
	case rest == "assistants/catalog" && r.Method == "GET":
		u := r.URL.Query().Get("url")
		if u == "" {
			u = m.catalogSources()[0].URL
		}
		list, err := m.CatalogEntries(u)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"catalog": u, "assistants": list})
	case rest == "assistants/clone" && r.Method == "POST":
		// The user's own repository of assistants (repo_clone.go): Moss's
		// to do, or the user's in a terminal; not an assistant that reads
		// outside content (its routines would run here at once).
		var v struct{ URL, Caller string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		if v.Caller != "" {
			s, ok := m.callerSession(v.Caller)
			main, err := m.assistant("main")
			if !ok || err != nil || filepath.Clean(s.Cwd) != filepath.Clean(main.Path) {
				http.Error(w, "only Moss sets up the user's repository: ask Moss", http.StatusForbidden)
				return
			}
		}
		out, err := m.UseRepository(v.URL)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, out)
	case rest == "assistants/install" && r.Method == "POST":
		var v struct{ Catalog, Path, Dir, Agent string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		if v.Catalog == "" {
			v.Catalog = m.catalogSources()[0].URL
		}
		a, err := m.InstallAssistant(v.Catalog, v.Path, v.Dir, v.Agent)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, a)
	case len(parts) == 3 && parts[0] == "assistants" && parts[2] == "update" && r.Method == "POST":
		var v struct{ Apply bool }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		u, err := m.UpdateFromCatalog(parts[1], v.Apply, nil, "")
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, u)
	case rest == "assistants/reload" && r.Method == "POST":
		// An agent changed an assistant.toml: apply it now (docs/architecture.md#moss-and-memory). As
		// at start, installed assistants' missing definitions come back.
		m.reloadShared()
		m.assistantsChanged()
		m.rt.poke()
		writeJSON(w, map[string]any{"assistants": len(m.Assistants())})
	case len(parts) == 3 && parts[0] == "assistants" && parts[2] == "send" && r.Method == "POST":
		var v struct{ Caller, Text string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		session, err := m.AgentSend(v.Caller, parts[1], v.Text)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, session)
	case rest == "messages" && r.Method == "POST":
		var req AgentMessageRequest
		if err := decode(w, r, &req); err != nil {
			bad(w, err)
			return
		}
		v, err := m.AgentAsk(req)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, v)
	case len(parts) == 2 && parts[0] == "messages" && r.Method == "GET":
		v, err := m.AgentMessageNow(parts[1])
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, v)
	case len(parts) == 3 && parts[0] == "messages" && parts[2] == "reply" && r.Method == "POST":
		var v struct{ Caller, Text string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		msg, err := m.AgentReply(v.Caller, parts[1], v.Text)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, msg)
	case rest == "targets" && r.Method == "GET":
		list, err := m.AgentTargets(r.URL.Query().Get("all") == "1")
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, list)
	default:
		http.NotFound(w, r)
	}
}

// writeAgentToken makes a new token for the command; an older one stops
// working.
func (s *Server) writeAgentToken() error {
	s.agentToken = token()
	return writePrivateFile(s.Manager.store.dir, agentTokenFile, []byte(s.agentToken))
}
