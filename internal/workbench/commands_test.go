package workbench

import (
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestCatalogMergesNativeAndWorkbenchCommands(t *testing.T) {
	meta := metadata{
		Commands: []any{
			map[string]any{"name": "compact", "argumentHint": "<instructions>", "description": "Free up context"},
			map[string]any{"name": "model", "description": "native model picker"},
			map[string]any{"name": "doctor", "description": "terminal only"},
			map[string]any{"name": "__remote-workflow"},
			map[string]any{"name": "dataviz", "description": "Charts skill"},
			map[string]any{"name": "clear", "aliases": []any{"reset", "new"}},
			// Plugin skills are listed by their bare name.
			map[string]any{"name": "docx", "description": "Word files (claude.ai sync)"},
			map[string]any{"name": "lint", "description": "two plugins have it"},
		},
		Skills: []any{
			map[string]any{"name": "dataviz"},
			map[string]any{"name": "anthropic-skills:docx"},
			map[string]any{"name": "a:lint"},
			map[string]any{"name": "b:lint"},
			map[string]any{"name": "x:unlisted"},
		},
		TerminalCommands: []string{"doctor"},
	}
	cat := buildCatalog("claude", meta)
	names := map[string]Command{}
	for _, c := range cat.Commands {
		if _, dup := names[c.Name]; dup {
			t.Fatalf("duplicate %s", c.Name)
		}
		names[c.Name] = c
	}
	if names["model"].Source != "workbench" || names["compact"].Source != "native" || names["plan"].Source != "workbench" {
		t.Fatalf("sources: %+v", names)
	}
	if _, ok := names["doctor"]; ok {
		t.Fatal("terminal-only command offered")
	}
	if _, ok := names["__remote-workflow"]; ok {
		t.Fatal("internal command offered")
	}
	if names["dataviz"].Kind != "skill" || cat.Skills[0].Description != "Charts skill" {
		t.Fatalf("skills: %+v %+v", names["dataviz"], cat.Skills)
	}
	// A plugin skill takes the name the CLI runs it by; a bare name two
	// plugins share stays a command.
	if names["docx"].Kind != "skill" || names["lint"].Kind != "command" {
		t.Fatalf("plugin skills: %+v %+v", names["docx"], names["lint"])
	}
	var skills []string
	for _, s := range cat.Skills {
		skills = append(skills, s.Name+"="+s.Description)
	}
	if got := strings.Join(skills, ","); got != "dataviz=Charts skill,docx=Word files (claude.ai sync),a:lint=,b:lint=,x:unlisted=" {
		t.Fatalf("skill list: %s", got)
	}
	if strings.Join(names["clear"].Aliases, ",") != "reset,new" {
		t.Fatalf("aliases: %+v", names["clear"])
	}
	if _, ok := names["review"]; ok {
		t.Fatal("Codex-only command offered to Claude")
	}

	codex := buildCatalog("codex", metadata{Skills: []any{map[string]any{"name": "pdf", "description": "PDFs", "path": "/s/pdf/SKILL.md"}}})
	got := map[string]bool{}
	for _, c := range codex.Commands {
		got[c.Name] = true
	}
	for _, want := range []string{"plan", "default", "compact", "review", "goal", "fork", "mcp", "diff", "new", "status", "skills", "quit", "s", "snippets"} {
		if !got[want] {
			t.Fatalf("codex catalog lacks /%s", want)
		}
	}
	if len(codex.Skills) != 1 || codex.Skills[0].Path != "/s/pdf/SKILL.md" {
		t.Fatalf("codex skills: %+v", codex.Skills)
	}
}

func TestPrepareTextFollowsEachCLI(t *testing.T) {
	posixOnly(t)
	skills := []Skill{{Name: "dataviz", Path: "/a"}, {Name: "pdf", Path: "/b"}}
	for _, c := range []struct {
		agent, in, out string
		attach         []string
		err            string
	}{
		{"claude", "$dataviz chart it", "/dataviz chart it", nil, ""},
		{"claude", "$nope x", "$nope x", nil, ""},
		{"claude", "/compact keep tests", "/compact keep tests", nil, ""},
		{"claude", "use $dataviz later", "use $dataviz later", nil, ""},
		{"codex", "use $dataviz and $pdf, then $dataviz again", "use $dataviz and $pdf, then $dataviz again", []string{"dataviz", "pdf"}, ""},
		{"codex", "price is $5", "price is $5", nil, ""},
		{"codex", "/theme dark", "", nil, "unknown command /theme"},
		{"codex", "//etc/hosts is a path", "/etc/hosts is a path", nil, ""},
	} {
		out, attach, err := prepareText(c.agent, c.in, skills)
		if c.err != "" {
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Fatalf("%q: %v", c.in, err)
			}
			continue
		}
		var names []string
		for _, s := range attach {
			names = append(names, s.Name)
		}
		if err != nil || out != c.out || strings.Join(names, ",") != strings.Join(c.attach, ",") {
			t.Fatalf("%s %q: %q %v %v", c.agent, c.in, out, names, err)
		}
	}
}

