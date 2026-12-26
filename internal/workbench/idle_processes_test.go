package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"testing"
	"time"
)

// codexWith is a ready Codex session whose engine is p, with its answers to
// listing background terminals: by thread, or an error.
func codexWith(t *testing.T, p *extraProcess, list func(thread string) (any, any)) (*Manager, *runtime) {
	t.Helper()
	s, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	engine := &listingEngine{extraProcess: p, list: list}
	m, err := NewManager(s, func(Session, func(map[string]any), func(error)) (Process, error) { return engine, nil }, time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	created, _ := m.Create("codex", t.TempDir(), "helpers")
	if err := m.Start(created.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[created.ID]
	engine.answer = func(v map[string]any) { m.receive(r.session.ID, r.generation, v) }
	engine.answer(map[string]any{"id": "init", "result": map[string]any{}})
	engine.answer(map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": "main"}}})
	return m, r
}

type listingEngine struct {
	*extraProcess
	list   func(thread string) (any, any)
	answer func(map[string]any)
}

func (p *listingEngine) Input(v any) error {
	in := obj(v)
	if str(in["method"]) == "thread/backgroundTerminals/list" {
		data, failed := p.list(str(obj(in["params"])["threadId"]))
		reply := map[string]any{"id": in["id"], "result": map[string]any{"data": data}}
		if failed != nil {
			reply = map[string]any{"id": in["id"], "error": failed}
		}
		go p.answer(reply)
	}
	return nil
}

func noTerminals(string) (any, any) { return []any{}, nil }

func listedTerminal(id string) []any {
	return []any{map[string]any{"processId": id, "command": "npm run dev", "cwd": "/w", "itemId": "i" + id}}
}

// childProcess is a process of this test: it descends from the engine when the
// engine is the test itself.
func childProcess(t *testing.T) int {
	t.Helper()
	if goruntime.GOOS != "linux" {
		t.Skip("a process's parent comes from /proc")
	}
	c := exec.Command("sleep", "60")
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	return c.Process.Pid
}

// A new session's first message can go before Codex has started its MCP
// servers. They descend from the engine and no terminal is listed: the
// engine sleeps, by itself and by the Sleep button.
func TestLateMCPServersLetCodexSleep(t *testing.T) {
	for _, button := range []bool{false, true} {
		p := &extraProcess{root: os.Getpid()}
		m, r := codexWith(t, p, noTerminals)
		id := r.session.ID
		m.receive(id, r.generation, map[string]any{"method": "turn/started", "params": map[string]any{"threadId": "main", "turn": map[string]any{"id": "t1"}}})
		p.pids = []int{childProcess(t)}
		m.receive(id, r.generation, map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "main", "turn": map[string]any{"id": "t1", "status": "completed"}}})
		if !sweptAwake(m, r, 10*time.Minute) {
			t.Fatal("slept before the terminals were listed")
		}
		m.pollTerminals(id)
		if button {
			if err := m.Stop(id, true); err != nil {
				t.Fatal(err)
			}
		} else if sweptAwake(m, r, 10*time.Minute) {
			t.Fatal("MCP servers that started late kept the engine awake")
		}
	}
}

// The same of Claude, which answers before its MCP servers have started; a
// command it lists as running keeps it awake.
func TestLateMCPServersLetClaudeSleep(t *testing.T) {
	m, _, r := claudeReady(t)
	p := &extraProcess{root: os.Getpid(), pids: []int{childProcess(t)}}
	r.proc = p
	id := r.session.ID
	m.receive(id, r.generation, map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{map[string]any{"task_id": "b1", "task_type": "local_bash", "description": "server"}}})
	if !sweptAwake(m, r, 2*time.Hour) {
		t.Fatal("slept while a background command ran")
	}
	m.receive(id, r.generation, map[string]any{"type": "system", "subtype": "background_tasks_changed", "tasks": []any{}})
	if sweptAwake(m, r, 10*time.Minute) {
		t.Fatal("MCP servers that started late kept the engine awake")
	}
}

// Work the engine left running still keeps it awake: a listed terminal of
// the session's thread or of a subagent's, a process that outlived its
// command, and any extra process when the terminals cannot be listed.
func TestLeftRunningKeepsCodexAwake(t *testing.T) {
	pid := childProcess(t)
	for name, c := range map[string]struct {
		root     int
		subagent bool
		list     func(string) (any, any)
	}{
		"terminal": {root: os.Getpid(), list: func(string) (any, any) { return listedTerminal("7"), nil }},
		"subagent's terminal": {root: os.Getpid(), subagent: true, list: func(thread string) (any, any) {
			if thread == "sub" {
				return listedTerminal("7"), nil
			}
			return []any{}, nil
		}},
		"outlived":     {list: noTerminals},
		"old Codex":    {root: os.Getpid(), list: func(string) (any, any) { return nil, map[string]any{"message": "unknown method"} }},
		"failing list": {root: os.Getpid(), list: func(string) (any, any) { return nil, map[string]any{"message": "try again"} }},
	} {
		t.Run(name, func(t *testing.T) {
			m, r := codexWith(t, &extraProcess{pids: []int{pid}, root: c.root}, c.list)
			if c.subagent {
				for _, method := range []string{"turn/started", "turn/completed"} {
					m.receive(r.session.ID, r.generation, map[string]any{"method": method, "params": map[string]any{"threadId": "sub", "turn": map[string]any{"id": "s1", "status": "completed"}}})
				}
			}
			m.pollTerminals(r.session.ID)
			if !sweptAwake(m, r, 2*time.Hour) {
				t.Fatal("slept")
			}
		})
	}
}

