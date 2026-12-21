package workbench

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Moss's definition (docs/architecture.md#moss-and-memory): the files Magi Dock ships for the
// personal assistant and the rules and skills every assistant shares. They
// go down to the user's repository on every start (a file the user did not
// change is replaced by the new version; one they changed is kept and
// offered), and come back with `magi-dock moss export`, which copies
// only these files into a magi-dock checkout. The user's name,
// language, routines, state, log and records never leave their repository.

// mossFiles maps a file in the repository of assistants to its source in
// internal/workbench/assistant.
var mossFiles = map[string]string{
	"main/AGENTS.md":                           "moss/AGENTS.md",
	"main/tools/repo_sync.py":                  "moss/tools/repo_sync.py",
	"main/tools/test_repo_sync.py":             "moss/tools/test_repo_sync.py",
	"main/tools/memory_report.py":              "moss/tools/memory_report.py",
	"main/tools/test_memory_report.py":         "moss/tools/test_memory_report.py",
	"main/tools/work_digest.py":                "moss/tools/work_digest.py",
	"main/tools/test_work_digest.py":           "moss/tools/test_work_digest.py",
	"AGENTS.md":                                "root/AGENTS.md",
	".agents/skills/create-assistant/SKILL.md": "root/skills/create-assistant/SKILL.md",
	".agents/skills/help/SKILL.md":             "root/skills/help/SKILL.md",
	".agents/skills/start-session/SKILL.md":    "root/skills/start-session/SKILL.md",
	"shared/tools/secret.py":                   "root/tools/secret.py",
	"shared/tools/test_secret.py":              "root/tools/test_secret.py",
	"shared/tools/private_check.py":            "root/tools/private_check.py",
	"shared/tools/test_private_check.py":       "root/tools/test_private_check.py",
}

func mossFile(src string) []byte {
	data, err := assistantTemplates.ReadFile("assistant/" + src)
	if err != nil {
		panic(err)
	}
	return data
}

// shipped is a definition file as this version installs it for lang.
func shipped(path, lang string) []byte {
	data := mossFile(mossFiles[path])
	if path == "AGENTS.md" {
		data = []byte(strings.Replace(string(data), "{{.LanguageLine}}", languageLine(lang), 1))
	}
	return data
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// mossState is what the workbench remembers of the files it shipped: each
// one's digest as last written, and the ones waiting for the user.
type mossState struct {
	Shipped map[string]string `json:"shipped"`
	Pending []string          `json:"pending,omitempty"`
	// Versions the user chose not to take, by file: not offered again.
	Declined map[string]string `json:"declined,omitempty"`
}

func (m *Manager) mossState() mossState {
	var v mossState
	m.store.readSetting("moss", &v)
	if v.Shipped == nil {
		v.Shipped = map[string]string{}
	}
	if v.Declined == nil {
		v.Declined = map[string]string{}
	}
	return v
}

// updateMoss brings the user's copy of Moss's definition up to this
// version: missing or unchanged files are written, changed ones are kept
// and listed as pending. It reports whether it wrote anything.
func (m *Manager) updateMoss(root string) (bool, error) {
	st := m.mossState()
	lang := m.language()
	st.Pending = nil
	wrote := false
	paths := make([]string, 0, len(mossFiles))
	for p := range mossFiles {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, p := range paths {
		dest := filepath.Join(root, filepath.FromSlash(p))
		if strings.HasPrefix(p, "main/") {
			if _, err := os.Stat(filepath.Join(root, "main", "assistant.toml")); err != nil {
				continue
			}
		}
		next := shipped(p, lang)
		have, err := os.ReadFile(dest)
		switch {
		case err != nil:
			if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
				return wrote, err
			}
		case digest(have) == digest(next):
			st.Shipped[p] = digest(next)
			continue
		case st.Shipped[p] != "" && digest(have) == st.Shipped[p]:
			// Unchanged since it was shipped: the new version replaces it.
		default:
			// The user changed it (or it predates this record): keep it,
			// and offer this version unless they declined it already.
			if st.Declined[p] != digest(next) {
				st.Pending = append(st.Pending, p)
			}
			continue
		}
		if err := os.WriteFile(dest, next, 0o644); err != nil {
			return wrote, err
		}
		st.Shipped[p] = digest(next)
		wrote = true
	}
	if changed, err := updateGlobalRules(root); err != nil {
		return wrote, err
	} else if changed {
		wrote = true
	}
	if home, err := globalRulesHome(); err == nil {
		_ = copyGlobalRules(root, home)
	}
	return wrote, m.store.setting("moss", st)
}

// globalRulesHome is the home folder that gets the copy; tests replace it so
// they never write the user's real ~/.agents/AGENTS.md.
var globalRulesHome = os.UserHomeDir

// The global rules reach every agent session as a copy in the agents'
// own global file (docs/architecture.md#computers-and-private-words): ~/.agents/AGENTS.md (which Codex's may link
// to), between these markers, refreshed from the repository at each start
// and reload. A copy, not a link: other programs that write that file
// change only their own part, never the repository; and Codex reads no
// imports. Only a file that has the markers gets the copy (Moss adds them
// after asking), so a home folder is never changed unasked.
const (
	globalCopyStart = "<!-- assistants:global-rules:begin (copied from ~/assistants/shared/agents/AGENTS.md by Magi Dock; edit that file) -->"
	globalCopyEnd   = "<!-- assistants:global-rules:end -->"
)

var globalCopyTargets = []string{".agents/AGENTS.md"}

func copyGlobalRules(root, home string) error {
	rules, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(globalRules)))
	if err != nil {
		return nil
	}
	for _, t := range globalCopyTargets {
		path := filepath.Join(home, filepath.FromSlash(t))
		have, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		text := string(have)
		i := strings.Index(text, "<!-- assistants:global-rules:begin")
		if i < 0 {
			continue
		}
		e := strings.Index(text[i:], globalCopyEnd)
		if e < 0 {
			continue
		}
		j := i + e + len(globalCopyEnd)
		block := globalCopyStart + "\n" + strings.TrimRight(lf(string(rules)), "\n") + "\n" + globalCopyEnd
		if lf(text[i:j]) == block {
			continue
		}
		block = endsLike(text, block)
		// Write through a link: the file it points to is the agents' own.
		if real, err := filepath.EvalSymlinks(path); err == nil {
			path = real
		}
		if err := writeAtomic(path, []byte(text[:i]+block+text[j:])); err != nil {
			return err
		}
	}
	return nil
}

