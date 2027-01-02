package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var Service = DefaultInstance + ".service"

type Process interface {
	Input(any) error
	Stop() error
}

// processOwner is a running engine that knows which processes are its own,
// so a Claude engine it runs is not mistaken for another client.
type processOwner interface{ Owns(pid int) bool }
type Launch func(Session, func(map[string]any), func(error)) (Process, error)
type runtime struct {
	rpc                   map[string]chan map[string]any
	effective             Options
	applied               Options
	baseline              float64
	configuring           bool
	total, usage, context map[string]any
	samples               []sample
	turnOut               float64   // estimated output tokens this turn
	phase                 string    // what the running turn is doing
	retrySince            time.Time // a Codex reconnect waited on since (progress.go)
	began                 time.Time
	average               float64
	session               Session
	proc                  Process
	spare                 *spare // an engine to start with (warm.go)
	spared                bool   // the engine was a spare
	pending               map[string]any
	ready                 bool
	turn                  bool
	turnID                string
	generation            int
	mcp                   map[string]string
	last                  time.Time
	previews              map[string]*Preview
	buf                   delta
	bufTimer              *time.Timer
	agyDeltaSeg           int
	agyDeltaChan          string
	closedForks           map[string]bool
	queue                 []queued
	queuePaused           bool
	interrupted           bool
	// codex: a stop asked before Codex named the turn, sent once it does.
	stopAsked bool
	// agy: a plan handed back this turn, a goal cancel sent (agy_markers.go).
	agyPlanHandedBack, agyGoalCancelling bool
	// agy: the turn's session/prompt requests not answered yet, in the order
	// sent; the last one's answer ends the turn. A steer is another prompt
	// (steer.go), kept with its message to queue again if agy refuses it.
	agyPrompts []string
	agySteers  map[string]agySteer // dsh's too
	// dsh reports a turn of its own running (dsh_engine.go).
	dshTurn bool
	// dsh: the message the running turn was asked with, whether the last
	// turn was stopped or failed, and a goal the user set that dsh has not
	// started on.
	dshPrompt           string
	dshStopped, dshGoal bool
	// Changes of the settings go one at a time (changeOptions).
	optionsMu sync.Mutex
	// A queued message is on its way to the engine.
	dispatching bool
	// dsh: the side chats opened in this engine, whose records are deleted
	// after it exits.
	dshSides []string
	// Agents' messages steered into the running turn (steer.go): it
	// handles them too, for the limits on asks (handlingMessages).
	steeredTags []string
	// The running turn was started by the engine itself (a background task
	// ended, a goal), not by a message: its last words count for the
	// messages the session has not replied to (noteLastWords).
	selfTurn bool
	// Claude: what the CLI advertised on system/init (send-now steering).
	caps map[string]bool
	// Claude: steered messages, by uuid, that no turn has answered yet.
	steering map[string]*steered
	// Codex: the last turn/start sent, to send again without auto-review if
	// Codex refuses it.
	turnRequest map[string]any
	// Claude: the permission mode last sent, to tell the CLI's own mode
	// changes from ours.
	requestedMode string
	// The session's /goal (also kept in the store for the page); Claude's
	// is read from its JSONL (goal.go).
	goal      *Goal
	goalScan  *claudeGoalScan
	goalTimer *time.Timer
	// Codex: the goal has been read since the engine started; settings
	// syncs go one at a time (codexSyncSettings).
	goalRead bool
	syncMu   sync.Mutex
	// A fork's source until its own native session exists (fork.go).
	fork *forkSource
	// Claude would not continue the session under this account, and the
	// user's word that it may (claude_start.go).
	accountRefused, switchAccount bool
	// Codex: an async question awaits an answer; a plan-mode turn ended with
	// a plan that awaits a decision (planSeen: this turn produced one).
	asking, planReady, planSeen bool
	// What the turn waits on, in words, when the phase does not say it: an
	// API retry, a permission check, a hook, an auto-review (progress.go).
	detail, detailKind string
	// Background work (background.go): the agents' tasks by id, the extra
	// processes last seen, Claude output files named before their task
	// ended, and the Codex terminal poll.
	tasks        map[string]*BackgroundTask
	taskSeq      int
	others       []BackgroundTask
	taskOutputs  map[string]string
	terminalPoll *time.Timer
	noTerminals  bool
	// Codex: the terminals of every thread were listed since the last turn,
	// and the subagent threads that may have some.
	terminalsListed bool
	terminalThreads map[string]bool
	// Claude: foreground tasks by their tool_use id (they can move to the
	// background once registered), and moves asked for before that.
	foreground     map[string]string
	wantBackground map[string]bool
	// What the user would likely type next, made after the last turn
	// (suggest.go).
	suggestion string
	// Codex: the subagent threads this thread started, with their paths,
	// and those running a turn now (subagents.go).
	children  map[string]string
	childBusy map[string]bool
	// Codex: what auto-review denied in the latest turn, by review
	// (codex_denials.go).
	denied map[string]map[string]any
	// dsh: the folder of its scheduled tasks, and the conversations they
	// started in this engine (dsh_schedules.go).
	scheduleKey string
	dshRuns     map[string]bool
	// Claude: timers that will wake the session (CronCreate, /loop), and
	// the scheduling calls awaiting their results (schedule.go).
	schedules     map[string]*schedule
	scheduleCalls map[string]scheduleCall
	// The routine run whose message started the running turn (routine.go),
	// and the turn's last reply so far, which becomes the run's report.
	routineRun string
	// Its queue was resumed once by itself for an agent's message after
	// the engine exited (agent_messages.go).
	messageResumed bool
	reply          string
	// Codex: the model check after a compaction (model_check.go).
	check modelCheck
}
type Manager struct {
	// Terminal tabs (terminal.go), made on first use.
	terms terminals
	// Questions sent back to the session that asked (approvals.go).
	forwarded forwardedQuestions
	// closing: the workbench is shutting down (Shutdown); engines it stops
	// then are asleep, not failed.
	sides   map[string]*sideRuntime
	closing bool
	// Sessions and routine runs an update's restart cuts short (continue.go).
	continuing continuing
	runsKept   map[string]*keptRun
	// An engine started for the new session being written (warm.go).
	spare *spare
	// dsh's scheduled tasks, by session (dsh_schedules.go).
	dshSchedules map[string]*dshTasks
	// dsh's account balance as last read, and when (dshBalance).
	dshUsage   map[string]any
	dshUsageAt time.Time
	resetMu    sync.Mutex
	metaMu     sync.Mutex
	metadata   map[string]metadata
	// Probes under way, by key, and the scheduled refresh
	// (options_refresh.go).
	metaLoading map[string]chan struct{}
	optRefresh  optionsRefresh
	// probeMeta stands in for probeMetadata in tests.
	probeMeta func(agent, cwd string, usageOnly bool) metadata
	// Agents' messages are read, changed and written under it.
	msgMu sync.Mutex
	// Since when each message's receiver has been idle without replying
	// (agent_messages.go messageFallback), under idleMu.
	idleMu  sync.Mutex
	msgIdle map[string]time.Time
	// When routines began: agents' messages left before then are recovered.
	started  time.Time
	mu       sync.Mutex
	store    *Store
	sessions map[string]*runtime
	launch   Launch
	idle     time.Duration
	catalog  *NativeCatalog
	changes  *notifier
	prefsMu  sync.Mutex
	// Conversations' newest pages (history_kept.go).
	kept keptPages
	// The Go heap limit set last (memlimit.go).
	memMu    sync.Mutex
	memLimit int64
	activity *ActivityIndex
	// renameCodex renames an unloaded Codex thread; replaced in tests.
	renameCodex func(map[string]any) error
	// codexThread sends one thread request (archive, unarchive, delete)
	// through a short-lived app-server; replaced in tests.
	codexThread func(method string, params map[string]any) error
	// codexThreads sends one thread request for each thread through a
	// single app-server, returning the failures; replaced in tests.
	codexThreads func(method string, threads []string) map[string]error
	// agyClean deletes Antigravity conversations on disk; replaced in tests.
	agyClean func(ids []string) error
	// rpcLimit, when set, replaces the control limit (tests).
	rpcLimit time.Duration
	// terminalRetry, when set, replaces the wait before a retry (tests).
	terminalRetry time.Duration

	// Incremental readers of native records other clients are writing.
	usageMu sync.Mutex
	usage   map[string]*usageScan
	// Sessions whose compressed record is being read for usage, and when
	// the page last asked.
	usageReading map[string]time.Time
	extMu        sync.Mutex
	external     map[string]*externalActivity
	// The host and port preview origins are served on (p-<id>.magi.localhost).
	previewHost string
	previewPort string
	// The agents' programs and homes Settings chose (agents_setup.go).
	agentsMu sync.Mutex
	agents   AgentsSetup
	// Logins under way from the page, and what the CLIs said of their
	// logins (agents_login.go, agents_api.go).
	loginsMu sync.Mutex
	logins   map[string]*loginFlow
	signIns  signInCache
	// Images added in the page for messages (uploads.go).
	uploads *Uploads
	// Routines: the scheduler's state (routine.go).
	rt *routines
	// Each assistant's routine work, one at a time (lane.go).
	ln *lanes
	// Assistants: the files last read, topic changes (assistant.go).
	as assistants
	// Keeping the computer awake, as Settings asks (keepawake.go).
	awake *keepAwake
}

func NewManager(store *Store, launch Launch, idle time.Duration) (*Manager, error) {
	m := &Manager{store: store, launch: launch, idle: idle, sessions: map[string]*runtime{}, changes: newNotifier(), activity: NewActivityIndex(store), uploads: &Uploads{dir: filepath.Join(store.dir, "uploads")}, rt: newRoutines(), ln: newLanes(), awake: newKeepAwake(holdAwake)}
	m.renameCodex, m.codexThread, m.codexThreads = m.codexRename, m.codexThreadRequest, m.codexThreadRequests
	m.agyClean = m.agyCleanConversations
	m.catalog = NewNativeCatalog()
	m.catalog.startCodex = m.startCodexClient
	m.catalog.startAgy = m.startAgyClient
	m.catalog.agyKept = storeAgyHistory{m.store}
	m.catalog.dshKept = storeDshIndex{m.store}
	m.catalog.dshChanges = m.dshStoredChanges
	m.optRefresh.now = make(chan struct{}, 1)
	m.loadAgents()
	m.loadDshSchedules()
	return m, nil
}

