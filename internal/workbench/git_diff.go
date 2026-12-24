package workbench

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"
)

// changes is a "changes" event: what files changed, as one diff.
type changes struct {
	// The card's identity: a later one with the same id replaces it.
	ID    string   `json:"id,omitempty"`
	Diff  string   `json:"diff"`
	Files []string `json:"files"`
	// Files whose changes are not in Diff, as they are too large.
	Omitted []string `json:"omitted,omitempty"`
	// Changed files beyond those named.
	More int `json:"more,omitempty"`
	// Asked for with /diff: not part of what a turn did.
	Asked bool `json:"asked,omitempty"`
}

// Limits of one changes event, so an opened page stays light.
const (
	changesFileMax  = 256 << 10
	changesTotalMax = 768 << 10
	// Names kept, for a folder full of files git does not know.
	changesFilesMax = 1000
)

var gitDiffTimeout = 20 * time.Second

// add takes a file's diff, or only its name when there is no room.
func (c *changes) add(file, diff string, whole bool) {
	if len(c.Files) >= changesFilesMax {
		c.More++
		return
	}
	c.Files = append(c.Files, file)
	if !whole || len(diff) > changesFileMax || len(c.Diff)+len(diff) > changesTotalMax {
		c.Omitted = append(c.Omitted, file)
		return
	}
	c.Diff += diff
}