// The user's global agent rules (docs/architecture.md#computers-and-private-words): every agent session on every
// computer reads them once ~/.agents/AGENTS.md links here. The file is the
// user's and grows with them; only the block between the markers is the
// workbench's, replaced by each version. A file without the block (the
// user removed it) is left alone.
const (
	globalRules      = "shared/agents/AGENTS.md"
	globalRulesSrc   = "root/global-agents.md"
	globalBlockStart = "<!-- magi-dock:begin"
	globalBlockEnd   = "<!-- magi-dock:end -->"
	// The markers before the Magi Dock rename: found once, and replaced
	// with the block in the current markers (docs/migration.md).
	legacyBlockStart = "<!-- agent-workbench:begin"
	legacyBlockEnd   = "<!-- agent-workbench:end -->"
)

// lf is text with Windows line ends as "\n": a file git checked out on
// Windows has "\r\n" and the same lines.
func lf(text string) string { return strings.ReplaceAll(text, "\r\n", "\n") }

// endsLike writes block with the line ends text uses.
func endsLike(text, block string) string {
	if strings.Contains(text, "\r\n") {
		return strings.ReplaceAll(lf(block), "\n", "\r\n")
	}
	return lf(block)
}

// globalBlock finds the workbench's block in text, in the current markers
// or the legacy ones: its start and end.
func globalBlock(text string) (int, int, bool) {
	for _, m := range [][2]string{{globalBlockStart, globalBlockEnd}, {legacyBlockStart, legacyBlockEnd}} {
		i := strings.Index(text, m[0])
		if i < 0 {
			continue
		}
		j := strings.Index(text[i:], m[1])
		if j < 0 {
			continue
		}
		return i, i + j + len(m[1]), true
	}
	return 0, 0, false
}

// updateGlobalRules writes the starting file when there is none, and
// otherwise brings only the workbench's block up to this version.
func updateGlobalRules(root string) (bool, error) {
	dest := filepath.Join(root, filepath.FromSlash(globalRules))
	seed := string(mossFile(globalRulesSrc))
	have, err := os.ReadFile(dest)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
			return false, err
		}
		return true, writeAtomic(dest, []byte(seed))
	}
	if err != nil {
		return false, err
	}
	text := string(have)
	i, j, ok := globalBlock(text)
	si, sj, _ := globalBlock(seed)
	if !ok || lf(text[i:j]) == lf(seed[si:sj]) {
		return false, nil
	}
	return true, writeAtomic(dest, []byte(text[:i]+endsLike(text, seed[si:sj])+text[j:]))
}

// exportGlobalBlock copies the block of the user's global rules into the
// starting file of a checkout; the user's own rules stay home.
func exportGlobalBlock(root, base string) (bool, error) {
	have, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(globalRules)))
	if err != nil {
		return false, nil
	}
	i, j, ok := globalBlock(string(have))
	if !ok {
		return false, nil
	}
	dest := filepath.Join(base, filepath.FromSlash(globalRulesSrc))
	seed, err := os.ReadFile(dest)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil // a checkout from before global rules
	}
	if err != nil {
		return false, err
	}
	si, sj, ok := globalBlock(string(seed))
	if !ok || lf(string(seed[si:sj])) == lf(string(have[i:j])) {
		return false, nil
	}
	out := string(seed[:si]) + endsLike(string(seed), string(have[i:j])) + string(seed[sj:])
	return true, os.WriteFile(dest, []byte(out), 0o644)
}

