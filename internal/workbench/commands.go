package workbench

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// "/" commands and "$" skills in the composer.
//
// Claude publishes its own command catalog (initialize) and runs "/name
// args" itself, so its commands pass through as text. Codex's slash commands
// are implemented by its TUI, so the workbench maps the meaningful ones to
// app-server calls. Commands that change a session setting are handled here
// for both agents, so the option pills stay the single source of truth.

type Command struct {
	Name         string   `json:"name"`
	Aliases      []string `json:"aliases,omitempty"`
	ArgumentHint string   `json:"argumentHint,omitempty"`
	Description  string   `json:"description,omitempty"`
	Kind         string   `json:"kind"`   // command | skill
	Source       string   `json:"source"` // native | workbench
	// Action is done by the page itself: new, status, skills, snippet,
	// snippets.
	Action string `json:"action,omitempty"`
	// In the new session box only: option, start or page (workbenchCommand).
	Fresh string `json:"fresh,omitempty"`
}

type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Path        string `json:"path,omitempty"`
}

type Catalog struct {
	Commands []Command `json:"commands"`
	Skills   []Skill   `json:"skills"`
}

type workbenchCommand struct {
	Command
	agents string // "", or comma-separated agents e.g. "codex", "claude", "codex,agy"
	// What it does in the new session box, before a session exists:
	// "option" changes the settings the session starts with, "start" starts
	// the session with it, "page" is done by the page; "" needs a
	// conversation and is not offered there.
	fresh string
}

func (c workbenchCommand) matches(agent string) bool {
	if c.agents == "" {
		return true
	}
	for _, a := range strings.Split(c.agents, ",") {
		if a == agent {
			return true
		}
	}
	return false
}

var workbenchCommands = []workbenchCommand{
	{agents: "codex,agy,dsh", Command: Command{Name: "side", Aliases: []string{"btw"}, ArgumentHint: "[question]", Description: "Open a side chat without interrupting this task"}},
	{agents: "claude", Command: Command{Name: "btw", ArgumentHint: "[question]", Description: "Ask a side question without interrupting this task"}},
	{fresh: "option", Command: Command{Name: "plan", ArgumentHint: "[task]", Description: "Switch to plan mode, and send the task if given"}},
	{fresh: "option", Command: Command{Name: "default", ArgumentHint: "[task]", Description: "Leave plan mode, and send the task if given"}},
	{fresh: "option", Command: Command{Name: "model", ArgumentHint: "<model>", Description: "Set the model for this session"}},
	{fresh: "option", Command: Command{Name: "effort", ArgumentHint: "<level>", Description: "Set the reasoning effort"}},
	{fresh: "option", Command: Command{Name: "permissions", ArgumentHint: "<profile>", Description: "Set what the agent may do"}},
	{agents: "claude,codex", fresh: "option", Command: Command{Name: "fast", ArgumentHint: "[on|off]", Description: "Toggle fast mode"}},
	{agents: "dsh", fresh: "option", Command: Command{Name: "team", ArgumentHint: "[task|off]", Description: "Let the agent and its subagents share a task board, and send the task if given"}},
	{agents: "codex,dsh", Command: Command{Name: "compact", Description: "Summarize the conversation to free context"}},
	{agents: "codex,agy", fresh: "start", Command: Command{Name: "review", ArgumentHint: "[instructions]", Description: "Review the current changes for issues"}},
	{agents: "codex,dsh", fresh: "start", Command: Command{Name: "goal", ArgumentHint: "[<objective>|clear|edit|pause|resume]", Description: "Set, show, pause or clear the goal of a long task"}},
	{agents: "codex,agy,dsh", Command: Command{Name: "rename", ArgumentHint: "<name>", Description: "Rename the current session"}},
	{Command: Command{Name: "fork", Description: "Fork the current chat into a new session"}},
	{agents: "codex", Command: Command{Name: "mcp", Description: "List MCP servers and their tools"}},
	{agents: "codex", Command: Command{Name: "diff", Description: "Show git diff, including untracked files"}},
	{agents: "codex,agy,dsh", Command: Command{Name: "new", Description: "Start a new chat in this project", Action: "new"}},
	{agents: "codex,agy,dsh", Command: Command{Name: "status", Description: "Show session configuration and token usage", Action: "status"}},
	{Command: Command{Name: "usage", Description: "Show account usage and limits", Action: "status"}},
	{agents: "codex,dsh", fresh: "page", Command: Command{Name: "skills", Description: "Use skills for specific tasks", Action: "skills"}},
	{agents: "codex,agy,dsh", Command: Command{Name: "quit", Aliases: []string{"exit"}, Description: "Put the engine to sleep"}},
	// Snippets (docs/architecture.md#snippets): the page inserts or edits them; never sent.
	{fresh: "page", Command: Command{Name: "s", ArgumentHint: "<filter>", Description: "Insert a snippet", Action: "snippet"}},
	{fresh: "page", Command: Command{Name: "snippets", Description: "Edit your snippets", Action: "snippets"}},
}

