package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

const (
	binaryName       = "magi-dock.exe"
	legacyBinaryName = "agent-workbench.exe"
)

// companions are other files install copies next to the binary: the same
// program built for the GUI subsystem, which runs without a console window.
var companions = []string{"magi-dockw.exe"}

// installCompatLink keeps an agent-workbench.exe compatibility twin beside
// magi-dock.exe (hard link where possible, otherwise a copy).
func installCompatLink(dir, target string) error {
	compat := filepath.Join(dir, legacyBinaryName)
	if same(compat, target) {
		return nil
	}
	_ = os.Remove(compat)
	if os.Link(target, compat) == nil {
		return nil
	}
	return copyFile(target, compat)
}

func removeCompatLink(dir string) {
	_ = os.Remove(filepath.Join(dir, legacyBinaryName))
}

// backgroundExe is the windowless twin next to exe, when there is one.
func backgroundExe(exe string) string {
	w := filepath.Join(filepath.Dir(exe), companions[0])
	if exists(w) {
		return w
	}
	return exe
}

// startBackground starts cmd without a console and outside the terminal's
// job, so closing the terminal does not end it. Some terminals forbid
// leaving their job; then it stays in it.
func startBackground(build func() *exec.Cmd) (*exec.Cmd, error) {
	flags := uint32(windows.CREATE_NO_WINDOW | windows.CREATE_NEW_PROCESS_GROUP)
	cmd := build()
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags | windows.CREATE_BREAKAWAY_FROM_JOB}
	err := cmd.Start()
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		cmd = build()
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: flags}
		err = cmd.Start()
	}
	return cmd, err
}