// ResolveMoss answers the offer of a newer Moss: take replaces the user's
// changed files with the new version; otherwise they are kept and not
// offered again until the next version.
func (m *Manager) ResolveMoss(take bool) error {
	root := m.assistantsRoot()
	if root == "" {
		return errors.New("set assistants up first")
	}
	st := m.mossState()
	lang := m.language()
	for _, p := range st.Pending {
		next := shipped(p, lang)
		if take {
			if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(p)), next, 0o644); err != nil {
				return err
			}
			st.Shipped[p] = digest(next)
			delete(st.Declined, p)
		} else {
			st.Declined[p] = digest(next)
		}
	}
	if take && len(st.Pending) > 0 {
		m.commitPaths(root, "chore: take the new Moss from Magi Dock", sharedPaths())
	}
	st.Pending = nil
	if err := m.store.setting("moss", st); err != nil {
		return err
	}
	m.assistantsChanged()
	return nil
}

// ExportMoss copies the user's Moss definition into a magi-dock
// checkout, for review and a commit there. The language rule goes back to
// its placeholder; a file that looks like it holds a credential stops it.
// It returns the repository paths it changed.
func ExportMoss(root, repo string) ([]string, error) {
	base := filepath.Join(repo, "internal", "workbench", "assistant")
	if _, err := os.Stat(filepath.Join(base, "moss", "AGENTS.md")); err != nil {
		return nil, fmt.Errorf("%s is not a magi-dock checkout", repo)
	}
	paths := make([]string, 0, len(mossFiles))
	for p := range mossFiles {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	private := privateWords(root)
	var changed []string
	for _, p := range paths {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(p)))
		if err != nil {
			continue
		}
		text := string(data)
		if p == "AGENTS.md" {
			text = languageRule.ReplaceAllLiteralString(text, "{{.LanguageLine}}")
		}
		for _, pat := range secretPatterns {
			if pat.MatchString(text) {
				return changed, fmt.Errorf("%s looks like it holds a credential; nothing more was copied", p)
			}
		}
		if w := private.find(text); w != "" {
			return changed, fmt.Errorf("%s has %q, one of the user's private words (shared/private-terms.txt); move it to their own files; nothing more was copied", p, w)
		}
		dest := filepath.Join(base, filepath.FromSlash(mossFiles[p]))
		if old, err := os.ReadFile(dest); err == nil && string(old) == text {
			continue
		}
		if err := os.WriteFile(dest, []byte(text), 0o644); err != nil {
			return changed, err
		}
		changed = append(changed, filepath.ToSlash(filepath.Join("internal/workbench/assistant", mossFiles[p])))
	}
	if ok, err := exportGlobalBlock(root, base); err != nil {
		return changed, err
	} else if ok {
		changed = append(changed, "internal/workbench/assistant/"+globalRulesSrc)
	}
	return changed, nil
}

// The user's private words (docs/architecture.md#computers-and-private-words): what is theirs and must not go into
// a definition that Magi Dock or a catalog publishes. Their list,
// shared/private-terms.txt (one per line, # starts a comment), and by
// themselves the computers' names (shared/machines/), the home folder and
// the repository's git e-mail. shared/tools/private_check.py reads the same
// list as a git pre-push hook in public clones.
type privateList struct{ re *regexp.Regexp }

const privateTermsFile = "shared/private-terms.txt"

func privateWords(root string) privateList {
	var words []string
	if b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(privateTermsFile))); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			if i := strings.IndexByte(line, '#'); i >= 0 {
				line = line[:i]
			}
			if w := strings.TrimSpace(line); w != "" {
				words = append(words, w)
			}
		}
	}
	if pages, err := filepath.Glob(filepath.Join(root, "shared", "machines", "*.md")); err == nil {
		for _, p := range pages {
			words = append(words, strings.TrimSuffix(filepath.Base(p), ".md"))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		words = append(words, strings.TrimRight(home, "/")+"/")
	}
	if out, err := exec.Command("git", "-C", root, "config", "user.email").Output(); err == nil {
		if e := strings.TrimSpace(string(out)); e != "" {
			words = append(words, e)
		}
	}
	return privateList{re: privatePattern(words)}
}

// privatePattern matches any word without case: whole words where it
// starts or ends with a Latin letter or digit, anywhere for other scripts.
func privatePattern(words []string) *regexp.Regexp {
	latin := func(c byte) bool {
		return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
	}
	var parts []string
	for _, w := range words {
		p := "(" + regexp.QuoteMeta(w) + ")"
		if latin(w[0]) {
			p = `(?:^|[^A-Za-z0-9_])` + p
		}
		if latin(w[len(w)-1]) {
			p += `(?:$|[^A-Za-z0-9_])`
		}
		parts = append(parts, p)
	}
	if len(parts) == 0 {
		return nil
	}
	return regexp.MustCompile(`(?im)` + strings.Join(parts, "|"))
}

// find returns the private word text holds, "" when none.
func (l privateList) find(text string) string {
	if l.re == nil {
		return ""
	}
	m := l.re.FindStringSubmatch(text)
	for i := 1; i < len(m); i++ {
		if m[i] != "" {
			return m[i]
		}
	}
	return ""
}