// Argument hints for Claude commands that report none in stream-json mode
// (from their terminal versions).
var claudeHints = map[string]string{"goal": "[<condition> | clear]"}

func workbenchFor(agent string) []Command {
	out := []Command{}
	for _, c := range workbenchCommands {
		if c.matches(agent) {
			cmd := c.Command
			cmd.Kind, cmd.Source = "command", "workbench"
			out = append(out, cmd)
		}
	}
	return out
}

// freshFor is workbenchFor in the new session box: the commands that work
// before a session exists, with what each does there (Command.Fresh).
func freshFor(agent string) []Command {
	out := []Command{}
	for _, c := range workbenchCommands {
		if c.matches(agent) && c.fresh != "" {
			cmd := c.Command
			cmd.Kind, cmd.Source, cmd.Fresh = "command", "workbench", c.fresh
			out = append(out, cmd)
		}
	}
	return out
}

// freshCommand is a command that starts a session (fresh "start").
func freshCommand(agent, name string) bool {
	for _, c := range freshFor(agent) {
		if c.Fresh == "start" && c.Name == name {
			return true
		}
	}
	return false
}

// buildCatalog merges the workbench commands with what the CLI reports.
func buildCatalog(agent string, meta metadata) Catalog {
	return mergeCatalog(agent, workbenchFor(agent), meta)
}

// freshCatalog is the catalog of the new session box (freshFor).
func freshCatalog(agent string, meta metadata) Catalog {
	return mergeCatalog(agent, freshFor(agent), meta)
}

// mergeCatalog adds what the CLI reports to the given workbench commands.
// Every workbench command's name stays taken, offered here or not, so a CLI
// command of the same name never stands in for it.
func mergeCatalog(agent string, commands []Command, meta metadata) Catalog {
	cat := Catalog{Commands: commands, Skills: []Skill{}}
	taken := map[string]bool{}
	for _, c := range workbenchFor(agent) {
		taken[c.Name] = true
		for _, a := range c.Aliases {
			taken[a] = true
		}
	}
	for _, raw := range meta.Skills {
		s := obj(raw)
		cat.Skills = append(cat.Skills, Skill{Name: str(s["name"]), Description: str(s["description"]), Path: str(s["path"])})
	}
	if agent == "agy" || agent == "dsh" {
		for _, raw := range meta.Commands {
			c := obj(raw)
			name := strings.TrimPrefix(str(c["name"]), "/")
			if name == "" || taken[name] {
				continue
			}
			hint := str(obj(c["input"])["hint"])
			cat.Commands = append(cat.Commands, Command{
				Name:         name,
				ArgumentHint: hint,
				Description:  str(c["description"]),
				Kind:         "command",
				Source:       "native",
			})
		}
		return cat
	}
	if agent != "claude" {
		return cat
	}
	// Skills by name, and plugin skills ("plugin:name") by their bare name,
	// which is how the command list shows them (-1 when two share it).
	skill, bare := map[string]int{}, map[string]int{}
	for i, s := range cat.Skills {
		skill[s.Name] = i
		if j := strings.LastIndex(s.Name, ":"); j >= 0 {
			if _, dup := bare[s.Name[j+1:]]; dup {
				bare[s.Name[j+1:]] = -1
			} else {
				bare[s.Name[j+1:]] = i
			}
		}
	}
	terminal := map[string]bool{}
	for _, t := range meta.TerminalCommands {
		terminal[t] = true
	}
	for _, raw := range meta.Commands {
		c := obj(raw)
		name := str(c["name"])
		if name == "" || terminal[name] || strings.HasPrefix(name, "__") {
			continue
		}
		kind := "command"
		i, ok := skill[name]
		if !ok {
			i, ok = bare[name]
			ok = ok && i >= 0
		}
		if ok {
			kind = "skill"
			// "$docx" is sent as "/docx", the name the CLI runs it by.
			cat.Skills[i].Name = name
			// Claude lists skills by name only; the description is here.
			if cat.Skills[i].Description == "" {
				cat.Skills[i].Description = str(c["description"])
			}
		}
		if taken[name] {
			continue
		}
		hint := str(c["argumentHint"])
		if hint == "" {
			hint = claudeHints[name]
		}
		cat.Commands = append(cat.Commands, Command{Name: name, Aliases: strs(c["aliases"]), ArgumentHint: hint, Description: str(c["description"]), Kind: kind, Source: "native"})
	}
	return cat
}

