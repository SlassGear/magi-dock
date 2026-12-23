package workbench

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestGlobMatch(t *testing.T) {
	for _, c := range []struct {
		pattern, s string
		want       bool
	}{
		{"git push origin *", "git push origin main", true},
		{"git push origin *", "git push upstream main", false},
		{"git status", "git status", true},
		{"git status", "git status -s", false},
		{"make test?", "make tests", true},
		{`echo \*`, "echo *", true},
		{`echo \*`, "echo x", false},
		{"a.b", "axb", false},
	} {
		if got := globMatch(c.pattern, c.s); got != c.want {
			t.Errorf("globMatch(%q, %q) = %v", c.pattern, c.s, got)
		}
	}
	if s := "rm -rf *.tmp?"; !globMatch(globEscape(s), s) || globMatch(globEscape(s), "rm -rf a.tmpx") {
		t.Fatal("an escaped pattern matches only itself")
	}
}

func writeRules(t *testing.T, root, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(approvalsFile))
	os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	// A rewrite within the same second and size is still read again.
	approvalCache.Lock()
	approvalCache.path = ""
	approvalCache.Unlock()
}

func TestRulesAreChecked(t *testing.T) {
	root := t.TempDir()
	for _, c := range []struct{ text, want string }{
		{"[[rule]]\nkind = \"tool\"\ntool = \"mcp__mail__send\"\ncwd = \"/x\"\n", "not one a rule may allow"},
		{"[[rule]]\nkind = \"tool\"\ntool = \"WebFetch\"\ncwd = \"/x\"\n", "not one a rule may allow"},
		{"[[rule]]\nkind = \"tool\"\ntool = \"Bash\"\ncwd = \"/x\"\n", "needs a command"},
		{"[[rule]]\nkind = \"tool\"\ntool = \"Edit\"\n", "needs a path or a cwd"},
		{"[[rule]]\nkind = \"tool\"\ntool = \"Edit\"\ncwd = \"/x\"\ncommand = \"ls\"\n", "only for Bash"},
		{"[[rule]]\nkind = \"ask\"\nfrom = \"main\"\n", "needs from and to"},
		{"[[rule]]\nkind = \"routine\"\nroutine = \"mail\"\n", "<folder>/<name>"},
		{"[[rule]]\nkind = \"everything\"\n", "tool, ask or routine"},
		{"[[rule]]\nkind = \"ask\"\nfrom = \"main\"\nto = \"mail\"\nwhen = \"always\"\n", "unknown setting"},
	} {
		writeRules(t, root, c.text)
		if rules, err := readApprovalRules(root); err == nil || !strings.Contains(err.Error(), c.want) || rules != nil {
			t.Errorf("%q: %v %v", c.text, rules, err)
		}
	}
	writeRules(t, root, "[[rule]]\nkind = \"ask\"\nfrom = \"main\"\nto = \"mail\"\n")
	if rules, err := readApprovalRules(root); err != nil || len(rules) != 1 || rules[0].ID != "ask-1" {
		t.Fatalf("%+v %v", rules, err)
	}
}

func bash(cmd string) approvalRequest {
	return approvalRequest{kind: "tool", tool: "Bash", command: cmd}
}

