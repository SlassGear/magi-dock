package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"

	"github.com/SlassGear/magi-dock/internal/workbench"
)

// Several workbenches can run for one user, each with its own --data-dir
// and --listen. The one in the default data directory keeps the default name
// (magi-dock); another is named after its port (magi-dock-17881). The name and
// address are recorded in the data directory, so stop, status and uninstall
// find the instance from --data-dir alone.

// legacyData is the data directory an Agent Workbench install kept beside
// the default one (docs/migration.md), when c uses the default place and
// that directory is still there; else "".
func legacyData(c config) string {
	if !sameDir(c.dataDir, defaultDataDir()) {
		return ""
	}
	legacy := filepath.Join(filepath.Dir(c.dataDir), workbench.LegacyInstance)
	if !exists(legacy) {
		return ""
	}
	return legacy
}

// settleLegacyData runs before anything reads or makes the default data
// directory: install moves Agent Workbench's there; start, serve and update
// refuse while it has not moved, so they never begin an empty one.
func settleLegacyData(c config, action string) error {
	legacy := legacyData(c)
	if legacy == "" {
		return nil
	}
	if exists(c.dataDir) {
		if action != "install" {
			return nil
		}
		// Its data stays, but it no longer runs: it would hold the address.
		if err := retireLegacy(c, legacy); err != nil {
			return err
		}
		fmt.Printf("Kept %s: %s is already Magi Dock's; move what you need from it yourself (docs/migration.md).\n", legacy, c.dataDir)
		return nil
	}
	switch action {
	case "install":
		return moveLegacyData(c, legacy)
	case "start", "serve", "update":
		return fmt.Errorf("Agent Workbench's data is still in %s: run `magi-dock install` once to move it (docs/migration.md)", legacy)
	}
	return nil
}

// Tests replace these, so they never check or stop a real service.
var (
	// canMove is whether install can set up the login start afterwards:
	// where it cannot, the old install is left as it is.
	canMove = func() error {
		exe, err := executable()
		if err != nil {
			return err
		}
		return canAutostart(exe)
	}
	// stopLegacy stops Agent Workbench and removes its login start, so a
	// later step that fails cannot have it start again without its data.
	stopLegacy = func(c config) error {
		if err := stop(c, false); err != nil {
			return err
		}
		return uninstallAutostart(c)
	}
)

// retireLegacy stops the Agent Workbench of legacy and removes its login
// start, where install can set up Magi Dock's.
func retireLegacy(c config, legacy string) error {
	if err := canMove(); err != nil {
		return err
	}
	old := c
	old.dataDir, old.name = legacy, workbench.LegacyInstance
	return stopLegacy(old)
}

// moveLegacyData moves legacy to c's data directory, which does not exist.
func moveLegacyData(c config, legacy string) error {
	if err := retireLegacy(c, legacy); err != nil {
		return err
	}
	if info, err := workbench.ReadServerInfo(legacy); err == nil && workbench.ProcessAlive(info.PID) {
		return fmt.Errorf("a workbench still runs from %s (process %d): stop it, then run install again", legacy, info.PID)
	}
	if err := os.Rename(legacy, c.dataDir); err != nil {
		return fmt.Errorf("move %s to %s (Agent Workbench is stopped; nothing was deleted; run install again): %w", legacy, c.dataDir, err)
	}
	fmt.Printf("Moved %s to %s\n", legacy, c.dataDir)
	return nil
}

type instanceInfo struct {
	Name   string `json:"name"`
	Listen string `json:"listen"`
}

func instancePath(dataDir string) string { return filepath.Join(dataDir, "instance.json") }

func readInstance(dataDir string) instanceInfo {
	var v instanceInfo
	if b, err := os.ReadFile(instancePath(dataDir)); err == nil {
		_ = json.Unmarshal(b, &v)
	}
	return v
}

