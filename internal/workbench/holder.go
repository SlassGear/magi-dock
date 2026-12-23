package workbench

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Holder is what keeps a session busy in another client, and whether the
// workbench can end it there (docs/architecture.md#forks). Only a program that holds this one
// session is ended; an engine of this workbench lets the session go; a
// program that may hold others (the Codex app's service, an editor's
// app-server) is named, not ended.
type Holder struct {
	// process (a terminal codex or claude, a codex exec run), client (a
	// terminal codex using a shared app-server), workbench (an engine of
	// another session here), shared, unknown, or none.
	Kind string `json:"kind"`
	PID  int    `json:"pid,omitempty"`
	// kind client: the programs that have the session open through a
	// shared app-server (a terminal codex on the Codex app's service).
	Clients []int  `json:"clients,omitempty"`
	Name    string `json:"name,omitempty"`
	Session string `json:"session,omitempty"`
	Running bool   `json:"running"`
	CanEnd  bool   `json:"canEnd"`
	Message string `json:"message"`
}

// errHeldElsewhere is an end the workbench does not do (HTTP 409).
var errHeldElsewhere = errors.New("held elsewhere")

type holderError struct{ text string }

func (e holderError) Error() string { return e.text }
func (e holderError) Unwrap() error { return errHeldElsewhere }

// SessionHolder finds what holds the session in another client.
func (m *Manager) SessionHolder(id string) (Holder, error) {
	if err := m.Attach(id); err != nil {
		return Holder{}, err
	}
	m.mu.Lock()
	r := m.find(id)
	s := r.session
	m.mu.Unlock()
	if s.Source == "subagent" {
		return Holder{Kind: "unknown", Message: "A subagent's transcript is read only; continue in its parent session."}, nil
	}
	if !m.isExternal(s) {
		return Holder{Kind: "none", Message: "No other client holds this session."}, nil
	}
	running, _ := m.externalRunning(s)
	h := Holder{Kind: "unknown", Running: running}
	if s.Agent == "claude" {
		// Not this workbench's own engine for the session.
		var ours func(int) bool
		m.mu.Lock()
		if o, ok := r.proc.(processOwner); ok && r.proc != nil {
			ours = o.Owns
		}
		m.mu.Unlock()
		pid := 0
		if _, ok := m.catalog.claudeOwnerWith(s, ours, &pid); !ok || pid == os.Getpid() {
			h.Message = "The program that holds this session was not found."
			return h, nil
		}
		args := processArgs(pid)
		if !strings.Contains(strings.Join(args, " "), "claude") {
			// A registration left behind, its PID reused: not ended.
			h.Message = "The program registered for this session is not Claude Code; close the session where it runs."
			return h, nil
		}
		h.Kind, h.PID, h.Name, h.CanEnd = "process", pid, describeHolder(args, pid), true
		h.Message = h.Name + " holds this session."
		return h, nil
	}
	lockDir, lock := filepath.Join(m.catalog.CodexHome, "thread-writer-locks"), s.NativeID+".lock"
	switch s.Agent {
	case "agy":
		lockDir = filepath.Join(m.catalog.AgyHome, "presence")
	case "dsh":
		lockDir, lock = filepath.Split(m.catalog.dshLock(s.ID))
	}
	held, err := lockHolders(lockDir)
	if err != nil {
		h.Message = "Which program holds this session cannot be told on this system; close it there."
		return h, nil
	}
	pid := held[lock]
	if pid == 0 || pid == os.Getpid() {
		h.Message = "The program that holds this session was not found."
		return h, nil
	}
	h.PID = pid
	// Owns may ask systemd, so not under m.mu.
	type engine struct {
		id, title string
		owner     processOwner
	}
	var engines []engine
	m.mu.Lock()
	for _, other := range m.sessions {
		if o, ok := other.proc.(processOwner); ok && other.proc != nil {
			engines = append(engines, engine{other.session.ID, other.session.Title, o})
		}
	}
	m.mu.Unlock()
	for _, e := range engines {
		if e.owner.Owns(pid) {
			h.Kind, h.Session, h.Name = "workbench", e.id, fmt.Sprintf("the engine of %q here", e.title)
			break
		}
	}
	if h.Kind == "workbench" && s.Agent == "dsh" {
		h.Message = "Held by " + h.Name + ". It lets go when that session sleeps."
		return h, nil
	}
	if h.Kind == "workbench" {
		// Unsubscribed, Codex unloads the thread about a minute later; the
		// other session keeps working.
		h.CanEnd = true
		h.Message = "Held by " + h.Name + ". Ending lets it go (Codex takes about a minute); that session keeps working."
		return h, nil
	}
	args := processArgs(pid)
	h.Name = describeHolder(args, pid)
	if s.Agent == "dsh" {
		// dsh's app keeps every session it has open in one program.
		if n := m.catalog.dshHeldBy(pid); n > 1 {
			h.Kind = "shared"
			h.Message = h.Name + " has other sessions open too, so it is not ended here. Close dsh there to continue this session here."
			return h, nil
		}
	}
	others := 0
	for _, p := range held {
		if p == pid {
			others++
		}
	}
	if isAppServer(args) || others > 1 {
		// Not ended itself; a terminal codex that opened this session
		// through it is, and the service lets the session go a minute
		// after its last client.
		if clients := codexClientsOf(s.NativeID); len(clients) > 0 {
			h.Kind, h.Clients, h.CanEnd = "client", clients, true
			h.Name = describeHolder(processArgs(clients[0]), clients[0])
			h.Message = h.Name + " has this session open through " + lowerFirst(describeHolder(args, pid)) + ". Ending it lets the session go about a minute later."
			return h, nil
		}
		h.Kind = "shared"
		h.Message = h.Name + " may hold other sessions too, so it is not ended here. Close this session there; Codex lets it go about a minute later."
		return h, nil
	}
	h.Kind, h.CanEnd = "process", true
	h.Message = h.Name + " holds this session."
	return h, nil
}