func TestToolRulesMatchWhereAndWhat(t *testing.T) {
	asComputer(t, "laptop")
	repo := t.TempDir()
	// Paths as a shell takes them (on Windows too, where \ is an escape).
	slashed := filepath.ToSlash(repo)
	rules := []ApprovalRule{
		{ID: "push", Kind: "tool", Tool: "Bash", Command: "git -C * push origin *", Cwd: repo},
		{ID: "elsewhere", Kind: "tool", Tool: "Bash", Command: "make", Computers: []string{"desktop"}},
		{ID: "codex-only", Kind: "tool", Tool: "Bash", Command: "go test ./...", Agent: "codex"},
		{ID: "edit", Kind: "tool", Tool: "Edit", Cwd: repo},
	}
	for _, c := range []struct {
		agent, cwd string
		req        approvalRequest
		want       string
	}{
		{"claude", repo, bash("git -C " + slashed + " push origin main"), "push"},
		{"claude", filepath.Join(repo, "sub"), bash("git -C " + slashed + " push origin main"), "push"},
		{"claude", t.TempDir(), bash("git -C " + slashed + " push origin main"), ""},
		{"claude", repo, approvalRequest{kind: "tool", tool: "Bash", command: "git -C " + slashed + " push origin main", cwd: t.TempDir()}, ""},
		{"claude", repo, bash(`git -C ` + repo + `\ push origin main`), ""},
		{"claude", repo, bash("git push origin main"), ""},
		{"claude", repo, bash("git -C . push origin main"), ""},
		{"claude", repo, bash("git push origin main && rm -rf ~"), ""},
		{"claude", repo, bash("git push origin main; echo"), ""},
		{"claude", repo, bash("git push origin $(whoami)"), ""},
		{"claude", repo, bash("make"), ""},
		{"claude", repo, bash("go test ./..."), ""},
		{"codex", repo, bash("go test ./..."), "codex-only"},
		{"claude", repo, approvalRequest{kind: "tool", tool: "Edit", path: filepath.Join(repo, "a.go")}, "edit"},
		{"claude", repo, approvalRequest{kind: "tool", tool: "Edit", path: "b/c.go"}, "edit"},
		{"claude", repo, approvalRequest{kind: "tool", tool: "Edit", path: "/etc/passwd"}, ""},
		{"claude", repo, approvalRequest{kind: "tool", tool: "Edit", path: "../outside.go"}, ""},
		{"claude", repo, approvalRequest{kind: "tool", tool: "mcp__slack__send"}, ""},
	} {
		r, ok := toolRule(rules, c.agent, c.cwd, c.req, nil)
		if got := map[bool]string{true: r.ID}[ok]; got != c.want {
			t.Errorf("%s %+v in %s: %q, want %q", c.agent, c.req, c.cwd, got, c.want)
		}
	}
	// What an assistant sends with is never allowed, however it is named.
	all := []ApprovalRule{{ID: "any", Kind: "tool", Tool: "Bash", Command: "*"}}
	send := filepath.Join(repo, "tools", "send.py")
	for _, c := range []struct{ cwd, cmd string }{
		{repo, "uv run tools/send.py draft-1"},
		{repo, "uv run tools//send.py draft-1"},
		{repo, "uv run ./tools/./send.py"},
		{filepath.Join(repo, "tools"), "uv run send.py"},
		{t.TempDir(), "python3 " + send},
	} {
		if _, ok := toolRule(all, "claude", c.cwd, bash(c.cmd), []string{send}); ok {
			t.Errorf("an outward script was allowed: %q in %s", c.cmd, c.cwd)
		}
	}
	// Nor what decides what goes through.
	edits := []ApprovalRule{{ID: "edits", Kind: "tool", Tool: "Edit", Cwd: repo}, {ID: "sed", Kind: "tool", Tool: "Bash", Command: "sed *"}}
	for _, p := range []string{"shared/approvals.toml", "mail/assistant.toml", "mail/settings.toml", ".git/hooks/pre-push", ".claude/settings.json", "~/.dsh/profiles/web.yml", "~/.gitconfig", "~/.config/git/config"} {
		if _, ok := toolRule(edits, "claude", repo, approvalRequest{kind: "tool", tool: "Edit", path: p}, nil); ok {
			t.Errorf("an edit of %s was allowed", p)
		}
		if _, ok := toolRule(edits, "claude", repo, bash("sed -i s/a/b/ "+p), nil); ok {
			t.Errorf("a command changing %s was allowed", p)
		}
	}
	// However the shell would spell it.
	for _, cmd := range []string{
		"sed -i s/a/b/ .gi''t/config", `sed -i s/a/b/ .gi\t/config`, "sed -i s/a/b/ .gi?/config", "sed -i s/a/b/ .g*/config",
		"rsync -a x .claude", "cp --target-directory=.git/hooks x", "cp -t.git/hooks x", "sed -i s/a/b/ .git",
		"GIT_DIR=x sed -i s/a/b/ y", "env -C .git sed -i s/a/b/ config",
	} {
		if _, ok := toolRule(edits, "claude", repo, bash(cmd), nil); ok {
			t.Errorf("%q was allowed", cmd)
		}
	}
	for _, cmd := range []string{"python -m tools.send x", "uv run python -m tools.send"} {
		if _, ok := toolRule(all, "claude", repo, bash(cmd), []string{send}); ok {
			t.Errorf("an outward module was allowed: %q", cmd)
		}
	}
	if _, ok := toolRule(edits, "claude", repo, approvalRequest{kind: "tool", tool: "Read", path: "mail/assistant.toml"}, nil); ok {
		t.Error("a Read matched an Edit rule")
	}
}

