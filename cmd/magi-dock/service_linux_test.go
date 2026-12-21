package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnitFileQuotesItsArguments(t *testing.T) {
	c := config{name: "magi-dock", dataDir: "/home/a b/50%/$x", listen: "0.0.0.0:17880", idle: 5 * time.Minute}
	unit := unitFile(c, `/opt/my "bin"/magi-dock`)
	want := `ExecStart="/opt/my \"bin\"/magi-dock" "serve" "--name" "magi-dock" "--data-dir" "/home/a b/50%%/$$x" "--listen" "0.0.0.0:17880" "--idle" "5m0s" "--env-file" "/home/a b/50%%/$$x/service-env.json"`
	if !strings.Contains(unit, want+"\n") {
		t.Fatalf("unit:\n%s\nwant line:\n%s", unit, want)
	}
	for _, line := range []string{"KillMode=control-group", "Restart=on-failure", "WantedBy=default.target"} {
		if !strings.Contains(unit, line+"\n") {
			t.Fatalf("missing %s", line)
		}
	}
}

func TestLegacyAutostartsListsAgentWorkbenchUnits(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if got := legacyAutostarts(); len(got) != 0 {
		t.Fatalf("none yet: %v", got)
	}
	dir := filepath.Dir(unitPath(config{name: "magi-dock"}))
	os.MkdirAll(dir, 0o755)
	for _, n := range []string{"magi-dock.service", "agent-workbench-17881.service"} {
		os.WriteFile(filepath.Join(dir, n), []byte("[Unit]\n"), 0o644)
	}
	if got := legacyAutostarts(); len(got) != 1 || got[0] != "agent-workbench-17881.service" {
		t.Fatalf("got %v", got)
	}
}
