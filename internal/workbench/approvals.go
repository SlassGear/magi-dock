package workbench

import (
	"crypto/sha1"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BurntSushi/toml"
)

// Standing approvals (docs/architecture.md#standing-approvals): rules the user wrote in the repository of
// assistants allow a tool request, send an assistant's questions back to
// the session that asked it, or let a routine's run go on, without the
// user. Rules only allow; matching is literal text with wildcards, never an
// agent's judgment.

const approvalsFile = "shared/approvals.toml"

// ApprovalRule is one [[rule]] of shared/approvals.toml.
type ApprovalRule struct {
	ID   string `toml:"id,omitempty"`
	Kind string `toml:"kind"` // tool | ask | routine
	// tool: the tool, and where and on what.
	Agent   string `toml:"agent,omitempty"`
	Cwd     string `toml:"cwd,omitempty"`
	Tool    string `toml:"tool,omitempty"`
	Command string `toml:"command,omitempty"`
	Path    string `toml:"path,omitempty"`
	// ask: the pair whose questions go back to the session that asked.
	From string `toml:"from,omitempty"`
	To   string `toml:"to,omitempty"`
	// routine: "<folder>/<name>".
	Routine   string   `toml:"routine,omitempty"`
	Computers []string `toml:"computers,omitempty"`
	Added     string   `toml:"added,omitempty"`
	Note      string   `toml:"note,omitempty"`
}

// The tools a rule may allow: Claude's names; Codex's command approvals are
// Bash. MCP tools (which may send or post) and the web tools (a URL can
// carry anything out) are not.
var approvalTools = map[string]bool{"Bash": true, "Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "Read": true, "Glob": true, "Grep": true}

// Tools that change files.
var changeTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true}

// Tools that name a file or folder.
var pathTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "NotebookEdit": true, "Read": true, "Glob": true, "Grep": true}

func (r *ApprovalRule) check() error {
	if !runsHereValid(r.Computers) {
		return errors.New("computers: host names")
	}
	switch r.Kind {
	case "tool":
		if !approvalTools[r.Tool] {
			return fmt.Errorf("tool %q is not one a rule may allow", r.Tool)
		}
		if r.Agent != "" && r.Agent != "claude" && r.Agent != "codex" && r.Agent != "dsh" {
			return errors.New(`agent: "claude", "codex" or "dsh"`)
		}
		if r.Command != "" && r.Tool != "Bash" {
			return errors.New("command: only for Bash")
		}
		if r.Path != "" && !pathTools[r.Tool] {
			return errors.New("path: only for file tools")
		}
		// Never everything: a command, or a folder or file.
		if r.Tool == "Bash" && strings.TrimSpace(r.Command) == "" {
			return errors.New("a Bash rule needs a command")
		}
		if pathTools[r.Tool] && r.Path == "" && r.Cwd == "" {
			return errors.New("a file tool's rule needs a path or a cwd")
		}
	case "ask":
		if strings.TrimSpace(r.From) == "" || !folderName.MatchString(r.To) {
			return errors.New("an ask rule needs from and to (an assistant's folder)")
		}
	case "routine":
		dir, name, ok := strings.Cut(r.Routine, "/")
		if !ok || !folderName.MatchString(dir) || name == "" {
			return errors.New(`routine: "<folder>/<name>"`)
		}
	default:
		return fmt.Errorf("kind %q: tool, ask or routine", r.Kind)
	}
	return nil
}

func runsHereValid(list []string) bool {
	for _, c := range list {
		if strings.TrimSpace(c) == "" {
			return false
		}
	}
	return true
}

// The rules as last read, again only when the file changed.
var approvalCache struct {
	sync.Mutex
	path  string
	mod   time.Time
	size  int64
	rules []ApprovalRule
	err   error
}

// readApprovalRules reads root's rules; a file that does not parse allows
// nothing (the error says why).
func readApprovalRules(root string) ([]ApprovalRule, error) {
	if root == "" {
		return nil, nil
	}
	path := filepath.Join(root, filepath.FromSlash(approvalsFile))
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	c := &approvalCache
	c.Lock()
	defer c.Unlock()
	if c.path == path && c.mod.Equal(st.ModTime()) && c.size == st.Size() {
		return c.rules, c.err
	}
	rules, err := parseApprovalRules(path)
	if err != nil {
		rules = nil
		fmt.Fprintln(os.Stderr, "standing approvals:", err)
	}
	c.path, c.mod, c.size, c.rules, c.err = path, st.ModTime(), st.Size(), rules, err
	return rules, err
}

func parseApprovalRules(path string) ([]ApprovalRule, error) {
	var f struct {
		Rule []ApprovalRule `toml:"rule"`
	}
	md, err := toml.DecodeFile(path, &f)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", approvalsFile, err)
	}
	if extra := md.Undecoded(); len(extra) > 0 {
		return nil, fmt.Errorf("%s: unknown setting %q", approvalsFile, extra[0].String())
	}
	for i := range f.Rule {
		r := &f.Rule[i]
		if err := r.check(); err != nil {
			return nil, fmt.Errorf("%s: rule %d: %w", approvalsFile, i+1, err)
		}
		if r.ID == "" {
			r.ID = r.Kind + "-" + strconv.Itoa(i+1)
		}
	}
	return f.Rule, nil
}