// gitChanges is everything not committed in the repository dir is in: staged,
// unstaged and untracked. It only reads: no lock, no external diff program,
// no file monitor.
func gitChanges(dir string) (changes, error) {
	c := changes{Files: []string{}, Asked: true}
	git, err := exec.LookPath("git")
	if err != nil {
		return c, errors.New("git is not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), gitDiffTimeout)
	defer cancel()
	command := func(dir string, args ...string) *exec.Cmd {
		cmd := exec.CommandContext(ctx, git, append([]string{"--no-pager", "-c", "core.quotePath=false", "-c", "core.fsmonitor=false"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(routineEnv(), "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
		hideWindow(cmd)
		return cmd
	}
	failed := func(err error) error {
		if ctx.Err() != nil {
			return errors.New("git took too long")
		}
		if e := (*exec.ExitError)(nil); errors.As(err, &e) {
			if said := strings.TrimSpace(string(e.Stderr)); said != "" {
				return errors.New(clip(said, 500))
			}
		}
		return err
	}
	top, err := command(dir, "rev-parse", "--show-toplevel").Output()
	if err != nil {
		if strings.Contains(failed(err).Error(), "not a git repository") {
			return c, errors.New("this folder is not in a git repository")
		}
		return c, failed(err)
	}
	root := filepath.FromSlash(strings.TrimRight(string(top), "\r\n"))
	base := "HEAD"
	if command(root, "rev-parse", "--verify", "--quiet", "HEAD").Run() != nil {
		// Nothing committed yet: everything is new since the empty tree.
		empty := command(root, "hash-object", "-t", "tree", "--stdin")
		empty.Stdin = strings.NewReader("")
		out, err := empty.Output()
		if err != nil {
			return c, failed(err)
		}
		base = strings.TrimSpace(string(out))
	}
	diff := command(root, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--no-renames", "--src-prefix=a/", "--dst-prefix=b/", "--submodule=short", "--raw", "-z", "-p", base, "--")
	out, err := diff.StdoutPipe()
	if err != nil {
		return c, err
	}
	if err := diff.Start(); err != nil {
		return c, err
	}
	// The names come first, so both are of the same moment, and then the
	// diffs in their order, one for each.
	in := bufio.NewReaderSize(out, 64<<10)
	tracked, err := rawNames(in)
	if err != nil {
		return c, err
	}
	// Two when it became another kind of file, such as a link.
	n, last, part, all := -1, "", "", true
	flush := func() {
		if n >= 0 && n < len(tracked) {
			c.add(tracked[n], part, all)
		}
	}
	read := splitDiff(in, func(text string, whole bool) {
		head, _, _ := strings.Cut(text, "\n")
		if n >= 0 && head == last {
			part, all = part+text, all && whole
			return
		}
		flush()
		n, last, part, all = n+1, head, text, whole
	})
	flush()
	if err := diff.Wait(); err != nil {
		return c, failed(err)
	}
	if read != nil {
		return c, read
	}
	names, err := command(root, "ls-files", "-z", "--others", "--exclude-standard").Output()
	if err != nil {
		return c, failed(err)
	}
	for _, name := range zeroSplit(names) {
		if len(c.Files) >= changesFilesMax {
			c.More++
			continue
		}
		if text, whole, ok := newFileDiff(root, name); ok {
			c.add(name, text, whole)
		}
	}
	return c, nil
}

// rawNames reads the list before git's diffs (--raw -z): for each file
// ":<modes, ids and what happened>\x00<name>\x00", and an empty one at the end.
func rawNames(in *bufio.Reader) ([]string, error) {
	var out []string
	for {
		head, err := in.ReadString(0)
		if err == io.EOF || err == nil && head == "\x00" {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		name, err := in.ReadString(0)
		if err != nil {
			return nil, errors.New("git's list of changes ends early")
		}
		out = append(out, strings.TrimSuffix(name, "\x00"))
	}
}

func zeroSplit(b []byte) []string {
	var out []string
	for _, s := range strings.Split(string(b), "\x00") {
		if s != "" {
			out = append(out, s)
		}
	}
	return out
}

// splitDiff gives each file's part of a git diff, without holding more of a
// large one than would be shown.
func splitDiff(in *bufio.Reader, file func(text string, whole bool)) error {
	var part strings.Builder
	open, whole, start := false, true, true
	end := func() {
		if open {
			file(part.String(), whole)
		}
		part.Reset()
		whole = true
	}
	for {
		b, err := in.ReadSlice('\n')
		// Every line of a file's content has a mark before it.
		if start && bytes.HasPrefix(b, []byte("diff --git ")) {
			end()
			open = true
		}
		if part.Len()+len(b) > changesFileMax {
			whole = false
		} else if whole {
			part.Write(b)
		}
		start = err == nil
		if err == io.EOF {
			end()
			return nil
		}
		if err != nil && err != bufio.ErrBufferFull {
			return err
		}
	}
}

// newFileDiff is a file git does not know yet as an added one. whole is
// false when it is too large to show; ok when there is anything to show.
func newFileDiff(root, name string) (text string, whole, ok bool) {
	path := filepath.Join(root, filepath.FromSlash(name))
	info, err := os.Lstat(path)
	if err != nil {
		return "", false, false
	}
	mode := "100644"
	var content []byte
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return "", false, false
		}
		mode, content = "120000", []byte(target)
	case info.IsDir():
		// Another repository inside this one.
		return "", false, true
	case !info.Mode().IsRegular():
		return "", false, false
	case info.Size() > changesFileMax:
		return "", false, true
	default:
		if info.Mode()&0o111 != 0 {
			mode = "100755"
		}
		f, err := os.Open(path)
		if err != nil {
			return "", false, true
		}
		defer f.Close()
		if content, err = io.ReadAll(io.LimitReader(f, changesFileMax+1)); err != nil || len(content) > changesFileMax {
			return "", false, true
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\nnew file mode %s\n", name, name, mode)
	switch {
	case len(content) == 0:
	case bytes.IndexByte(content[:min(len(content), 8000)], 0) >= 0 || !utf8.Valid(content):
		fmt.Fprintf(&b, "Binary files /dev/null and b/%s differ\n", name)
	default:
		text := string(content)
		lines := strings.Count(text, "\n")
		ended := strings.HasSuffix(text, "\n")
		if !ended {
			lines++
		}
		fmt.Fprintf(&b, "--- /dev/null\n+++ b/%s\n@@ -0,0 +1,%d @@\n", name, lines)
		for _, line := range strings.SplitAfter(text, "\n") {
			if line != "" {
				b.WriteString("+" + line)
			}
		}
		if !ended {
			b.WriteString("\n\\ No newline at end of file\n")
		}
	}
	return b.String(), true, true
}

// showDiff puts what is not committed into the conversation (/diff).
func (m *Manager) showDiff(id, cwd string) error {
	c, err := gitChanges(cwd)
	if err != nil {
		return err
	}
	if len(c.Files) == 0 {
		m.notice(id, "No uncommitted changes.")
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		m.emit(r.session.ID, "changes", c)
	}
	return nil
}
