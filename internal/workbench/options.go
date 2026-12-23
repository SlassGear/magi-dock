package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// mergeOptions overlays the user's overrides on the values the CLI reports;
// empty overrides keep the CLI value.
func mergeOptions(base, override Options) Options {
	if override.Model != "" {
		base.Model = override.Model
	}
	if override.Effort != "" {
		base.Effort = override.Effort
	}
	if override.Speed != "" {
		base.Speed = override.Speed
	}
	if override.Mode != "" {
		base.Mode = override.Mode
	}
	if override.Permissions != "" {
		base.Permissions = override.Permissions
	}
	return base
}

// codexProfile maps a Codex sandbox policy (camelCase over the app-server,
// kebab-case in rollout files) to the permission profile id the workbench
// offers.
func codexProfile(sandbox map[string]any) string {
	switch str(sandbox["type"]) {
	case "readOnly", "read-only":
		return ":read-only"
	case "workspaceWrite", "workspace-write":
		return ":workspace"
	case "dangerFullAccess", "danger-full-access":
		return ":danger-full-access"
	}
	return ""
}

// codexAutoReview is the workbench's permission choice for the Codex TUI's
// "Approve for me": the workspace sandbox, with approval requests reviewed
// by Codex's auto-review agent instead of the user.
const codexAutoReview = "auto-review"

// codexPermissions is the permission choice a sandbox and an approvals
// reviewer amount to.
func codexPermissions(sandbox map[string]any, reviewer string) string {
	profile := codexProfile(sandbox)
	if profile == ":workspace" && (reviewer == "auto_review" || reviewer == "guardian_subagent") {
		return codexAutoReview
	}
	return profile
}

// builtinDefaults are the settings new sessions start with when the user saved
// none: approvals in each CLI's automatic mode (Claude Code's auto mode,
// Codex's auto-review, Antigravity's auto mode).
func builtinDefaults(agent string) Options {
	if agent == "codex" {
		return Options{Permissions: codexAutoReview}
	}
	if agent == "dsh" {
		// DSH ACP exposes no workbench-style permission presets in M1.
		return Options{}
	}
	return Options{Permissions: "auto"}
}

// validateAgentOptions rejects settings an agent cannot apply. Writing an
// ignored value would make Options differ from what the agent has effective,
// leaving telemetry pending forever. DSH M1 has only model and effort.
func validateAgentOptions(agent string, o Options) error {
	if agent != "dsh" {
		return nil
	}
	var unsupported []string
	if o.Speed != "" {
		unsupported = append(unsupported, "speed")
	}
	if o.Mode != "" {
		unsupported = append(unsupported, "mode")
	}
	if o.Permissions != "" {
		unsupported = append(unsupported, "permissions")
	}
	if len(unsupported) > 0 {
		return fmt.Errorf("DSH only supports model and effort; unsupported options: %s", strings.Join(unsupported, ", "))
	}
	return nil
}

// supportedAgentOptions drops stale settings written before validation
// existed (or by an older build) when choosing defaults for a new session.
func supportedAgentOptions(agent string, o Options) Options {
	if agent == "dsh" {
		return Options{Model: o.Model, Effort: o.Effort}
	}
	return o
}

// newSessionDefaults are the built-in defaults with the user's saved ones on top.
func (m *Manager) newSessionDefaults(agent string) Options {
	var saved Options
	m.store.readSetting("defaults:"+agent, &saved)
	return supportedAgentOptions(agent, mergeOptions(builtinDefaults(agent), saved))
}

// codexTurnOptions reads the settings a Codex turn ran with from a rollout
// turn_context record.
func codexTurnOptions(p map[string]any) Options {
	o := Options{
		Model:       str(p["model"]),
		Effort:      str(p["effort"]),
		Speed:       str(p["service_tier"]),
		Mode:        str(obj(p["collaboration_mode"])["mode"]),
		Permissions: codexPermissions(obj(p["sandbox_policy"]), str(p["approvals_reviewer"])),
	}
	if o.Mode == "" {
		o.Mode = "default"
	}
	return o
}

// codexSettingsOptions reads the settings of a thread/settings/updated
// notification.
func codexSettingsOptions(ts map[string]any) Options {
	o := Options{
		Model:       str(ts["model"]),
		Effort:      str(ts["effort"]),
		Speed:       str(ts["serviceTier"]),
		Mode:        str(obj(ts["collaborationMode"])["mode"]),
		Permissions: codexPermissions(obj(ts["sandboxPolicy"]), str(ts["approvalsReviewer"])),
	}
	if o.Speed == "" {
		o.Speed = "default"
	}
	if o.Mode == "" {
		o.Mode = "default"
	}
	return o
}

// codexThreadOptions reads the effective settings from a thread/start or
// thread/resume result.
func codexThreadOptions(result map[string]any) Options {
	o := Options{
		Model:       str(result["model"]),
		Effort:      str(result["reasoningEffort"]),
		Speed:       str(result["serviceTier"]),
		Mode:        str(obj(result["collaborationMode"])["mode"]),
		Permissions: codexPermissions(obj(result["sandbox"]), str(result["approvalsReviewer"])),
	}
	if o.Speed == "" {
		o.Speed = "default"
	}
	if o.Mode == "" {
		o.Mode = "default"
	}
	return o
}

