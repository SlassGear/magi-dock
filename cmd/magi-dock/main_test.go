package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/SlassGear/magi-dock/internal/workbench"
)

func TestServiceEnvKeepsPathsAndProxiesButNotSecrets(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://proxy.local:3128")
	t.Setenv("ANTHROPIC_API_KEY", "sk-secret")
	t.Setenv("WORKBENCH_EXTRA", "named")
	path := filepath.Join(t.TempDir(), "service-env.json")
	if err := writeEnv(path, []string{"WORKBENCH_EXTRA"}, io.Discard); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(path)
	env := map[string]string{}
	if err := json.Unmarshal(data, &env); err != nil {
		t.Fatal(err)
	}
	if env["PATH"] == "" || env["HTTPS_PROXY"] != "http://proxy.local:3128" || env["WORKBENCH_EXTRA"] != "named" {
		t.Fatalf("env: %v", env)
	}
	if _, ok := env["ANTHROPIC_API_KEY"]; ok {
		t.Fatal("a secret was captured")
	}
	if st, _ := os.Stat(path); runtime.GOOS != "windows" && st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
	t.Setenv("HTTPS_PROXY", "")
	if err := loadEnv(path); err != nil || os.Getenv("HTTPS_PROXY") != "http://proxy.local:3128" {
		t.Fatalf("load: %v %q", err, os.Getenv("HTTPS_PROXY"))
	}
}

// agentDir is a folder holding stand-in programs with the given names.
func agentDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if runtime.GOOS == "windows" {
			n += ".exe"
		}
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func recordedPath(t *testing.T, file string) string {
	t.Helper()
	env, err := readEnv(file)
	if err != nil {
		t.Fatal(err)
	}
	return env["PATH"]
}

// An install from a shell without the agents on PATH (a detached systemd
// unit has only systemd's PATH) keeps the PATH the previous install
// recorded, and says so.
func TestServiceEnvKeepsThePreviousPathWhenAgentsAreMissing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "service-env.json")
	full := agentDir(t, "claude", "codex", "agy", "dsh")
	bare := agentDir(t)

	t.Setenv("PATH", full)
	var out strings.Builder
	if err := writeEnv(file, nil, &out); err != nil || out.Len() != 0 {
		t.Fatalf("full PATH: %v %q", err, out.String())
	}

	t.Setenv("PATH", bare)
	out.Reset()
	if err := writeEnv(file, nil, &out); err != nil {
		t.Fatal(err)
	}
	if got := recordedPath(t, file); got != full {
		t.Fatalf("recorded %q, want the previous %q", got, full)
	}
	if !strings.Contains(out.String(), "claude, codex, agy and dsh not found") || !strings.Contains(out.String(), "keeping the PATH") {
		t.Fatalf("warning: %q", out.String())
	}

	// A PATH that finds them replaces the recorded one.
	other := agentDir(t, "claude", "codex", "agy", "dsh")
	t.Setenv("PATH", other)
	out.Reset()
	if err := writeEnv(file, nil, &out); err != nil || out.Len() != 0 || recordedPath(t, file) != other {
		t.Fatalf("new full PATH: %v %q %q", err, out.String(), recordedPath(t, file))
	}
}

// With no better PATH recorded, the new one is kept and the missing agent named.
func TestServiceEnvWarnsWhenNoPathFindsTheAgents(t *testing.T) {
	file := filepath.Join(t.TempDir(), "service-env.json")
	t.Setenv("PATH", agentDir(t, "claude", "agy", "dsh"))
	if err := writeEnv(file, nil, io.Discard); err != nil {
		t.Fatal(err)
	}
	only := agentDir(t, "codex", "agy", "dsh")
	t.Setenv("PATH", only)
	var out strings.Builder
	if err := writeEnv(file, nil, &out); err != nil {
		t.Fatal(err)
	}
	if got := recordedPath(t, file); got != only {
		t.Fatalf("recorded %q, want %q", got, only)
	}
	if !strings.Contains(out.String(), "claude not found on PATH") || strings.Contains(out.String(), "keeping") {
		t.Fatalf("warning: %q", out.String())
	}
}