// EndElsewhere ends what holds the session in another client, if it is
// something the workbench ends (SessionHolder), and waits until the session
// is free to continue here.
func (m *Manager) EndElsewhere(id string, expect int) (Holder, error) {
	h, err := m.SessionHolder(id)
	if err != nil {
		return h, err
	}
	if !h.CanEnd {
		return h, holderError{h.Message}
	}
	// Only what the user was shown and agreed to end.
	if expect != 0 && h.PID != expect {
		return h, holderError{"What holds this session has changed; look again."}
	}
	m.mu.Lock()
	s := m.find(id).session
	m.mu.Unlock()
	free := func() bool { return !m.isExternal(s) }
	// Codex unloads a thread a minute after its last subscriber leaves.
	const unload = 75 * time.Second
	switch h.Kind {
	case "workbench":
		if _, err := m.rpc(h.Session, "thread/unsubscribe", map[string]any{"threadId": s.NativeID}); err != nil {
			return h, err
		}
		if !pollUntil(unload, free) {
			return h, errors.New(h.Name + " has not let the session go yet; try again in a minute")
		}
	case "client":
		for _, pid := range h.Clients {
			_ = endProcess(pid, false)
		}
		gone := func() bool {
			for _, pid := range h.Clients {
				if processAlive(pid) && len(processArgs(pid)) > 0 {
					return false
				}
			}
			return true
		}
		if !pollUntil(8*time.Second, gone) {
			for _, pid := range h.Clients {
				if containsWord(processArgs(pid), s.NativeID) {
					_ = endProcess(pid, true)
				}
			}
		}
		if !pollUntil(unload, free) {
			return h, errors.New("Codex has not let the session go yet; try again in a minute")
		}
	case "process":
		// One that exited meanwhile has let go already.
		if err := endProcess(h.PID, false); err != nil && processAlive(h.PID) {
			return h, err
		}
		if !pollUntil(8*time.Second, free) {
			// Still the same holder: end it outright.
			if again, _ := m.SessionHolder(id); again.PID == h.PID && again.CanEnd {
				_ = endProcess(h.PID, true)
			}
			if !pollUntil(3*time.Second, free) {
				return h, errors.New(h.Name + " did not exit")
			}
		}
	}
	m.catalog.mu.Lock()
	m.catalog.updated = time.Time{}
	m.catalog.mu.Unlock()
	return Holder{Kind: "none", Message: "Ended. This session is yours to continue."}, nil
}

func pollUntil(d time.Duration, ok func() bool) bool {
	for deadline := time.Now().Add(d); ; time.Sleep(100 * time.Millisecond) {
		if ok() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

func containsWord(args []string, word string) bool {
	for _, a := range args {
		if a == word {
			return true
		}
	}
	return false
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToLower(s[:1]) + s[1:]
}

// codexClientsOf lists the codex programs (not app-servers) whose command
// line names the thread: "codex resume <id>" and its native binary.
func codexClientsOf(thread string) []int {
	var out []int
	for pid, args := range processList() {
		if pid != os.Getpid() && isCodexProgram(args) && containsWord(args, thread) && !isAppServer(args) {
			out = append(out, pid)
		}
	}
	sort.Ints(out)
	return out
}

// isCodexProgram is whether the command runs codex itself (the binary, or
// node running its launcher), not a command that mentions it.
func isCodexProgram(args []string) bool {
	if len(args) == 0 {
		return false
	}
	codex := func(a string) bool { return strings.HasPrefix(filepath.Base(a), "codex") }
	if codex(args[0]) {
		return true
	}
	return len(args) > 1 && strings.HasPrefix(filepath.Base(args[0]), "node") && codex(args[1])
}

func isAppServer(args []string) bool {
	for _, a := range args {
		if a == "app-server" {
			return true
		}
	}
	return false
}

// describeHolder names a holding program for the page.
func describeHolder(args []string, pid int) string {
	base := ""
	if len(args) > 0 {
		base = filepath.Base(args[0])
	}
	has := func(word string) bool {
		for _, a := range args[min(1, len(args)):] {
			if a == word {
				return true
			}
		}
		return false
	}
	joined := strings.Join(args, " ")
	switch {
	case isAppServer(args) && strings.Contains(joined, "--managed-daemon"):
		return fmt.Sprintf("The Codex app's background service (pid %d)", pid)
	case isAppServer(args):
		return fmt.Sprintf("A Codex app-server, from an editor or another app (pid %d)", pid)
	case has("exec"):
		return fmt.Sprintf("A codex exec run (pid %d)", pid)
	case strings.Contains(joined, "agy") && has("acp"):
		return fmt.Sprintf("An Antigravity ACP server, from an editor or another app (pid %d)", pid)
	case base == "agy" || strings.Contains(joined, "/agy ") || strings.HasSuffix(joined, "/agy"):
		return fmt.Sprintf("Antigravity CLI (pid %d)", pid)
	case base == "dsh" || strings.Contains(joined, "/dsh ") || strings.HasSuffix(joined, "/dsh") || strings.Contains(joined, "@deepseek-ai/dsh"):
		return fmt.Sprintf("DeepSeek Harness (pid %d)", pid)
	case strings.Contains(joined, "claude"):
		return fmt.Sprintf("Claude Code (pid %d)", pid)
	case strings.Contains(joined, "codex"):
		return fmt.Sprintf("Codex in a terminal (pid %d)", pid)
	case base != "":
		return fmt.Sprintf("%s (pid %d)", base, pid)
	}
	return fmt.Sprintf("A program (pid %d)", pid)
}