// startCodexClient starts a read-only app-server with the chosen codex.
func (m *Manager) startCodexClient(name string) (*codexClient, error) {
	run, err := m.cli("codex")
	if err != nil {
		return nil, err
	}
	return startCodexClientWith(run, name)
}
func (m *Manager) emit(id, kind string, data any) {
	if strings.HasPrefix(id, "side:") {
		m.sideEmit(id, kind, data)
		return
	}
	if _, err := m.store.Append(id, kind, data); err != nil {
		fmt.Fprintln(os.Stderr, "persist event:", err)
	}
	m.changes.Broadcast()
}
func (m *Manager) status(r *runtime, state string) {
	r.session.Status = state
	r.session.Attention = attentionOf(r)
	r.session.Background = backgroundOf(r)
	r.last = time.Now()
	if err := m.store.Save(r.session); err != nil {
		fmt.Fprintln(os.Stderr, "save session:", err)
	}
	m.emit(r.session.ID, "status", r.session)
}
func (m *Manager) Create(agent, cwd, title string) (Session, error) {
	return m.CreateSession(agent, cwd, title, "")
}

// CreateSession registers a new session. A title the user typed becomes the
// native name; otherwise the display title comes from the first message and
// the CLI keeps its own automatic title.
func (m *Manager) CreateSession(agent, cwd, title, first string) (Session, error) {
	return m.createSession(agent, cwd, title, first, nil)
}

// createSession is CreateSession, on the engine already started for it if
// there is one (warm.go).
func (m *Manager) createSession(agent, cwd, title, first string, sp *spare) (Session, error) {
	if !validAgent(agent) {
		return Session{}, errors.New("agent must be codex, claude, agy or an enabled experimental dsh")
	}
	abs, err := sessionFolder(cwd)
	if err != nil {
		return Session{}, err
	}
	explicit := strings.TrimSpace(title) != ""
	if !explicit {
		title = sessionTitle(first)
	}
	if title == "" {
		title = filepath.Base(abs)
	}
	id := token()[:24]
	if sp != nil {
		id = sp.id
	}
	s := Session{ID: id, Agent: agent, Cwd: abs, Workspace: workspaceNamespace(abs), Title: title, Status: "sleeping", ExplicitName: explicit}
	s.Origin = pathOrigin(s.Workspace)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.store.Save(s); err != nil {
		return s, err
	}
	m.sessions[s.ID] = &runtime{session: s, pending: map[string]any{}, previews: map[string]*Preview{}, last: time.Now(), spare: sp}
	m.emit(s.ID, "status", s)
	return s, nil
}

// newSession creates a session with its settings, on the engine started while
// its message was written if spared allows and there is one (warm.go).
func (m *Manager) newSession(agent, cwd, title, named string, options Options, spared bool) (Session, error) {
	var sp *spare
	if spared {
		sp = m.takeSpare(agent, cwd, options.Permissions)
	}
	s, err := m.createSession(agent, cwd, title, named, sp)
	if err != nil {
		if sp != nil {
			go sp.proc.Stop()
		}
		return s, err
	}
	m.store.setting("options:"+s.ID, options)
	return s, nil
}

// createWithMessage starts a new session with its first message and waits
// until the agent has made the native session. named titles it when title
// is empty; options default to the agent's new-session defaults. routine is
// the routine run that sent the message, if any.
func (m *Manager) createWithMessage(agent, cwd, title, named, text string, images []string, chosen *Options, routine string) (Session, error) {
	options := m.newSessionDefaults(agent)
	if chosen != nil {
		options = *chosen
	}
	// The spare engine is for what the user writes, not for a routine.
	session, err := m.newSession(agent, cwd, title, named, options, routine == "")
	if err != nil {
		return session, err
	}
	defer m.releaseSpare(session.ID)
	if err := m.send(session.ID, text, images, routine); err != nil {
		return session, err
	}
	return m.created(session, options)
}

// createWithCommand starts a session with a workbench command instead of a
// first message (the new session box: Codex /goal, /review).
func (m *Manager) createWithCommand(agent, cwd, title, named, command, args string, chosen *Options) (Session, error) {
	// No first message for the CLI to name the session by: it is named by
	// the command (thread/name/set once the thread starts).
	if strings.TrimSpace(title) == "" {
		title = sessionTitle(named)
	}
	options := m.newSessionDefaults(agent)
	if chosen != nil {
		options = *chosen
	}
	session, err := m.newSession(agent, cwd, title, named, options, true)
	if err != nil {
		return session, err
	}
	defer m.releaseSpare(session.ID)
	if _, err := m.RunCommand(session.ID, command, args); err != nil {
		return session, err
	}
	return m.created(session, options)
}

// created waits for the CLI to confirm a session just started, and keeps
// its settings under the id it now has.
func (m *Manager) created(session Session, options Options) (Session, error) {
	deadline := time.Now().Add(10 * time.Second)
	for {
		m.mu.Lock()
		ready := m.find(session.ID).session.NativeID != ""
		m.mu.Unlock()
		if ready {
			break
		}
		if time.Now().After(deadline) {
			return session, errors.New("native session creation not confirmed; inspect session errors")
		}
		time.Sleep(20 * time.Millisecond)
	}
	m.mu.Lock()
	created := m.find(session.ID).session
	m.store.setting("options:"+created.ID, options)
	m.mu.Unlock()
	m.catalog.mu.Lock()
	m.catalog.updated = time.Time{}
	m.catalog.mu.Unlock()
	return created, nil
}

func (m *Manager) Start(id string) error { return m.start(id, false) }

// start starts a session's engine; quietly, the session does not show that
// it is starting (Warm).
func (m *Manager) start(id string, quiet bool) error {
	if m.findUnlocked(id) == nil {
		if err := m.Attach(id); err != nil {
			return err
		}
	}
	m.releaseDshRun(id)
	if err := m.checkPendingFork(id); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil {
		return errors.New("session not found")
	}
	if _, ok := m.continuing.telling[id]; ok && m.closing {
		// Shutdown would not know this engine.
		return errors.New("Magi Dock is stopping")
	}
	if r.proc != nil {
		if !quiet && !r.ready && r.session.Status == "sleeping" {
			// Being warmed: now a message waits for it.
			m.status(r, "starting")
		}
		return nil
	}
	// An assistant's session reads the owner's additions as they are now.
	m.agentFilesFor(r.session.Cwd)
	if r.session.Status == "stopping" {
		return errors.New("session is stopping")
	}
	if r.session.Source == "subagent" {
		return errors.New("subagent transcripts are read-only; continue in the parent session")
	}
	if r.session.Archived {
		return errors.New("session is archived; unarchive it to continue")
	}
	if m.catalog.Busy(r.session) {
		return errors.New("native session is active in another client; read-only")
	}
	var saved Telemetry
	m.store.readSetting("telemetry:"+r.session.ID, &saved)
	r.total = saved.Total
	r.usage = saved.Last
	r.context = saved.Context
	r.average = saved.Average
	r.mcp = map[string]string{}
	r.generation++
	generation := r.generation
	r.ready = false
	r.turn = false
	r.pending = map[string]any{}
	r.rpc = map[string]chan map[string]any{}
	r.caps, r.steering = nil, nil
	// The program and home in use; a launcher that needs a program and
	// finds none says so itself.
	m.loadFork(r)
	launched := r.session
	launched.fork = r.fork
	if run, err := m.cli(launched.Agent); err == nil {
		launched.run = run
	}
	m.claudeStart(r, &launched.run)
	// The magi-dock command finds this workbench and session.
	launched.run.Env = m.engineEnv(launched.run.Env, r.session.ID)
	m.dshScheduleEnv(&launched.run, r.session)
	r.scheduleKey = m.dshScheduleKey(r.session)
	onMessage := func(v map[string]any) { m.receive(id, generation, v) }
	onExit := func(err error) { m.exited(id, generation, err) }
	if sp := r.spare; sp != nil {
		// Its engine is up already: hear what it said, from the start.
		r.spare, r.spared = nil, true
		r.proc = sp.proc
		m.status(r, "starting")
		go sp.attach(onMessage, onExit)
		return nil
	}
	r.spared = false
	proc, err := m.startEngine(launched, onMessage, onExit)
	if err != nil {
		if quiet {
			return err
		}
		m.emit(r.session.ID, "error", map[string]any{"message": err.Error()})
		m.status(r, "error")
		return err
	}
	r.proc = proc
	r.last = time.Now()
	if !quiet {
		m.status(r, "starting")
	}
	switch r.session.Agent {
	case "codex":
		return proc.Input(codexInitializeRequest())
	case "agy":
		return proc.Input(agyInitializeRequest())
	case "dsh":
		return proc.Input(dshInitializeRequest())
	default:
		// One that has ended already says why as it exits (exited).
		_ = proc.Input(map[string]any{"type": "control_request", "request_id": "init", "request": map[string]any{"subtype": "initialize"}})
		return nil
	}
}
func (m *Manager) Send(id, text string) error { return m.SendWith(id, text, nil) }

// errSessionBusy: a turn is running or a request waits for an answer, so a
// message cannot start one now. Enqueue keeps such a message for later.
var errSessionBusy = errors.New("session is busy or awaiting approval")

// restingStatus is the status of a ready session that is not starting.
func restingStatus(r *runtime) string {
	switch {
	case len(r.pending) > 0:
		return "waiting"
	case r.turn:
		return "running"
	}
	return "idle"
}

// checkMessage: text, images (their upload ids), or both.
func checkMessage(text string, images []string) error {
	if len(text) > 1024*1024 || (strings.TrimSpace(text) == "" && len(images) == 0) {
		return errors.New("a message needs text (at most 1048576 bytes) or an image")
	}
	if len(images) > uploadsPerMessage {
		return fmt.Errorf("a message can have at most %d images", uploadsPerMessage)
	}
	return nil
}