// approvalRequest is what a waiting request asks, as rules see it.
type approvalRequest struct {
	kind string // tool | question | other
	tool string
	// Where it runs, when the request says (Codex); else the session's.
	cwd       string
	command   string
	path      string
	questions []forwardQuestion
	// What it does cannot be told from the request: no rule matches it.
	byHand bool
}

// folder is where the request acts, "" when that cannot be told; session is
// the session's folder, for requests that name none.
func (r approvalRequest) folder(session string) string {
	switch {
	case r.byHand:
		return ""
	case r.cwd != "":
		return r.cwd
	}
	return session
}

type forwardQuestion struct {
	ID, Text string
	Options  []string
}

// describeRequest reads a Claude, Codex or dsh request (agy's always wait).
func describeRequest(agent string, v map[string]any) approvalRequest {
	switch agent {
	case "codex":
		method := str(v["method"])
		p := obj(v["params"])
		switch {
		case method == "item/commandExecution/requestApproval":
			return approvalRequest{kind: "tool", tool: "Bash", command: commandText(p["command"]), cwd: str(p["cwd"])}
		case strings.Contains(method, "requestUserInput"):
			var qs []forwardQuestion
			for _, q := range anyList(p["questions"]) {
				q := obj(q)
				fq := forwardQuestion{ID: str(q["id"]), Text: str(q["question"])}
				for _, o := range anyList(q["options"]) {
					fq.Options = append(fq.Options, str(obj(o)["label"]))
				}
				qs = append(qs, fq)
			}
			if len(qs) > 0 {
				return approvalRequest{kind: "question", questions: qs}
			}
		}
		// A file change names no files here: it waits for the user.
	case "claude":
		req := obj(v["request"])
		if str(req["subtype"]) != "can_use_tool" {
			break
		}
		name, in := str(req["tool_name"]), obj(req["input"])
		switch name {
		case "AskUserQuestion":
			var qs []forwardQuestion
			for _, q := range anyList(in["questions"]) {
				q := obj(q)
				fq := forwardQuestion{ID: str(q["question"]), Text: str(q["question"])}
				for _, o := range anyList(q["options"]) {
					fq.Options = append(fq.Options, str(obj(o)["label"]))
				}
				qs = append(qs, fq)
			}
			if len(qs) > 0 {
				return approvalRequest{kind: "question", questions: qs}
			}
			return approvalRequest{kind: "other"}
		case "ExitPlanMode":
			return approvalRequest{kind: "other"}
		}
		r := approvalRequest{kind: "tool", tool: name, command: str(in["command"])}
		for _, k := range []string{"file_path", "notebook_path", "path"} {
			if p := str(in[k]); p != "" {
				r.path = p
				break
			}
		}
		return r
	case "dsh":
		return describeDshRequest(v)
	}
	return approvalRequest{kind: "other"}
}

// The arguments of dsh's command and file tools.
var dshToolArgs = map[string]bool{
	"command": true, "workdir": true, "run_in_background": true, "timeoutMs": true,
	"file_path": true, "content": true, "old_string": true, "new_string": true, "replace_all": true, "offset": true, "limit": true,
	"description": true, "justification": true, "sandbox_permissions": true,
}

// describeDshRequest reads a request of dsh's: a command, or a file outside
// what the session may change. The model can move a dsh session to another
// folder or computer, so a rule holds only where dsh said where it works.
func describeDshRequest(v map[string]any) approvalRequest {
	p := obj(v["params"])
	switch str(v["method"]) {
	case "session/request_permission":
		tc := obj(p["toolCall"])
		in := obj(tc["rawInput"])
		r := approvalRequest{kind: "tool", tool: str(tc["name"]), cwd: str(p["cwd"])}
		r.byHand = r.cwd == ""
		place := &r.path
		switch r.tool {
		case "Shell":
			// Under its own name dsh could run another shell than Bash.
			if r.tool = str(tc["title"]); r.tool == "bash" {
				r.tool = "Bash"
			}
			r.command = str(in["command"])
			place = new(string)
			*place = str(in["workdir"])
			if filepath.IsAbs(*place) {
				r.cwd = *place
			} else if *place != "" {
				r.cwd = filepath.Join(r.cwd, *place)
			}
		case "Grep", "Glob":
			// The pattern can reach outside the folder.
			r.path, r.byHand = str(in["path"]), true
		default:
			if r.path = str(in["file_path"]); r.path == "" {
				// A patch names its files in its text: no rule can tell
				// where it writes, as with Codex's file changes.
				r.tool, r.byHand = str(tc["title"]), true
			}
		}
		// An argument not known here can change what the call does: a
		// plugin of dsh's adds the computer to run it on.
		for k := range in {
			if !dshToolArgs[k] {
				r.byHand = true
			}
		}
		// dsh follows a link before "..", and "~" is a name to it.
		if strings.HasPrefix(*place, "~") || slices.Contains(strings.Split(filepath.ToSlash(*place), "/"), "..") {
			r.byHand = true
		}
		return r
	case "dsh/questions":
		var qs []forwardQuestion
		for _, q := range anyList(p["questions"]) {
			q := obj(q)
			fq := forwardQuestion{ID: str(q["id"]), Text: str(q["question"])}
			for _, o := range anyList(q["options"]) {
				fq.Options = append(fq.Options, str(obj(o)["label"]))
			}
			qs = append(qs, fq)
		}
		if len(qs) > 0 {
			return approvalRequest{kind: "question", questions: qs}
		}
	}
	return approvalRequest{kind: "other"}
}

