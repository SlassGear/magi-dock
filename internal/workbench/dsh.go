package workbench

import (
	"bytes"
	_ "embed"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// DeepSeek Harness (dsh). Its ACP profile carries only finished replies: no
// streaming, questions, plans, steering or permission changes. Magi Dock
// therefore runs dsh's web profile, one process per session, with a small
// plugin (dsh/bridge.mjs) that carries the web interface over stdin and
// stdout instead of a port. dsh_conn.go speaks it, and gives the manager
// what an ACP agent would send.

//go:embed dsh/bridge.mjs
var dshBridge []byte

// dshVersions are the dsh releases this speaks to: the 0.3 interface, from
// the first one checked.
const dshVersions = "0.3 (0.3.0-rc.4 or later)"

var dshVersionShape = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)(?:-rc\.(\d+))?\s*$`)

// dshVersion reads a dsh --version: whether it is one, and one supported.
func dshVersion(version string) (known, supported bool) {
	m := dshVersionShape.FindStringSubmatch(strings.TrimSpace(version))
	if m == nil {
		return false, false
	}
	if m[1] != "0" || m[2] != "3" {
		return true, false
	}
	if m[3] == "0" && m[4] != "" {
		return true, len(m[4]) > 1 || m[4] >= "4"
	}
	return true, true
}

// dshOverlay changes the web profile for one process: the bridge in, the web
// server out. The settings editor is out too, or picking a model for a
// session would make it the user's default; and what dsh caches across
// sessions goes to Magi Dock's own folder, as dsh does not lock it against
// its other processes. Scheduled tasks go to a table of the session's own
// (dsh_schedules.go). Sessions, sign-in and plugins stay the user's.
func dshOverlay(bridge, storages string) []byte {
	quote := func(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return []byte(`- insert:
    - id: magi-dock-bridge
      name: ` + quote(fileURL(bridge)) + `
- { id: webserver, disabled: true }
- { id: web-runtime, disabled: true }
- { id: client-hmr, disabled: true }
- { id: config-editor, disabled: true }
- id: storage-json
  config:
    root: ` + quote(filepath.ToSlash(storages)) + `
- id: storage-domain
  config:
    backend: json
    routes: { schedule: magi-dock-schedules }
`)
}

// fileURL is a path as a module address: on Windows Node takes no other.
func fileURL(path string) string {
	p := filepath.ToSlash(path)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// dshPatch writes the overlay and the plugin where dsh reads them, and
// returns the overlay's path.
func dshPatch(dataDir string) (string, error) {
	dir := filepath.Join(dataDir, "dsh")
	storages := filepath.Join(dir, "storages")
	if err := os.MkdirAll(storages, 0o700); err != nil {
		return "", err
	}
	bridge, patch := filepath.Join(dir, "bridge.mjs"), filepath.Join(dir, "patch.yml")
	if err := writeIfChanged(bridge, dshBridge); err != nil {
		return "", err
	}
	return patch, writeIfChanged(patch, dshOverlay(bridge, storages))
}

// writeIfChanged replaces a file in one step, so a dsh starting meanwhile
// reads it whole.
func writeIfChanged(path string, data []byte) error {
	if old, err := os.ReadFile(path); err == nil && bytes.Equal(old, data) {
		return nil
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func dshArgs(patch string) []string {
	return []string{"--profile", "web", "--patch", patch}
}

// dshModel is a model as the workbench names it: the provider and its model,
// as a model id alone can belong to several providers.
func dshModel(selection map[string]any) string {
	if str(selection["model"]) == "" {
		return ""
	}
	return str(selection["provider"]) + "/" + str(selection["model"])
}

// dshModels are the models and efforts dsh offers (models/catalog).
func dshModels(catalog map[string]any) []any {
	out := []any{}
	chosen := dshModel(obj(catalog["default"]))
	groups := asList(catalog["groups"])
	for _, g := range groups {
		group := obj(g)
		for _, raw := range asList(group["models"]) {
			c := obj(raw)
			id := dshModel(map[string]any{"provider": group["id"], "model": c["id"]})
			name := str(c["name"])
			if name == "" {
				name = str(c["id"])
			}
			if len(groups) > 1 && str(group["name"]) != "" {
				name += " (" + str(group["name"]) + ")"
			}
			m := map[string]any{"id": id, "displayName": name, "isDefault": id == chosen}
			if s := str(c["description"]); s != "" {
				m["description"] = s
			}
			reasoning := obj(c["reasoning"])
			levels := []string{}
			for _, e := range asList(reasoning["efforts"]) {
				levels = append(levels, str(obj(e)["id"]))
			}
			if len(levels) > 0 {
				m["supportedEffortLevels"] = levels
				m["defaultReasoningEffort"] = reasoning["defaultEffort"]
			}
			out = append(out, m)
		}
	}
	return out
}

// dshOptions reads a session's settings from dsh's projections: only those
// the projections carry.
func dshOptions(o Options, values map[string]any) Options {
	if sel, ok := values["modelSelection"]; ok {
		next := obj(obj(sel)["next"])
		if len(next) == 0 {
			next = obj(obj(sel)["lastUsed"])
		}
		if id := dshModel(next); id != "" {
			o.Model, o.Effort = id, str(next["reasoningEffort"])
		}
	}
	if p := str(obj(values["permissions"])["currentValue"]); p != "" {
		o.Permissions = p
	}
	if plan, ok := values["plan"]; ok {
		o.Mode = "default"
		if obj(plan)["active"] == true {
			o.Mode = "plan"
		}
	}
	if team, ok := values["agentTeam"]; ok {
		o.Team = "off"
		if obj(team)["enabled"] == true {
			o.Team = "on"
		}
	}
	return o
}

// dshGoal reads dsh's goal, nil when there is none.
func dshGoal(v any) *Goal {
	p := obj(v)
	g := obj(p["goal"])
	if str(g["objective"]) == "" {
		return nil
	}
	return &Goal{
		Objective:  str(g["objective"]),
		Status:     str(g["phase"]),
		Checks:     int(num(p["roundsStarted"])),
		LastReason: str(obj(g["blockedReason"])["message"]),
		Updated:    dshTime(p["updatedAt"]),
	}
}

// dshCheckpoints is where dsh keeps, for each session, what it would else
// read from the whole record. It never deletes one.
func dshCheckpoints(dataDir string) string {
	return filepath.Join(dataDir, "dsh", "storages", "session_projcache", "sessions")
}

// pruneDshCheckpoints drops those not written since before; dsh makes them
// again from the record.
func pruneDshCheckpoints(dataDir string, before time.Time) {
	dir := dshCheckpoints(dataDir)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.Mode().IsRegular() && info.ModTime().Before(before) {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