// Outgoing is the text a message gives the session's agent, and whether
// anything goes at all; a page waits for that text's echo.
func (m *Manager) Outgoing(id, text string) (string, bool) {
	// As send does: a session not loaded yet has its goal in the store.
	if m.findUnlocked(id) == nil {
		_ = m.Attach(id)
	}
	m.mu.Lock()
	r := m.find(id)
	agent := ""
	if r != nil {
		agent = r.session.Agent
	}
	m.mu.Unlock()
	return m.outgoing(id, agent, text)
}

// outgoing rewrites what an agent has no command for: Antigravity's
// "/goal clear" (agy_markers.go).
func (m *Manager) outgoing(id, agent, text string) (string, bool) {
	if agent == "agy" {
		return m.agyGoalOutgoing(id, text)
	}
	return text, true
}

// SendWith sends a message with the images added in the page.
func (m *Manager) SendWith(id, text string, images []string) error {
	return m.send(id, text, images, "")
}

// send is SendWith for a message that may come from a routine run.
func (m *Manager) send(id, text string, images []string, routine string) error {
	if err := checkMessage(text, images); err != nil {
		return err
	}
	// "$" skills and "/" rules (see prepareText).
	if m.findUnlocked(id) == nil {
		if err := m.Attach(id); err != nil {
			return err
		}
	}
	m.mu.Lock()
	agent, cwd := m.find(id).session.Agent, m.find(id).session.Cwd
	m.mu.Unlock()
	text, attach, err := m.prepareFor(agent, cwd, text)
	if err != nil {
		return err
	}
	var sent bool
	if text, sent = m.outgoing(id, agent, text); !sent {
		return nil
	}
	pics, err := m.uploads.Read(images)
	if err != nil {
		return err
	}

	if err := m.Start(id); err != nil {
		return err
	}
	// Initializing is asynchronous. Do not hold the manager lock while waiting.
	deadline := time.Now().Add(30 * time.Second)
	var mcpSince time.Time
	for {
		m.mu.Lock()
		r := m.find(id)
		if r.proc == nil {
			err := startupError(r)
			m.mu.Unlock()
			return err
		}
		// Back to what the session is doing if the message is not sent after
		// all: idle, or a turn the engine started itself.
		revert := func() {
			if r.phase == "mcp" {
				r.phase = ""
				if r.proc != nil && r.session.Status == "starting" {
					m.status(r, restingStatus(r))
				}
			}
		}
		// Woken, Codex may start a turn of its own as soon as the thread is
		// ready (it resumes an active goal). The session is busy then; its
		// status stays as that turn set it.
		if r.ready && (r.turn || len(r.pending) > 0) {
			revert()
			m.mu.Unlock()
			return errSessionBusy
		}
		settled := mcpSettled(r)
		if r.ready && !settled {
			// Codex starts its MCP servers after the thread is ready. Show
			// that wait, and never let one slow server fail the message:
			// past mcpWait the turn starts without it.
			if mcpSince.IsZero() {
				mcpSince = time.Now()
				r.phase = "mcp"
				m.status(r, "starting")
			}
			settled = time.Since(mcpSince) > mcpWait
		}
		if r.ready && settled {
			if r.session.Status == "error" {
				m.mu.Unlock()
				return errors.New("agent reported an error; end the session before retrying")
			}
			if o, ok := r.proc.(processOwner); ok && r.session.Agent == "claude" && m.catalog.ClaudeBusyExcept(r.session, o.Owns) {
				revert()
				m.mu.Unlock()
				return errors.New("native session is active in another client; read-only")
			}
			if r.turn || r.configuring || len(r.pending) > 0 {
				revert()
				m.mu.Unlock()
				return errSessionBusy
			}
			r.configuring = true
			m.mu.Unlock()
			err := m.applyOptions(id)
			m.mu.Lock()
			r.configuring = false
			if err != nil {
				revert()
				m.mu.Unlock()
				return err
			}
			if r.proc == nil || !r.ready {
				m.mu.Unlock()
				return errors.New("agent exited while applying settings")
			}
			if r.turn || len(r.pending) > 0 {
				revert()
				m.mu.Unlock()
				return errSessionBusy
			}
			userActed(r)
			m.beginTurn(r)
			r.routineRun = routine
			m.goesOn(r, text, routine)
			if strings.HasPrefix(routine, msgTag) || strings.HasPrefix(routine, repTag) {
				go m.messageStarted(routine)
			}
			m.emit(r.session.ID, "user", userShown(text, pics, nil))
			var v any
			switch r.session.Agent {
			case "codex":
				params := map[string]any{"threadId": r.session.NativeID, "input": codexInput(attach, text, pics)}
				chosen := checkOptions(r, m.options(r.session.ID))
				if chosen.Mode != "" && chosen.Model == "" {
					chosen.Model = r.effective.Model
				}
				codexOptions(params, chosen)
				request := map[string]any{"id": "turn:" + token(), "method": "turn/start", "params": params}
				r.turnRequest = request
				v = request
			case "agy":
				m.agyGoalSending(r, text)
				prompt := "turn:" + token()
				r.agyPrompts, r.agySteers = []string{prompt}, nil
				v = map[string]any{
					"jsonrpc": "2.0",
					"id":      prompt,
					"method":  "session/prompt",
					"params": map[string]any{
						"sessionId": r.session.NativeID,
						"prompt":    agyPromptBlocks(text, pics),
					},
				}
			case "dsh":
				msg := dshMessage(text, pics)
				r.dshPrompt = str(msg["id"])
				v = msg
			default:
				v = map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": claudeContent(text, pics)}, "parent_tool_use_id": nil, "session_id": r.session.NativeID}
			}
			err = r.proc.Input(v)
			m.mu.Unlock()
			return err
		}
		m.mu.Unlock()
		if mcpSince.IsZero() && time.Now().After(deadline) {
			return errors.New("agent initialization timed out; inspect session errors")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// userShown is a sent message as the page shows it at once: the images by
// their address, never their bytes (events are kept).
func userShown(text string, pics []pasted, more map[string]any) map[string]any {
	v := map[string]any{"text": text}
	if len(pics) > 0 {
		urls := make([]string, len(pics))
		for i, p := range pics {
			urls[i] = uploadURL(p.ID)
		}
		v["images"] = urls
	}
	for k, x := range more {
		v[k] = x
	}
	return v
}

// claudeContent is a user message for Claude: the text alone, or the
// images and then the text, as Anthropic advises (base64 blocks, as the
// Agent SDK's streaming input takes them).
func claudeContent(text string, pics []pasted) any {
	if len(pics) == 0 {
		return text
	}
	content := []any{}
	for _, p := range pics {
		content = append(content, map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": p.Mime, "data": p.Base64}})
	}
	if strings.TrimSpace(text) != "" {
		content = append(content, map[string]any{"type": "text", "text": text})
	}
	return content
}

// codexInput is a user message for Codex: skill mentions first, as the
// Codex TUI sends them, then the images and the text. Images go as data
// URLs, so the thread's own record holds them.
func codexInput(attach []Skill, text string, pics []pasted) []any {
	input := []any{}
	for _, s := range attach {
		input = append(input, map[string]any{"type": "skill", "name": s.Name, "path": s.Path})
	}
	for _, p := range pics {
		input = append(input, map[string]any{"type": "image", "url": "data:" + p.Mime + ";base64," + p.Base64})
	}
	if strings.TrimSpace(text) != "" || len(pics) == 0 {
		input = append(input, map[string]any{"type": "text", "text": text})
	}
	return input
}

// beginTurn marks a turn as running (m.mu held): one the page sent, or one
// Codex started itself to pursue a goal.
func (m *Manager) beginTurn(r *runtime) {
	if value, ok := r.total["outputTokens"].(float64); ok {
		r.baseline = value
	}
	r.began = time.Now()
	r.turnOut, r.phase = 0, "requesting"
	r.detail, r.detailKind = "", ""
	r.suggestion = ""
	r.reply = ""
	r.turn = true
	r.terminalsListed = false
	for _, p := range r.previews {
		// The turn may start its server again.
		p.down = time.Time{}
	}
	r.selfTurn = false
	r.interrupted = false
	r.stopAsked = false
	m.status(r, "running")
}

// prepareFor applies the "$" skill and "/" rules to a message (see
// prepareText), loading the skill list only when the text could name one.
func (m *Manager) prepareFor(agent, cwd, text string) (string, []Skill, error) {
	var skills []Skill
	if trimmed := strings.TrimLeft(text, " \t\n"); strings.Contains(text, "$") && (agent == "codex" || strings.HasPrefix(trimmed, "$")) {
		skills = buildCatalog(agent, m.Metadata(agent, cwd)).Skills
	}
	return prepareText(agent, text, skills)
}

// mcpWait is how long a message waits for MCP servers still starting.
var mcpWait = 60 * time.Second

// mcpProgress counts MCP servers that finished starting (ready or failed).
func mcpProgress(r *runtime) (done, total int) {
	for _, status := range r.mcp {
		total++
		if status != "starting" {
			done++
		}
	}
	return done, total
}
func str(v any) string { s, _ := v.(string); return s }
func obj(v any) map[string]any {
	x, _ := v.(map[string]any)
	if x == nil {
		return map[string]any{}
	}
	return x
}
func (m *Manager) receive(id string, generation int, v map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil || r.proc == nil || r.generation != generation {
		return
	}
	defer m.syncAttention(r)
	key := str(v["id"])
	response := obj(v["response"])
	if v["type"] == "control_response" {
		key = str(response["request_id"])
	}
	if ch := r.rpc[key]; ch != nil {
		reply := v
		if v["type"] == "control_response" {
			reply = map[string]any{"result": response["response"]}
			if response["subtype"] == "error" {
				reply["error"] = response["error"]
			}
		}
		select {
		case ch <- reply:
		default:
		}
		return
	}
	// The goal read when a Codex engine starts (a CLI without goals answers
	// with an error, which is not the session's).
	if r.session.Agent == "codex" && str(v["id"]) == "goal" && v["method"] == nil {
		if v["error"] == nil {
			m.setGoal(r, codexGoal(obj(obj(v["result"])["goal"])))
		}
		r.goalRead = true
		return
	}
	// The answer to a stop: a stop that comes after the turn ended (a second
	// Esc, a click while the end was on its way) is refused by Codex, which
	// is no fault of the session's.
	if r.session.Agent == "codex" && strings.HasPrefix(str(v["id"]), "interrupt:") && v["method"] == nil {
		if e := obj(v["error"]); v["error"] != nil {
			m.emit(r.session.ID, "diagnostic", map[string]any{"text": "stop refused: " + str(e["message"])})
		}
		return
	}
	if m.modelCheckAnswer(r, v) {
		return
	}
	if m.sideReceive(r, v) {
		return
	}
	if r.session.Agent == "agy" && agyRejectClosedFork(r, v) {
		return
	}
	// A Codex subagent's thread speaks on this connection too: its records
	// are not this session's turn (subagents.go).
	if child := codexChildOf(r, v); child != "" {
		m.childRecord(r, child, v)
		return
	}
	if r.session.Agent == "codex" && strings.HasPrefix(str(v["id"]), "turn:") && v["error"] == nil {
		chosen := m.options(r.session.ID)
		r.applied = chosen
		// Codex keeps turn overrides for later turns, so a cleared override
		// leaves the previous value in effect.
		r.effective = mergeOptions(r.effective, chosen)
		// It carried the model a check had yet to give back.
		m.modelGivenBack(r)
	}
	if model := r.effective.Model; r.session.Agent == "codex" && m.noteModel(r, v) {
		m.track(r, v)
		r.effective.Model = model
	} else {
		m.track(r, v)
	}
	if activity(r, v) {
		r.last = time.Now()
	}
	switch d, class := classifyLive(v); class {
	case liveDelta:
		m.bufferDelta(r, agyDeltaItem(r, d))
	case liveKeep:
		r.agyDeltaChan = ""
		m.flushDelta(r)
		shown := v
		// The same records as history shows (claude_records.go, docs/architecture.md#native-records).
		if r.session.Agent == "claude" {
			noteClaudeLive(v)
			shown = claudeView(v)
		}
		if shown != nil {
			m.emit(r.session.ID, "native", boundJSON(shown))
		}
	}
	if v["type"] == "stderr" {
		m.emit(r.session.ID, "diagnostic", v)
	}
	m.noteAccountRefusal(r, v)
	if r.session.Agent == "codex" {
		if v["error"] != nil && m.retryWithoutAutoReview(r, v) {
			return
		}
		if v["error"] != nil {
			m.emit(r.session.ID, "error", v["error"])
			r.turn = false
			// As after a turn that failed: nothing sends the next one.
			if strings.HasPrefix(str(v["id"]), "turn:") && len(r.queue) > 0 && !r.queuePaused {
				r.queuePaused = true
				m.emitQueue(r)
			}
			// No turn/completed comes to have the terminals listed.
			m.scheduleTerminalPoll(r, 300*time.Millisecond)
			m.status(r, "error")
			return
		}
		switch str(v["id"]) {
		case "init":
			if r.spared {
				// Asked for its thread when it was started (warm.go).
				break
			}
			_ = r.proc.Input(map[string]any{"method": "initialized"})
			method := "thread/start"
			params := codexThreadParams(r.session.Cwd, m.options(r.session.ID).Permissions)
			if r.session.NativeID != "" {
				method = "thread/resume"
				params["threadId"] = r.session.NativeID
				// Only the thread's settings are read from the result; the
				// history comes from thread/turns/list. Codex 0.167 sends a
				// deprecation notice on every resume that returns all turns.
				params["excludeTurns"] = true
			} else if r.fork != nil {
				// A fork, made in this engine so the new thread is this
				// session's (fork.go). Its goal waits for its first turn,
				// not to work alongside the source.
				method = "thread/fork"
				params["threadId"] = r.fork.From
				params["excludeTurns"] = true
				params["deferGoalContinuation"] = true
				if r.fork.At != "" {
					params["lastTurnId"] = r.fork.At
				}
			}
			_ = r.proc.Input(map[string]any{"id": "thread", "method": method, "params": params})
		case "thread":
			r.effective = codexThreadOptions(obj(v["result"]))
			newThread := r.session.NativeID == ""
			r.session.NativeID = str(obj(obj(v["result"])["thread"])["id"])
			if r.session.NativeID == "" {
				m.emit(r.session.ID, "error", map[string]any{"message": "missing native thread ID"})
				return
			}
			if r.session.NativeID != "" {
				oldID := r.session.ID
				r.session.ID = nativeKey(r.session.Agent, r.session.NativeID)
				if oldID != r.session.ID {
					m.moveSessionRows(oldID, r.session.ID)
				}
				m.forked(r, oldID)
				if newThread && r.session.ExplicitName && r.session.Title != "" {
					_ = r.proc.Input(map[string]any{"id": "name", "method": "thread/name/set", "params": map[string]any{"threadId": r.session.NativeID, "name": r.session.Title}})
				}
			}
			r.ready = true
			if p, ok := r.proc.(interface{ MarkReady() }); ok {
				p.MarkReady()
			}
			m.status(r, "idle")
			// Codex keeps the mode of the thread's last turn; one changed on
			// the page while the engine slept is given to it now. Out of Plan
			// mode, a goal that waited there starts, as Codex starts an
			// active goal on waking in Default mode anyway.
			r.goalRead = false
			m.resumeModelCheck(r)
			if chosen := m.options(r.session.ID); chosen.Mode != "" && chosen.Mode != r.effective.Mode {
				go m.codexApplyOptions(r.session.ID, r.session.NativeID, true)
			}
			// The thread's goal; later changes arrive as notifications.
			_ = r.proc.Input(map[string]any{"id": "goal", "method": "thread/goal/get", "params": map[string]any{"threadId": r.session.NativeID}})
			m.scheduleTerminalPoll(r, time.Second)
		}
		method := str(v["method"])
		params := obj(v["params"])
		trackAttention(r, method, params)
		trackReply(r, method, params)
		trackDenials(r, method, params)
		if method == "mcpServer/startupStatus/updated" {
			r.mcp[str(params["name"])] = str(params["status"])
			if mcpSettled(r) && !r.turn {
				if p, ok := r.proc.(interface{ MarkReady() }); ok {
					p.MarkReady()
				}
			}
		}

		if method == "turn/started" {
			r.turnID = str(obj(params["turn"])["id"])
			// Codex starts turns itself to pursue a goal (after /goal, after
			// each turn while the goal is active, on resume).
			if !r.turn {
				m.beginTurn(r)
				r.selfTurn = true
			}
			if r.stopAsked {
				r.stopAsked = false
				_ = r.proc.Input(map[string]any{"id": "interrupt:" + token(), "method": "turn/interrupt", "params": map[string]any{"threadId": r.session.NativeID, "turnId": r.turnID}})
			}
		}
		switch method {
		case "thread/goal/updated":
			m.setGoal(r, codexGoal(obj(params["goal"])))
		case "thread/goal/cleared":
			m.setGoal(r, nil)
		}
		// Codex asks the client for the time (its current-time reminder):
		// answered here, not a question for the user.
		if v["id"] != nil && method == "currentTime/read" {
			_ = r.proc.Input(map[string]any{"id": v["id"], "result": map[string]any{"currentTimeAt": time.Now().Unix()}})
		} else if v["id"] != nil && method != "" {
			key := fmt.Sprint(v["id"])
			r.pending[key] = v
			m.emit(r.session.ID, "approval", m.approvalData(r, key, v))
			m.status(r, "waiting")
			m.afterPending(r, key, v)
		}
		switch method {
		case "thread/settings/updated":
			// Changed by another client or by Codex: the pills follow.
			r.effective = codexSettingsOptions(obj(params["threadSettings"]))
		case "thread/name/updated":
			m.renamed(r, str(params["threadName"]))
		}
		if method == "turn/started" {
			m.emit(r.session.ID, "turn", map[string]any{"id": r.turnID})
		}
		if method == "serverRequest/resolved" {
			m.requestResolved(r, params)
		}
		// The subagents this thread started, by thread, for their requests.
		if it := obj(params["item"]); str(it["type"]) == "subAgentActivity" && str(it["agentThreadId"]) != "" {
			if r.children == nil {
				r.children = map[string]string{}
			}
			r.children[str(it["agentThreadId"])] = str(it["agentPath"])
			// Listed with the background work, as Claude's subagents are.
			codexAgentStarted(r, it)
		}
		if method == "turn/completed" {
			// Commands it left running are listed after the turn.
			r.terminalsListed = false
			m.scheduleTerminalPoll(r, 300*time.Millisecond)
			r.turn = false
			// Ended: a stop from now on has no turn to stop.
			r.turnID = ""
			r.pending = map[string]any{}
			m.status(r, "idle")
			turnStatus := str(obj(params["turn"])["status"])
			failed := turnStatus == "failed" || turnStatus == "interrupted"
			if r.check.asking != "" {
				if m.modelCheckTurnEnded(r, failed) {
					return
				}
				// The check's failure does not hold back the user's queue;
				// a stop does, as ever.
				failed = false
			}
			m.turnEnded(r, failed)
			if !failed {
				m.modelCheckLater(r)
			}
		}
	} else if r.session.Agent == "agy" {
		m.agyReceive(r, v)
	} else if r.session.Agent == "dsh" {
		m.dshReceive(r, v)
	} else {
		if str(v["type"]) == "control_response" && str(obj(v["response"])["request_id"]) == "init" {
			if str(obj(v["response"])["subtype"]) == "error" {
				m.status(r, "error")
				return
			}
			if r.session.NativeID != "" {
				oldID := r.session.ID
				r.session.ID = nativeKey(r.session.Agent, r.session.NativeID)
				if oldID != r.session.ID {
					m.moveSessionRows(oldID, r.session.ID)
				}
			}
			r.ready = true
			if p, ok := r.proc.(interface{ MarkReady() }); ok {
				p.MarkReady()
			}
			m.status(r, "idle")
			if r.session.NativeID != "" {
				m.refreshClaudeGoal(r)
			}
			if !m.Preferences().Suggestions {
				go m.pauseSuggestions(r.session.ID, true)
			}
		}
		if sid := str(v["session_id"]); sid != "" && sid != r.session.NativeID {
			oldID := r.session.ID
			r.session.NativeID = sid
			r.session.ID = nativeKey(r.session.Agent, sid)
			if oldID != r.session.ID {
				m.moveSessionRows(oldID, r.session.ID)
			}
			m.forked(r, oldID)
			// A session just started has no time of its own until the
			// CLI's records are read: now, so it sorts with the newest.
			if r.session.Updated == "" {
				r.session.Updated = time.Now().UTC().Format(time.RFC3339)
			}
			_ = m.store.Save(r.session)
			// Pages list a session only under its native identity: say it
			// now, not at the end of the first turn (as Codex's thread
			// answer does).
			m.emit(r.session.ID, "status", r.session)
		}
		// Claude starts turns itself too (a background task ended, a monitor
		// reported): they run like the page's.
		if !r.turn && r.ready && claudeTurnSignal(v) {
			m.beginTurn(r)
			r.selfTurn = true
		}
		switch str(v["type"]) {
		case "control_request":
			key := str(v["request_id"])
			r.pending[key] = v
			m.emit(r.session.ID, "approval", m.approvalData(r, key, v))
			m.status(r, "waiting")
			m.afterPending(r, key, v)
		case "control_cancel_request":
			delete(r.pending, str(v["request_id"]))
			m.emit(r.session.ID, "approval_cancelled", map[string]any{"id": v["request_id"]})
		case "assistant": // Full message is retained in native history, not duplicated into text deltas.
			// Local command output (/goal set, cleared, shown).
			if str(obj(v["message"])["model"]) == "<synthetic>" {
				m.refreshClaudeGoal(r)
			}
		case "user":
			// A goal check that found the condition not yet met.
			if strings.HasPrefix(nativeText(obj(v["message"])["content"]), "Stop hook feedback:") {
				m.refreshClaudeGoal(r)
			}
			noteClaudeOutput(r, v)
		case "system":
			if strings.HasPrefix(str(v["subtype"]), "task_") || str(v["subtype"]) == "background_tasks_changed" {
				m.trackClaudeTask(r, v)
			}
			if str(v["subtype"]) == "session_title_changed" {
				m.renamed(r, str(v["title"]))
			}
			if str(v["subtype"]) == "init" {
				r.caps = map[string]bool{}
				for _, c := range strs(v["capabilities"]) {
					r.caps[c] = true
				}
			}
		case "command_lifecycle":
			m.claudeLifecycle(r, v)
		case "prompt_suggestion":
			m.suggested(r, str(v["suggestion"]))
		case "result":
			// A goal met (or given up) is only in the JSONL.
			m.refreshClaudeGoal(r)
			for _, u := range strs(v["user_message_uuids"]) {
				delete(r.steering, u)
			}
			// A steered message this turn did not take in (send-now ended the
			// turn to make room) runs next on its own: the session keeps
			// working rather than going idle in between.
			if len(r.steering) > 0 && !r.interrupted {
				r.pending = map[string]any{}
				r.began = time.Now()
				r.turnOut, r.phase = 0, "requesting"
				return
			}
			r.turn = false
			r.pending = map[string]any{}
			r.reply = str(v["result"])
			// A user interrupt ends the turn with an error result; the transcript already says so.
			if v["is_error"] == true && !r.interrupted {
				m.emit(r.session.ID, "error", v)
			}
			m.status(r, "idle")
			m.turnEnded(r, v["is_error"] == true)
		}
	}
}

// activity is whether a record is the session at work, so that the idle time
// starts again. The log lines of the CLI and its MCP servers are not, nor is
// what Codex says between turns about no thread (skills or limits that
// changed): they go on whatever the session does.
func activity(r *runtime, v map[string]any) bool {
	if v["type"] == "stderr" {
		return false
	}
	if r.session.Agent != "codex" || !r.ready || r.turn || v["id"] != nil {
		return true
	}
	return str(obj(v["params"])["threadId"]) != ""
}

// codexChildOf is the subagent thread a Codex record comes from, or "" for
// the session's own (and for replies, which carry no thread).
func codexChildOf(r *runtime, v map[string]any) string {
	if r.session.Agent != "codex" || r.session.NativeID == "" || str(v["method"]) == "" {
		return ""
	}
	if t := str(obj(v["params"])["threadId"]); t != "" && t != r.session.NativeID {
		return t
	}
	return ""
}

// childRecord takes a record of a Codex subagent's thread (m.mu held): its
// requests are answered here like the session's, its tool items become
// lines under the row that started it, and the rest (its turns, messages,
// token use) is not the session's.
func (m *Manager) childRecord(r *runtime, child string, v map[string]any) {
	r.last = time.Now()
	method := str(v["method"])
	params := obj(v["params"])
	if v["id"] != nil {
		if method == "currentTime/read" {
			_ = r.proc.Input(map[string]any{"id": v["id"], "result": map[string]any{"currentTimeAt": time.Now().Unix()}})
			return
		}
		key := fmt.Sprint(v["id"])
		r.pending[key] = v
		m.emit(r.session.ID, "approval", m.approvalData(r, key, v))
		m.status(r, "waiting")
		m.afterPending(r, key, v)
		return
	}
	switch method {
	case "turn/started", "turn/completed", "item/started", "item/completed":
		m.codexAgentRecord(r, child, method, params)
	}
	switch method {
	case "serverRequest/resolved":
		m.requestResolved(r, params)
	case "turn/started", "turn/completed":
		// Its own turns: the sidebar shows it at work under this session.
		if r.childBusy == nil {
			r.childBusy = map[string]bool{}
		}
		r.childBusy[child] = method == "turn/started"
		// Its terminals are its own thread's, and may outlast its turn.
		if r.terminalThreads == nil {
			r.terminalThreads = map[string]bool{}
		}
		r.terminalThreads[child] = true
		r.terminalsListed = false
		m.scheduleTerminalPoll(r, 300*time.Millisecond)
		if r.children == nil {
			r.children = map[string]string{}
		}
		if _, ok := r.children[child]; !ok {
			r.children[child] = ""
		}
	case "item/started", "item/completed":
		if data := codexChildRecord(child, method, params); data != nil {
			m.flushDelta(r)
			m.emit(r.session.ID, "native", data)
		}
	}
}

// requestResolved: Codex answered or withdrew a request (m.mu held).
func (m *Manager) requestResolved(r *runtime, params map[string]any) {
	key := fmt.Sprint(params["requestId"])
	if _, ok := r.pending[key]; ok {
		delete(r.pending, key)
		m.forwarded.dropFor(r, key)
		m.emit(r.session.ID, "approval_resolved", map[string]any{"id": key})
		if len(r.pending) == 0 && r.turn {
			m.status(r, "running")
		}
	}
}

func (m *Manager) Reply(id, key string, allow bool, answers map[string]any) error {
	decision := "deny"
	if allow {
		decision = "allow"
	}
	return m.ReplyDecision(id, key, decision, "", answers, "")
}

// ReplyDecision answers a pending native request. decision is allow,
// allowAlways (session-scoped), deny (the turn continues, message is shown to
// the agent) or cancel (deny and interrupt the turn). mode is the permission
// mode an approved Claude plan continues in, as Claude Code's own choices set
// it: auto, acceptEdits, or default (edits approved one by one; also when
// empty).
func (m *Manager) ReplyDecision(id, key, decision, message string, answers map[string]any, mode string) error {
	return m.ReplyWithNotes(id, key, decision, message, answers, nil, mode)
}

// ReplyWithNotes is ReplyDecision with the notes a user added to their
// answers to Claude's questions: AskUserQuestion's annotations, keyed by
// question text ({"<question>": {"notes": "..."}}). Codex carries its notes
// in the answers themselves ("user_note: ...").
func (m *Manager) ReplyWithNotes(id, key, decision, message string, answers, annotations map[string]any, mode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil || r.proc == nil {
		return errors.New("session is not active")
	}
	v := r.pending[key]
	if err := m.replyLocked(r, key, decision, message, answers, annotations, mode); err != nil {
		return err
	}
	// The user's own approvals are kept: Moss proposes rules from those
	// they repeat (docs/architecture.md#standing-approvals).
	if req, _ := v.(map[string]any); req != nil && (decision == "allow" || decision == "allowAlways") {
		if d := loggedRequest(r.session.Agent, req); d.kind == "tool" {
			m.store.logApproval(ApprovalLog{Session: r.session.ID, Agent: r.session.Agent, Kind: "tool", Tool: d.tool, Detail: requestSummary(d), Cwd: d.folder(r.session.Cwd)})
		}
	}
	return nil
}

// replyLocked answers a waiting request of r (m.mu held).
func (m *Manager) replyLocked(r *runtime, key, decision, message string, answers, annotations map[string]any, mode string) error {
	if r.proc == nil {
		return errors.New("session is not active")
	}
	v, ok := r.pending[key]
	if !ok {
		return errors.New("approval expired")
	}
	switch decision {
	case "allow", "allowAlways", "deny", "cancel":
	default:
		return errors.New("decision must be allow, allowAlways, deny or cancel")
	}
	allow := decision == "allow" || decision == "allowAlways"
	request := obj(v)
	var reply any
	// An approved Claude plan leaves plan mode.
	leavesPlan := false
	if r.session.Agent == "codex" {
		method := str(request["method"])
		var result any
		switch {
		case strings.Contains(method, "requestUserInput"):
			if !allow {
				return errors.New("provide answers or interrupt the turn")
			}
			result = map[string]any{"answers": answers}
		case method == "item/commandExecution/requestApproval" || method == "item/fileChange/requestApproval":
			result = map[string]any{"decision": map[string]string{"allow": "accept", "allowAlways": "acceptForSession", "deny": "decline", "cancel": "cancel"}[decision]}
		case method == "item/permissions/requestApproval":
			// Grant what was asked, for this turn or the session; deny grants
			// nothing (cancel also stops the turn, below).
			result = map[string]any{"permissions": map[string]any{}}
			if allow {
				scope := "turn"
				if decision == "allowAlways" {
					scope = "session"
				}
				result = map[string]any{"permissions": obj(obj(request["params"])["permissions"]), "scope": scope}
			}
		case method == "mcpServer/elicitation/request":
			result = elicitationResult(decision, answers)
		default:
			return errors.New("unsupported agent request; interrupt the turn instead")
		}
		reply = map[string]any{"id": request["id"], "result": result}
		if decision == "cancel" && method == "item/permissions/requestApproval" && r.turnID != "" {
			defer func() {
				_ = r.proc.Input(map[string]any{"id": "interrupt:" + token(), "method": "turn/interrupt", "params": map[string]any{"threadId": r.session.NativeID, "turnId": r.turnID}})
				r.interrupted = true
			}()
		}
	} else if r.session.Agent == "agy" && str(request["method"]) == "elicitation/create" {
		// agy's own questions, answered like an MCP elicitation.
		if allow && agyUnanswered(request, answers) > 0 {
			return errors.New("answer every question, or decline")
		}
		reply = map[string]any{"jsonrpc": "2.0", "id": request["id"], "result": elicitationResult(decision, answers)}
	} else if r.session.Agent == "dsh" {
		var feedback string
		var err error
		reply, feedback, err = dshReply(request, decision, message, answers)
		if err != nil {
			return err
		}
		if feedback != "" {
			// dsh's refusal says nothing of why: the reason follows as a
			// message into the turn.
			defer func() { go func() { _, _ = m.Steer(r.session.ID, feedback) }() }()
		}
		if decision == "cancel" {
			defer func() {
				_ = r.proc.Input(dshRequest("", "session/cancel", nil))
				r.interrupted = true
			}()
		}
	} else if r.session.Agent == "agy" {
		if str(request["method"]) != "session/request_permission" {
			return errors.New("unsupported agent request; interrupt the turn instead")
		}
		var err error
		reply, err = agyPermissionReply(request, decision)
		if err != nil {
			return err
		}
		if decision == "cancel" && r.session.NativeID != "" {
			defer func() {
				_ = r.proc.Input(map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": r.session.NativeID}})
				r.interrupted = true
			}()
		}
	} else if req := obj(request["request"]); str(req["subtype"]) == "elicitation" {
		// An MCP server asks the user for input.
		reply = map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": key, "response": elicitationResult(decision, answers)}}
	} else {
		if str(req["subtype"]) != "can_use_tool" {
			return errors.New("unsupported control request")
		}
		if message == "" {
			message = "Denied by user"
		}
		response := map[string]any{"behavior": "deny", "message": message}
		if decision == "cancel" {
			response["interrupt"] = true
		}
		if allow {
			input := obj(req["input"])
			if str(req["tool_name"]) == "AskUserQuestion" {
				if len(answers) == 0 {
					return errors.New("provide answers")
				}
				input["answers"] = answers
				if len(annotations) > 0 {
					input["annotations"] = annotations
				}
			}
			response = map[string]any{"behavior": "allow", "updatedInput": input}
			if suggestions, ok := req["permission_suggestions"].([]any); decision == "allowAlways" && ok && len(suggestions) > 0 {
				response["updatedPermissions"] = suggestions
			}
			if str(req["tool_name"]) == "ExitPlanMode" {
				switch mode {
				case "", "default", "manual":
					mode = "default"
				case "acceptEdits", "auto":
				default:
					return errors.New("an approved plan continues in auto, acceptEdits or default mode")
				}
				response["updatedPermissions"] = []any{map[string]any{"type": "setMode", "destination": "session", "mode": mode}}
				leavesPlan = true
			}
		}
		reply = map[string]any{"type": "control_response", "response": map[string]any{"subtype": "success", "request_id": key, "response": response}}
	}
	if err := r.proc.Input(reply); err != nil {
		return err
	}
	delete(r.pending, key)
	m.forwarded.dropFor(r, key)
	r.session.Attention = attentionOf(r)
	if leavesPlan {
		m.leavePlan(r, mode)
	}
	m.emit(r.session.ID, "approval_resolved", map[string]any{"id": key})
	nextStatus := "running"
	if r.session.Agent == "dsh" {
		nextStatus = dshStatus(r)
	} else if r.session.Agent == "agy" {
		if len(r.pending) > 0 {
			nextStatus = "waiting"
		} else if !r.turn {
			// Post-turn background task/subagent wakeup: no session/prompt response
			// is in flight, so do not strand the session in "running".
			nextStatus = "idle"
		}
	}
	m.status(r, nextStatus)
	return nil
}

// approvalData is an approval as the page gets it. A Claude plan in a session
// that was in auto mode before planning says so: Claude Code then offers to
// go back to auto mode (m.mu held).
func (m *Manager) approvalData(r *runtime, key string, v any) map[string]any {
	data := map[string]any{"id": key, "request": v}
	if sub := m.subagentOf(r, v); sub != nil {
		data["subagent"] = sub
	}
	req := obj(obj(v)["request"])
	if r.session.Agent == "claude" && str(req["tool_name"]) == "ExitPlanMode" && m.planModeBefore(r) == "auto" {
		data["planResume"] = "auto"
	}
	// "Always allow this" (docs/architecture.md#standing-approvals).
	if r.session.Agent != "agy" && m.assistantsRoot() != "" && standingOffer(r.session.Agent, r.session.Cwd, v) {
		data["standing"] = true
	}
	return data
}

// planModeBefore is the permission mode a Claude session ran in before it
// planned (docs/architecture.md#engines): the one chosen here; else the last one Claude Code
// recorded other than plan, which it resumes in when the workbench names
// none; else the default for new sessions (m.mu held).
func (m *Manager) planModeBefore(r *runtime) string {
	if p := m.options(r.session.ID).Permissions; p != "" {
		return p
	}
	if file, ok := m.catalog.record(r.session.ID); ok {
		if mode := claudeRecordedMode(file.Path); mode != "" {
			_, permissions := claudePermissionOptions(mode)
			return permissions
		}
	}
	return m.newSessionDefaults("claude").Permissions
}

// leavePlan records that an approved plan took a Claude session out of plan
// mode into mode, so the settings shown, and those set before the next turn,
// are no longer plan mode.
func (m *Manager) leavePlan(r *runtime, mode string) {
	permissions := "manual"
	if mode == "acceptEdits" || mode == "auto" {
		permissions = mode
	}
	o := m.options(r.session.ID)
	o.Mode, o.Permissions = "default", permissions
	_ = m.store.setting("options:"+r.session.ID, o)
	r.applied.Mode, r.applied.Permissions = "default", permissions
	r.effective.Mode, r.effective.Permissions = "default", permissions
}

// Live returns approvals still awaiting a reply and the running turn's start,
// for a browser that subscribed after they were emitted.
func (m *Manager) Live(id string) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()
	pending := []map[string]any{}
	out := map[string]any{"pending": pending}
	r := m.find(id)
	if r == nil {
		return out
	}
	keys := make([]string, 0, len(r.pending))
	for k := range r.pending {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		pending = append(pending, m.approvalData(r, k, r.pending[k]))
	}
	out["pending"] = pending
	out["queue"] = append([]queued{}, r.queue...)
	out["queuePaused"] = r.queuePaused
	if r.turn && !r.began.IsZero() {
		out["turnStartedAt"] = r.began.UTC().Format(time.RFC3339Nano)
	}
	return out
}
func (m *Manager) Interrupt(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil || r.proc == nil {
		return errors.New("session is not running")
	}
	m.setAside(r.session.ID)
	var v any
	switch r.session.Agent {
	case "codex":
		if !r.turn {
			return errors.New("no active turn")
		}
		if r.turnID == "" {
			// Sent, but Codex has not started it yet: stopped as it starts.
			r.stopAsked = true
			r.interrupted = true
			userActed(r)
			m.syncAttention(r)
			return nil
		}
		v = map[string]any{"id": "interrupt:" + token(), "method": "turn/interrupt", "params": map[string]any{"threadId": r.session.NativeID, "turnId": r.turnID}}
	case "agy":
		if r.session.NativeID == "" {
			return errors.New("no active session")
		}
		v = map[string]any{"jsonrpc": "2.0", "method": "session/cancel", "params": map[string]any{"sessionId": r.session.NativeID}}
	case "dsh":
		if r.session.NativeID == "" {
			return errors.New("no active session")
		}
		v = dshRequest("", "session/cancel", nil)
	default:
		request := map[string]any{"subtype": "interrupt"}
		// A stop also drops steered messages still waiting at the CLI; they
		// come back to the workbench queue (claudeLifecycle).
		if len(r.steering) > 0 && r.caps["interrupt_cancel_queued_v1"] {
			request["cancel_queued"] = true
		}
		v = map[string]any{"type": "control_request", "request_id": token(), "request": request}
	}
	if err := r.proc.Input(v); err != nil {
		return err
	}
	r.interrupted = true
	userActed(r)
	m.syncAttention(r)
	return nil
}
func (m *Manager) Stop(id string, sleep bool) error {
	return m.stop(id, sleep, false)
}

// SleepStoppingBackground puts an engine to sleep although background work
// runs: its tasks and processes end with it. A running turn, a pending
// request or a managed preview still keeps it awake.
func (m *Manager) SleepStoppingBackground(id string) error {
	return m.stop(id, true, true)
}

func (m *Manager) stop(id string, sleep, background bool) error {
	m.mu.Lock()
	r := m.find(id)
	if r == nil {
		m.mu.Unlock()
		return errors.New("session not found")
	}
	if !m.closing && m.hasSideLocked(r.session.ID) {
		m.mu.Unlock()
		return errors.New("close the active side chat with confirmation first")
	}
	// An engine that is not ready has run no work yet.
	if sleep && (r.turn || len(r.pending) > 0 || r.ready && hasServicePreviews(r)) {
		m.mu.Unlock()
		return errors.New("session has active work or previews")
	}
	if sleep && !background && r.ready && (engineBusy(r) || inProcessWork(r) || scheduledWork(r, time.Now())) {
		m.mu.Unlock()
		return errors.New("background work is running; stop it, or sleep stopping it")
	}
	if !sleep && !m.closing {
		m.setAside(r.session.ID)
	}
	m.flushDelta(r)
	if len(r.queue) > 0 && !r.queuePaused {
		r.queuePaused = true
		m.emitQueue(r)
	}
	// A turn stopped with its session: what it handled ends here.
	if run := r.routineRun; run != "" && r.turn {
		r.routineRun = ""
		go m.endTagged(run, r.session.ID, "its session was stopped")
	}
	if r.turn {
		go m.noteLastWords(r.session.ID, "", "its session was stopped", nil, true)
	}
	r.steeredTags = nil
	proc := r.proc
	r.proc = nil
	r.ready = false
	r.turn = false
	r.suggestion = ""
	r.children, r.childBusy, r.dshRuns = nil, nil, nil
	m.releasePending(r)
	clearTasks(r)
	// Its timers ended with the process.
	r.schedules, r.scheduleCalls = nil, nil
	forgetHeavy(r)
	sides := r.dshSides
	r.dshSides = nil
	previews := r.previews
	if sleep {
		previews = map[string]*Preview{}
	} else {
		r.previews = map[string]*Preview{}
		_ = m.store.forgetFilePreviewsOf(r.session.ID)
	}
	m.status(r, "stopping")
	m.mu.Unlock()
	var errs []error
	if proc != nil {
		if err := proc.Stop(); err != nil {
			errs = append(errs, err)
		}
	}
	m.catalog.deleteDshSides(sides)
	for _, p := range previews {
		if p.stop != nil {
			if err := p.stop(); err != nil {
				errs = append(errs, err)
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	state := "stopped"
	if sleep || m.closing {
		// Put away with the workbench, the session resumes on its next message.
		state = "sleeping"
	}
	if len(errs) > 0 && !m.closing {
		state = "error"
	}
	m.status(r, state)
	return errors.Join(errs...)
}
func (m *Manager) exited(id string, generation int, err error) {
	requested := stoppedOnRequest(err)
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(id)
	if r == nil || r.proc == nil || r.generation != generation {
		return
	}
	m.flushDelta(r)
	// Paused by the user before (an interrupt), it stays so.
	pausedBefore := r.queuePaused
	if len(r.queue) > 0 && !r.queuePaused {
		r.queuePaused = true
		m.emitQueue(r)
	}
	m.sideExited(r)
	if run := r.routineRun; run != "" {
		r.routineRun = ""
		if !strings.HasPrefix(run, msgTag) && !strings.HasPrefix(run, repTag) {
			go m.routineTurnEnded(run, r.session.ID, true, "the agent stopped before the turn ended", "")
		}
	}
	if r.turn {
		go m.noteLastWords(r.session.ID, "", "its agent stopped before the turn ended", nil, true)
	}
	r.steeredTags = nil
	// An agent's message first in a queue the engine's exit paused goes
	// on once by itself (the user did not stop it); again only by the user.
	if len(r.queue) > 0 && r.queuePaused && !pausedBefore && !r.messageResumed && (strings.HasPrefix(r.queue[0].Routine, msgTag) || strings.HasPrefix(r.queue[0].Routine, repTag)) {
		r.messageResumed = true
		id := r.session.ID
		time.AfterFunc(2*time.Second, func() { m.ResumeQueue(id) })
	}
	r.proc = nil
	r.ready = false
	r.turn = false
	r.suggestion = ""
	r.children, r.childBusy, r.dshRuns = nil, nil, nil
	m.releasePending(r)
	clearTasks(r)
	// Its timers ended with the process.
	r.schedules, r.scheduleCalls = nil, nil
	state := "sleeping"
	if err != nil && !requested && !m.closing {
		state = "error"
		if r.accountRefused {
			// Said already; it can be continued.
			state = "sleeping"
		} else {
			m.emit(r.session.ID, "error", map[string]any{"message": err.Error()})
		}
	}
	m.status(r, state)
}

// stoppedOnRequest reports engine exits that are stops, not crashes: killed
// by SIGTERM or SIGINT, or exiting with 143 or 130 after catching them. When
// the workbench's unit stops, systemd stops the engines bound to it first,
// and Claude Code exits 143 there (Codex exits 0); the systemd-run clients in
// the workbench's own cgroup may be terminated as well.
func stoppedOnRequest(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	switch exit.ExitCode() {
	case 143, 130:
		return true
	case -1:
		s := exit.String()
		return strings.Contains(s, "signal: terminated") || strings.Contains(s, "signal: interrupt")
	}
	return false
}

// releasePending drops the agent's pending requests (approvals, questions)
// when its engine is gone, and tells open pages so their cards go away.
func (m *Manager) releasePending(r *runtime) {
	keys := make([]string, 0, len(r.pending))
	for k := range r.pending {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		m.emit(r.session.ID, "approval_resolved", map[string]any{"id": k})
	}
	r.pending = map[string]any{}
}
func (m *Manager) Sweep() {
	m.refreshAllOthers()
	m.probePreviews()
	m.mu.Lock()
	ids := []string{}
	for id, r := range m.sessions {
		// An engine that failed to start, or never said it was ready, has no
		// work: the next message starts another.
		if r.proc != nil && !r.ready && len(r.pending) == 0 && time.Since(r.last) >= max(m.idle, startGrace) {
			ids = append(ids, id)
			continue
		}
		// A Codex goal that is still active keeps its engine, as the TUI
		// would: Codex starts the next turn itself.
		// So does dsh's, once it runs: one read from the record waits for
		// "/goal resume".
		pursuing := (r.session.Agent == "codex" || r.session.Agent == "dsh" && r.goalRead) && r.goal != nil && r.goal.Status == "active"
		if !m.hasSideLocked(r.session.ID) && r.proc != nil && r.ready && !r.turn && !pursuing && len(r.pending) == 0 && (len(r.queue) == 0 || r.queuePaused) && !hasServicePreviews(r) && !inProcessWork(r) && !scheduledWork(r, time.Now()) && !m.dshDueSoon(r, time.Now()) && (time.Since(r.last) >= m.idle || dshRunsDone(r)) && !engineBusy(r) {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	for _, id := range ids {
		_ = m.Stop(id, true)
	}
	m.wakeDshSchedules(time.Now())
	m.evictIdle()
	m.AdjustMemory()
	m.awake.Check()
}

// moveSessionRows moves what is kept under a session's first id (a
// workbench token) to its native id, and drops the old rows.
func (m *Manager) moveSessionRows(oldID, newID string) {
	for _, sc := range m.sides {
		if sc.Parent == oldID {
			sc.Parent = newID
			m.saveSide(sc)
		}
	}
	if t := m.dshSchedules[oldID]; t != nil {
		m.dshSchedules[newID] = t
		delete(m.dshSchedules, oldID)
		_ = m.store.setting("schedules:"+newID, t)
		_ = m.store.deleteSetting("schedules:" + oldID)
	}
	_ = m.store.setting("options:"+newID, m.options(oldID))
	_ = m.store.deleteSetting("options:" + oldID)
	_, _ = m.store.db.Exec(`DELETE FROM sessions WHERE id=?`, oldID)
	m.kept.drop(oldID)
	// An assistant's topic names the session by its first id.
	go m.topicMoved(oldID, newID)
	go m.prefsMoved(oldID, newID)
}

// Shutdown stops the engines and previews when the workbench exits. Under
// systemd the engines' units are bound to the workbench's, so systemd may be
// stopping them already; either way the sessions are asleep afterwards.
func (m *Manager) Shutdown() {
	// Terminals are the workbench's children: they end with it.
	m.endTerminals("", "Magi Dock stopped")
	m.awake.Release()
	m.mu.Lock()
	m.closing = true
	sp := m.spare
	m.spare = nil
	for _, sc := range m.sides {
		if sc.cancel != nil {
			sc.cancel()
		}
		m.flushDelta(sc.rt)
		sc.Status = "interrupted"
		m.saveSide(sc)
	}
	ids := []string{}
	for id, r := range m.sessions {
		if r.proc != nil || len(r.previews) > 0 {
			ids = append(ids, id)
		}
	}
	m.mu.Unlock()
	if sp != nil {
		sp.expiry.Stop()
		_ = sp.proc.Stop()
	}
	for _, id := range ids {
		_ = m.Stop(id, false)
	}
}

// Each engine is its own systemd service; --pipe transports stdio without a SDK host.
type systemProcess struct {
	cmd      *exec.Cmd
	stdin    io.WriteCloser
	unit     string
	mu       sync.Mutex
	baseline map[string]bool
	main     int
}

func (p *systemProcess) Input(v any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return json.NewEncoder(p.stdin).Encode(v)
}
func (p *systemProcess) Stop() error { return stopUnit(p.unit) }

// systemctl runs a user systemctl command; replaced in tests.
var systemctl = func(args ...string) (string, error) {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).Output()
	return strings.TrimSpace(string(out)), err
}

// stopUnit stops an engine's unit. A failed stop still counts when the unit
// ends up stopped: when the workbench itself stops, systemd stops the units
// bound to it in the same transaction, and a second stop request can fail.
func stopUnit(unit string) error {
	_, err := systemctl("stop", unit)
	if err == nil {
		return nil
	}
	for range 30 {
		state, _ := systemctl("is-active", unit)
		switch state {
		case "active", "activating", "deactivating", "reloading", "refreshing":
			time.Sleep(100 * time.Millisecond)
		default:
			// inactive, failed, or no longer known: stopped.
			return nil
		}
	}
	return err
}

// unitArgs runs an engine or preview as a transient unit bound to the
// workbench. SuccessExitStatus=143 makes a stop that the program answers by
// exiting 143 (Claude Code catches SIGTERM) a successful stop, as systemd
// already counts a death by SIGTERM: the journal records no failure and
// systemd-run returns 0.
func unitArgs(unit, cwd string) []string {
	return []string{"--user", "--quiet", "--pipe", "--wait", "--collect", "--service-type=exec", "--unit=" + unit, "--working-directory=" + cwd, "--property=KillMode=control-group", "--property=TimeoutStopSec=10s", "--property=SuccessExitStatus=143", "--property=BindsTo=" + Service, "--property=After=" + Service, "--setenv=PATH=" + os.Getenv("PATH")}
}

// claudeMessageRules let a Claude session send messages and replies without
// an approval: auto mode's classifier judged a reply to another session
// "unsanctioned communication" and blocked it, leaving the sender with only
// the automatic fallback. Claude Code matches no rule on a command that starts
// with a variable, so these name the command engineEnv puts on the PATH; a
// command chained or substituted into one still needs its own approval.
const claudeMessageRules = "Bash(magi-dock reply *),Bash(magi-dock ask *)"

// agentCommand is the agent binary and arguments for a session's engine.
func agentCommand(s Session) (string, []string, error) {
	binary := s.run.Binary
	if binary == "" {
		path, err := exec.LookPath(s.Agent)
		if err != nil {
			return "", nil, err
		}
		binary = path
	}
	switch s.Agent {
	case "codex":
		return binary, []string{"app-server"}, nil
	case "agy":
		return binary, []string{"acp", "--disable-telemetry"}, nil
	case "dsh":
		return binary, dshArgs(s.run.Patch), nil
	}
	args := []string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose", "--include-partial-messages", "--permission-prompt-tool", "stdio", "--allowedTools=" + claudeMessageRules}
	// Hook events: which hook runs, and when one fails. Prompt suggestions:
	// what the user would likely type next (suggest.go).
	args = append(args, claudeTakes(binary, "--include-hook-events", "--prompt-suggestions")...)
	args = append(args, s.run.claudeArgs()...)
	if s.NativeID != "" {
		args = append(args, "--resume", s.NativeID)
	} else if s.fork != nil {
		// A fork: the new record is written with the first message, under
		// the id chosen for it (fork.go).
		args = append(args, "--resume", s.fork.From, "--fork-session", "--session-id", s.fork.Session)
		if s.fork.At != "" {
			args = append(args, "--resume-session-at", s.fork.At)
		}
		// Its own name: the copied record carries the source's.
		if s.Title != "" {
			args = append(args, "--name", s.Title)
		}
	} else if s.ExplicitName && s.Title != "" {
		args = append(args, "--name", s.Title)
	}
	return binary, args, nil
}

// claudeHelp is the last claude --help read, by binary path, size and
// modification time.
var claudeHelp struct {
	sync.Mutex
	key, text string
}

// claudeTakes keeps the optional flags the claude binary lists in its help:
// a CLI exits on a flag it does not know, and these came in later versions.
func claudeTakes(binary string, flags ...string) []string {
	info, err := os.Stat(binary)
	if err != nil {
		return nil
	}
	key := fmt.Sprint(binary, info.Size(), info.ModTime().UnixNano())
	claudeHelp.Lock()
	defer claudeHelp.Unlock()
	if claudeHelp.key != key {
		// A program that does not answer is given no optional flags.
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		out, _ := exec.CommandContext(ctx, binary, "--help").Output()
		cancel()
		claudeHelp.key, claudeHelp.text = key, string(out)
	}
	var took []string
	for _, f := range flags {
		if strings.Contains(claudeHelp.text, f+" ") {
			took = append(took, f)
		}
	}
	return took
}

// pump delivers an engine's JSON lines and stderr until it exits. abort ends
// the engine when its output cannot be read; done runs after the exit.
func pump(cmd *exec.Cmd, out, stderr io.Reader, onMessage func(map[string]any), onExit func(error), abort, done func()) {
	said := make(chan struct{})
	go func() {
		defer close(said)
		scan := newLineReader(stderr)
		for scan.Scan() {
			onMessage(map[string]any{"type": "stderr", "text": scan.Text()})
		}
	}()
	go func() {
		scan := newLineReader(out)
		for scan.Scan() {
			var v map[string]any
			if err := json.Unmarshal(scan.Bytes(), &v); err == nil {
				onMessage(v)
			}
		}
		scanErr := scan.Err()
		if scanErr != nil {
			abort()
		}
		// Its last words say why it ended; Wait would cut them off. What it
		// left running may hold stderr open, so not for long.
		select {
		case <-said:
		case <-time.After(500 * time.Millisecond):
		}
		err := cmd.Wait()
		if scanErr != nil {
			err = scanErr
		}
		done()
		onExit(err)
	}()
}

// DefaultLaunch runs engines as systemd units when the workbench is its own
// systemd service, and as its child processes everywhere else.
func DefaultLaunch() Launch {
	if UnderSystemd() {
		return SystemLaunch
	}
	return DirectLaunch
}

func SystemLaunch(s Session, onMessage func(map[string]any), onExit func(error)) (Process, error) {
	binary, agentArgs, err := agentCommand(s)
	if err != nil {
		return nil, err
	}
	unit := instance + "-session-" + s.ID + ".service"
	args := unitArgs(unit, s.Cwd)
	// Variables are passed by name: systemd-run reads the values from its
	// own environment, which carries the home Settings chose.
	env := s.run.Env
	if env == nil {
		env = os.Environ()
	}
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if name != "INVOCATION_ID" && name != "SYSTEMD_EXEC_PID" {
			args = append(args, "--setenv="+name)
		}
	}
	args = append(append(args, "--", binary), agentArgs...)
	cmd := exec.Command("systemd-run", args...)
	cmd.Env = s.run.Env
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	p := &systemProcess{cmd: cmd, stdin: in, unit: unit}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	pump(cmd, out, stderr, onMessage, onExit, func() { _ = stopUnit(unit) }, func() {})
	return p, nil
}

func (p *systemProcess) processes() map[string]bool {
	out := map[string]bool{}
	b, err := exec.Command("systemctl", "--user", "show", p.unit, "--property=ControlGroup", "--value").Output()
	if err != nil {
		return nil
	}
	group := strings.TrimSpace(string(b))
	if group == "" || group == "/" {
		return nil
	}
	root := filepath.Join("/sys/fs/cgroup", group)
	err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Name() == "cgroup.procs" {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, id := range strings.Fields(string(data)) {
				out[id] = true
			}
		}
		return nil
	})
	if err != nil {
		return nil
	}
	return out
}
func (p *systemProcess) MarkReady() {
	p.baseline = p.processes()
	if p.main == 0 {
		b, _ := exec.Command("systemctl", "--user", "show", p.unit, "--property=MainPID", "--value").Output()
		p.main, _ = strconv.Atoi(strings.TrimSpace(string(b)))
	}
}

// RootPID is the engine's main process in its unit.
func (p *systemProcess) RootPID() int { return p.main }

// ExtraPIDs are the unit's processes that were not there when the engine
// became ready, or nil when that cannot be told.
func (p *systemProcess) ExtraPIDs() []int {
	now := p.processes()
	if now == nil || p.baseline == nil {
		return nil
	}
	out := []int{}
	for id := range now {
		if !p.baseline[id] {
			if pid, err := strconv.Atoi(id); err == nil {
				out = append(out, pid)
			}
		}
	}
	return out
}
func (p *systemProcess) Busy() bool {
	now := p.processes()
	if now == nil || p.baseline == nil {
		return true
	}
	for id := range now {
		if pid, _ := strconv.Atoi(id); !p.baseline[id] && !engineHelper(p.main, pid) {
			return true
		}
	}
	return false
}

// inProcessWork is work an engine does inside its own process, which no
// extra process shows: a background task Claude reports running (a
// background subagent), or a Codex subagent thread in a turn. It keeps the
// engine awake while the engine is heard from; past an hour of silence it is
// taken for an end that was never reported, so it cannot keep an engine
// awake for good.
func inProcessWork(r *runtime) bool {
	if time.Since(r.last) > inProcessQuiet {
		return false
	}
	if runningTasks(r) > 0 {
		return true
	}
	for _, busy := range r.childBusy {
		if busy {
			return true
		}
	}
	return false
}

const inProcessQuiet = time.Hour

// startGrace is how long an engine may take to start without a word, however
// short the idle time is.
const startGrace = time.Minute

func processBusy(p Process) bool {
	if v, ok := p.(interface{ Busy() bool }); ok {
		return v.Busy()
	}
	return false
}

// engineBusy is whether processes of the engine are work it left running
// (m.mu held). An extra process alone does not tell: MCP servers start after
// the engine is ready, again for each Codex subagent and after a lost
// connection, and start programs of their own (a browser). Codex and Claude
// list the commands they keep running, so without one only a process that
// outlived the command that started it is work. Where that is not known,
// every extra process is.
func engineBusy(r *runtime) bool {
	if !processBusy(r.proc) {
		return false
	}
	switch r.session.Agent {
	case "claude":
	case "codex":
		if r.noTerminals || !r.terminalsListed {
			return true
		}
	default:
		return true
	}
	// A subagent at work may be running a command that is not listed.
	if runningTasks(r) > 0 {
		return true
	}
	left, known := outlived(r.proc)
	return left || !known
}

func mcpSettled(r *runtime) bool {
	for _, status := range r.mcp {
		if status == "starting" {
			return false
		}
	}
	return true
}

// hasServicePreviews is whether a preview shows a server that answers, or
// did a short while ago.
func hasServicePreviews(r *runtime) bool {
	for _, p := range r.previews {
		if p.target != nil && (p.down.IsZero() || time.Since(p.down) < previewDown) {
			return true
		}
	}
	return false
}

func (m *Manager) findUnlocked(id string) *runtime {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.find(id)
}

// Owns is whether pid is one of the unit's processes.
func (p *systemProcess) Owns(pid int) bool {
	return p.processes()[strconv.Itoa(pid)]
}

// retryWithoutAutoReview sends a turn Codex refused because of auto-review
// again with approvals asked of the user, and keeps that choice for the
// session (m.mu held).
func (m *Manager) retryWithoutAutoReview(r *runtime, v map[string]any) bool {
	sent := r.turnRequest
	if sent == nil || str(sent["id"]) != str(v["id"]) {
		return false
	}
	params := obj(sent["params"])
	reason := fmt.Sprint(obj(v["error"])["message"])
	if params["approvalsReviewer"] != "auto_review" || !strings.Contains(strings.ToLower(reason), "review") {
		return false
	}
	params["approvalsReviewer"], params["permissions"] = "user", ":workspace"
	retry := map[string]any{"id": "turn:" + token(), "method": "turn/start", "params": params}
	r.turnRequest = retry
	o := m.options(r.session.ID)
	o.Permissions = ":workspace"
	_ = m.store.setting("options:"+r.session.ID, o)
	m.emit(r.session.ID, "notice", map[string]any{"text": "Codex couldn't use auto-review (" + reason + "); approvals will ask you."})
	return r.proc.Input(retry) == nil
}

// renamed follows a name the CLI gave the session (m.mu held).
func (m *Manager) renamed(r *runtime, title string) {
	if title == "" || title == r.session.Title {
		return
	}
	r.session.Title = title
	if err := m.store.Save(r.session); err != nil {
		fmt.Fprintln(os.Stderr, "save session:", err)
	}
	m.emit(r.session.ID, "status", r.session)
}
