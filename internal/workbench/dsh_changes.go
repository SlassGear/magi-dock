package workbench

import (
	"encoding/json"
	"fmt"
	"strings"
)

// What a dsh turn changed. dsh's record only says that a turn changed files
// (workspace/changes); the diffs are gone with its process. So the bridge is
// asked for them at once (magi-dock/changes), and they are kept as a
// "changes" event, the card Codex's turns have, which the record's row is
// filled from later.

// dshChangesID names a turn's card. dsh counts again when something changed
// after its first count; that one replaces it.
func dshChangesID(session string, turn any) string {
	return fmt.Sprintf("dsh:%s:%.0f", session, num(turn))
}

// dshChanges puts dsh's comparisons together as one diff.
func dshChanges(id string, v map[string]any) (changes, bool) {
	c := changes{ID: id, Files: []string{}}
	for _, raw := range asList(v["files"]) {
		f := obj(raw)
		// A line end would forge lines of the diff.
		name := strings.NewReplacer("\n", "?", "\r", "?").Replace(str(f["path"]))
		if name == "" {
			continue
		}
		var b strings.Builder
		fmt.Fprintf(&b, "diff --git a/%s b/%s\n", name, name)
		if f["kind"] == "binary" {
			fmt.Fprintf(&b, "Binary files a/%s and b/%s differ\n", name, name)
			c.add(name, b.String(), true)
			continue
		}
		from, to := "a/"+name, "b/"+name
		if f["before"] == false {
			from = "/dev/null"
			b.WriteString("new file mode 100644\n")
		}
		if f["after"] == false {
			to = "/dev/null"
			b.WriteString("deleted file mode 100644\n")
		}
		hunks := asList(f["hunks"])
		if len(hunks) > 0 {
			fmt.Fprintf(&b, "--- %s\n+++ %s\n", from, to)
		}
		for _, raw := range hunks {
			h := obj(raw)
			fmt.Fprintf(&b, "@@ -%.0f,%.0f +%.0f,%.0f @@\n", num(h["oldStart"]), num(h["oldLines"]), num(h["newStart"]), num(h["newLines"]))
			for _, line := range strs(h["lines"]) {
				b.WriteString(line + "\n")
			}
		}
		c.add(name, b.String(), f["kind"] == "text")
	}
	c.More += max(0, int(num(v["total"]))-len(asList(v["files"])))
	return c, len(c.Files) > 0
}

// changed asks for what a turn changed (c.mu held).
func (c *dshConn) changed(e map[string]any) {
	if !c.changes {
		return
	}
	id := dshChangesID(c.session, obj(e["data"])["turn"])
	_ = c.call("magi-dock/changes", map[string]any{"sessionId": c.session, "seq": e["seq"]}, func(v any, err map[string]any) []map[string]any {
		card, ok := dshChanges(id, obj(v))
		if err != nil || !ok {
			return nil
		}
		return []map[string]any{{"method": "dsh/changes", "params": map[string]any{"changes": card}}}
	})
}

// dshStoredChanges is a turn's card as it was kept, nil once its event has
// been cleaned up (retention.go) or when no Magi Dock was there.
func (m *Manager) dshStoredChanges(session, id string) json.RawMessage {
	var raw string
	if m.store.db.QueryRow(`SELECT data FROM events WHERE session = ? AND kind = 'changes' AND json_extract(data, '$.id') = ? ORDER BY seq DESC LIMIT 1`, session, id).Scan(&raw) != nil {
		return nil
	}
	return json.RawMessage(raw)
}