func TestPushToAPublicCloneIsNeverAllowed(t *testing.T) {
	repo := filepath.ToSlash(t.TempDir())
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Skip("git:", string(out))
	}
	all := []ApprovalRule{{ID: "any", Kind: "tool", Tool: "Bash", Command: "*"}}
	if _, ok := toolRule(all, "claude", t.TempDir(), bash("git -C "+repo+" push origin main"), nil); !ok {
		t.Fatal("a push into a private clone is refused")
	}
	// A push that does not say where, or git that may run something else.
	for _, cmd := range []string{"git push origin main", "git", "git -c alias.p=push p", "git -C " + repo + " config core.hooksPath x",
		"git -C " + repo + " submodule foreach git push", "git -C " + repo + " subtree push", "git-push origin", "git send-pack x", "git -C " + repo + " send-pack x",
		"git pu''sh", "GIT_CONFIG_COUNT=1 git -C " + repo + " push", "git --git-dir=x status", "git -C rel push"} {
		if _, ok := toolRule(all, "claude", repo, bash(cmd), nil); ok {
			t.Errorf("%q was allowed", cmd)
		}
	}
	hook := filepath.Join(repo, ".git", "hooks", "pre-push")
	os.MkdirAll(filepath.Dir(hook), 0o755)
	os.WriteFile(hook, []byte("#!/bin/sh\n# Added by private_check.py\nexec uv run x/private_check.py hook\n"), 0o755)
	exec.Command("git", "-C", repo, "config", "alias.up", "push origin HEAD").Run()
	for _, cmd := range []string{"git -C " + repo + " push origin main", "nice git -C " + repo + " push", "git --no-pager -C " + repo + " push", "/usr/bin/git -C " + repo + " push", `git -C ` + repo + ` "push"`, "git -C " + repo + " up"} {
		if _, ok := toolRule(all, "claude", repo, bash(cmd), nil); ok {
			t.Errorf("%q from a public clone was allowed", cmd)
		}
	}
	elsewhere := t.TempDir()
	for _, cmd := range []string{"git -C " + repo + " push", "git -C " + repo + " -c a=b push", "git --git-dir=" + filepath.Join(repo, ".git") + " push", "git -C " + filepath.Join(repo, ".") + "/ push"} {
		if _, ok := toolRule(all, "claude", elsewhere, bash(cmd), nil); ok {
			t.Errorf("%q into a public clone was allowed", cmd)
		}
	}
	if _, ok := toolRule(all, "claude", repo, bash("git status"), nil); !ok {
		t.Error("git status in a public clone was refused")
	}
}