// codexDefaults resolves what a new Codex turn uses without overrides: the
// config for the directory, then the default model's own defaults. The
// workbench always starts threads with the workspace-write sandbox.
func codexDefaults(config map[string]any, models []any) Options {
	o := Options{
		Model:       str(config["model"]),
		Effort:      str(config["model_reasoning_effort"]),
		Speed:       str(config["service_tier"]),
		Mode:        "default",
		Permissions: ":workspace",
	}
	var chosen map[string]any
	for _, raw := range models {
		m := obj(raw)
		id := str(m["model"])
		if id == "" {
			id = str(m["id"])
		}
		if (o.Model != "" && id == o.Model) || (o.Model == "" && m["isDefault"] == true) {
			chosen = m
			if o.Model == "" {
				o.Model = id
			}
			break
		}
	}
	if o.Effort == "" && chosen != nil {
		o.Effort = str(chosen["defaultReasoningEffort"])
	}
	if o.Speed == "" {
		o.Speed = "default"
	}
	return o
}

// claudePermissionOptions splits a Claude permission mode into the
// workbench's Mode and Permissions settings.
func claudePermissionOptions(mode string) (string, string) {
	switch mode {
	case "plan":
		return "plan", "manual"
	case "", "default", "manual":
		return "default", "manual"
	}
	return "default", mode
}

// claudeRecordedMode is the last permission mode, other than plan, that
// Claude Code recorded in a session's record (its "permission-mode" lines),
// read from the record's end; empty when it has none there.
func claudeRecordedMode(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	const tail = 256 << 10
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	start := info.Size() - tail
	if start < 0 {
		start = 0
	}
	b := make([]byte, info.Size()-start)
	if _, err := f.ReadAt(b, start); err != nil && !errors.Is(err, io.EOF) {
		return ""
	}
	lines := bytes.Split(b, []byte("\n"))
	for i := len(lines) - 1; i >= 0; i-- {
		if !bytes.Contains(lines[i], []byte(`"permission-mode"`)) {
			continue
		}
		var v struct {
			Type           string `json:"type"`
			PermissionMode string `json:"permissionMode"`
		}
		// The first line read may be cut; a line that does not parse is
		// passed over.
		if json.Unmarshal(lines[i], &v) != nil || v.Type != "permission-mode" {
			continue
		}
		if v.PermissionMode != "" && v.PermissionMode != "plan" {
			return v.PermissionMode
		}
	}
	return ""
}

// claudePermissionMode is the permission mode applyOptions sends for the
// chosen settings; empty sends nothing.
func claudePermissionMode(o Options) string {
	if o.Mode == "plan" {
		return "plan"
	}
	if o.Permissions == "" && o.Mode == "default" {
		return "manual"
	}
	return o.Permissions
}

// claudeApplied is what a Claude session uses after applyOptions: a cleared
// model, effort or speed falls back to the CLI's own value (reported again
// later), a sent permission mode replaces mode and permissions, and the
// overrides win.
func claudeApplied(effective, previous, o Options) Options {
	if previous.Model != "" && o.Model == "" {
		effective.Model = ""
	}
	if previous.Effort != "" && o.Effort == "" {
		effective.Effort = ""
	}
	if previous.Speed != "" && o.Speed == "" {
		effective.Speed = ""
	}
	if p := claudePermissionMode(o); p != "" {
		effective.Mode, effective.Permissions = claudePermissionOptions(p)
	}
	return mergeOptions(effective, o)
}

// claudeInitOptions reads the model, permission mode and fast mode from a
// Claude system init message.
func claudeInitOptions(o Options, v map[string]any) Options {
	if model := str(v["model"]); model != "" {
		o.Model = model
	}
	if mode := str(v["permissionMode"]); mode != "" {
		o.Mode, o.Permissions = claudePermissionOptions(mode)
	}
	switch str(v["fast_mode_state"]) {
	case "off":
		o.Speed = "standard"
	case "on", "cooldown":
		o.Speed = "fast"
	}
	return o
}

// claudeSettingsDefaults reads the effective defaults from Claude's settings
// layers (user, project, local; later wins). Only these keys are decoded.
func claudeSettingsDefaults(home, cwd string) Options {
	var model, effort, mode string
	fast := false
	for _, path := range []string{
		filepath.Join(home, "settings.json"),
		filepath.Join(cwd, ".claude", "settings.json"),
		filepath.Join(cwd, ".claude", "settings.local.json"),
	} {
		b, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var v struct {
			Model       *string `json:"model"`
			EffortLevel *string `json:"effortLevel"`
			FastMode    *bool   `json:"fastMode"`
			Permissions struct {
				DefaultMode *string `json:"defaultMode"`
			} `json:"permissions"`
		}
		if json.Unmarshal(b, &v) != nil {
			continue
		}
		if v.Model != nil {
			model = *v.Model
		}
		if v.EffortLevel != nil {
			effort = *v.EffortLevel
		}
		if v.FastMode != nil {
			fast = *v.FastMode
		}
		if v.Permissions.DefaultMode != nil {
			mode = *v.Permissions.DefaultMode
		}
	}
	o := Options{Model: model, Effort: effort, Speed: "standard"}
	if o.Model == "" {
		o.Model = "default"
	}
	if fast {
		o.Speed = "fast"
	}
	o.Mode, o.Permissions = claudePermissionOptions(mode)
	return o
}