// cli builds the command once per test and runs it.
func cli(t *testing.T) func(args ...string) (string, error) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), binaryName)
	if out, err := exec.Command("go", "build", "-o", exe, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return func(args ...string) (string, error) {
		cmd := exec.Command(exe, args...)
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
}

func freePort(t *testing.T) string {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	_, port, _ := net.SplitHostPort(l.Addr().String())
	return port
}

// The background start, status and stop, on whatever this machine offers
// (a transient systemd unit, or a detached process).
func TestStartStatusStop(t *testing.T) {
	run := cli(t)
	port := freePort(t)
	flags := []string{"--name", fmt.Sprintf("aw-cli-test-%d", os.Getpid()), "--data-dir", t.TempDir(), "--listen", "127.0.0.1:" + port}
	t.Cleanup(func() { run(append([]string{"stop"}, flags...)...) })
	out, err := run(append([]string{"start"}, flags...)...)
	if err != nil || !strings.Contains(out, "Open http://magi.localhost:"+port) {
		t.Fatalf("start: %v\n%s", err, out)
	}
	if out, _ := run(append([]string{"start"}, flags...)...); !strings.Contains(out, "Already running") {
		t.Fatalf("second start: %s", out)
	}
	if out, _ := run(append([]string{"status"}, flags...)...); !strings.Contains(out, "Running") || !strings.Contains(out, "Autostart not installed") {
		t.Fatalf("status: %s", out)
	}
	res, err := http.Get("http://127.0.0.1:" + port + "/api/auth/status")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("auth status: %v %v", res, err)
	}
	res.Body.Close()
	if out, err := run(append([]string{"stop"}, flags...)...); err != nil {
		t.Fatalf("stop: %v\n%s", err, out)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		_, err := http.Get("http://127.0.0.1:" + port + "/api/auth/status")
		if err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("still answering after stop")
		}
		time.Sleep(100 * time.Millisecond)
	}
	if out, _ := run(append([]string{"status"}, flags...)...); !strings.Contains(out, "Not running") {
		t.Fatalf("status after stop: %s", out)
	}
}

// install and uninstall change the login start of the account running the
// tests, so they run only where asked (CI).
func TestInstallUninstall(t *testing.T) {
	if os.Getenv("MAGI_DOCK_INSTALL_TEST") != "1" {
		t.Skip("set MAGI_DOCK_INSTALL_TEST=1 to register and remove a real login start")
	}
	if exe, _ := executable(); canAutostart(exe) != nil {
		t.Skip("no login start on this machine:", canAutostart(exe))
	}
	run := cli(t)
	port := freePort(t)
	name := fmt.Sprintf("aw-install-test-%d", os.Getpid())
	flags := []string{"--name", name, "--data-dir", t.TempDir(), "--listen", "127.0.0.1:" + port}
	t.Cleanup(func() { run(append([]string{"uninstall"}, flags...)...) })
	out, err := run(append([]string{"install"}, flags...)...)
	if err != nil || !strings.Contains(out, "Installed") || strings.Contains(out, "Autostart not installed") {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(installDir(), binaryName)); err != nil && !packaged(installDir()) {
		t.Fatalf("binary not installed: %v", err)
	}
	res, err := http.Get("http://127.0.0.1:" + port + "/api/auth/status")
	if err != nil || res.StatusCode != 200 {
		t.Fatalf("after install: %v %v", res, err)
	}
	res.Body.Close()
	if out, err := run(append([]string{"uninstall"}, flags...)...); err != nil {
		t.Fatalf("uninstall: %v\n%s", err, out)
	}
	if out, _ := run(append([]string{"status"}, flags...)...); !strings.Contains(out, "Not running") || !strings.Contains(out, "Autostart not installed") {
		t.Fatalf("status after uninstall: %s", out)
	}
	if _, err := http.Get("http://127.0.0.1:" + port + "/api/auth/status"); err == nil {
		t.Fatal("still answering after uninstall")
	}
}