// loggedRequest is what a request approved by hand is recorded as: as rules
// see it for Claude and Codex, and agy's tool requests read the same way,
// though no rule matches them (they are only kept, for rules to come).
func loggedRequest(agent string, v map[string]any) approvalRequest {
	if agent == "agy" {
		return describeAgyRequest(v)
	}
	return describeRequest(agent, v)
}

// describeAgyRequest reads an ACP session/request_permission: a command
// (kind execute, its CommandLine) is Bash, a file tool (edit, read) is
// Edit or Read with its Path; others keep agy's own name. It runs in the
// session's folder: the request names none.
func describeAgyRequest(v map[string]any) approvalRequest {
	if str(v["method"]) != "session/request_permission" {
		return approvalRequest{kind: "other"}
	}
	tc := obj(obj(v["params"])["toolCall"])
	in := obj(tc["rawInput"])
	if len(in) == 0 {
		in = obj(tc["args"])
	}
	kind := str(tc["kind"])
	r := approvalRequest{kind: "tool"}
	switch kind {
	case "execute":
		r.tool = "Bash"
		r.command = str(in["CommandLine"])
		if r.command == "" {
			r.command = str(tc["title"])
		}
		return r
	case "edit":
		r.tool = "Edit"
	case "read":
		r.tool = "Read"
	default:
		for _, t := range []string{str(tc["name"]), kind, str(tc["title"]), "Tool"} {
			if t != "" {
				r.tool = t
				break
			}
		}
	}
	r.path = str(in["Path"])
	if r.path == "" {
		if locs := anyList(tc["locations"]); len(locs) > 0 {
			r.path = str(obj(locs[0])["path"])
		}
	}
	return r
}

func anyList(v any) []any {
	l, _ := v.([]any)
	return l
}

// commandText is a Codex command: a string, or its arguments.
func commandText(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	var parts []string
	for _, p := range anyList(v) {
		parts = append(parts, fmt.Sprint(p))
	}
	return strings.Join(parts, " ")
}

// Characters that let a command do more than its pattern shows.
var shellControl = regexp.MustCompile("[;&|<>$`(){}\n\r]")