// A subagent's terminals are stopped in its own thread, and a thread Codex
// unloaded took them along.
func TestSubagentTerminals(t *testing.T) {
	var gone bool
	m, r := codexWith(t, &extraProcess{pids: []int{childProcess(t)}, root: os.Getpid()}, func(thread string) (any, any) {
		switch {
		case thread != "sub":
			return listedTerminal("7"), nil
		case gone:
			return nil, map[string]any{"message": "thread not found: sub"}
		}
		return listedTerminal("7"), nil
	})
	id := r.session.ID
	for _, method := range []string{"turn/started", "turn/completed"} {
		m.receive(id, r.generation, map[string]any{"method": method, "params": map[string]any{"threadId": "sub", "turn": map[string]any{"id": "s1", "status": "completed"}}})
	}
	m.pollTerminals(id)
	running := func() (out []string) {
		_, tasks := backgroundNow(m, r)
		for _, task := range tasks {
			if task.Kind == "terminal" && task.Status == "running" {
				out = append(out, task.ID)
			}
		}
		return out
	}
	if got := running(); len(got) != 2 {
		t.Fatalf("both threads' terminals: %q", got)
	}
	gone = true
	m.pollTerminals(id)
	if got := running(); len(got) != 1 || got[0] != "terminal:7" {
		t.Fatalf("after the subagent's thread was unloaded: %q", got)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(r.terminalThreads) != 0 {
		t.Fatal("still asks for a thread that is gone")
	}
}

// A listing that failed is asked for again.
func TestFailedTerminalListIsRetried(t *testing.T) {
	before := terminalRetry
	terminalRetry = 10 * time.Millisecond
	t.Cleanup(func() { terminalRetry = before })
	calls := make(chan int, 100)
	n := 0
	m, r := codexWith(t, &extraProcess{}, func(string) (any, any) {
		if n++; n == 1 {
			calls <- n
			return nil, map[string]any{"message": "try again"}
		}
		calls <- n
		return []any{}, nil
	})
	m.pollTerminals(r.session.ID)
	for want := 1; want <= 2; want++ {
		select {
		case <-calls:
		case <-time.After(5 * time.Second):
			t.Fatal("not asked again")
		}
	}
}

// A turn Codex refuses ends without turn/completed: the terminals are listed
// all the same, and the engine can sleep.
func TestRefusedTurnListsTheTerminals(t *testing.T) {
	m, r := codexWith(t, &extraProcess{pids: []int{childProcess(t)}, root: os.Getpid()}, noTerminals)
	m.mu.Lock()
	m.beginTurn(r)
	m.mu.Unlock()
	m.receive(r.session.ID, r.generation, map[string]any{"id": "turn:1", "error": map[string]any{"message": "refused"}})
	for deadline := time.Now().Add(5 * time.Second); sweptAwake(m, r, 10*time.Minute); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the engine stayed awake")
		}
	}
}

// A subagent at work may run a command nobody lists, silent for hours.
func TestSubagentsSilentCommandKeepsClaudeAwake(t *testing.T) {
	m, _, r := claudeReady(t)
	r.proc = &extraProcess{root: os.Getpid(), pids: []int{childProcess(t)}}
	m.receive(r.session.ID, r.generation, map[string]any{"type": "system", "subtype": "task_started", "task_id": "a1", "task_type": "local_agent", "is_backgrounded": true, "description": "build"})
	if !sweptAwake(m, r, 2*time.Hour) {
		t.Fatal("slept while the subagent's command ran")
	}
}

// An error about a subagent's thread does not mean this Codex lists no
// terminals, and a new engine is asked again.
func TestOneOddListingErrorIsNotAnOldCodex(t *testing.T) {
	m, r := codexWith(t, &extraProcess{}, func(thread string) (any, any) {
		if thread == "sub" {
			return nil, map[string]any{"message": "unknown thread"}
		}
		return []any{}, nil
	})
	m.mu.Lock()
	r.terminalThreads = map[string]bool{"sub": true}
	m.mu.Unlock()
	m.pollTerminals(r.session.ID)
	m.mu.Lock()
	defer m.mu.Unlock()
	if r.noTerminals {
		t.Fatal("taken for a Codex without background terminals")
	}
	r.noTerminals = true
	clearTasks(r)
	if r.noTerminals {
		t.Fatal("remembered for the next engine")
	}
}

// The crash reporter of a browser an MCP server opened detaches by design.
func TestCrashReporterIsNotWork(t *testing.T) {
	if goruntime.GOOS != "linux" {
		t.Skip("a process's program comes from /proc")
	}
	dir := t.TempDir()
	for name, work := range map[string]bool{"chrome_crashpad_handler": false, "server": true} {
		c := exec.Command(copiedShell(t, dir, name), "-c", "read x")
		in, err := c.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = in.Close(); _ = c.Wait() })
		if got := leftBehind(c.Process.Pid, 1<<30); got != work {
			t.Errorf("%s: work %v", name, got)
		}
	}
}

func copiedShell(t *testing.T, dir, as string) string {
	t.Helper()
	src, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh not found")
	}
	b, err := os.ReadFile(src)
	if err != nil {
		t.Fatal(err)
	}
	dst := filepath.Join(dir, as)
	if err := os.WriteFile(dst, b, 0o755); err != nil {
		t.Fatal(err)
	}
	return dst
}