// Catalog lists the commands and skills for a session.
func (m *Manager) Catalog(id string) (Catalog, error) {
	if err := m.Attach(id); err != nil {
		return Catalog{}, err
	}
	m.mu.Lock()
	r := m.find(id)
	agent, cwd := r.session.Agent, r.session.Cwd
	m.mu.Unlock()
	return buildCatalog(agent, m.Metadata(agent, cwd)), nil
}

// lookupCommand finds a workbench command by name or alias for an agent.
func lookupCommand(agent, name string) (Command, bool) {
	for _, c := range workbenchFor(agent) {
		if c.Name == name {
			return c, true
		}
		for _, a := range c.Aliases {
			if a == name {
				return c, true
			}
		}
	}
	return Command{}, false
}

// CommandResult tells the page what to do after a command.
type CommandResult struct {
	SideChat string   `json:"sideChat,omitempty"`
	Session  string   `json:"session,omitempty"` // open this session (fork)
	Options  *Options `json:"options,omitempty"` // settings now in force
	Sent     bool     `json:"sent,omitempty"`    // the task was sent as a turn
}

// RunCommand runs a workbench command (see workbenchCommands).
func (m *Manager) RunCommand(id, name, args string) (CommandResult, error) {
	return m.runCommand(id, name, args, "")
}

