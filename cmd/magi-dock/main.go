package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"
	"time"

	"github.com/SlassGear/magi-dock/internal/workbench"
	"github.com/SlassGear/magi-dock/web"
)

// version is set at release builds with -ldflags "-X main.version=…".
var version = "dev"

const usage = `usage: magi-dock <command> [flags]

Commands:
  start       start Magi Dock in the background (default)
  stop        stop it
  status      show whether it runs, where, and the autostart state
  install     copy this binary to the user's program folder, start Magi Dock
              at login, and start it now (also upgrades, and moves an Agent
              Workbench install over)
  uninstall   remove the login start (--purge also deletes data)
  update      install the newest release over this one and restart it
              (checked against the release's checksums; --to vX.Y.Z
              installs that release)
  serve       run in the foreground
  doctor      check the agents and the platform
  version     print the version
  routine     add, list or remove routines (magi-dock routine help)
  assistant   send an assistant a message (magi-dock assistant help)
  session     session new: an assistant starts a session the user asked for
  moss        moss export --to REPO: copy your Moss's definition into a
              Magi Dock checkout, for review and a commit there
  approvals   log: approvals given by rules or by hand; suggest: rules to
              propose from what was approved by hand again and again

Flags:
  --data-dir PATH      private state directory
  --listen HOST:PORT   listen address (default 0.0.0.0:17880)
  --idle 5m            idle engine timeout
  --base-path /PATH/   serve, start, install: serve the pages under this
                       path prefix, for a reverse proxy ("" for the root;
                       also in Settings → Access)
  --env NAME           install: also pass this variable to the service
  --purge              uninstall: also delete the data directory

More than one workbench: give each its own --data-dir and --listen. One
with its own data directory is named after its port (the service
magi-dock-17881, for --listen 127.0.0.1:17881); stop, status and
uninstall then find it from --data-dir alone.
`

// config is the command line, shared by all commands.
type config struct {
	// name names the service: systemd unit, launchd label, Run value.
	name    string
	dataDir string
	listen  string
	idle    time.Duration
	envFile string
	env     []string
	purge   bool
	// update: the release to install, and the program the workbench runs
	// (from the About tab).
	to, program string
	// serve, start, install: the path prefix to save (basepath.go).
	basePath string
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run() error {
	action := "start"
	args := os.Args[1:]
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = args[0]
		args = args[1:]
	}
	// The agents' commands take their own flags (agents.go).
	if action == "routine" || action == "assistant" || action == "session" {
		return agentCommand(action, args)
	}
	// Agents talking to each other (docs/architecture.md#agent-messages): ask, reply, sessions.
	if action == "ask" || action == "reply" || action == "sessions" {
		return messageCommand(action, args)
	}
	if action == "tell" {
		return errors.New("tell was removed: every message expects a reply; use magi-dock ask")
	}
	if action == "moss" {
		return mossCommand(args)
	}
	if action == "approvals" {
		return approvalsCommand(args)
	}
	var c config
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, usage) }
	flags.StringVar(&c.dataDir, "data-dir", defaultDataDir(), "private state directory")
	// All interfaces, so LAN devices can connect (see hostAccess for who may
	// use which Host); 127.0.0.1:PORT keeps the workbench local-only.
	flags.StringVar(&c.listen, "listen", "0.0.0.0:17880", "listen address")
	flags.DurationVar(&c.idle, "idle", 5*time.Minute, "idle engine timeout")
	flags.StringVar(&c.envFile, "env-file", "", "serve: load the environment install captured")
	flags.Func("env", "install: also pass this variable to the service", func(v string) error {
		c.env = append(c.env, v)
		return nil
	})
	flags.BoolVar(&c.purge, "purge", false, "uninstall: also delete the data directory")
	flags.StringVar(&c.to, "to", "", "update: the release to install (the newest)")
	flags.StringVar(&c.program, "program", "", "update: the program Magi Dock runs")
	flags.StringVar(&c.basePath, "base-path", "", "serve, start, install: path prefix of the pages")
	// The service name; by default the instance's, from --data-dir and
	// --listen (instance.go).
	flags.StringVar(&c.name, "name", workbench.DefaultInstance, "service name")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q\n%s", flags.Arg(0), usage)
	}
	dir, err := filepath.Abs(c.dataDir)
	if err != nil {
		return err
	}
	c.dataDir = dir
	if err := settleLegacyData(c, action); err != nil {
		return err
	}
	given := map[string]bool{}
	flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
	if action != "version" && action != "help" && action != "-h" && action != "--help" {
		if err := resolveInstance(&c, given, action); err != nil {
			return err
		}
	}
	if given["base-path"] {
		switch action {
		case "serve", "start", "install":
			if err := saveBasePath(c); err != nil {
				return err
			}
		case "stop", "status", "uninstall", "update", "doctor":
			return fmt.Errorf("--base-path is for serve, start and install")
		}
	}
	switch action {
	case "serve":
		return serve(c)
	case "start":
		return start(c)
	case "stop":
		return stop(c, true)
	case "status":
		return status(c)
	case "install":
		return install(c)
	case "uninstall":
		return uninstall(c)
	case "update":
		return update(c, c.to)
	case "doctor":
		return doctor(c)
	case "version":
		fmt.Println(version)
		return nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	}
	return fmt.Errorf("unknown command %q\n%s", action, usage)
}

