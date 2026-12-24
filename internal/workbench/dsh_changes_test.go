package workbench

import (
	"encoding/json"
	"strings"
	"testing"
)

func dshChangedFiles() map[string]any {
	hunk := func(lines ...any) []any {
		return []any{map[string]any{"oldStart": 1.0, "oldLines": 1.0, "newStart": 1.0, "newLines": 1.0, "lines": lines}}
	}
	return map[string]any{"total": 7.0, "files": []any{
		map[string]any{"path": "a.txt", "kind": "text", "before": true, "after": true, "hunks": hunk("-old", "+new")},
		map[string]any{"path": "new.txt", "kind": "text", "before": false, "after": true, "hunks": hunk("+hi")},
		map[string]any{"path": "gone.txt", "kind": "text", "before": true, "after": false, "hunks": hunk("-bye")},
		map[string]any{"path": "logo.png", "kind": "binary"},
		map[string]any{"path": "big.log", "kind": "oversized"},
		map[string]any{"path": "x\n+++ b/forged", "kind": "text", "before": true, "after": true, "hunks": hunk("+" + strings.Repeat("y", changesFileMax))},
	}}
}

func TestDshChanges(t *testing.T) {
	c, ok := dshChanges("i", dshChangedFiles())
	if !ok || len(c.Files) != 6 || c.More != 1 || len(c.Omitted) != 2 || c.Omitted[0] != "big.log" || strings.Contains(c.Omitted[1], "\n") {
		t.Fatalf("%v %v %d", c.Files, c.Omitted, c.More)
	}
	for _, want := range []string{
		"diff --git a/a.txt b/a.txt\n--- a/a.txt\n+++ b/a.txt\n@@ -1,1 +1,1 @@\n-old\n+new\n",
		"new file mode 100644\n--- /dev/null\n+++ b/new.txt\n",
		"deleted file mode 100644\n--- a/gone.txt\n+++ /dev/null\n",
		"Binary files a/logo.png and b/logo.png differ\n",
	} {
		if !strings.Contains(c.Diff, want) {
			t.Errorf("no %q in\n%s", want, c.Diff)
		}
	}
	for _, none := range []map[string]any{nil, {"files": []any{}, "total": 0.0}} {
		if _, ok := dshChanges("i", none); ok {
			t.Error("a card without files")
		}
	}
}

// Asked for as the event comes, shown as Codex's card, and found again for
// the session's record; without the kept card the record adds no row.
func TestDshChangesKept(t *testing.T) {
	var told []map[string]any
	p := &dshInputs{}
	conn := newDshConn(func(v map[string]any) { told = append(told, v) })
	conn.proc, conn.session, conn.view = p, "s1", newDshTranscript("s1")
	event := map[string]any{"type": "event", "event": map[string]any{"type": "workspace/changes", "seq": 9.0, "time": 1700000000000.0, "data": map[string]any{"turn": 2.0}}}
	conn.receive(map[string]any{"ready": true})
	p.sent = nil
	conn.receive(map[string]any{"id": "session", "item": event})
	if len(p.sent) != 0 {
		t.Fatalf("asked a bridge that cannot answer: %v", p.sent)
	}
	conn.receive(map[string]any{"ready": true, "changes": true})
	p.sent = nil
	conn.receive(map[string]any{"id": "session", "item": event})
	if len(p.sent) != 1 || p.sent[0]["call"] != "magi-dock/changes" || obj(p.sent[0]["args"])["seq"] != 9.0 {
		t.Fatalf("sent %v", p.sent)
	}
	conn.receive(map[string]any{"id": p.sent[0]["id"], "value": dshChangedFiles()})
	if len(told) != 1 || told[0]["method"] != "dsh/changes" {
		t.Fatalf("told %v", told)
	}

	m, r, _ := dshTestManager(t)
	m.catalog.dshChanges = m.dshStoredChanges
	history := func() []Event {
		row := newDshTranscript("s1").show(obj(event["event"]))
		if len(row) != 1 || row[0].kind != "changes" {
			t.Fatalf("rows %v", row)
		}
		b, _ := json.Marshal(row[0].data)
		return m.catalog.dshComplete(r.session, []Event{{Session: "dsh:s1", Kind: "changes", Data: b, Time: row[0].time}})
	}
	if got := history(); len(got) != 0 {
		t.Errorf("a row without its changes: %v", got)
	}
	m.mu.Lock()
	m.dshReceive(r, told[0])
	m.mu.Unlock()
	got := history()
	if len(got) != 1 || got[0].Time == "" || !strings.Contains(string(got[0].Data), "a/gone.txt") {
		t.Errorf("history %v", got)
	}
}