// runCommand is RunCommand from the page, where the user agreed to replace
// the goal with the objective replaces, if any.
func (m *Manager) runCommand(id, name, args, replaces string) (CommandResult, error) {
	var res CommandResult
	if err := m.Attach(id); err != nil {
		return res, err
	}
	m.mu.Lock()
	r := m.find(id)
	agent := r.session.Agent
	readOnly := r.session.ReadOnly
	m.mu.Unlock()
	if readOnly {
		return res, errors.New("session is read-only")
	}
	cmd, ok := lookupCommand(agent, name)
	if !ok {
		return res, fmt.Errorf("unknown command /%s", name)
	}
	args = strings.TrimSpace(args)
	if cmd.Name == "side" || cmd.Name == "btw" {
		sc, err := m.OpenSide(id)
		if err != nil {
			return res, err
		}
		res.SideChat = sc.ID
		if args != "" {
			_, err = m.SendSide(sc.ID, args, token())
		}
		return res, err
	}
	if cmd.Name == "fork" {
		forked, err := m.Fork(id)
		res.Session = forked
		return res, err
	}
	setOption := func(change func(*Options)) error {
		o, err := m.changeOptions(id, change, true)
		if err != nil {
			return err
		}
		res.Options = &o
		return nil
	}
	need := func() error {
		if args == "" {
			return fmt.Errorf("usage: /%s %s", cmd.Name, cmd.ArgumentHint)
		}
		return nil
	}
	switch cmd.Name {
	case "plan", "default":
		o, err := m.changeOptions(id, func(o *Options) { o.Mode = cmd.Name }, args == "")
		if err != nil {
			return res, err
		}
		res.Options = &o
		if args != "" {
			res.Sent = true
			return res, m.Send(id, args)
		}
		return res, nil
	case "team":
		off := strings.EqualFold(args, "off")
		team := "on"
		if off {
			team = "off"
		}
		if err := setOption(func(o *Options) { o.Team = team }); err != nil {
			return res, err
		}
		if args != "" && !off && !strings.EqualFold(args, "on") {
			res.Sent = true
			return res, m.Send(id, args)
		}
		return res, nil
	case "model":
		if err := need(); err != nil {
			return res, err
		}
		return res, setOption(func(o *Options) { o.Model, o.Effort, o.Speed = args, "", "" })
	case "effort":
		if err := need(); err != nil {
			return res, err
		}
		return res, setOption(func(o *Options) { o.Effort = args })
	case "permissions":
		if err := need(); err != nil {
			return res, err
		}
		return res, setOption(func(o *Options) { o.Permissions = args })
	case "fast":
		on := args == "" || args == "on"
		if args != "" && args != "on" && args != "off" {
			return res, errors.New("usage: /fast [on|off]")
		}
		speed := map[bool]map[bool]string{true: {true: "priority", false: "default"}, false: {true: "fast", false: "standard"}}[agent == "codex"][on]
		return res, setOption(func(o *Options) { o.Speed = speed })
	case "quit":
		return res, m.Stop(id, true)
	case "rename":
		if err := need(); err != nil {
			return res, err
		}
		_, err := m.Rename(id, args)
		return res, err
	}
	if agent == "agy" && cmd.Name == "review" {
		// agy reviews with its built-in code-review skill.
		res.Sent = true
		return res, m.Send(id, strings.TrimSpace("/code-review "+args))
	}
	if agent == "dsh" {
		line := strings.TrimSpace("/" + cmd.Name + " " + args)
		if cmd.Name == "goal" && dshGoalControl(args) {
			// Also while dsh pursues it; dsh says what came of it.
			if a := strings.ToLower(args); a == "clear" || a == "pause" {
				m.mu.Lock()
				r.dshGoal = false
				m.mu.Unlock()
			}
			return res, m.dshCommand(id, line)
		}
		if cmd.Name == "goal" {
			sent, err := m.dshSetGoal(id, line, replaces)
			res.Sent = sent
			return res, err
		}
		if cmd.Name == "compact" {
			res.Sent = true
			return res, m.Send(id, line)
		}
	}
	if agent != "codex" {
		return res, fmt.Errorf("/%s is handled by the page", cmd.Name)
	}
	// The rest drive the Codex app-server.
	thread, err := m.readyEngine(id)
	if err != nil {
		return res, err
	}
	switch cmd.Name {
	case "compact":
		return res, m.codexTurn(id, "thread/compact/start", map[string]any{"threadId": thread})
	case "review":
		target := map[string]any{"type": "uncommittedChanges"}
		if args != "" {
			target = map[string]any{"type": "custom", "instructions": args}
		}
		return res, m.codexTurn(id, "review/start", map[string]any{"threadId": thread, "target": target, "delivery": "inline"})
	case "diff":
		_, err := m.rpc(id, "thread/shellCommand", map[string]any{"threadId": thread, "command": "git status --short && git diff"})
		return res, err
	case "goal":
		return res, m.codexGoal(id, thread, args)
	case "mcp":
		v, err := m.rpc(id, "mcpServerStatus/list", map[string]any{})
		if err != nil {
			return res, err
		}
		m.notice(id, mcpSummary(v))
		return res, nil
	}
	return res, fmt.Errorf("/%s is handled by the page", cmd.Name)
}