// codexReady starts a Codex session on the fake process and answers RPCs.
func codexReady(t *testing.T) (*Manager, *fakeProcess, *runtime, func(method string, result map[string]any)) {
	t.Helper()
	m, p := fixture(t)
	s, _ := m.Create("codex", t.TempDir(), "cmd")
	_ = m.Start(s.ID)
	r := m.sessions[s.ID]
	m.receive(s.ID, r.generation, map[string]any{"id": "init", "result": map[string]any{}})
	m.receive(s.ID, r.generation, map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": "th"}}})
	answer := func(method string, result map[string]any) {
		go func() {
			for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
				p.mu.Lock()
				var id any
				for _, in := range p.in {
					if in["method"] == method {
						id = in["id"]
					}
				}
				p.mu.Unlock()
				if id != nil {
					m.receive(r.session.ID, r.generation, map[string]any{"id": id, "result": result})
					return
				}
			}
		}()
	}
	return m, p, r, answer
}

func sentMethod(p *fakeProcess, method string) map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := len(p.in) - 1; i >= 0; i-- {
		if p.in[i]["method"] == method {
			return p.in[i]
		}
	}
	return nil
}

func notices(t *testing.T, m *Manager, id string) []string {
	t.Helper()
	events, _ := m.store.Events(id, 0, 1000)
	var out []string
	for _, e := range events {
		if e.Kind == "notice" {
			var v map[string]any
			json.Unmarshal(e.Data, &v)
			out = append(out, str(v["text"]))
		}
	}
	return out
}