// writeInstance records the instance; a failure only loses the shortcut.
func writeInstance(c config) {
	b, _ := json.Marshal(instanceInfo{Name: c.name, Listen: c.listen})
	_ = os.WriteFile(instancePath(c.dataDir), b, 0o600)
}

func sameDir(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	return filepath.Clean(a) == filepath.Clean(b)
}

// resolveInstance settles the service name and, when not given, the
// address an instance was last run with.
func resolveInstance(c *config, given map[string]bool, action string) error {
	saved := readInstance(c.dataDir)
	if !given["listen"] {
		if saved.Listen != "" {
			c.listen = saved.Listen
		} else if info, err := workbench.ReadServerInfo(c.dataDir); err == nil && info.Listen != "" {
			c.listen = info.Listen
		}
	}
	if given["name"] {
		return nil
	}
	if sameDir(c.dataDir, defaultDataDir()) {
		c.name = workbench.DefaultInstance
		return nil
	}
	if !given["listen"] && saved.Listen == "" {
		switch action {
		case "serve", "start", "install":
			// Its own data, then its own address: the default one is the
			// default workbench's.
			if _, err := workbench.ReadServerInfo(c.dataDir); err != nil {
				return errors.New("a Magi Dock with its own --data-dir needs its own --listen, for example --listen 127.0.0.1:17881")
			}
		}
	}
	// Agent Workbench's own folder, installed as an extra one, is named
	// after its port like any other, not as the old service.
	if saved.Name != "" && !given["listen"] && !(saved.Name == workbench.LegacyInstance && action == "install") {
		c.name = saved.Name
		// An extra instance named before the rename: install gives it the
		// new name and moves its login start over (migrateLegacyAutostart);
		// until then the other commands find it by the old one.
		if port, ok := cutPrefix(c.name, workbench.LegacyInstance+"-"); ok && action == "install" {
			c.name = workbench.DefaultInstance + "-" + port
		}
		return nil
	}
	_, port, err := net.SplitHostPort(c.listen)
	if err != nil || port == "" {
		return fmt.Errorf("--listen %q: use HOST:PORT", c.listen)
	}
	c.name = workbench.DefaultInstance + "-" + port
	return nil
}

// legacyDefault returns the Agent Workbench service config when c is the
// default magi-dock instance and that service belongs to c's data directory
// (or the default install).
func legacyDefault(c config) (config, bool) {
	if c.name != workbench.DefaultInstance {
		return config{}, false
	}
	legacy := c
	legacy.name = workbench.LegacyInstance
	if !autostartFor(legacy, c.dataDir) && !(sameDir(c.dataDir, defaultDataDir()) && autostartExists(legacy)) {
		return config{}, false
	}
	return legacy, true
}

// migrateLegacyAutostart removes a login start an older install made for
// this data directory (including Agent Workbench's, when moving from it)
// before installing the current unit.
func migrateLegacyAutostart(c config) error {
	if c.name == workbench.DefaultInstance {
		legacy, ok := legacyDefault(c)
		if !ok {
			return nil
		}
		fmt.Printf("Moving the login start of %s from %s to %s\n", c.dataDir, legacy.name, c.name)
		return uninstallAutostart(legacy)
	}
	candidates := []string{workbench.DefaultInstance, workbench.LegacyInstance}
	if port, ok := cutPrefix(c.name, workbench.DefaultInstance+"-"); ok {
		candidates = append(candidates, workbench.LegacyInstance+"-"+port)
	}
	for _, name := range candidates {
		if name == c.name {
			continue
		}
		legacy := c
		legacy.name = name
		if !autostartFor(legacy, c.dataDir) {
			continue
		}
		fmt.Printf("Moving the login start of %s from %s to %s\n", c.dataDir, legacy.name, c.name)
		if err := uninstallAutostart(legacy); err != nil {
			return err
		}
	}
	return nil
}

func cutPrefix(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && s[:len(prefix)] == prefix {
		return s[len(prefix):], true
	}
	return s, false
}
