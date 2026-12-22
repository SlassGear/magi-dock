package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// warmProc answers as codex app-server and agy acp do, and keeps what it was
// asked.
type warmProc struct {
	mu      sync.Mutex
	session Session
	asked   []string
	stopped bool
	say     func(map[string]any)
	exit    func(error)
	// Held back until released, as a slow start would.
	mcp bool
}

func (p *warmProc) Input(v any) error {
	in := boundJSON(v).(map[string]any)
	method := str(in["method"])
	p.mu.Lock()
	p.asked = append(p.asked, method)
	p.mu.Unlock()
	// From another goroutine, in order, as a real engine's output comes.
	answer := func(result map[string]any, before ...map[string]any) {
		go func() {
			for _, v := range before {
				p.say(v)
			}
			p.say(map[string]any{"jsonrpc": "2.0", "id": in["id"], "result": result})
		}()
	}
	switch method {
	case "thread/start":
		var before []map[string]any
		if p.mcp {
			before = append(before, map[string]any{"method": "mcpServer/startupStatus/updated", "params": map[string]any{"name": "slow", "status": "starting"}})
		}
		answer(map[string]any{"thread": map[string]any{"id": "native"}}, before...)
	case "thread/resume":
		answer(map[string]any{"thread": map[string]any{"id": "native"}})
	case "session/new", "session/resume":
		answer(map[string]any{"sessionId": "native"})
	case "turn/start", "session/prompt":
		// The turn goes on.
	default:
		if in["id"] != nil {
			answer(map[string]any{})
		}
	}
	return nil
}

func (p *warmProc) Stop() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.stopped = true
	return nil
}

func (p *warmProc) count(method string) int {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := 0
	for _, a := range p.asked {
		if a == method {
			n++
		}
	}
	return n
}

func (p *warmProc) isStopped() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.stopped
}

type warmRig struct {
	*Manager
	mu    sync.Mutex
	procs []*warmProc
	mcp   bool
}

func (g *warmRig) started() []*warmProc {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]*warmProc{}, g.procs...)
}

func newWarmRig(t *testing.T) *warmRig {
	t.Helper()
	bin := t.TempDir()
	for _, name := range []string{"codex", "agy", "codex.exe", "agy.exe"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g := &warmRig{}
	g.Manager, err = NewManager(store, func(s Session, say func(map[string]any), exit func(error)) (Process, error) {
		g.mu.Lock()
		defer g.mu.Unlock()
		p := &warmProc{session: s, say: say, exit: exit, mcp: g.mcp}
		g.procs = append(g.procs, p)
		return p, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Shutdown(); store.Close() })
	return g
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal(what)
		}
	}
}

func TestANewSessionTakesTheEngineStartedWhileItWasWritten(t *testing.T) {
	for agent, first := range map[string]string{"codex": "thread/start", "agy": "session/list"} {
		t.Run(agent, func(t *testing.T) {
			g := newWarmRig(t)
			dir := t.TempDir()
			for range 2 {
				if err := g.WarmNew(agent, dir, nil); err != nil {
					t.Fatal(err)
				}
			}
			eventually(t, "not warmed", func() bool { p := g.started(); return len(p) == 1 && p[0].count(first) == 1 })
			g.Manager.mu.Lock()
			known := len(g.sessions)
			g.Manager.mu.Unlock()
			if known != 0 {
				t.Fatalf("an engine nobody wrote to yet is a session: %d", known)
			}
			s, err := g.createWithMessage(agent, dir, "", "hello", "hello", nil, nil, "")
			if err != nil {
				t.Fatal(err)
			}
			procs := g.started()
			if len(procs) != 1 || s.NativeID != "native" {
				t.Fatalf("engines=%d session=%+v", len(procs), s)
			}
			p := procs[0]
			turn, start := "turn/start", "thread/start"
			if agent == "agy" {
				turn, start = "session/prompt", "session/new"
			}
			if p.count("initialize") != 1 || p.count(start) != 1 || p.count(turn) != 1 {
				t.Fatalf("asked: %v", p.asked)
			}
			if g.Manager.spare != nil || p.isStopped() {
				t.Fatal("the engine was not handed over")
			}
		})
	}
}

func TestASpareEngineIsOnlyForItsOwnSession(t *testing.T) {
	g := newWarmRig(t)
	dir, other := t.TempDir(), t.TempDir()
	if err := g.WarmNew("codex", dir, nil); err != nil {
		t.Fatal(err)
	}
	// Another folder replaces it.
	if err := g.WarmNew("codex", other, nil); err != nil {
		t.Fatal(err)
	}
	procs := g.started()
	eventually(t, "the first is still running", procs[0].isStopped)
	own := g.newSessionDefaults("codex").Permissions
	// Another permission, another folder and a routine start their own.
	if g.takeSpare("codex", other, "another") != nil || g.takeSpare("codex", dir, own) != nil || g.takeSpare("agy", other, own) != nil {
		t.Fatal("handed to the wrong session")
	}
	if _, err := g.createWithMessage("codex", other, "", "x", "x", nil, nil, "routine-run"); err != nil {
		t.Fatal(err)
	}
	if n := len(g.started()); n != 3 {
		t.Fatalf("a routine took the engine: %d", n)
	}
	// Claude needs none, and a folder must exist.
	if err := g.WarmNew("claude", dir, nil); err != nil || len(g.started()) != 3 {
		t.Fatal("claude warmed")
	}
	if g.WarmNew("codex", filepath.Join(dir, "none"), nil) == nil {
		t.Fatal("a missing folder")
	}
}