func TestCodexCommandsDriveTheAppServer(t *testing.T) {
	m, p, r, answer := codexReady(t)
	id := r.session.ID
	responder(t, m, p, r)("thread/settings/update", map[string]any{})

	if res, err := m.RunCommand(id, "plan", ""); err != nil || res.Options.Mode != "plan" || m.options(id).Mode != "plan" {
		t.Fatalf("/plan: %+v %v", res, err)
	}
	if _, err := m.RunCommand(id, "fast", "on"); err != nil || m.options(id).Speed != "priority" {
		t.Fatalf("/fast: %v %+v", err, m.options(id))
	}

	answer("thread/compact/start", map[string]any{})
	if err := runCmd(m, id, "compact", ""); err != nil {
		t.Fatal(err)
	}
	if sentMethod(p, "thread/compact/start") == nil || !r.turn || r.session.Status != "running" {
		t.Fatalf("compact turn: %v %s", r.turn, r.session.Status)
	}
	m.receive(id, r.generation, map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": "completed"}}})

	answer("review/start", map[string]any{"turn": map[string]any{"id": "t2"}})
	if err := runCmd(m, id, "review", "check the error paths"); err != nil {
		t.Fatal(err)
	}
	target := obj(obj(sentMethod(p, "review/start")["params"])["target"])
	if target["type"] != "custom" || target["instructions"] != "check the error paths" {
		t.Fatalf("review target: %v", target)
	}
	m.receive(id, r.generation, map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": "completed"}}})

	answer("thread/goal/set", map[string]any{})
	if err := runCmd(m, id, "goal", "ship it"); err != nil {
		t.Fatal(err)
	}
	if params := obj(sentMethod(p, "thread/goal/set")["params"]); params["objective"] != "ship it" || params["origin"] != "user" {
		t.Fatalf("goal: %v", params)
	}
	answer("mcpServerStatus/list", map[string]any{"data": []any{map[string]any{"name": "docs", "runtimeStatus": "ready", "tools": map[string]any{"a": 1, "b": 2}}}})
	if err := runCmd(m, id, "mcp", ""); err != nil {
		t.Fatal(err)
	}
	got := notices(t, m, id)
	if len(got) != 2 || got[0] != "Goal set: ship it"+planHold("plan") || got[1] != "MCP servers:\ndocs · ready · 2 tools" {
		t.Fatalf("notices: %q", got)
	}
	// "/plan task" switches the mode and sends the task as a turn.
	if res, err := m.RunCommand(id, "default", "go on"); err != nil || !res.Sent || m.options(id).Mode != "default" {
		t.Fatalf("/default task: %+v %v", res, err)
	}
	turn := sentMethod(p, "turn/start")
	if turn == nil || str(obj(asList(obj(turn["params"])["input"])[0])["text"]) != "go on" {
		t.Fatalf("task not sent: %v", turn)
	}
	m.receive(id, r.generation, map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": "completed"}}})

	// The fork is made by its own engine, not this one, which keeps running.
	m.store.setting("options:"+id, Options{Model: "m1"})
	type forkResult struct {
		res CommandResult
		err error
	}
	forkDone := make(chan forkResult, 1)
	go func() {
		res, err := m.RunCommand(id, "fork", "")
		forkDone <- forkResult{res, err}
	}()
	nr := forkingRuntime(t, m)
	m.receive(nr.session.ID, nr.generation, map[string]any{"id": "init", "result": map[string]any{}})
	waitUntil(t, "thread/fork", func() bool { return sentMethod(p, "thread/fork") != nil })
	fork := sentMethod(p, "thread/fork")
	if fork["id"] != "thread" {
		t.Fatalf("the fork was not asked of the new engine: %v", fork)
	}
	if params := obj(fork["params"]); params["threadId"] != "th" || params["excludeTurns"] != true || params["deferGoalContinuation"] != true {
		t.Fatalf("fork params: %v", params)
	}
	m.receive(nr.session.ID, nr.generation, map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": "forked"}}})
	fr := <-forkDone
	if fr.err != nil || fr.res.Session != "codex:forked" {
		t.Fatalf("fork: %+v %v", fr.res, fr.err)
	}
	m.mu.Lock()
	sourceAwake, forked := r.proc != nil, m.find("codex:forked")
	m.mu.Unlock()
	if !sourceAwake {
		t.Fatal("the source engine was stopped")
	}
	if forked == nil || forked.fork != nil || !strings.HasPrefix(forked.session.Title, "Fork: ") || forked.session.ReadOnly || m.options("codex:forked").Model != "m1" {
		t.Fatalf("forked session: %+v", forked)
	}
	if _, err := m.RunCommand(id, "theme", "dark"); err == nil {
		t.Fatal("unknown command accepted")
	}
}

func TestCodexSendAttachesSkills(t *testing.T) {
	m, p, r, _ := codexReady(t)
	// A warm capability cache, as after the page listed skills.
	m.metaMu.Lock()
	m.metadata = map[string]metadata{"codex:" + r.session.Cwd: {Skills: []any{map[string]any{"name": "pdf", "path": "/s/pdf/SKILL.md"}}, at: time.Now()}}
	m.metaMu.Unlock()
	if err := m.Send(r.session.ID, "fill the form with $pdf please"); err != nil {
		t.Fatal(err)
	}
	input := asList(obj(sentMethod(p, "turn/start")["params"])["input"])
	if len(input) != 2 || obj(input[0])["type"] != "skill" || obj(input[0])["path"] != "/s/pdf/SKILL.md" || obj(input[1])["text"] != "fill the form with $pdf please" {
		t.Fatalf("input: %v", input)
	}
	m.receive(r.session.ID, r.generation, map[string]any{"method": "turn/completed", "params": map[string]any{"turn": map[string]any{"status": "completed"}}})
	if err := m.Send(r.session.ID, "/theme dark"); err == nil || !strings.Contains(err.Error(), "unknown command") {
		t.Fatalf("unknown slash sent: %v", err)
	}
}

func TestCommandsRefuseReadOnlySessions(t *testing.T) {
	m, _, r, _ := codexReady(t)
	m.mu.Lock()
	r.session.ReadOnly = true
	m.mu.Unlock()
	if _, err := m.RunCommand(r.session.ID, "plan", ""); err == nil {
		t.Fatal("read-only session changed")
	}
}

// runCmd runs a command whose result the test does not need.
func runCmd(m *Manager, id, name, args string) error {
	_, err := m.RunCommand(id, name, args)
	return err
}

func TestClaudeHistoryShowsLocalCommandOutput(t *testing.T) {
	path := t.TempDir() + "/s.jsonl"
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"message":{"role":"user","content":"<command-name>/context</command-name>"}}`,
		`{"type":"system","subtype":"local_command","uuid":"c1","parentUuid":"u1","content":"<local-command-stdout>## Context Usage</local-command-stdout>"}`,
		`{"type":"system","subtype":"api_error","uuid":"e1","parentUuid":"c1","content":"hidden"}`,
	}
	os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	page, err := readClaudeHistory(path, Session{ID: "claude:x"}, "", 10)
	if err != nil || len(page.Events) != 2 {
		t.Fatalf("%d events: %v", len(page.Events), err)
	}
	var v map[string]any
	json.Unmarshal(page.Events[1].Data, &v)
	if v["subtype"] != "local_command" || !strings.Contains(str(v["content"]), "Context Usage") {
		t.Fatalf("local command record: %v", v)
	}
}

func TestClaudeHistoryShowsPeerMessages(t *testing.T) {
	path := t.TempDir() + "/s.jsonl"
	lines := []string{
		`{"type":"user","uuid":"u1","parentUuid":null,"message":{"role":"user","content":"review it"}}`,
		`{"type":"user","uuid":"m1","parentUuid":"u1","isMeta":true,"message":{"role":"user","content":"<system-reminder>hidden</system-reminder>"}}`,
		`{"type":"user","uuid":"p1","parentUuid":"m1","isMeta":true,"promptSource":"system","origin":{"kind":"peer","from":"ac77","handback":true,"handbackReportText":"## Report"},"message":{"role":"user","content":"Another Claude session sent a message:\n<agent-message from=\"ac77\">\n  ## Report\n</agent-message>"}}`,
	}
	os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600)
	page, err := readClaudeHistory(path, Session{ID: "claude:x"}, "", 10)
	if err != nil || len(page.Events) != 2 {
		t.Fatalf("%d events: %v", len(page.Events), err)
	}
	var p map[string]any
	json.Unmarshal(page.Events[1].Data, &p)
	if p["type"] != "workbench_peer" || !strings.HasPrefix(str(p["key"]), "peer:ac77:") || p["body"] != "## Report" || p["handback"] != true {
		t.Fatalf("peer record: %s", page.Events[1].Data)
	}
	// A report taken in mid-turn: a queued_command whose origin says it is one.
	queued := `{"type":"attachment","uuid":"q1","parentUuid":"p1","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"<agent-message from=\"ac78\">\n  ## Late\n</agent-message>","origin":{"kind":"peer","from":"ac78","handback":true,"handbackReportText":"## Late"}}}`
	os.WriteFile(path, []byte(strings.Join(append(lines, queued), "\n")+"\n"), 0o600)
	page, err = readClaudeHistory(path, Session{ID: "claude:x"}, "", 10)
	if err != nil || len(page.Events) != 3 {
		t.Fatalf("%d events: %v", len(page.Events), err)
	}
	var v map[string]any
	json.Unmarshal(page.Events[2].Data, &v)
	if v["type"] != "workbench_peer" || !strings.HasPrefix(str(v["key"]), "peer:ac78:") || v["body"] != "## Late" {
		t.Fatalf("queued peer record: %s", page.Events[2].Data)
	}
}

// forkingRuntime waits for the session a fork is starting.
func forkingRuntime(t *testing.T, m *Manager) *runtime {
	t.Helper()
	var nr *runtime
	waitUntil(t, "fork session", func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		for _, x := range m.sessions {
			if x.fork != nil && x.proc != nil {
				nr = x
				return true
			}
		}
		return false
	})
	return nr
}

// A fork Codex refuses leaves no session behind.
func TestCodexForkThatFails(t *testing.T) {
	m, _, r, _ := codexReady(t)
	got := make(chan error, 1)
	go func() {
		_, err := m.RunCommand(r.session.ID, "fork", "")
		got <- err
	}()
	nr := forkingRuntime(t, m)
	tmp := nr.session.ID
	m.receive(tmp, nr.generation, map[string]any{"id": "init", "result": map[string]any{}})
	m.receive(tmp, nr.generation, map[string]any{"id": "thread", "error": map[string]any{"message": "no such thread"}})
	if err := <-got; err == nil {
		t.Fatal("a failed fork reported success")
	}
	m.mu.Lock()
	left := m.sessions[tmp]
	m.mu.Unlock()
	if left != nil {
		t.Fatal("the failed fork's session was kept")
	}
}

// A Claude fork is written with its first message: until then the source
// is kept, and the engine starts with --resume --fork-session under the id
// chosen for it, which the session then takes.
func TestClaudeForkWaitsForItsFirstMessage(t *testing.T) {
	m, _ := fixture(t)
	m.catalog.CodexHome, m.catalog.ClaudeHome = t.TempDir(), t.TempDir()
	s, _ := m.Create("claude", t.TempDir(), "src")
	m.mu.Lock()
	m.sessions[s.ID].session.NativeID = "src-native"
	m.mu.Unlock()
	res, err := m.RunCommand(s.ID, "fork", "")
	if err != nil || res.Session == "" {
		t.Fatalf("fork: %+v %v", res, err)
	}
	var f forkSource
	m.store.readSetting("fork:"+res.Session, &f)
	if f.From != "src-native" || f.Session == "" {
		t.Fatalf("kept source: %+v", f)
	}
	// As after a restart (or its idle runtime dropped): listed and started
	// from what was kept.
	m.mu.Lock()
	delete(m.sessions, res.Session)
	m.mu.Unlock()
	listed, _ := m.NativeList()
	found := false
	for _, x := range listed {
		found = found || x.ID == res.Session && strings.HasPrefix(x.Title, "Fork: ")
	}
	if !found {
		t.Fatal("the fork is not listed before its first message")
	}
	if err := m.Start(res.Session); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	nr := m.find(res.Session)
	launched := nr.session
	launched.fork = nr.fork
	launched.run.Binary = "/nonexistent/claude"
	gen := nr.generation
	m.mu.Unlock()
	_, args, _ := agentCommand(launched)
	if !strings.Contains(strings.Join(args, " "), "--resume src-native --fork-session --session-id "+f.Session+" --name Fork: src") || !slices.Contains(args, "--allowedTools="+claudeMessageRules) {
		t.Fatalf("args: %v", args)
	}
	m.receive(res.Session, gen, map[string]any{"type": "system", "subtype": "init", "session_id": f.Session})
	m.mu.Lock()
	taken := m.find("claude:" + f.Session)
	m.mu.Unlock()
	var after forkSource
	m.store.readSetting("fork:"+res.Session, &after)
	if taken == nil || taken.fork != nil || after.From != "" {
		t.Fatalf("after the first message: %+v %+v", taken, after)
	}
}

// The new session box offers the commands that work before a session
// exists, with what each does there; the CLI's own commands and skills stay.
func TestFreshCatalog(t *testing.T) {
	meta := metadata{
		Commands: []any{
			map[string]any{"name": "init", "description": "Write CLAUDE.md"},
			map[string]any{"name": "btw", "description": "native side question"},
			map[string]any{"name": "dataviz", "description": "Charts skill"},
		},
		Skills: []any{map[string]any{"name": "dataviz"}},
	}
	fresh := func(agent string, meta metadata) map[string]Command {
		out := map[string]Command{}
		for _, c := range freshCatalog(agent, meta).Commands {
			out[c.Name] = c
		}
		return out
	}
	claude := fresh("claude", meta)
	if claude["plan"].Fresh != "option" || claude["model"].Fresh != "option" || claude["s"].Fresh != "page" {
		t.Fatalf("claude settings: %+v", claude)
	}
	if claude["init"].Source != "native" || claude["dataviz"].Kind != "skill" {
		t.Fatalf("claude's own: %+v", claude)
	}
	// The workbench's /btw needs a conversation; Claude's of the same name
	// does not stand in for it.
	if _, ok := claude["btw"]; ok {
		t.Fatal("/btw offered before a session")
	}
	codex := fresh("codex", metadata{})
	if codex["goal"].Fresh != "start" || codex["review"].Fresh != "start" || codex["skills"].Fresh != "page" {
		t.Fatalf("codex: %+v", codex)
	}
	for _, name := range []string{"side", "compact", "rename", "fork", "mcp", "diff", "new", "status", "usage", "quit"} {
		if _, ok := codex[name]; ok {
			t.Fatalf("/%s offered before a session", name)
		}
	}
	if !freshCommand("codex", "goal") || freshCommand("codex", "compact") || freshCommand("claude", "goal") {
		t.Fatal("commands that start a session")
	}
	// The session's own catalog is unchanged.
	if c, ok := lookupCommand("codex", "compact"); !ok || c.Fresh != "" {
		t.Fatalf("session catalog: %+v", c)
	}
}

// Codex /goal from the new session box starts the session and sets the goal
// once its thread is there.
func TestCreateWithCommandSetsTheGoal(t *testing.T) {
	m, p := fixture(t)
	go func() {
		answered := map[string]bool{}
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			m.mu.Lock()
			var id string
			var gen int
			for _, r := range m.sessions {
				if r.proc != nil {
					id, gen = r.session.ID, r.generation
				}
			}
			m.mu.Unlock()
			if id == "" {
				continue
			}
			if !answered["init"] {
				answered["init"], answered["thread"] = true, true
				m.receive(id, gen, map[string]any{"id": "init", "result": map[string]any{}})
				m.receive(id, gen, map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": "th"}}})
				continue
			}
			// Every other request (settings, the goal) is answered.
			p.mu.Lock()
			var asked []map[string]any
			for _, in := range p.in {
				if key := fmt.Sprint(in["id"]); in["method"] != nil && in["id"] != nil && !answered[key] {
					answered[key] = true
					asked = append(asked, in)
				}
			}
			p.mu.Unlock()
			for _, in := range asked {
				m.receive(id, gen, map[string]any{"id": in["id"], "result": map[string]any{}})
			}
			if answered["goal"] = sentMethod(p, "thread/goal/set") != nil && len(asked) == 0; answered["goal"] {
				return
			}
		}
	}()
	s, err := m.createWithCommand("codex", t.TempDir(), "", "/goal ship it", "goal", "ship it", nil)
	if err != nil {
		t.Fatal(err)
	}
	if s.NativeID != "th" || s.Title != "/goal ship it" {
		t.Fatalf("session: %+v", s)
	}
	// Named by the command, as Codex has no first message to name it by.
	if name := obj(sentMethod(p, "thread/name/set")["params"]); name["name"] != "/goal ship it" {
		t.Fatalf("name: %v", name)
	}
	if params := obj(sentMethod(p, "thread/goal/set")["params"]); params["objective"] != "ship it" || params["threadId"] != "th" {
		t.Fatalf("goal: %v", params)
	}
}