func TestInstallMovesAgentWorkbenchData(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("LOCALAPPDATA", home)
	stopped := 0
	saveStop, saveCan := stopLegacy, canMove
	t.Cleanup(func() { stopLegacy, canMove = saveStop, saveCan })
	stopLegacy = func(c config) error {
		if c.name != "agent-workbench" {
			t.Fatalf("stopped %q", c.name)
		}
		stopped++
		return nil
	}
	// Where the login start cannot be set up, nothing is stopped or moved.
	canMove = func() error { return errors.New("no systemd") }
	c := config{name: "magi-dock", dataDir: defaultDataDir()}
	legacy := filepath.Join(filepath.Dir(c.dataDir), "agent-workbench")
	write := func(dir, name, text string) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(legacy, "workbench.db", "data")
	write(legacy, "instance.json", `{"name":"agent-workbench","listen":"127.0.0.1:17999"}`)
	if err := settleLegacyData(c, "install"); err == nil || exists(c.dataDir) || stopped != 0 {
		t.Fatalf("moved without a login start: %v", err)
	}
	canMove = func() error { return nil }
	// Still running from the old folder: nothing moves.
	info, _ := json.Marshal(workbench.ServerInfo{PID: os.Getpid(), Listen: "127.0.0.1:1"})
	write(legacy, "server.json", string(info))
	if err := settleLegacyData(c, "install"); err == nil || exists(c.dataDir) {
		t.Fatalf("moved while running: %v", err)
	}
	_ = os.Remove(filepath.Join(legacy, "server.json"))
	// Before the move, a start refuses rather than begin an empty one, and
	// status changes nothing.
	for _, action := range []string{"start", "serve", "update"} {
		if err := settleLegacyData(c, action); err == nil || exists(c.dataDir) {
			t.Fatalf("%s before the move: %v", action, err)
		}
	}
	if err := settleLegacyData(c, "status"); err != nil || exists(c.dataDir) {
		t.Fatalf("status before the move: %v", err)
	}
	// Stopped: the folder moves whole, and the address it had comes along.
	if err := settleLegacyData(c, "install"); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(c.dataDir, "workbench.db")); err != nil || string(b) != "data" || exists(legacy) {
		t.Fatalf("after move: %q %v, old folder left: %v", b, err, exists(legacy))
	}
	moved := c
	moved.listen = "0.0.0.0:17880"
	if err := resolveInstance(&moved, map[string]bool{}, "install"); err != nil || moved.listen != "127.0.0.1:17999" || moved.name != "magi-dock" {
		t.Fatalf("after move: %+v %v", moved, err)
	}
	// Both there: neither is touched, the old install is stopped, and a
	// start goes on with the new one.
	write(legacy, "workbench.db", "old")
	for _, action := range []string{"install", "start"} {
		if err := settleLegacyData(c, action); err != nil || !exists(legacy) {
			t.Fatalf("both, %s: %v", action, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(c.dataDir, "workbench.db")); string(b) != "data" {
		t.Fatal("the new data was replaced")
	}
	// Another data folder of the user's own is never moved.
	if err := settleLegacyData(config{name: "magi-dock-17881", dataDir: filepath.Join(home, "work")}, "install"); err != nil || !exists(legacy) {
		t.Fatalf("custom folder: %v", err)
	}
	if stopped != 3 {
		t.Fatalf("stopped the old install %d times, want 3", stopped)
	}
}

func TestAnInstanceNamedBeforeTheRenameTakesTheNewName(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("LOCALAPPDATA", home)
	dir := filepath.Join(home, "work")
	os.MkdirAll(dir, 0o700)
	os.WriteFile(filepath.Join(dir, "instance.json"), []byte(`{"name":"agent-workbench-17881","listen":"127.0.0.1:17881"}`), 0o600)
	c := config{name: "magi-dock", dataDir: dir}
	if err := resolveInstance(&c, map[string]bool{}, "install"); err != nil || c.name != "magi-dock-17881" || c.listen != "127.0.0.1:17881" {
		t.Fatalf("%+v %v", c, err)
	}
	// Until then the other commands find its login start by the old name.
	c = config{name: "magi-dock", dataDir: dir}
	if err := resolveInstance(&c, map[string]bool{}, "uninstall"); err != nil || c.name != "agent-workbench-17881" {
		t.Fatalf("uninstall: %+v %v", c, err)
	}
	// Agent Workbench's own folder, opened as an extra one, keeps its name:
	// it is never taken for the default Magi Dock.
	old := filepath.Join(home, "old")
	os.MkdirAll(old, 0o700)
	os.WriteFile(filepath.Join(old, "instance.json"), []byte(`{"name":"agent-workbench","listen":"0.0.0.0:17880"}`), 0o600)
	c = config{name: "magi-dock", dataDir: old}
	if err := resolveInstance(&c, map[string]bool{}, "status"); err != nil || c.name != "agent-workbench" {
		t.Fatalf("old folder: %+v %v", c, err)
	}
	// Installed as an extra one, it is named after its port.
	c = config{name: "magi-dock", dataDir: old}
	if err := resolveInstance(&c, map[string]bool{}, "install"); err != nil || c.name != "magi-dock-17880" {
		t.Fatalf("old folder installed: %+v %v", c, err)
	}
}

func TestAgentWorkbenchProgramsAreRemoved(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("LOCALAPPDATA", home)
	var files []string
	for _, p := range legacyPrograms() {
		if filepath.Ext(p) == "" && runtime.GOOS == "windows" && filepath.Base(p) == "agent-workbench" {
			continue // the old folder itself
		}
		files = append(files, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("old"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	src := filepath.Join(t.TempDir(), binaryName)
	if err := os.WriteFile(src, []byte("#!/bin/sh\necho ok\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	target, err := installBinary(src)
	if err != nil || filepath.Base(target) != binaryName || !exists(target) {
		t.Fatalf("install: %q %v", target, err)
	}
	// install removes them once no Agent Workbench login start needs them
	// (legacyAutostarts).
	removeLegacyPrograms()
	if !exists(target) {
		t.Fatal("removed the new program")
	}
	for _, p := range legacyPrograms() {
		if exists(p) {
			t.Fatalf("%s left after install", p)
		}
	}
	if len(files) == 0 {
		t.Fatal("no old programs to check")
	}
}

// Install tells the workbench it is about to stop, with its token; one too
// old to know the request, or not running, is no obstacle.
func TestAnnounceRestart(t *testing.T) {
	asked := ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r.Method + " " + r.URL.Path + " " + r.Header.Get("X-Workbench-Stop")
		http.NotFound(w, r)
	}))
	defer srv.Close()
	c := config{dataDir: t.TempDir()}
	announceRestart(c)
	info, _ := json.Marshal(workbench.ServerInfo{PID: os.Getpid(), Listen: strings.TrimPrefix(srv.URL, "http://"), Token: "secret"})
	if err := os.WriteFile(filepath.Join(c.dataDir, "server.json"), info, 0o600); err != nil {
		t.Fatal(err)
	}
	announceRestart(c)
	if asked != "POST /api/local/before-restart secret" {
		t.Fatalf("asked %q", asked)
	}
}