func TestASpareEngineEndsUnused(t *testing.T) {
	old := warmIdle
	warmIdle = 30 * time.Millisecond
	t.Cleanup(func() { warmIdle = old })
	g := newWarmRig(t)
	dir := t.TempDir()
	if err := g.WarmNew("agy", dir, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "still running", g.started()[0].isStopped)
	warmIdle = time.Minute
	// One that exits by itself is not handed over.
	if err := g.WarmNew("agy", dir, nil); err != nil {
		t.Fatal(err)
	}
	g.started()[1].exit(nil)
	eventually(t, "a dead engine is kept", func() bool {
		g.Manager.mu.Lock()
		defer g.Manager.mu.Unlock()
		return g.Manager.spare == nil
	})
	// A message that cannot be sent does not leave it running.
	if err := g.WarmNew("agy", dir, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := g.createWithMessage("agy", dir, "", "x", "x", []string{"no-such-image"}, nil, ""); err == nil {
		t.Fatal("sent")
	}
	eventually(t, "left running", g.started()[2].isStopped)
}

func TestWritingWakesASleepingSessionQuietly(t *testing.T) {
	g := newWarmRig(t)
	s, err := g.createWithMessage("codex", t.TempDir(), "", "hi", "hi", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	r := g.find(s.ID)
	gen := r.generation
	g.receive(s.ID, gen, map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": "completed"}}})
	if err := g.Stop(s.ID, true); err != nil {
		t.Fatal(err)
	}
	seq := func() (n int64) {
		_ = g.store.db.QueryRow("SELECT COALESCE(MAX(seq),0) FROM events").Scan(&n)
		return
	}
	from := seq()
	g.Warm(s.ID)
	eventually(t, "not awake", func() bool {
		g.Manager.mu.Lock()
		defer g.Manager.mu.Unlock()
		return r.ready && r.session.Status == "idle"
	})
	rows, err := g.store.db.Query("SELECT data FROM events WHERE seq>? AND kind='status'", from)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var data string
		_ = rows.Scan(&data)
		if strings.Contains(data, `"status":"starting"`) {
			t.Fatal("shown as starting")
		}
	}
	rows.Close()
	n := len(g.started())
	g.Warm(s.ID)
	if len(g.started()) != n {
		t.Fatal("started twice")
	}
	// Codex would go on with an active goal: writing does not wake that.
	if err := g.Stop(s.ID, true); err != nil {
		t.Fatal(err)
	}
	g.Manager.mu.Lock()
	g.setGoal(r, &Goal{Objective: "x", Status: "active"})
	g.Manager.mu.Unlock()
	g.Warm(s.ID)
	if len(g.started()) != n {
		t.Fatal("writing resumed a goal")
	}
}

func TestEngineStartingNamesTheServersItWaitsFor(t *testing.T) {
	g := newWarmRig(t)
	g.mcp = true
	dir := t.TempDir()
	done := make(chan error, 1)
	go func() {
		_, err := g.createWithMessage("codex", dir, "", "hi", "hi", nil, nil, "")
		done <- err
	}()
	eventually(t, "not reported", func() bool {
		e := g.EngineStarting("codex", dir)
		return e.Phase == "mcp" && e.McpTotal == 1 && len(e.McpWaiting) == 1 && e.McpWaiting[0] == "slow"
	})
	g.started()[0].say(map[string]any{"method": "mcpServer/startupStatus/updated", "params": map[string]any{"name": "slow", "status": "ready"}})
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if e := g.EngineStarting("codex", dir); e.Phase != "" {
		t.Fatalf("still starting: %+v", e)
	}
}

func TestWarmNeedsASignIn(t *testing.T) {
	g := newWarmRig(t)
	s := NewServer(g.Manager, fstest.MapFS{"index.html": {Data: []byte("app")}}, "magi.localhost:17880", "")
	setAccess(t, s, `{"remoteAccess":"password","username":"u","password":"a long password"}`)
	body := `{"agent":"codex","cwd":"/"}`
	if w := lan(t, s, "POST", "/api/engines/warm", body, nil); w.Code != 401 || len(g.started()) != 0 {
		t.Fatalf("without a sign-in: %d, engines %d", w.Code, len(g.started()))
	}
	if w := request(t, s, s.Host, "POST", "/api/engines/warm", body, nil); w.Code != 200 || len(g.started()) != 1 {
		t.Fatalf("on this computer: %d %s", w.Code, w.Body.String())
	}
}
