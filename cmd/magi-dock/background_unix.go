//go:build !windows

package main

import (
	"os/exec"
	"path/filepath"
	"syscall"
)

const binaryName = "magi-dock"

// companions are other files install copies next to the binary.
var companions []string

// legacyPrograms are what an Agent Workbench install left in the program
// folder (docs/migration.md): its binary, the copy kept for rollback, and the
// compatibility link a development build made.
func legacyPrograms() []string {
	dir := installDir()
	return []string{filepath.Join(dir, "agent-workbench"), filepath.Join(dir, "agent-workbench.previous")}
}

// backgroundExe is the binary to run without a terminal.
func backgroundExe(exe string) string { return exe }

// startBackground starts cmd in its own session, detached from the
// terminal, so it outlives it.
func startBackground(build func() *exec.Cmd) (*exec.Cmd, error) {
	cmd := build()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd, cmd.Start()
}