// readyEngine starts the session's engine if needed and waits for its native
// session.
func (m *Manager) readyEngine(id string) (string, error) {
	if err := m.Start(id); err != nil {
		return "", err
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		m.mu.Lock()
		r := m.find(id)
		if r == nil || r.proc == nil {
			m.mu.Unlock()
			return "", errors.New("agent exited during startup")
		}
		if r.ready {
			thread := r.session.NativeID
			m.mu.Unlock()
			return thread, nil
		}
		m.mu.Unlock()
		if time.Now().After(deadline) {
			return "", errors.New("agent initialization timed out; inspect session errors")
		}
		time.Sleep(25 * time.Millisecond)
	}
}

// codexTurn starts a turn through an app-server call (compaction, review),
// with the same turn bookkeeping as a message.
func (m *Manager) codexTurn(id, method string, params map[string]any) error {
	m.mu.Lock()
	r := m.find(id)
	if r.turn || len(r.pending) > 0 {
		m.mu.Unlock()
		return errors.New("session is busy or awaiting approval")
	}
	if value, ok := r.total["outputTokens"].(float64); ok {
		r.baseline = value
	}
	r.began = time.Now()
	r.turnOut, r.phase = 0, "requesting"
	r.turn = true
	r.selfTurn = false
	r.interrupted = false
	m.status(r, "running")
	m.mu.Unlock()
	if _, err := m.rpc(id, method, params); err != nil {
		m.mu.Lock()
		if r.turn {
			r.turn, r.phase = false, ""
			m.status(r, "idle")
		}
		m.mu.Unlock()
		return err
	}
	return nil
}

// codexGoal follows the Codex TUI: /goal [<objective>|clear|edit|pause|resume].
func (m *Manager) codexGoal(id, thread, args string) error {
	current := func() (*Goal, error) {
		v, err := m.rpc(id, "thread/goal/get", map[string]any{"threadId": thread})
		if err != nil {
			return nil, err
		}
		g := codexGoal(obj(v["goal"]))
		m.mu.Lock()
		if r := m.find(id); r != nil {
			m.setGoal(r, g)
		}
		m.mu.Unlock()
		return g, nil
	}
	set := func(params map[string]any) error {
		params["threadId"], params["origin"] = thread, "user"
		v, err := m.rpc(id, "thread/goal/set", params)
		if err != nil {
			return err
		}
		if g := codexGoal(obj(v["goal"])); g != nil {
			m.mu.Lock()
			if r := m.find(id); r != nil {
				m.setGoal(r, g)
			}
			m.mu.Unlock()
		}
		return nil
	}
	verb, rest, _ := strings.Cut(args, " ")
	rest = strings.TrimSpace(rest)
	switch strings.ToLower(verb) {
	case "":
		g, err := current()
		if err != nil {
			return err
		}
		if g == nil {
			m.notice(id, "No goal is currently set.")
		} else {
			m.notice(id, codexGoalPanel(g))
		}
		return nil
	case "clear", "pause", "resume", "edit":
		if verb != "edit" && rest != "" {
			break // an objective that starts with the word
		}
		if strings.EqualFold(verb, "clear") {
			if _, err := m.rpc(id, "thread/goal/clear", map[string]any{"threadId": thread}); err != nil {
				return err
			}
			m.notice(id, "Goal cleared.")
			return nil
		}
		g, err := current()
		if err != nil {
			return err
		}
		if g == nil {
			m.notice(id, "No goal is currently set.")
			return nil
		}
		switch strings.ToLower(verb) {
		case "edit":
			if rest == "" {
				return errors.New("usage: /goal edit <objective>")
			}
			if err := set(map[string]any{"objective": rest}); err != nil {
				return err
			}
			m.notice(id, "Goal updated: "+rest)
		case "pause":
			if err := set(map[string]any{"status": "paused"}); err != nil {
				return err
			}
			m.notice(id, "Goal paused · /goal resume to continue")
		case "resume":
			mode := m.codexSyncNow(id, thread)
			if err := set(map[string]any{"status": "active"}); err != nil {
				return err
			}
			m.notice(id, "Goal resumed."+planHold(mode))
		}
		return nil
	}
	// A new objective replaces the goal, as the TUI's "Replace current
	// goal" does: setting an objective on an existing goal only renames it
	// (a complete goal stays complete), so it is cleared first and the new
	// one starts active, with its time and tokens from zero.
	m.mu.Lock()
	had := false
	if r := m.find(id); r != nil {
		had = r.goal != nil
	}
	m.mu.Unlock()
	if had {
		if _, err := m.rpc(id, "thread/goal/clear", map[string]any{"threadId": thread}); err != nil {
			return err
		}
	}
	// In the mode chosen on the page: Codex starts a goal at once unless its
	// thread is in Plan mode.
	mode := m.codexSyncNow(id, thread)
	if err := set(map[string]any{"objective": args, "status": "active"}); err != nil {
		return err
	}
	m.notice(id, "Goal set: "+args+planHold(mode))
	return nil
}