// A plain word: what a rule's command may be made of. Quotes, backslashes,
// globs and the like make the shell read a word otherwise than it is
// written, so a command with them always waits for the user.
var plainWord = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,=~^-]+$`)

// An environment variable set for the command (GIT_DIR=…, say).
var envAssignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)

// Files no rule lets a tool change, nor a command name: what decides what
// goes through without the user (the rules, an assistant's settings and
// routines, the agents' own permissions, git's hooks and settings).
var guardedNames = map[string]bool{"approvals.toml": true, "assistant.toml": true, "settings.toml": true, "settings.json": true, "settings.local.json": true, "config.toml": true, ".gitconfig": true}
var guardedDirs = map[string]bool{".git": true, ".claude": true, ".codex": true, ".dsh": true}

func guardedPath(p string) bool {
	p = resolved(p)
	slashed := filepath.ToSlash(p)
	if guardedNames[filepath.Base(p)] || strings.HasSuffix(slashed, "/git/config") {
		return true
	}
	for _, part := range strings.Split(slashed, "/") {
		if guardedDirs[part] {
			return true
		}
	}
	return false
}

// resolved is a path as it is on disk: its nearest folder that exists,
// resolved, and the rest as written.
func resolved(p string) string {
	p = filepath.Clean(p)
	rest := ""
	for {
		if real, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return filepath.Join(p, rest)
		}
		rest = filepath.Join(filepath.Base(p), rest)
		p = parent
	}
}

// wordPaths: what a word may name as a path: itself, what follows "=" (an
// option's value) and what follows a short option ("-o.git/x").
func wordPaths(w string) []string {
	out := []string{w}
	if i := strings.IndexByte(w, '='); i >= 0 {
		out = append(out, w[i+1:])
	}
	if strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "--") && len(w) > 2 {
		out = append(out, w[2:])
	}
	return out
}

// forbidden: what no rule may allow (docs/architecture.md#standing-approvals). outward holds
// the assistants' outward scripts, as absolute paths. deep also asks git
// (its aliases, the clone's hook): not under m.mu.
func forbidden(req approvalRequest, cwd string, outward []string, deep bool) bool {
	if req.kind != "tool" || req.byHand || !approvalTools[req.tool] {
		return true
	}
	if req.cwd != "" {
		cwd = req.cwd
	}
	if req.tool != "Bash" {
		return changeTools[req.tool] && guardedPath(absUnder(expandHome(req.path), cwd))
	}
	cmd := strings.TrimSpace(req.command)
	if cmd == "" || shellControl.MatchString(cmd) {
		return true
	}
	words := strings.Fields(cmd)
	for i, w := range words {
		if !plainWord.MatchString(w) || envAssignment.MatchString(w) {
			return true
		}
		for _, part := range wordPaths(w) {
			if part == "" {
				continue
			}
			p := absUnder(expandHome(part), cwd)
			if guardedPath(p) {
				return true
			}
			for _, o := range outward {
				if resolved(p) == resolved(o) || filepath.Base(part) == filepath.Base(o) {
					return true
				}
			}
		}
		// python -m tools.send names tools/send.py.
		if w == "-m" && i+1 < len(words) {
			mod := strings.ReplaceAll(words[i+1], ".", "/") + ".py"
			for _, o := range outward {
				if strings.HasSuffix(filepath.ToSlash(o), "/"+mod) || filepath.Base(o) == filepath.Base(mod) {
					return true
				}
			}
		}
	}
	return gitForbidden(words, deep)
}

// git's subcommands that never push nor change what git runs. Any other
// (config, an alias, submodule foreach…) waits for the user; push only as
// gitForbidden says.
var gitSafe = map[string]bool{"status": true, "diff": true, "log": true, "show": true, "add": true, "commit": true, "fetch": true, "pull": true, "branch": true, "switch": true, "checkout": true, "restore": true, "stash": true, "tag": true, "rebase": true, "merge": true, "reset": true, "rev-parse": true, "remote": true, "clone": true, "init": true, "mv": true, "rm": true, "grep": true, "blame": true, "cherry-pick": true, "revert": true, "worktree": true, "ls-files": true, "describe": true, "shortlog": true, "reflog": true}

// Programs that push by themselves.
var gitPushPrograms = map[string]bool{"git-push": true, "git-send-pack": true, "git-http-push": true, "send-pack": true, "http-push": true}

// gitForbidden: a git the rules may not allow. git -c and the like change
// what git runs (hooks, aliases); a push goes through only when the command
// names its clone (-C with a full path, as the folder the agent is in may
// have changed) and that clone is not one of a public repository.
func gitForbidden(words []string, deep bool) bool {
	for i, w := range words {
		base := strings.ToLower(strings.TrimSuffix(filepath.Base(w), ".exe"))
		if gitPushPrograms[base] {
			return true
		}
		if base != "git" {
			continue
		}
		dir, sub := "", ""
		for j := i + 1; j < len(words) && sub == ""; j++ {
			switch a := words[j]; {
			case a == "-C" && j+1 < len(words):
				j++
				d := expandHome(words[j])
				if !filepath.IsAbs(d) {
					return true
				}
				dir = filepath.Clean(d)
			case a == "-c" || strings.HasPrefix(a, "--git-dir") || strings.HasPrefix(a, "--work-tree") || strings.HasPrefix(a, "--exec-path") || strings.HasPrefix(a, "--config-env"):
				return true
			case strings.HasPrefix(a, "-"):
			default:
				sub = a
			}
		}
		switch {
		case gitSafe[sub]:
			continue
		case sub != "push" || dir == "":
			return true
		case deep && publicClone(dir):
			return true
		}
	}
	return false
}

// publicClone: the clone's pre-push hook is the private-words check
// (docs/architecture.md#computers-and-private-words), which is put in the clones
// of public repositories.
func publicClone(dir string) bool {
	out, err := exec.Command("git", "-C", dir, "rev-parse", "--git-path", "hooks/pre-push").Output()
	if err != nil {
		return false
	}
	hook := absUnder(strings.TrimSpace(string(out)), dir)
	b, err := os.ReadFile(hook)
	return err == nil && strings.Contains(string(b), "private_check.py")
}

func absUnder(p, dir string) string {
	if p == "" {
		return filepath.Clean(dir)
	}
	// On Windows, \x and /x are on the folder's drive, not in the folder.
	if !filepath.IsAbs(p) && filepath.VolumeName(p) == "" && (strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`)) {
		p = filepath.VolumeName(dir) + p
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return filepath.Clean(p)
}

// within: p is dir or below it, as they are on disk (links, and Windows'
// short names and case, resolved).
func within(p, dir string) bool {
	p, dir = resolved(p), resolved(dir)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}

