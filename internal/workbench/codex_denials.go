package workbench

import (
	"encoding/json"
	"errors"
	"regexp"
	"strings"
)

// What Codex's auto-review denied can be allowed once by the user
// (thread/approveGuardianDeniedAction, the TUI's /approve). The server keeps
// Codex's own record of the denial and the page only names it, so nothing
// but what was denied can be allowed. It is dropped as the next turn starts.

// An action longer than this is not offered: the page would not show all of
// it (web/src/transcript/codex.ts has the same limit).
const deniedActionMax = 16 * 1024

var camelHump = regexp.MustCompile(`([a-z0-9])([A-Z])`)

func snake(s string) string {
	return strings.ToLower(camelHump.ReplaceAllString(s, "${1}_${2}"))
}

func snakeKeys(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[snake(k)] = snakeKeys(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = snakeKeys(e)
		}
		return out
	}
	return v
}

// deniedEvent is a denial as Codex takes it back: its core's form of the
// record, which the app server renames for its clients.
func deniedEvent(p map[string]any) map[string]any {
	review, action := obj(p["review"]), obj(p["action"])
	if str(review["status"]) != "denied" || str(p["reviewId"]) == "" || len(action) == 0 {
		return nil
	}
	if b, err := json.Marshal(action); err != nil || len(b) > deniedActionMax {
		return nil
	}
	action = snakeKeys(action).(map[string]any)
	for _, k := range []string{"type", "source", "protocol"} {
		if s := str(action[k]); s != "" {
			action[k] = snake(s)
		}
	}
	return map[string]any{
		"id": p["reviewId"], "target_item_id": p["targetItemId"], "turn_id": p["turnId"],
		"started_at_ms": p["startedAtMs"], "completed_at_ms": p["completedAtMs"],
		"status": "denied", "risk_level": review["riskLevel"], "user_authorization": review["userAuthorization"],
		"rationale": review["rationale"], "decision_source": p["decisionSource"], "action": action,
	}
}

// trackDenials keeps the denials of the latest turn (m.mu held).
func trackDenials(r *runtime, method string, p map[string]any) {
	switch method {
	case "turn/started":
		r.denied = nil
	case "item/autoApprovalReview/completed":
		if t := str(p["threadId"]); t != "" && t != r.session.NativeID {
			return
		}
		if e := deniedEvent(p); e != nil {
			if r.denied == nil {
				r.denied = map[string]map[string]any{}
			}
			r.denied[str(e["id"])] = e
		}
	}
}

// AllowDenied lets Codex do what its auto-review denied, once.
func (m *Manager) AllowDenied(id, review string) error {
	m.mu.Lock()
	r := m.find(id)
	if r == nil || r.denied[review] == nil {
		m.mu.Unlock()
		return errors.New("this can no longer be allowed: the session went on, or it was allowed already")
	}
	if r.session.ReadOnly || r.session.Archived {
		m.mu.Unlock()
		return errors.New("this session is read-only")
	}
	// Taken now, so that a second click does not allow it twice.
	event, thread := r.denied[review], r.session.NativeID
	delete(r.denied, review)
	id = r.session.ID
	m.mu.Unlock()
	_, err := m.readyEngine(id)
	if err == nil {
		_, err = m.rpc(id, "thread/approveGuardianDeniedAction", map[string]any{"threadId": thread, "event": event})
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if r.denied == nil {
			r.denied = map[string]map[string]any{}
		}
		r.denied[review] = event
		return err
	}
	m.emit(id, "review_allowed", map[string]any{"id": review, "running": r.turn})
	return nil
}
