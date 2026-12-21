package workbench

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func asComputer(t *testing.T, name string) {
	t.Helper()
	old := hostname
	hostname = func() (string, error) { return name, nil }
	t.Cleanup(func() { hostname = old })
}

func TestRunsHereComparesShortNamesWithoutCase(t *testing.T) {
	asComputer(t, "Desk-PC.local")
	for _, c := range []struct {
		list []string
		want bool
	}{
		{nil, true},
		{[]string{"desk-pc"}, true},
		{[]string{"other", "DESK-PC"}, true},
		{[]string{"other"}, false},
		{[]string{"desk"}, false},
	} {
		if got := runsHere(c.list); got != c.want {
			t.Errorf("runsHere(%v) = %v", c.list, got)
		}
	}
}

func TestRoutinesRunOnlyOnTheirComputers(t *testing.T) {
	asComputer(t, "laptop")
	m, _ := fixture(t)
	if _, err := m.setUp(filepath.Join(t.TempDir(), "assistants"), "claude", "", "en"); err != nil {
		t.Fatal(err)
	}
	root := m.assistantsRoot()
	settings := `[routines."Daily check"]
computers = ["desktop"]

[routines."Repository sync"]
computers = ["laptop", "desktop"]
`
	if err := os.WriteFile(filepath.Join(root, "main", "settings.toml"), []byte(settings), 0o644); err != nil {
		t.Fatal(err)
	}
	m.assistantsChanged()
	m.Assistants()
	if _, err := m.store.routine(fileRoutineID("main", "Daily check")); err == nil {
		t.Fatal("a routine for another computer is scheduled here")
	}
	if v, _ := m.store.routine(fileRoutineID("main", "Repository sync")); v.Name != "Repository sync" {
		t.Fatalf("a routine for this computer is missing: %+v", v)
	}
	if v, _ := m.store.routine(fileRoutineID("main", "Weekly tidy")); v.Name != "Weekly tidy" {
		t.Fatalf("a routine for every computer is missing: %+v", v)
	}
	// Written back by the settings form, the list survives.
	s, err := readSettings(filepath.Join(root, "main"))
	if err != nil {
		t.Fatal(err)
	}
	if err := writeAssistantSettings(filepath.Join(root, "main"), s); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "main", "settings.toml")); !strings.Contains(string(b), `computers = ["desktop"]`) {
		t.Fatalf("settings.toml:\n%s", b)
	}
}

func TestGlobalRulesGrowWhileTheBlockFollowsVersions(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, filepath.FromSlash(globalRules))
	seed := string(mossFile(globalRulesSrc))
	// None yet: the starting file.
	if changed, err := updateGlobalRules(root); err != nil || !changed {
		t.Fatalf("seed: %v %v", changed, err)
	}
	if b, _ := os.ReadFile(path); string(b) != seed {
		t.Fatal("the starting file is not the seed")
	}
	// The user's rules stay; an old block is brought up to date.
	i, j, _ := globalBlock(seed)
	mine := "# My rules\n\n- Answer in French.\n\n" + globalBlockStart + " old -->\nold text\n" + globalBlockEnd + "\n\n- After the block.\n"
	os.WriteFile(path, []byte(mine), 0o644)
	if changed, err := updateGlobalRules(root); err != nil || !changed {
		t.Fatalf("update: %v %v", changed, err)
	}
	want := "# My rules\n\n- Answer in French.\n\n" + seed[i:j] + "\n\n- After the block.\n"
	if b, _ := os.ReadFile(path); string(b) != want {
		t.Fatalf("after update:\n%s", b)
	}
	if changed, _ := updateGlobalRules(root); changed {
		t.Fatal("an up-to-date file was written again")
	}
	// Checked out on Windows ("\r\n"): the same lines, not written.
	os.WriteFile(path, []byte(strings.ReplaceAll(want, "\n", "\r\n")), 0o644)
	if changed, _ := updateGlobalRules(root); changed {
		t.Fatal("a file with Windows line ends was written again")
	}
	// An old block in such a file comes back with its line ends.
	os.WriteFile(path, []byte(strings.ReplaceAll(mine, "\n", "\r\n")), 0o644)
	if changed, _ := updateGlobalRules(root); !changed {
		t.Fatal("an old block with Windows line ends was not updated")
	}
	if b, _ := os.ReadFile(path); string(b) != strings.ReplaceAll(want, "\n", "\r\n") {
		t.Fatalf("mixed line ends:\n%q", b)
	}
	// A block in the markers from before the Magi Dock rename comes back in
	// the current ones.
	os.WriteFile(path, []byte("# My rules\n\n"+legacyBlockStart+" (updated with Agent Workbench) -->\nold\n"+legacyBlockEnd+"\n"), 0o644)
	if changed, _ := updateGlobalRules(root); !changed {
		t.Fatal("a block in the old markers was not updated")
	}
	if b, _ := os.ReadFile(path); string(b) != "# My rules\n\n"+seed[i:j]+"\n" {
		t.Fatalf("old markers:\n%s", b)
	}
	// The user removed the block: left alone.
	os.WriteFile(path, []byte("# Only mine\n"), 0o644)
	if changed, _ := updateGlobalRules(root); changed {
		t.Fatal("a file without the block was changed")
	}
}

func TestExportCarriesOnlyTheBlockOfTheGlobalRules(t *testing.T) {
	root, base := t.TempDir(), t.TempDir()
	src := filepath.Join(base, filepath.FromSlash(globalRulesSrc))
	os.MkdirAll(filepath.Dir(src), 0o755)
	os.WriteFile(src, []byte("# Seed\n\n"+globalBlockStart+" -->\nold\n"+globalBlockEnd+"\n"), 0o644)
	user := filepath.Join(root, filepath.FromSlash(globalRules))
	os.MkdirAll(filepath.Dir(user), 0o755)
	os.WriteFile(user, []byte("# Mine\n\n- private habit\n\n"+globalBlockStart+" -->\nnew\n"+globalBlockEnd+"\n"), 0o644)
	if ok, err := exportGlobalBlock(root, base); err != nil || !ok {
		t.Fatalf("export: %v %v", ok, err)
	}
	b, _ := os.ReadFile(src)
	if string(b) != "# Seed\n\n"+globalBlockStart+" -->\nnew\n"+globalBlockEnd+"\n" {
		t.Fatalf("seed after export:\n%s", b)
	}
	if strings.Contains(string(b), "private habit") {
		t.Fatal("the user's own rules were exported")
	}
}