func serve(c config) error {
	// Named first: whether engines run as units depends on it.
	workbench.SetInstance(c.name)
	if c.envFile != "" {
		if err := loadEnv(c.envFile); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return err
	}
	code, err := os.ReadFile(filepath.Join(c.dataDir, "pairing-code"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	debug.SetMemoryLimit(32 * 1024 * 1024)
	store, err := workbench.OpenStore(c.dataDir)
	if err != nil {
		return err
	}
	defer store.Close()
	manager, err := workbench.NewManager(store, workbench.DefaultLaunch(), c.idle)
	if err != nil {
		return err
	}
	assets, err := fs.Sub(web.Assets, "dist")
	if err != nil {
		return err
	}
	workbench.Version = version
	workbench.Autostart = func() string { return autostartState(c) }
	// Install and restart from Settings → About (update.go).
	workbench.StartUpdate = func(to string) error { return startUpdate(c, to) }
	workbench.UpdateBlocked = func() string {
		exe, err := executable()
		if err != nil {
			return err.Error()
		}
		return updateBlocked(c, exe)
	}
	writeInstance(c)
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	return workbench.Run(ctx, manager, assets, c.listen, strings.TrimSpace(string(code)))
}

// running reads server.json and checks that the workbench answers.
func running(c config) (workbench.ServerInfo, bool) {
	info, err := workbench.ReadServerInfo(c.dataDir)
	if err != nil || !workbench.ProcessAlive(info.PID) {
		return info, false
	}
	client := http.Client{Timeout: 2 * time.Second}
	res, err := client.Get(localURL(info.Listen) + "/api/auth/status")
	if err != nil {
		return info, false
	}
	res.Body.Close()
	return info, res.StatusCode == 200
}

// localURL is where this machine reaches a workbench listening on listen.
func localURL(listen string) string {
	host, port, _ := net.SplitHostPort(listen)
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port)
}

func start(c config) error {
	if info, ok := running(c); ok {
		fmt.Println("Already running.")
		printURLs(info.Listen)
		return nil
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	var exited <-chan error
	handled, err := startService(c, exe)
	if err != nil {
		return err
	}
	if !handled {
		if exited, err = startDetached(c, exe); err != nil {
			return err
		}
	}
	info, err := waitRunning(c, exited, 20*time.Second)
	if err != nil {
		return err
	}
	printURLs(info.Listen)
	fmt.Printf("Stop: %s stop\n", exe)
	return nil
}

// startDetached runs serve in the background, its output appended to
// <data dir>/workbench.log. exited reports if it ends.
func startDetached(c config, exe string) (<-chan error, error) {
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return nil, err
	}
	logs, err := openLog(c.dataDir)
	if err != nil {
		return nil, err
	}
	defer logs.Close()
	args := []string{"serve", "--name", c.name, "--data-dir", c.dataDir, "--listen", c.listen, "--idle", c.idle.String()}
	if env := envPath(c); exists(env) {
		args = append(args, "--env-file", env)
	}
	cmd, err := startBackground(func() *exec.Cmd {
		cmd := exec.Command(backgroundExe(exe), args...)
		cmd.Stdout, cmd.Stderr = logs, logs
		return cmd
	})
	if err != nil {
		return nil, err
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	return exited, nil
}

// waitRunning waits until the workbench answers, or reports why it ended.
func waitRunning(c config, exited <-chan error, limit time.Duration) (workbench.ServerInfo, error) {
	deadline := time.Now().Add(limit)
	for {
		if info, ok := running(c); ok {
			return info, nil
		}
		select {
		case err := <-exited:
			return workbench.ServerInfo{}, fmt.Errorf("Magi Dock exited (%v):\n%s", err, logTail(c.dataDir))
		case <-time.After(200 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return workbench.ServerInfo{}, fmt.Errorf("Magi Dock did not answer within %s; see %s", limit, logPath(c.dataDir))
		}
	}
}

// stop ends the workbench: through the service manager when it runs the
// workbench, otherwise through the local shutdown route.
func stop(c config, verbose bool) error {
	handled, err := stopService(c)
	if handled || err != nil {
		if err == nil && verbose {
			fmt.Println("Stopped.")
		}
		return err
	}
	info, err := workbench.ReadServerInfo(c.dataDir)
	if err != nil || !workbench.ProcessAlive(info.PID) {
		if verbose {
			fmt.Println("Not running.")
		}
		return nil
	}
	if res, err := postLocal(info, "shutdown"); err == nil {
		res.Body.Close()
	}
	deadline := time.Now().Add(20 * time.Second)
	for workbench.ProcessAlive(info.PID) {
		if time.Now().After(deadline) {
			if p, err := os.FindProcess(info.PID); err == nil {
				_ = p.Kill()
			}
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if verbose {
		fmt.Println("Stopped.")
	}
	return nil
}

func status(c config) error {
	if info, ok := running(c); ok {
		fmt.Printf("Running   pid %d, version %s, engines as %s\n", info.PID, info.Version, map[string]string{"systemd": "systemd units", "direct": "child processes"}[info.Mode])
		printURLs(info.Listen)
	} else {
		fmt.Println("Not running.")
	}
	fmt.Printf("Autostart %s\n", autostartState(c))
	fmt.Printf("Data      %s\n", c.dataDir)
	fmt.Printf("Instance  %s\n", c.name)
	return nil
}

// announceRestart tells the running workbench that install is about to
// restart it, so it can note which sessions to continue (continue.go). One
// that is not running, or too old to know the request, changes nothing.
func announceRestart(c config) {
	info, err := workbench.ReadServerInfo(c.dataDir)
	if err != nil || !workbench.ProcessAlive(info.PID) {
		return
	}
	if res, err := postLocal(info, "before-restart"); err == nil {
		res.Body.Close()
	}
}

// postLocal asks a running workbench for something only its own command may.
func postLocal(info workbench.ServerInfo, what string) (*http.Response, error) {
	req, err := http.NewRequest("POST", localURL(info.Listen)+"/api/local/"+what, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("X-Workbench-Stop", info.Token)
	client := http.Client{Timeout: 5 * time.Second}
	return client.Do(req)
}

func install(c config) error {
	exe, err := executable()
	if err != nil {
		return err
	}
	// Change nothing where the login start cannot be set up.
	if err := canAutostart(exe); err != nil {
		return err
	}
	announceRestart(c)
	if err := stop(c, false); err != nil {
		return err
	}
	target, err := installBinary(exe)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return err
	}
	if err := writeEnv(envPath(c), c.env, os.Stderr); err != nil {
		return err
	}
	writeInstance(c)
	if err := migrateLegacyAutostart(c); err != nil {
		return err
	}
	// The old program goes once no Agent Workbench login start needs it.
	if left := legacyAutostarts(); len(left) > 0 {
		fmt.Printf("Kept the Agent Workbench program: %s still start with it. Run magi-dock install --data-dir <its folder> for each.\n", strings.Join(left, ", "))
	} else {
		removeLegacyPrograms()
	}
	exited, err := installAutostart(c, target)
	if err != nil {
		return err
	}
	info, err := waitRunning(c, exited, 20*time.Second)
	if err != nil {
		return err
	}
	fmt.Printf("Installed %s\nAutostart %s\n", target, autostartState(c))
	printURLs(info.Listen)
	if dir := filepath.Dir(target); !onPath(dir) {
		fmt.Printf("Note: %s is not on your PATH; add it to run magi-dock by name.\n", dir)
	}
	return nil
}

func uninstall(c config) error {
	if err := stop(c, false); err != nil {
		return err
	}
	if err := uninstallAutostart(c); err != nil {
		return err
	}
	_ = os.Remove(envPath(c))
	fmt.Println("Autostart removed.")
	if c.purge {
		if err := os.RemoveAll(c.dataDir); err != nil {
			return err
		}
		fmt.Printf("Deleted %s\n", c.dataDir)
		target := filepath.Join(installDir(), binaryName)
		if exists(target) && otherAutostarts(c) {
			fmt.Printf("Kept %s: another Magi Dock starts with it at login.\n", target)
		} else if exists(target) {
			if err := os.Remove(target); err != nil {
				fmt.Printf("Delete %s yourself: %v\n", target, err)
			} else {
				fmt.Printf("Deleted %s\n", target)
			}
		}
	}
	return nil
}

func doctor(c config) error {
	fmt.Printf("magi-dock %s (%s/%s)\n", version, runtime.GOOS, runtime.GOARCH)
	fmt.Printf("data dir: %s\n", c.dataDir)
	for _, name := range serviceAgents {
		// The program and home Settings chose, or else PATH and the
		// environment.
		path, home, from, err := workbench.AgentCLI(c.dataDir, name)
		if err != nil {
			fmt.Printf("%s: not found on PATH\n", name)
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		out, err := exec.CommandContext(ctx, path, "--version").Output()
		cancel()
		v := strings.TrimSpace(string(out))
		if err != nil {
			v = err.Error()
		}
		fmt.Printf("%s: %s (%s)\n", name, path, v)
		fmt.Printf("%s home: %s (%s)\n", name, home, from)
	}
	fmt.Printf("autostart: %s\n", autostartState(c))
	return doctorPlatform()
}

func printURLs(listen string) {
	host, port, _ := net.SplitHostPort(listen)
	fmt.Printf("Open http://magi.localhost:%s\n", port)
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		lan := lanURLs(port)
		for _, u := range lan {
			fmt.Printf("LAN  %s\n", u)
		}
		if len(lan) > 0 {
			fmt.Println("     Other devices sign in with a pairing code or password; choose one in Settings (off by default).")
		}
	}
}

// lanURLs lists this machine's private IPv4 addresses for LAN access.
func lanURLs(port string) []string {
	var out []string
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		n, ok := a.(*net.IPNet)
		if !ok || n.IP.To4() == nil || !n.IP.IsPrivate() {
			continue
		}
		out = append(out, "http://"+net.JoinHostPort(n.IP.String(), port))
	}
	return out
}

func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(exe)
}

// installBinary copies exe (and on Windows its windowless twin) into the
// user's program folder, unless a package manager put it in place.
func installBinary(exe string) (string, error) {
	if packaged(exe) {
		return exe, nil
	}
	dir := installDir()
	target := filepath.Join(dir, binaryName)
	if !same(exe, target) {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return "", err
		}
		if err := copyFile(exe, target); err != nil {
			return "", err
		}
		for _, extra := range companions {
			from := filepath.Join(filepath.Dir(exe), extra)
			if exists(from) {
				if err := copyFile(from, filepath.Join(dir, extra)); err != nil {
					return "", err
				}
			}
		}
	}
	return target, nil
}

// packaged is whether a package manager installed exe (deb, rpm, Homebrew).
func packaged(exe string) bool {
	return strings.HasPrefix(exe, "/usr/") || strings.HasPrefix(exe, "/opt/")
}

func same(a, b string) bool {
	ia, err := os.Stat(a)
	if err != nil {
		return false
	}
	ib, err := os.Stat(b)
	return err == nil && os.SameFile(ia, ib)
}

func copyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := to + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, to)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func onPath(dir string) bool {
	for _, p := range filepath.SplitList(os.Getenv("PATH")) {
		if same(p, dir) {
			return true
		}
	}
	return false
}

// The environment install hands to the service, which does not start from
// a shell: where the agents are, and how to reach the network. Secrets are
// left out unless named with --env.
var serviceEnv = []string{"PATH", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy", "CODEX_HOME", "CODEX_SQLITE_HOME", "CLAUDE_CONFIG_DIR"}

func envPath(c config) string { return filepath.Join(c.dataDir, "service-env.json") }

func writeEnv(path string, extra []string, warn io.Writer) error {
	env := map[string]string{}
	for _, name := range append(append([]string{}, serviceEnv...), extra...) {
		if v, ok := os.LookupEnv(name); ok {
			env[name] = v
		}
	}
	keepAgentPath(env, path, warn)
	data, err := json.MarshalIndent(env, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o600)
}

// The programs the service looks up on the recorded PATH.
var serviceAgents = []string{"claude", "codex", "agy", "dsh"}

// keepAgentPath keeps the PATH the previous install recorded when it finds
// more of the agents than this one. An install run from a detached unit or a
// minimal shell carries systemd's or launchd's own PATH, without ~/.local/bin
// or a version manager's folders, and the service could no longer start
// claude or codex.
func keepAgentPath(env map[string]string, file string, warn io.Writer) {
	missing := missingAgents(env["PATH"])
	if len(missing) == 0 {
		return
	}
	if old, err := readEnv(file); err == nil && old["PATH"] != "" && old["PATH"] != env["PATH"] {
		if still := missingAgents(old["PATH"]); len(still) < len(missing) {
			fmt.Fprintf(warn, "Warning: %s not found on this PATH; keeping the PATH the previous install recorded.\n", joinNames(missing))
			env["PATH"], missing = old["PATH"], still
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(warn, "Warning: %s not found on PATH; its sessions will not start unless a program is chosen in Settings → Agents. Run install again from a shell where it is found.\n", joinNames(missing))
	}
}

func joinNames(names []string) string {
	switch len(names) {
	case 0:
		return ""
	case 1:
		return names[0]
	case 2:
		return names[0] + " and " + names[1]
	default:
		return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
	}
}

func missingAgents(pathList string) []string {
	var missing []string
	for _, name := range serviceAgents {
		if !programOnPath(pathList, name) {
			missing = append(missing, name)
		}
	}
	return missing
}

// programOnPath reports whether name is an executable in one of pathList's folders,
// as exec.LookPath would find it with that PATH.
func programOnPath(pathList, name string) bool {
	names := []string{name}
	if runtime.GOOS == "windows" {
		exts := os.Getenv("PATHEXT")
		if exts == "" {
			exts = ".com;.exe;.bat;.cmd"
		}
		names = nil
		for _, ext := range strings.Split(exts, ";") {
			if ext != "" {
				names = append(names, name+strings.ToLower(ext))
			}
		}
	}
	for _, dir := range filepath.SplitList(pathList) {
		if dir == "" {
			continue
		}
		for _, n := range names {
			info, err := os.Stat(filepath.Join(dir, n))
			if err == nil && !info.IsDir() && (runtime.GOOS == "windows" || info.Mode()&0o111 != 0) {
				return true
			}
		}
	}
	return false
}

func readEnv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return env, nil
}

func loadEnv(path string) error {
	env, err := readEnv(path)
	if err != nil {
		return err
	}
	for k, v := range env {
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return nil
}

func logPath(dir string) string { return filepath.Join(dir, "workbench.log") }

// openLog appends to the log, keeping one previous file past 10 MB.
func openLog(dir string) (*os.File, error) {
	path := logPath(dir)
	if info, err := os.Stat(path); err == nil && info.Size() > 10<<20 {
		_ = os.Rename(path, path+".1")
	}
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
}

func logTail(dir string) string {
	f, err := os.Open(logPath(dir))
	if err != nil {
		return ""
	}
	defer f.Close()
	var lines []string
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		lines = append(lines, scan.Text())
		if len(lines) > 20 {
			lines = lines[1:]
		}
	}
	return strings.Join(lines, "\n")
}

// saveBasePath keeps the prefix in the data directory, where the workbench
// reads it when it starts.
func saveBasePath(c config) error {
	// Opening the data of a running workbench would reset what it tracks,
	// and it would not read the prefix until it starts again.
	if _, ok := running(c); ok {
		return errors.New("this Magi Dock is running: change its path prefix in Settings → Access, or stop it first")
	}
	if err := os.MkdirAll(c.dataDir, 0o700); err != nil {
		return err
	}
	store, err := workbench.OpenStore(c.dataDir)
	if err != nil {
		return err
	}
	defer store.Close()
	base, err := workbench.SaveBasePath(store, c.basePath)
	if err != nil {
		return err
	}
	if base == "" {
		base = "/"
	}
	fmt.Printf("Pages are served under %s\n", base)
	return nil
}

// removeLegacyPrograms deletes the Agent Workbench program files (and, on
// Windows, its emptied folder); a file that is not there is fine.
func removeLegacyPrograms() {
	for _, path := range legacyPrograms() {
		if fi, err := os.Lstat(path); err == nil && !fi.IsDir() {
			if os.Remove(path) == nil {
				fmt.Printf("Removed %s\n", path)
			}
		} else if err == nil {
			_ = os.Remove(path)
		}
	}
}