// globMatch: * any text, ? one character, \* and \? themselves.
func globMatch(pattern, s string) bool {
	var b strings.Builder
	b.WriteString(`(?s)^`)
	rs := []rune(pattern)
	for i := 0; i < len(rs); i++ {
		switch c := rs[i]; {
		case c == '\\' && i+1 < len(rs):
			i++
			b.WriteString(regexp.QuoteMeta(string(rs[i])))
		case c == '*':
			b.WriteString(`.*`)
		case c == '?':
			b.WriteString(`.`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteString(`$`)
	re, err := regexp.Compile(b.String())
	return err == nil && re.MatchString(s)
}

// globEscape makes text a pattern matching only itself.
func globEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`).Replace(s)
}

// toolRule is the first rule allowing req in a session of agent at cwd.
func toolRule(rules []ApprovalRule, agent, cwd string, req approvalRequest, outward []string) (ApprovalRule, bool) {
	if forbidden(req, cwd, outward, true) {
		return ApprovalRule{}, false
	}
	if req.cwd != "" {
		cwd = req.cwd
	}
	for _, r := range rules {
		if r.Kind != "tool" || r.Tool != req.tool || !runsHere(r.Computers) || (r.Agent != "" && r.Agent != agent) {
			continue
		}
		if r.Cwd != "" && !within(cwd, expandHome(r.Cwd)) {
			continue
		}
		if r.Command != "" && !globMatch(r.Command, strings.TrimSpace(req.command)) {
			continue
		}
		if pathTools[req.tool] {
			p := absUnder(expandHome(req.path), cwd)
			if r.Path != "" && !globMatch(expandHome(r.Path), p) {
				continue
			}
			if r.Path == "" && !within(p, expandHome(r.Cwd)) {
				continue
			}
		}
		return r, true
	}
	return ApprovalRule{}, false
}

// outwardScripts: what the assistants say sends, posts or pays, as
// absolute paths in their folders.
func (m *Manager) outwardScripts() []string {
	var out []string
	for _, a := range m.Assistants() {
		for _, o := range a.file.Outward {
			if o = strings.TrimSpace(o); o != "" {
				out = append(out, filepath.Join(a.Path, filepath.FromSlash(o)))
			}
		}
	}
	return out
}

func requestSummary(req approvalRequest) string {
	switch {
	case req.command != "":
		return req.command
	case req.path != "":
		return req.path
	}
	return req.tool
}

// standingApproval answers a request that now waits, where a rule allows
// it; run without m.mu (it reads the assistants).
func (m *Manager) standingApproval(r *runtime, key, agent, cwd, run string, v map[string]any) {
	root := m.assistantsRoot()
	rules, _ := readApprovalRules(root)
	if len(rules) == 0 {
		return
	}
	req := describeRequest(agent, v)
	switch req.kind {
	case "tool":
		rule, ok := toolRule(rules, agent, cwd, req, m.outwardScripts())
		if !ok {
			return
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		// Still the request the rule was matched against, not a later
		// one that reused its key.
		if !samePending(r.pending[key], v) {
			return
		}
		if err := m.replyLocked(r, key, "allow", "", nil, nil, ""); err != nil {
			return
		}
		m.emit(r.session.ID, "notice", map[string]any{"text": "Approved by rule " + rule.ID + ": " + requestSummary(req)})
		m.store.logApproval(ApprovalLog{Session: r.session.ID, Agent: agent, Rule: rule.ID, Kind: "tool", Tool: req.tool, Detail: requestSummary(req), Cwd: cwd})
	case "question":
		if id, ok := strings.CutPrefix(run, msgTag); ok {
			m.forwardQuestion(r, key, id, cwd, req, rules)
		}
	}
}

// afterPending is called where a request starts to wait (m.mu held).
func (m *Manager) afterPending(r *runtime, key string, v any) {
	req, _ := v.(map[string]any)
	if req == nil || r.session.Agent == "agy" {
		return
	}
	go m.standingApproval(r, key, r.session.Agent, r.session.Cwd, r.routineRun, req)
}

// --- questions back to the session that asked ---

type forwarded struct {
	r   *runtime
	key string
	// The request that waited: answered only while that one still waits.
	request   any
	agent     string
	questions []forwardQuestion
	rule      string
	// The question was answered on the screen: a late answer is only kept.
	done bool
	at   time.Time
}

// forwardedQuestions: asks sent for a waiting question, by message id.
type forwardedQuestions struct {
	mu   sync.Mutex
	byID map[string]forwarded
}

func (f *forwardedQuestions) add(id string, v forwarded) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.byID == nil {
		f.byID = map[string]forwarded{}
	}
	for old, x := range f.byID {
		if time.Since(x.at) > 24*time.Hour {
			delete(f.byID, old)
		}
	}
	v.at = time.Now()
	f.byID[id] = v
}

func (f *forwardedQuestions) take(id string) (forwarded, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	v, ok := f.byID[id]
	delete(f.byID, id)
	return v, ok
}

// askRule is the rule naming the pair: the asking session (its assistant,
// or its folder) and the assistant that got the ask.
func (m *Manager) askRule(rules []ApprovalRule, msg AgentMessage, toDir string) (ApprovalRule, bool) {
	from, ok := m.callerSession(msg.From)
	for _, r := range rules {
		if r.Kind != "ask" || r.To != toDir || !runsHere(r.Computers) {
			continue
		}
		if r.From == msg.FromDir || (ok && within(from.Cwd, expandHome(r.From))) {
			return r, true
		}
	}
	return ApprovalRule{}, false
}

func forwardText(who string, msgID string, qs []forwardQuestion) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s, working on your message %s, has a question for you", who, msgID)
	if len(qs) > 1 {
		fmt.Fprintf(&b, "s (%d)", len(qs))
	}
	b.WriteString(":\n")
	for i, q := range qs {
		fmt.Fprintf(&b, "\n%d. %s", i+1, q.Text)
		if len(q.Options) > 0 {
			b.WriteString("\n   Options: " + strings.Join(q.Options, " / "))
		}
	}
	b.WriteString("\n\nAnswer from what you know")
	if len(qs) > 1 {
		b.WriteString(", each on its own line starting with its number (1: …)")
	}
	b.WriteString(". Reply once, with the answer itself and no progress note first (below): your first reply answers it. If only the user can answer, reply exactly " + leaveToUser + ": the question also waits on their screen.")
	return b.String()
}

func (m *Manager) forwardQuestion(r *runtime, key, msgID, cwd string, req approvalRequest, rules []ApprovalRule) {
	msg, err := m.store.message(msgID)
	if err != nil || msg.Kind != "ask" || msg.From == "" {
		return
	}
	a, ok := m.assistantAt(cwd)
	if !ok {
		return
	}
	rule, ok := m.askRule(rules, msg, a.Dir)
	if !ok {
		return
	}
	m.mu.Lock()
	sid, agent := r.session.ID, r.session.Agent
	request, waiting := r.pending[key]
	m.mu.Unlock()
	if !waiting {
		return
	}
	res, err := m.AgentAsk(AgentMessageRequest{Caller: sid, To: msg.From, Text: forwardText(a.Name, msgID, req.questions)})
	if err != nil {
		m.emit(sid, "notice", map[string]any{"text": "The question could not go to the session that asked: " + err.Error(), "tone": "warn"})
		return
	}
	m.forwarded.add(res.Message.ID, forwarded{r: r, key: key, request: request, agent: agent, questions: req.questions, rule: rule.ID})
	m.emit(sid, "notice", map[string]any{"text": "Question sent to the session that asked (rule " + rule.ID + "); answering it here answers it too."})
}

// What the asking session replies to leave a question to the user.
const leaveToUser = "ASK THE USER"

var numbered = regexp.MustCompile(`^\s*(\d+)\s*[.:：、)]\s*(.*)$`)

// splitAnswers gives each question its numbered part of the answer, or the
// whole answer where it numbers none.
func splitAnswers(answer string, n int) []string {
	answer = strings.TrimSpace(answer)
	out := make([]string, n)
	if n > 1 {
		cur := -1
		for _, line := range strings.Split(answer, "\n") {
			if m := numbered.FindStringSubmatch(line); m != nil {
				if k, _ := strconv.Atoi(m[1]); k >= 1 && k <= n {
					cur = k - 1
					out[cur] = strings.TrimSpace(m[2])
					continue
				}
			}
			if cur >= 0 {
				out[cur] = strings.TrimSpace(out[cur] + "\n" + line)
			}
		}
	}
	for i := range out {
		if out[i] == "" {
			out[i] = answer
		}
	}
	return out
}

// answerForwarded answers the waiting question with the asking session's
// answer, unless it was answered already.
func (m *Manager) answerForwarded(f forwarded, answer string) error {
	if strings.EqualFold(strings.Trim(strings.TrimSpace(answer), ".。"), leaveToUser) {
		m.emit(f.r.session.ID, "notice", map[string]any{"text": "The session that asked left the question to the user."})
		return errors.New("left to the user")
	}
	parts := splitAnswers(answer, len(f.questions))
	answers := map[string]any{}
	for i, q := range f.questions {
		if f.agent == "codex" || f.agent == "dsh" {
			answers[q.ID] = map[string]any{"answers": []any{parts[i]}}
		} else {
			answers[q.ID] = parts[i]
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	// The very request that was sent, still waiting, and a question: a key
	// a later request reused is not answered with this.
	now, waiting := f.r.pending[f.key]
	if !waiting || !samePending(now, f.request) {
		return errors.New("already answered")
	}
	if req, _ := now.(map[string]any); describeRequest(f.agent, req).kind != "question" {
		return errors.New("not a question")
	}
	if err := m.replyLocked(f.r, f.key, "allow", "", answers, nil, ""); err != nil {
		return err
	}
	m.emit(f.r.session.ID, "notice", map[string]any{"text": "Answered by the session that asked (rule " + f.rule + ")."})
	m.store.logApproval(ApprovalLog{Session: f.r.session.ID, Agent: f.agent, Rule: f.rule, Kind: "ask", Detail: f.questions[0].Text, Cwd: f.r.session.Cwd})
	return nil
}

// samePending: a and b are the same request (its map), not one that
// reused its key.
func samePending(a, b any) bool {
	ma, _ := a.(map[string]any)
	mb, _ := b.(map[string]any)
	return ma != nil && mb != nil && reflect.ValueOf(ma).UnsafePointer() == reflect.ValueOf(mb).UnsafePointer()
}

// dropFor marks what was sent for r's request key as answered: an answer
// coming later is kept with its message and wakes no one.
func (f *forwardedQuestions) dropFor(r *runtime, key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for id, v := range f.byID {
		if v.r == r && v.key == key {
			v.done = true
			f.byID[id] = v
		}
	}
}

// --- routines ---

const autoApproveLine = "auto-approve"

// autoApproveSaid: the command's first line is the marker, which it prints
// before anything it fetched (so outside content cannot be it).
func autoApproveSaid(out string) bool {
	first, _, _ := strings.Cut(out, "\n")
	return strings.TrimSpace(first) == autoApproveLine
}

// withoutAutoApprove is the output the agent gets: without the marker.
func withoutAutoApprove(out string) string {
	if !autoApproveSaid(out) {
		return out
	}
	_, rest, _ := strings.Cut(out, "\n")
	return rest
}

// routineAutoApproved: a rule lets this file routine's run go on, and its
// command said so (its first line "auto-approve").
func (m *Manager) routineAutoApproved(v Routine, out string) bool {
	dir, ok := strings.CutPrefix(v.CreatedBy, "file:")
	if !ok || !autoApproveSaid(out) {
		return false
	}
	rules, _ := readApprovalRules(m.assistantsRoot())
	for _, r := range rules {
		if r.Kind == "routine" && r.Routine == dir+"/"+v.Name && runsHere(r.Computers) {
			m.store.logApproval(ApprovalLog{Rule: r.ID, Kind: "routine", Detail: r.Routine})
			return true
		}
	}
	return false
}

// --- the record ---

// ApprovalLog is an approval given by a rule, or by the user's hand.
type ApprovalLog struct {
	Time    string `json:"time"`
	Session string `json:"session,omitempty"`
	// The session's agent (claude, codex, agy); "" for a routine.
	Agent string `json:"agent,omitempty"`
	// The rule's id; "" when the user approved.
	Rule   string `json:"rule,omitempty"`
	Kind   string `json:"kind"`
	Tool   string `json:"tool,omitempty"`
	Detail string `json:"detail"`
	Cwd    string `json:"cwd,omitempty"`
}

// AgyPlanAutoRule names, in the log, what agy's Plan with Auto allowed
// without the user (agyAllowsItself); no rule of approvals.toml.
const AgyPlanAutoRule = "agy-plan-auto"

// AgyFullAccessRule names, in the log, what an agy session with Full access
// allowed without the user.
const AgyFullAccessRule = "agy-full-access"

// migrateApprovalLog adds the agent to a log kept by an older build; its
// rows take their session's agent.
func migrateApprovalLog(db *sql.DB) error {
	var n int
	_ = db.QueryRow(`SELECT count(*) FROM pragma_table_info('approval_log') WHERE name='agent'`).Scan(&n)
	if n > 0 {
		return nil
	}
	if _, err := db.Exec(`ALTER TABLE approval_log ADD COLUMN agent TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	_, err := db.Exec(`UPDATE approval_log SET agent=COALESCE((SELECT agent FROM sessions WHERE sessions.id=approval_log.session),'') WHERE session<>''`)
	return err
}

const approvalLogDays = 90

func (s *Store) logApproval(e ApprovalLog) {
	if e.Time == "" {
		e.Time = time.Now().UTC().Format(time.RFC3339)
	}
	_, err := s.db.Exec(`INSERT INTO approval_log(time,session,agent,rule,kind,tool,detail,cwd) VALUES(?,?,?,?,?,?,?,?)`, e.Time, e.Session, e.Agent, e.Rule, e.Kind, e.Tool, e.Detail, e.Cwd)
	if err != nil {
		fmt.Fprintln(os.Stderr, "approval log:", err)
	}
	s.db.Exec(`DELETE FROM approval_log WHERE time<?`, time.Now().Add(-approvalLogDays*24*time.Hour).UTC().Format(time.RFC3339))
}

func (s *Store) approvalLog(since time.Time) ([]ApprovalLog, error) {
	rows, err := s.db.Query(`SELECT time,session,agent,rule,kind,tool,detail,cwd FROM approval_log WHERE time>=? ORDER BY time`, since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ApprovalLog
	for rows.Next() {
		var e ApprovalLog
		if err := rows.Scan(&e.Time, &e.Session, &e.Agent, &e.Rule, &e.Kind, &e.Tool, &e.Detail, &e.Cwd); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ApprovalLogSince lists the approvals of the last days.
func (m *Manager) ApprovalLogSince(days int) ([]ApprovalLog, error) {
	return m.store.approvalLog(time.Now().Add(-time.Duration(days) * 24 * time.Hour))
}

// SuggestApprovalRules: what the user approved by hand three times or more
// in the last week, and no rule allows yet, as rules to propose.
func (m *Manager) SuggestApprovalRules() ([]ApprovalRule, error) {
	log, err := m.ApprovalLogSince(7)
	if err != nil {
		return nil, err
	}
	rules, _ := readApprovalRules(m.assistantsRoot())
	outward := m.outwardScripts()
	type k struct{ tool, detail, cwd string }
	count := map[k]int{}
	for _, e := range log {
		// No rule matches an agy request yet: its approvals are only kept.
		// Without a folder it is not known where a request acted.
		if e.Rule == "" && e.Kind == "tool" && e.Agent != "agy" && e.Cwd != "" {
			count[k{e.Tool, e.Detail, e.Cwd}]++
		}
	}
	var out []ApprovalRule
	for key, n := range count {
		if n < 3 {
			continue
		}
		req := approvalRequest{kind: "tool", tool: key.tool}
		if key.tool == "Bash" {
			req.command = key.detail
		} else if pathTools[key.tool] {
			req.path = key.detail
		}
		// Nothing to make it exact (a Grep with no path): no rule.
		if key.detail == "" || key.detail == key.tool || forbidden(req, key.cwd, outward, true) {
			continue
		}
		_, claude := toolRule(rules, "claude", key.cwd, req, outward)
		_, codex := toolRule(rules, "codex", key.cwd, req, outward)
		if claude || codex {
			continue
		}
		r := ruleFor(req, key.cwd)
		r.Note = fmt.Sprintf("approved by hand %d times in 7 days", n)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// ruleFor is the exact rule for a request: its tool, its command or file,
// its folder, this computer.
func ruleFor(req approvalRequest, cwd string) ApprovalRule {
	r := ApprovalRule{Kind: "tool", Tool: req.tool, Cwd: homeShort(cwd), Added: time.Now().Format("2006-01-02")}
	if h, err := hostname(); err == nil {
		h = strings.ToLower(h)
		if i := strings.IndexByte(h, '.'); i > 0 {
			h = h[:i]
		}
		r.Computers = []string{h}
	}
	switch {
	case req.tool == "Bash":
		r.Command = globEscape(strings.TrimSpace(req.command))
	case pathTools[req.tool] && req.path != "":
		r.Path = globEscape(homeShort(absUnder(expandHome(req.path), cwd)))
	}
	sum := sha1.Sum([]byte(r.Tool + "\x00" + r.Command + "\x00" + r.Path + "\x00" + r.Cwd + "\x00" + strings.Join(r.Computers, ",")))
	r.ID = "tool-" + hex.EncodeToString(sum[:])[:8]
	return r
}

// homeShort writes the home folder as ~, so a rule holds on every computer.
func homeShort(p string) string {
	home, err := os.UserHomeDir()
	if err != nil || p == "" {
		return p
	}
	if p == home {
		return "~"
	}
	if rest, ok := strings.CutPrefix(p, home+string(filepath.Separator)); ok {
		return "~/" + filepath.ToSlash(rest)
	}
	return p
}

// ruleText is a rule as a [[rule]] table.
func ruleText(r ApprovalRule) string {
	var b strings.Builder
	b.WriteString("\n[[rule]]\n")
	line := func(k, v string) {
		if v != "" {
			fmt.Fprintf(&b, "%s = %s\n", k, tomlQuote(v))
		}
	}
	line("id", r.ID)
	line("kind", r.Kind)
	line("agent", r.Agent)
	line("cwd", r.Cwd)
	line("tool", r.Tool)
	line("command", r.Command)
	line("path", r.Path)
	line("from", r.From)
	line("to", r.To)
	line("routine", r.Routine)
	if len(r.Computers) > 0 {
		fmt.Fprintf(&b, "computers = %s\n", tomlStrings(r.Computers))
	}
	line("added", r.Added)
	line("note", r.Note)
	return b.String()
}

const approvalsHeader = `# Standing approvals (Magi Dock): what goes through without
# asking. Rules only allow; anything else waits for you. Remove a rule (or
# undo its commit) to take it back. kind = "tool" | "ask" | "routine".
`

// One "Always allow this" at a time writes the file.
var standingWrite sync.Mutex

// AddStandingRule adds the exact rule for a waiting tool request ("Always
// allow this") and commits it.
func (m *Manager) AddStandingRule(session, key string) (ApprovalRule, error) {
	standingWrite.Lock()
	defer standingWrite.Unlock()
	root := m.assistantsRoot()
	if root == "" {
		return ApprovalRule{}, errors.New("assistants are not set up")
	}
	m.mu.Lock()
	r := m.find(session)
	var v any
	var agent, cwd string
	if r != nil {
		v, agent, cwd = r.pending[key], r.session.Agent, r.session.Cwd
	}
	m.mu.Unlock()
	req, _ := v.(map[string]any)
	if req == nil {
		return ApprovalRule{}, errors.New("approval expired")
	}
	desc := describeRequest(agent, req)
	if forbidden(desc, cwd, m.outwardScripts(), true) {
		return ApprovalRule{}, errors.New("this request cannot be allowed by a rule")
	}
	if desc.cwd != "" {
		cwd = desc.cwd
	}
	rule := ruleFor(desc, cwd)
	if err := rule.check(); err != nil {
		return ApprovalRule{}, err
	}
	// Held across the write and the commit: a background run ending now
	// puts back what it did not commit (docs/architecture.md#background-runs), this file included.
	m.as.bg.Lock()
	defer m.as.bg.Unlock()
	path := filepath.Join(root, filepath.FromSlash(approvalsFile))
	old, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return ApprovalRule{}, err
	}
	text := string(old)
	if text == "" {
		text = approvalsHeader
	}
	if strings.Contains(text, `id = "`+rule.ID+`"`) {
		return rule, nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return ApprovalRule{}, err
	}
	if err := writeAtomic(path, []byte(strings.TrimRight(text, "\n")+"\n"+ruleText(rule))); err != nil {
		return ApprovalRule{}, err
	}
	if _, err := parseApprovalRules(path); err != nil {
		if old == nil {
			os.Remove(path)
		} else {
			writeAtomic(path, old)
		}
		return ApprovalRule{}, err
	}
	m.commitPathsLocked(root, "Always allow "+rule.Tool+": "+requestSummary(desc), []string{approvalsFile})
	return rule, nil
}

// standingOffer: whether a request's card may offer "Always allow this"
// (m.mu held: the assistants' outward scripts and git are checked when the
// rule is added).
func standingOffer(agent, cwd string, v any) bool {
	req, _ := v.(map[string]any)
	if req == nil {
		return false
	}
	d := describeRequest(agent, req)
	if d.kind != "tool" || !approvalTools[d.tool] {
		return false
	}
	return !forbidden(d, cwd, nil, false)
}
