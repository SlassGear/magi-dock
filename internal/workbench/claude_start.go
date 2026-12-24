package workbench

import (
	"errors"
	"regexp"
	"strings"
)

// What a Claude engine is started with besides its session: the auto-compact
// window, which a running engine does not change, and the user's word to go
// on under the account signed in now.

const (
	claudeSwitchFlag  = "--allow-account-switch"
	claudeCompactFlag = "--autocompact"
)

var claudeCompactShape = regexp.MustCompile(`^[1-9]\d{5,6}$`)

// claudeStart sets what the next engine starts with (m.mu held). The word is
// good for one start.
func (m *Manager) claudeStart(r *runtime, run *agentRun) {
	if r.session.Agent != "claude" {
		return
	}
	if c := m.options(r.session.ID).Compact; claudeCompactShape.MatchString(c) && len(claudeTakes(run.Binary, claudeCompactFlag)) > 0 {
		run.Compact = c
	}
	run.SwitchAccount, r.switchAccount = r.switchAccount, false
	r.effective.Compact = run.Compact
	r.accountRefused = false
}

func (run agentRun) claudeArgs() []string {
	var args []string
	if run.Compact != "" {
		args = append(args, claudeCompactFlag, run.Compact)
	}
	if run.SwitchAccount {
		args = append(args, claudeSwitchFlag)
	}
	return args
}

// accountRefusal is whether Claude says the session belongs to another
// account: it then names the flag that lets the one signed in go on.
func accountRefusal(v map[string]any) bool {
	said := ""
	switch str(v["type"]) {
	case "stderr":
		said = str(v["text"])
	case "control_response":
		said = str(obj(v["response"])["error"])
	case "result":
		if v["is_error"] != true {
			return false
		}
		said = str(v["result"]) + strings.Join(strs(v["errors"]), "\n")
	}
	return strings.Contains(said, claudeSwitchFlag)
}

// noteAccountRefusal says so once per start, with what can be done on the
// page (m.mu held).
func (m *Manager) noteAccountRefusal(r *runtime, v map[string]any) {
	if r.session.Agent != "claude" || r.accountRefused || !accountRefusal(v) {
		return
	}
	r.accountRefused = true
	m.emit(r.session.ID, "account", map[string]any{"refused": true})
}

// ContinueAccount starts the session's engine under the account signed in
// now: only ever because the user said so, and for this start only.
func (m *Manager) ContinueAccount(id string) error {
	if err := m.Attach(id); err != nil {
		return err
	}
	run, err := m.cli("claude")
	if err != nil {
		return err
	}
	m.mu.Lock()
	r := m.find(id)
	switch {
	case r.session.Agent != "claude" || r.session.ReadOnly:
		err = errors.New("this session cannot be continued here")
	case r.turn || len(r.pending) > 0:
		err = errSessionBusy
	case len(claudeTakes(run.Binary, claudeSwitchFlag)) == 0:
		err = errors.New("this Claude Code cannot do that yet; update it, or fork the session")
	}
	running := r.proc != nil
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if running {
		// It refused and stayed.
		if err := m.Stop(id, true); err != nil {
			return err
		}
	}
	m.mu.Lock()
	if r = m.find(id); r != nil {
		r.switchAccount = true
	}
	m.mu.Unlock()
	if _, err := m.readyEngine(id); err != nil {
		m.mu.Lock()
		if r := m.find(id); r != nil {
			r.switchAccount = false
		}
		m.mu.Unlock()
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		m.emit(r.session.ID, "account", map[string]any{"refused": false})
	}
	return nil
}

// startupError is why an engine that is gone did not start (m.mu held).
func startupError(r *runtime) error {
	if r != nil && r.accountRefused {
		return errors.New("Claude did not continue this session under the account signed in now")
	}
	return errors.New("agent exited during startup")
}
