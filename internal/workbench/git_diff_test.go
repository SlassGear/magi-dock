package workbench

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func gitRepo(t *testing.T) (string, func(args ...string)) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "core.autocrlf=false"}, args...)...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q")
	run("config", "core.autocrlf", "false")
	return dir, run
}

func put(t *testing.T, dir, name, text string) {
	t.Helper()
	path := filepath.Join(dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestGitChanges(t *testing.T) {
	dir, git := gitRepo(t)
	put(t, dir, "staged.txt", "one\n")
	put(t, dir, "unstaged.txt", "one\n")
	put(t, dir, "gone.txt", "one\n")
	put(t, dir, "large.txt", "x\n")
	put(t, dir, "sub/kept.txt", "one\n")
	put(t, dir, ".gitignore", "ignored\n")
	git("add", ".")
	git("commit", "-qm", "first")
	put(t, dir, "staged.txt", "two\n")
	git("add", "staged.txt")
	put(t, dir, "unstaged.txt", "-- two\n")
	put(t, dir, "large.txt", strings.Repeat("a long line\n", 40000))
	if err := os.Remove(filepath.Join(dir, "gone.txt")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "sub/new file ü.txt", "a\nb")
	put(t, dir, "empty", "")
	put(t, dir, "data.bin", "a\x00b")
	put(t, dir, "huge.txt", strings.Repeat("a long line\n", 40000))
	put(t, dir, "ignored", "secret")
	put(t, dir, "other/file", "x")
	cmd := exec.Command("git", "init", "-q")
	cmd.Dir = filepath.Join(dir, "other")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	// An external diff program must not run.
	git("config", "diff.external", "false")

	c, err := gitChanges(filepath.Join(dir, "sub"))
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(c.Files)
	want := []string{"data.bin", "empty", "gone.txt", "huge.txt", "large.txt", "other/", "staged.txt", "sub/new file ü.txt", "unstaged.txt"}
	if !slices.Equal(c.Files, want) {
		t.Fatalf("files %q", c.Files)
	}
	if slices.Sort(c.Omitted); !slices.Equal(c.Omitted, []string{"huge.txt", "large.txt", "other/"}) {
		t.Fatalf("omitted %q", c.Omitted)
	}
	for _, want := range []string{
		"-one\n+two\n", "+-- two\n", "deleted file mode",
		"diff --git a/sub/new file ü.txt b/sub/new file ü.txt\nnew file mode 100644\n--- /dev/null\n+++ b/sub/new file ü.txt\n@@ -0,0 +1,2 @@\n+a\n+b\n\\ No newline at end of file\n",
		"Binary files /dev/null and b/data.bin differ\n", "diff --git a/empty b/empty\n",
	} {
		if !strings.Contains(c.Diff, want) {
			t.Errorf("no %q in\n%s", want, c.Diff)
		}
	}
	if strings.Contains(c.Diff, "a long line") || strings.Contains(c.Diff, "secret") {
		t.Error("shows what it should leave out")
	}
}

func TestGitChangesWithoutCommits(t *testing.T) {
	dir, git := gitRepo(t)
	if c, err := gitChanges(dir); err != nil || len(c.Files) != 0 {
		t.Fatalf("%+v %v", c, err)
	}
	put(t, dir, "a", "a\n")
	put(t, dir, "b", "b\n")
	git("add", "a")
	c, err := gitChanges(dir)
	if err != nil || !slices.Equal(c.Files, []string{"a", "b"}) || !strings.Contains(c.Diff, "+a\n") || !strings.Contains(c.Diff, "+b\n") {
		t.Fatalf("%+v %v", c, err)
	}
	if _, err := gitChanges(t.TempDir()); err == nil || err.Error() != "this folder is not in a git repository" {
		t.Fatal(err)
	}
}

// A file that became a link has two diffs under one name.
func TestGitChangesOfKind(t *testing.T) {
	if filepath.Separator == '\\' {
		t.Skip("links need a privilege on Windows")
	}
	dir, git := gitRepo(t)
	put(t, dir, "a", "text\n")
	put(t, dir, "b", "one\n")
	git("add", ".")
	git("commit", "-qm", "first")
	if err := os.Remove(filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("b", filepath.Join(dir, "a")); err != nil {
		t.Fatal(err)
	}
	put(t, dir, "b", strings.Repeat("a long line\n", 40000))
	c, err := gitChanges(dir)
	if err != nil || !slices.Equal(c.Files, []string{"a", "b"}) || !slices.Equal(c.Omitted, []string{"b"}) || strings.Count(c.Diff, "diff --git a/a b/a") != 2 {
		t.Fatalf("%+v %v", c, err)
	}
}

func TestChangesLimits(t *testing.T) {
	c := changes{}
	for range changesFilesMax + 5 {
		c.add("f", "d", true)
	}
	if len(c.Files) != changesFilesMax || c.More != 5 {
		t.Fatal(len(c.Files), c.More)
	}
	c = changes{}
	for range 5 {
		c.add("f", strings.Repeat("d", changesFileMax), true)
	}
	if len(c.Diff) > changesTotalMax || len(c.Omitted) != 2 {
		t.Fatal(len(c.Diff), len(c.Omitted))
	}
}