// codexSyncNow gives the thread the chosen settings before a goal is set,
// in turn with any sync under way, and returns its mode.
func (m *Manager) codexSyncNow(id, thread string) string {
	m.mu.Lock()
	r := m.find(id)
	m.mu.Unlock()
	if r == nil {
		return ""
	}
	r.syncMu.Lock()
	defer r.syncMu.Unlock()
	mode, _ := m.codexSyncSettings(id, thread)
	return mode
}

// planHold notes that Codex holds an active goal while in Plan mode.
func planHold(mode string) string {
	if mode != "plan" {
		return ""
	}
	return "\nCodex does not pursue a goal in Plan mode; switch to Default to start it."
}

func mcpSummary(v map[string]any) string {
	lines := []string{}
	for _, raw := range asList(v["data"]) {
		s := obj(raw)
		status := str(s["runtimeStatus"])
		if status == "" {
			status = str(obj(s["runtimeStatus"])["type"])
		}
		tools := len(obj(s["tools"]))
		if tools == 0 {
			tools = len(asList(s["tools"]))
		}
		line := str(s["name"])
		if status != "" {
			line += " · " + status
		}
		line += fmt.Sprintf(" · %d tools", tools)
		if e := str(s["toolsError"]); e != "" {
			line += " · " + e
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return "No MCP servers are configured."
	}
	return "MCP servers:\n" + strings.Join(lines, "\n")
}

// notice posts a workbench message into the session's timeline.
func (m *Manager) notice(id, text string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		m.emit(r.session.ID, "notice", map[string]any{"text": text})
	}
}

var skillMention = regexp.MustCompile(`(?:^|\s)\$([\w][\w:.-]*)`)

// prepareText applies "$" skills and "/" rules before a message is sent.
// All but Codex run a leading "$skill" as "/skill"; Codex attaches every "$skill"
// mention as a skill input, refuses unknown "/" commands (its slash
// commands belong to its TUI) and sends "//text" as "/text".
func prepareText(agent, text string, skills []Skill) (string, []Skill, error) {
	known := map[string]Skill{}
	for _, s := range skills {
		known[s.Name] = s
	}
	trimmed := strings.TrimLeft(text, " \t\n")
	if agent == "claude" || agent == "agy" || agent == "dsh" {
		if strings.HasPrefix(trimmed, "$") {
			name, _, _ := strings.Cut(trimmed[1:], " ")
			if _, ok := known[strings.TrimSpace(name)]; ok {
				return "/" + trimmed[1:], nil, nil
			}
		}
		return text, nil, nil
	}
	if strings.HasPrefix(trimmed, "//") {
		return trimmed[1:], nil, nil
	}
	if strings.HasPrefix(trimmed, "/") {
		name, _, _ := strings.Cut(trimmed[1:], " ")
		return "", nil, fmt.Errorf("unknown command /%s (start with // to send it as text)", strings.TrimSpace(name))
	}
	var attach []Skill
	seen := map[string]bool{}
	for _, m := range skillMention.FindAllStringSubmatch(text, -1) {
		if s, ok := known[m[1]]; ok && !seen[s.Name] {
			seen[s.Name] = true
			attach = append(attach, s)
		}
	}
	return text, attach, nil
}
