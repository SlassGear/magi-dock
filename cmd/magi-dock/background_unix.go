//go:build !windows

package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const (
	binaryName       = "magi-dock"
	legacyBinaryName = "agent-workbench"
)

// companions are other files install copies next to the binary.
var companions []string

// installCompatLink creates/updates the legacy symlink agent-workbench -> magi-dock
// in dir so existing assistant rules, scripts and Claude Code approval prefixes
// keep working seamlessly.
func installCompatLink(dir, target string) error {
	link := filepath.Join(dir, legacyBinaryName)
	if same(link, target) {
		if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
			return nil
		}
	}
	_ = os.Remove(link)
	return os.Symlink(filepath.Base(target), link)
}

// removeCompatLink removes the legacy symlink during uninstall --purge if it
// points to the installed binary (or is a dangling symlink).
func removeCompatLink(dir string) {
	link := filepath.Join(dir, legacyBinaryName)
	if fi, err := os.Lstat(link); err == nil && fi.Mode()&os.ModeSymlink != 0 {
		_ = os.Remove(link)
	}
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
