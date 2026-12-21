package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestLoginStartsOfOtherInstances(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	dir := "/data/work bench"
	work := config{name: "magi-dock-17881", dataDir: dir, listen: "127.0.0.1:17881", idle: 5 * time.Minute}
	legacy := work
	legacy.name = "agent-workbench"
	os.MkdirAll(filepath.Dir(unitPath(work)), 0o755)

	// An older install of this data directory under the legacy default name.
	os.WriteFile(unitPath(legacy), []byte(unitFile(legacy, "/bin/agent-workbench")), 0o644)
	if !autostartFor(legacy, dir) || autostartFor(legacy, "/data/other") {
		t.Fatal("legacy login start not recognised by its data directory")
	}
	if !autostartExists(legacy) {
		t.Fatal("legacy login start not seen")
	}
	if !otherAutostarts(work) {
		t.Fatal("the legacy default instance's login start not seen")
	}
	// Its own unit alone: nothing else uses the program.
	os.Remove(unitPath(legacy))
	os.WriteFile(unitPath(work), []byte(unitFile(work, "/bin/magi-dock")), 0o644)
	if otherAutostarts(work) {
		t.Fatal("own login start counted as another")
	}
	if unit := unitFile(work, "/bin/magi-dock"); !strings.Contains(unit, `"--name" "magi-dock-17881"`) {
		t.Fatalf("unit does not name the instance:\n%s", unit)
	}
}