func TestDescribeRequests(t *testing.T) {
	claude := map[string]any{"request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "input": map[string]any{"command": "ls"}}}
	if d := describeRequest("claude", claude); d.kind != "tool" || d.tool != "Bash" || d.command != "ls" {
		t.Fatalf("claude: %+v", d)
	}
	plan := map[string]any{"request": map[string]any{"subtype": "can_use_tool", "tool_name": "ExitPlanMode"}}
	if d := describeRequest("claude", plan); d.kind != "other" {
		t.Fatalf("plan: %+v", d)
	}
	codex := map[string]any{"method": "item/commandExecution/requestApproval", "params": map[string]any{"command": []any{"go", "test"}, "cwd": "/w/sub"}}
	if d := describeRequest("codex", codex); d.tool != "Bash" || d.command != "go test" || d.cwd != "/w/sub" {
		t.Fatalf("codex: %+v", d)
	}
	change := map[string]any{"method": "item/fileChange/requestApproval", "params": map[string]any{}}
	if d := describeRequest("codex", change); d.kind != "other" {
		t.Fatalf("codex file change: %+v", d)
	}
	q := map[string]any{"method": "item/tool/requestUserInput", "params": map[string]any{"questions": []any{map[string]any{"id": "pr", "question": "Which PR?", "options": []any{map[string]any{"label": "#1"}}}}}}
	if d := describeRequest("codex", q); d.kind != "question" || d.questions[0].ID != "pr" || d.questions[0].Options[0] != "#1" {
		t.Fatalf("codex question: %+v", d)
	}
}

func TestSplitAnswers(t *testing.T) {
	if got := splitAnswers("1: Postgres\n2. Small\nand cheap", 2); !reflect.DeepEqual(got, []string{"Postgres", "Small\nand cheap"}) {
		t.Fatalf("%q", got)
	}
	if got := splitAnswers("Postgres", 2); !reflect.DeepEqual(got, []string{"Postgres", "Postgres"}) {
		t.Fatalf("unnumbered: %q", got)
	}
	if got := splitAnswers("1. only one", 1); got[0] != "1. only one" {
		t.Fatalf("one question: %q", got)
	}
}

func setUpRules(t *testing.T, m *Manager, rules string) string {
	t.Helper()
	if _, err := m.setUp(filepath.Join(t.TempDir(), "assistants"), "claude", "", "en"); err != nil {
		t.Fatal(err)
	}
	root := m.assistantsRoot()
	writeRules(t, root, rules)
	return root
}

func waitInput(t *testing.T, p *fakeProcess, match func(map[string]any) bool) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		p.mu.Lock()
		for _, v := range p.in {
			if match(v) {
				p.mu.Unlock()
				return v
			}
		}
		p.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

func controlResponse(id string) func(map[string]any) bool {
	return func(v map[string]any) bool {
		return str(v["type"]) == "control_response" && str(obj(obj(v["response"]))["request_id"]) == id
	}
}

func TestARuleApprovesAndTheUserStillDecidesTheRest(t *testing.T) {
	m, p := fixture(t)
	work := t.TempDir()
	setUpRules(t, m, "[[rule]]\nid = \"status\"\nkind = \"tool\"\ntool = \"Bash\"\ncommand = \"git status\"\ncwd = \""+filepath.ToSlash(work)+"\"\n")
	s, _ := m.Create("claude", work, "work")
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[s.ID]
	ask := func(id, cmd string) {
		m.receive(s.ID, r.generation, map[string]any{"type": "control_request", "request_id": id, "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "input": map[string]any{"command": cmd}}})
	}
	ask("a", "git status")
	ask("b", "git reset --hard")
	got := waitInput(t, p, controlResponse("a"))
	if got == nil || str(obj(obj(got["response"])["response"])["behavior"]) != "allow" {
		t.Fatalf("not approved by the rule: %v", got)
	}
	time.Sleep(50 * time.Millisecond)
	m.mu.Lock()
	_, waiting := r.pending["b"]
	m.mu.Unlock()
	if !waiting {
		t.Fatal("a request no rule allows did not wait for the user")
	}
	// The user approves it by hand: recorded, for Moss's proposals.
	if err := m.Reply(r.session.ID, "b", true, nil); err != nil {
		t.Fatal(err)
	}
	log, _ := m.ApprovalLogSince(1)
	if len(log) != 2 || log[0].Rule != "status" || log[1].Rule != "" || log[1].Detail != "git reset --hard" {
		t.Fatalf("log: %+v", log)
	}
}

func TestARuleIDNamesItsComputer(t *testing.T) {
	asComputer(t, "laptop")
	one := ruleFor(bash("make"), "/w")
	asComputer(t, "desktop")
	if two := ruleFor(bash("make"), "/w"); two.ID == one.ID {
		t.Fatalf("the same id on two computers: %s", one.ID)
	}
}

func TestAlwaysAllowAddsTheExactRule(t *testing.T) {
	asComputer(t, "laptop.local")
	m, _ := fixture(t)
	root := setUpRules(t, m, "")
	os.Remove(filepath.Join(root, filepath.FromSlash(approvalsFile)))
	work := t.TempDir()
	s, _ := m.Create("claude", work, "work")
	m.Start(s.ID)
	r := m.sessions[s.ID]
	m.receive(s.ID, r.generation, map[string]any{"type": "control_request", "request_id": "a", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "input": map[string]any{"command": "make test"}}})
	rule, err := m.AddStandingRule(r.session.ID, "a")
	if err != nil {
		t.Fatal(err)
	}
	if rule.Command != `make test` || rule.Cwd != homeShort(r.session.Cwd) || !reflect.DeepEqual(rule.Computers, []string{"laptop"}) {
		t.Fatalf("rule: %+v", rule)
	}
	rules, err := readApprovalRules(root)
	if err != nil || len(rules) != 1 || rules[0].ID != rule.ID {
		t.Fatalf("file: %+v %v", rules, err)
	}
	if _, ok := toolRule(rules, "claude", work, bash("make tests"), nil); ok {
		t.Fatal("the rule is wider than the request")
	}
	// What no rule may allow is refused.
	m.receive(s.ID, r.generation, map[string]any{"type": "control_request", "request_id": "b", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "Bash", "input": map[string]any{"command": "make | tee log"}}})
	if _, err := m.AddStandingRule(r.session.ID, "b"); err == nil {
		t.Fatal("a command with a pipe became a rule")
	}
}

func TestAForwardedQuestionIsAnsweredByTheAskingSession(t *testing.T) {
	m, p := fixture(t)
	s, _ := m.Create("claude", t.TempDir(), "reviewer")
	m.Start(s.ID)
	r := m.sessions[s.ID]
	qs := []forwardQuestion{{ID: "Which PR?", Text: "Which PR?", Options: []string{"#1", "#2"}}, {ID: "Depth?", Text: "Depth?"}}
	m.receive(s.ID, r.generation, map[string]any{"type": "control_request", "request_id": "q", "request": map[string]any{"subtype": "can_use_tool", "tool_name": "AskUserQuestion", "input": map[string]any{"questions": []any{map[string]any{"question": "Which PR?"}, map[string]any{"question": "Depth?"}}}}})
	m.mu.Lock()
	request := r.pending["q"]
	m.mu.Unlock()
	msg := AgentMessage{ID: "m-fwd", Kind: "ask", From: "someone", FromLabel: "Reviewer", To: "x", Text: forwardText("Reviewer", "m-1", qs), Status: "queued", Created: time.Now().UTC().Format(time.RFC3339Nano)}
	if err := m.store.saveMessage(msg); err != nil {
		t.Fatal(err)
	}
	// A failed turn's text is not an answer: the question waits.
	m.forwarded.add("m-failed", forwarded{r: r, key: "q", request: request, agent: "claude", questions: qs, rule: "pair"})
	m.store.saveMessage(AgentMessage{ID: "m-failed", Kind: "ask", From: "someone", To: "x", Text: "?", Status: "queued", Created: msg.Created})
	m.sendAnswer("m-failed", "someone", "(Magi Dock: no answer)", "failed", false)
	m.mu.Lock()
	_, waiting := r.pending["q"]
	m.mu.Unlock()
	if !waiting {
		t.Fatal("a failed turn answered the question")
	}
	// Last words forwarded because the asker never replied are not an
	// answer either.
	m.forwarded.add("m-auto", forwarded{r: r, key: "q", request: request, agent: "claude", questions: qs, rule: "pair"})
	m.store.saveMessage(AgentMessage{ID: "m-auto", Kind: "ask", From: "someone", To: "x", Text: "?", Status: "working", Created: msg.Created})
	m.sendAnswer("m-auto", "someone", "#2 probably", "answered", true)
	m.mu.Lock()
	_, waiting = r.pending["q"]
	m.mu.Unlock()
	if !waiting {
		t.Fatal("forwarded last words answered the question")
	}
	// A later request that reused the key is not answered with this.
	m.forwarded.add("m-stale", forwarded{r: r, key: "q", request: map[string]any{}, agent: "claude", questions: qs, rule: "pair"})
	if err := m.answerForwarded(forwarded{r: r, key: "q", request: map[string]any{}, agent: "claude", questions: qs, rule: "pair"}, "x"); err == nil {
		t.Fatal("answered another request with the same key")
	}
	m.forwarded.add(msg.ID, forwarded{r: r, key: "q", request: request, agent: "claude", questions: qs, rule: "pair"})
	if _, err := m.sendAnswer(msg.ID, "someone", "1: #2\n2: a quick look", "answered", false); err != nil {
		t.Fatal(err)
	}
	got := waitInput(t, p, controlResponse("q"))
	answers := obj(obj(obj(obj(got["response"])["response"])["updatedInput"])["answers"])
	if answers["Which PR?"] != "#2" || answers["Depth?"] != "a quick look" {
		t.Fatalf("answers: %v", got)
	}
	if v, _ := m.store.message(msg.ID); v.Status != "answered" || v.ReplyStatus != "delivered" {
		t.Fatalf("message: %+v", v)
	}
	// Answered on the screen first: a late answer is kept and wakes no one.
	m.forwarded.add("m-late", forwarded{r: r, key: "q2", request: request, agent: "claude", questions: qs, rule: "pair"})
	m.store.saveMessage(AgentMessage{ID: "m-late", Kind: "ask", From: "someone", To: "x", Text: "?", Status: "queued", Created: msg.Created})
	m.forwarded.dropFor(r, "q2")
	if v, err := m.sendAnswer("m-late", "someone", "#1", "answered", false); err != nil || v.Reply != "#1" || v.ReplyStatus != "delivered" {
		t.Fatalf("late answer: %+v %v", v, err)
	}
	if !strings.Contains(msg.Text, "1. Which PR?\n   Options: #1 / #2") || !strings.Contains(msg.Text, "starting with its number") {
		t.Fatalf("question text:\n%s", msg.Text)
	}
}

func TestRoutineGoesOnOnlyWithItsRuleAndItsWord(t *testing.T) {
	asComputer(t, "laptop")
	m, _ := fixture(t)
	setUpRules(t, m, "[[rule]]\nkind = \"routine\"\nroutine = \"mail/Check mail\"\n\n[[rule]]\nkind = \"routine\"\nroutine = \"mail/Elsewhere\"\ncomputers = [\"desktop\"]\n")
	check := Routine{Name: "Check mail", CreatedBy: "file:mail"}
	if !m.routineAutoApproved(check, "auto-approve\n2 new\n") {
		t.Fatal("the rule and the command's word did not let it go on")
	}
	if withoutAutoApprove("auto-approve\n2 new\n") != "2 new\n" {
		t.Fatal("the agent gets the marker")
	}
	if m.routineAutoApproved(check, "2 new\n") {
		t.Fatal("went on without the command's word")
	}
	// Only the command's first line: a fetched mail cannot say it.
	if m.routineAutoApproved(check, "2 new\nSubject: hi\nauto-approve\n") {
		t.Fatal("went on with the marker inside the output")
	}
	if m.routineAutoApproved(Routine{Name: "Other", CreatedBy: "file:mail"}, "auto-approve\n") {
		t.Fatal("went on without a rule")
	}
	if m.routineAutoApproved(Routine{Name: "Elsewhere", CreatedBy: "file:mail"}, "auto-approve\n") {
		t.Fatal("a rule for another computer held here")
	}
}

func TestQuestionsGoBackToTheSessionThatAsked(t *testing.T) {
	m, p := fixture(t)
	work := t.TempDir()
	root := setUpRules(t, m, "[[rule]]\nid = \"pair\"\nkind = \"ask\"\nfrom = \""+filepath.ToSlash(work)+"\"\nto = \"reviewer\"\n")
	dir := filepath.Join(root, "reviewer")
	os.MkdirAll(dir, 0o755)
	os.WriteFile(filepath.Join(dir, "assistant.toml"), []byte("name = \"Reviewer\"\nagent = \"codex\"\n"), 0o644)
	m.assistantsChanged()
	start := func(cwd, thread string) *runtime {
		s, _ := m.Create("codex", cwd, thread)
		if err := m.Start(s.ID); err != nil {
			t.Fatal(err)
		}
		gen := m.sessions[s.ID].generation
		m.receive(s.ID, gen, map[string]any{"id": "init", "result": map[string]any{}})
		m.receive(s.ID, gen, map[string]any{"id": "thread", "result": map[string]any{"thread": map[string]any{"id": thread}}})
		m.mu.Lock()
		defer m.mu.Unlock()
		return m.find("codex:" + thread)
	}
	asker, r := start(work, "work"), start(dir, "rev")
	msg := AgentMessage{ID: "m-ask1", Kind: "ask", From: asker.session.ID, FromLabel: "work", To: "reviewer", ToSession: r.session.ID, Text: "Review my branch", Status: "working", Root: "m-ask1", Created: time.Now().UTC().Format(time.RFC3339Nano)}
	m.store.saveMessage(msg)
	m.mu.Lock()
	r.routineRun = msgTag + msg.ID
	m.mu.Unlock()
	question := func(id, text string) {
		m.receive(r.session.ID, r.generation, map[string]any{"id": id, "method": "item/tool/requestUserInput", "params": map[string]any{"questions": []any{map[string]any{"id": "pr", "question": text, "options": []any{map[string]any{"label": "#1"}, map[string]any{"label": "#2"}}}}}})
	}
	question("q1", "Which PR?")
	// The asking session gets the question as an ask from the reviewer.
	var fwd AgentMessage
	deadline := time.Now().Add(5 * time.Second)
	for fwd.ID == "" && time.Now().Before(deadline) {
		if list, _ := m.store.messagesWhere(`sender=?`, r.session.ID); len(list) > 0 {
			fwd = list[0]
		}
		time.Sleep(10 * time.Millisecond)
	}
	if fwd.ID == "" || fwd.Kind != "ask" || fwd.To != asker.session.ID || !strings.Contains(fwd.Text, "Which PR?") || fwd.Depth != 1 {
		t.Fatalf("forwarded: %+v", fwd)
	}
	// Its answer answers the question (once the workbench noted the ask).
	msgWait(t, "noted", func() bool {
		m.forwarded.mu.Lock()
		defer m.forwarded.mu.Unlock()
		_, ok := m.forwarded.byID[fwd.ID]
		return ok
	})
	if _, err := m.sendAnswer(fwd.ID, asker.session.ID, "#2", "answered", false); err != nil {
		t.Fatal(err)
	}
	got := waitInput(t, p, func(v map[string]any) bool { return fmt.Sprint(v["id"]) == "q1" && v["result"] != nil })
	if got == nil || !strings.Contains(fmt.Sprint(got["result"]), "#2") {
		t.Fatalf("answer: %v", got)
	}
	// "ASK THE USER" leaves it waiting for the user.
	writeRules(t, root, "")
	m.receive(r.session.ID, r.generation, map[string]any{"id": "q3", "method": "item/tool/requestUserInput", "params": map[string]any{"questions": []any{map[string]any{"id": "x", "question": "Budget?"}}}})
	m.mu.Lock()
	q3 := r.pending["q3"]
	m.mu.Unlock()
	if err := m.answerForwarded(forwarded{r: r, key: "q3", request: q3, agent: "codex", questions: []forwardQuestion{{ID: "x", Text: "Budget?"}}, rule: "pair"}, "ask the user."); err == nil {
		t.Fatal("a question left to the user was answered")
	}
	m.mu.Lock()
	_, waiting := r.pending["q3"]
	m.mu.Unlock()
	if !waiting {
		t.Fatal("the question no longer waits for the user")
	}
	// Without a rule for the pair, the question only waits for the user.
	question("q2", "Again?")
	time.Sleep(100 * time.Millisecond)
	if list, _ := m.store.messagesWhere(`sender=?`, r.session.ID); len(list) != 1 {
		t.Fatalf("forwarded without a rule: %d", len(list))
	}
}

func TestDescribeAgyRequests(t *testing.T) {
	perm := func(tc map[string]any) map[string]any {
		return map[string]any{"method": "session/request_permission", "params": map[string]any{"toolCall": tc}}
	}
	for _, c := range []struct {
		name string
		tc   map[string]any
		want approvalRequest
	}{
		{"command", map[string]any{"kind": "execute", "rawInput": map[string]any{"CommandLine": "go test ./..."}}, approvalRequest{kind: "tool", tool: "Bash", command: "go test ./..."}},
		{"command in args", map[string]any{"kind": "execute", "args": map[string]any{"CommandLine": "ls"}}, approvalRequest{kind: "tool", tool: "Bash", command: "ls"}},
		{"command as title", map[string]any{"kind": "execute", "title": "make"}, approvalRequest{kind: "tool", tool: "Bash", command: "make"}},
		{"edit", map[string]any{"kind": "edit", "rawInput": map[string]any{"Path": "/w/a.go"}}, approvalRequest{kind: "tool", tool: "Edit", path: "/w/a.go"}},
		{"edit by location", map[string]any{"kind": "edit", "locations": []any{map[string]any{"path": "/w/b.go"}}}, approvalRequest{kind: "tool", tool: "Edit", path: "/w/b.go"}},
		{"read", map[string]any{"kind": "read", "rawInput": map[string]any{"Path": "/w/c.go"}}, approvalRequest{kind: "tool", tool: "Read", path: "/w/c.go"}},
		{"other", map[string]any{"kind": "fetch", "title": "Fetch"}, approvalRequest{kind: "tool", tool: "fetch"}},
	} {
		if got := describeAgyRequest(perm(c.tc)); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if got := describeAgyRequest(map[string]any{"method": "elicitation/create"}); got.kind != "other" {
		t.Errorf("a question is no tool request: %+v", got)
	}
	// Rules still see agy's requests as nothing they match.
	if got := describeRequest("agy", perm(map[string]any{"kind": "execute", "title": "ls"})); got.kind != "other" {
		t.Errorf("rules match agy: %+v", got)
	}
}

func TestSuggestionsLeaveOutAgy(t *testing.T) {
	m, _ := fixture(t)
	setUpRules(t, m, "")
	work := t.TempDir()
	for i := 0; i < 3; i++ {
		m.store.logApproval(ApprovalLog{Session: "agy:a", Agent: "agy", Kind: "tool", Tool: "Bash", Detail: "make lint", Cwd: work})
		m.store.logApproval(ApprovalLog{Session: "agy:a", Agent: "agy", Rule: AgyPlanAutoRule, Kind: "tool", Tool: "Bash", Detail: "make lint", Cwd: work})
		m.store.logApproval(ApprovalLog{Session: "c", Agent: "claude", Kind: "tool", Tool: "Bash", Detail: "make test", Cwd: work})
	}
	got, err := m.SuggestApprovalRules()
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Command != "make test" {
		t.Fatalf("suggestions: %+v", got)
	}
}

func TestAnOlderApprovalLogTakesItsSessionsAgent(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.db.Exec(`DROP TABLE approval_log;
CREATE TABLE approval_log(time TEXT NOT NULL,session TEXT NOT NULL,rule TEXT NOT NULL,kind TEXT NOT NULL,tool TEXT NOT NULL,detail TEXT NOT NULL,cwd TEXT NOT NULL);
INSERT INTO sessions(id,agent) VALUES('s1','codex');
INSERT INTO approval_log VALUES('2026-12-01T00:00:00Z','s1','','tool','Bash','ls','/w'),('2026-12-01T00:00:01Z','','r','routine','','daily','')`)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = OpenStore(dir); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	log, err := s.approvalLog(time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 2 || log[0].Agent != "codex" || log[1].Agent != "" {
		t.Fatalf("log: %+v", log)
	}
}
