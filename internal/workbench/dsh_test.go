package workbench

import (
	"bufio"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
)

// testdata/dsh holds one session of dsh 0.3.0-rc.4 with a stand-in model:
// what went between dsh and Magi Dock (session.engine.jsonl), and what dsh
// recorded of it (session.record.jsonl, and its subagent's). Ids and paths
// are made up; what neither side reads is left out.
const dshTestSession = "session-00000000-0000-4000-8000-000000000002"

// dshReplay plays dsh's side of the recording: each request must be the one
// that came next, and is answered by what dsh sent until the one after it.
type dshReplay struct {
	t     *testing.T
	out   chan map[string]any
	mu    sync.Mutex
	steps []map[string]map[string]any
	at    int
}

func newDshReplay(t *testing.T, receive func(map[string]any)) *dshReplay {
	p := &dshReplay{t: t, out: make(chan map[string]any, 4096)}
	f, err := os.Open("testdata/dsh/session.engine.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	scan.Buffer(nil, 1<<22)
	for scan.Scan() {
		var step map[string]map[string]any
		if err := json.Unmarshal(scan.Bytes(), &step); err != nil {
			t.Fatal(err)
		}
		p.steps = append(p.steps, step)
	}
	go func() {
		for v := range p.out {
			receive(v)
		}
	}()
	p.play()
	return p
}

func (p *dshReplay) play() {
	for ; p.at < len(p.steps) && p.steps[p.at]["out"] != nil; p.at++ {
		p.out <- p.steps[p.at]["out"]
	}
}

func dshRequestKey(v map[string]any) string {
	return str(v["call"]) + str(v["open"]) + str(v["cancel"]) + " " + str(v["id"])
}

func (p *dshReplay) Input(v any) error {
	b, _ := json.Marshal(v)
	var in map[string]any
	_ = json.Unmarshal(b, &in)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.at >= len(p.steps) {
		p.t.Errorf("a request after the recording's end: %s", b)
		return nil
	}
	want := p.steps[p.at]["in"]
	if dshRequestKey(in) != dshRequestKey(want) {
		p.t.Errorf("request %s, recorded %v", b, want)
		return nil
	}
	// The user's answers, as dsh takes them.
	if in["call"] == "$events/result" && !reflect.DeepEqual(in["args"], want["args"]) {
		p.t.Errorf("answer %v, recorded %v", in["args"], want["args"])
	}
	p.at++
	p.play()
	return nil
}

func (p *dshReplay) Stop() error { return nil }

func dshEventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("timed out waiting for " + what)
		}
	}
}

// writeDshRecord stores a recorded session as dsh does: a zstd frame for
// every few lines.
func writeDshRecord(t *testing.T, home, id, lines string) string {
	t.Helper()
	dir := filepath.Join(home, "sessions", "--work-app--", id)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var out []byte
	all := strings.SplitAfter(lines, "\n")
	for len(all) > 0 {
		n := min(7, len(all))
		out = append(out, dshTestFrame(t, strings.Join(all[:n], ""))...)
		all = all[n:]
	}
	path := filepath.Join(dir, "session.v4.jsonl.zstd")
	if err := os.WriteFile(path, out, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func dshTestFrame(t *testing.T, s string) []byte {
	t.Helper()
	w, err := zstd.NewWriter(nil)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	return w.EncodeAll([]byte(s), nil)
}

func dshTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata/dsh", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func dshTestCatalog(t *testing.T) (*NativeCatalog, string) {
	t.Helper()
	home := t.TempDir()
	c := &NativeCatalog{}
	none := filepath.Join(home, "none")
	c.SetHomes(none, none, none, home)
	return c, home
}

type dshRow struct{ Key, Kind, Text string }

// dshRows folds events into the rows a page shows: streamed text joined, a
// dropped reply gone, a tool with its latest state.
func dshRows(t *testing.T, events []Event) []dshRow {
	t.Helper()
	var keys []string
	rows, steps := map[string]*dshRow{}, map[string]string{}
	row := func(key, kind string) *dshRow {
		if rows[key] == nil {
			rows[key] = &dshRow{Key: key, Kind: kind}
			keys = append(keys, key)
		}
		return rows[key]
	}
	for _, e := range events {
		var d map[string]any
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatal(err)
		}
		switch e.Kind {
		case "delta":
			row(str(d["item"]), str(d["channel"])).Text += str(d["text"])
		case "notice":
			if str(d["id"]) != "" {
				row(str(d["id"]), "notice").Text = str(d["text"])
			}
		case "native":
			u := obj(obj(d["params"])["update"])
			key, text := str(u["itemId"]), str(obj(u["content"])["text"])
			switch kind := str(u["sessionUpdate"]); kind {
			case "reply_dropped":
				for _, k := range asList(u["itemIds"]) {
					delete(rows, str(k))
				}
			case "user_message_chunk":
			case "agent_message", "agent_message_chunk":
				row(key, "text").Text = text
			case "agent_thought", "agent_thought_chunk":
				row(key, "thinking").Text = text
			case "tool_call", "tool_call_update":
				// A subagent's steps are lines under its call, wherever
				// they come.
				if call := str(u["parentToolCallId"]); call != "" {
					if text := " " + str(u["name"]); str(u["name"]) != "" && !strings.Contains(steps[call], text) {
						steps[call] += text
					}
					continue
				}
				r := row(str(u["toolCallId"]), "tool")
				if str(u["name"]) != "" {
					r.Text = str(u["name"])
				}
				if s := str(u["status"]); s != "" {
					r.Text = strings.SplitN(r.Text, " ", 2)[0] + " " + s
				}
			case "plan_proposal":
				row(key, kind).Text = str(u["text"])
			case "plan":
				b, _ := json.Marshal(u["entries"])
				row(key, kind).Text = string(b)
			}
		}
	}
	out := []dshRow{}
	for _, k := range keys {
		if r := rows[k]; r != nil {
			r.Text += steps[k]
			out = append(out, *r)
			delete(rows, k)
		}
	}
	return out
}

// The whole recorded session through the manager: replies, a reply dsh gave
// up and tried again, an approval, questions, a plan, steering, a subagent, a
// command in the background, stopping. What it showed is what history shows.
func TestDshSessionLiveIsItsHistory(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var replay *dshReplay
	m, err := NewManager(store, func(s Session, receive func(map[string]any), _ func(error)) (Process, error) {
		replay = newDshReplay(t, receive)
		return replay, nil
	}, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	cat, home := dshTestCatalog(t)
	m.catalog = cat
	s, err := m.CreateSession("dsh", t.TempDir(), "", "Say hello")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	id := "dsh:" + dshTestSession
	state := func(fn func(r *runtime) bool) bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		r := m.find(id)
		if r == nil {
			r = m.find(s.ID)
		}
		return r != nil && fn(r)
	}
	settled := func() {
		t.Helper()
		dshEventually(t, "the turn's end", func() bool {
			return state(func(r *runtime) bool {
				return !r.turn && r.session.Status == "idle" && r.session.ID == id
			}) && replayAtRest(replay)
		})
	}
	dshEventually(t, "the session", func() bool { return state(func(r *runtime) bool { return r.ready }) })
	dshEventually(t, "the engine to be ready", func() bool { return state(func(r *runtime) bool { return r.session.ID == id }) })
	send := func(text string) {
		t.Helper()
		if err := m.Send(id, text); err != nil {
			t.Fatal(text, err)
		}
	}
	waiting := func(attention string) (key string) {
		t.Helper()
		dshEventually(t, attention, func() bool {
			return state(func(r *runtime) bool {
				for key = range r.pending {
				}
				return key != "" && r.session.Attention == attention
			})
		})
		return key
	}
	send("Say hello")
	settled()
	send("DO:flaky END")
	settled()

	send("touch a file outside")
	key := waiting("approval")
	m.mu.Lock()
	d := describeRequest("dsh", obj(m.find(id).pending[key]))
	m.mu.Unlock()
	if d.tool != "Bash" || !strings.Contains(d.command, "touch /tmp/outside") {
		t.Errorf("the approval is described as %+v", d)
	}
	if err := m.ReplyDecision(id, key, "deny", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	settled()
	send("write")
	settled()
	send("edit")
	settled()
	for _, text := range []string{"a list", "a list dsh refuses", "a command that fails"} {
		send(text)
		settled()
	}

	send("ask")
	key = waiting("question")
	if err := m.ReplyDecision(id, key, "allow", "", nil, ""); err == nil {
		t.Error("questions were answered without answers")
	}
	if err := m.ReplyDecision(id, key, "allow", "", map[string]any{"color": map[string]any{"answers": []any{"Blue"}}}, ""); err != nil {
		t.Fatal(err)
	}
	settled()

	if err := m.SetOptions(id, Options{Mode: "plan"}); err != nil {
		t.Fatal(err)
	}
	dshEventually(t, "plan mode", func() bool { return state(func(r *runtime) bool { return r.effective.Mode == "plan" }) })
	dshEventually(t, "the settings", func() bool { return state(func(r *runtime) bool { return r.applied.Mode == "plan" }) })
	send("plan")
	key = waiting("plan")
	if err := m.ReplyDecision(id, key, "allow", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	settled()
	if o := m.options(id); o.Mode != "default" {
		t.Errorf("after an approved plan the next message would plan again: %+v", o)
	}

	send("DO:brief END")
	dshEventually(t, "the turn", func() bool { return state(func(r *runtime) bool { return r.dshTurn }) })
	if res, err := m.SteerWith(id, "And this too", nil); err != nil || !res.Steered {
		t.Fatal("not steered:", res, err)
	}
	settled()

	send("subagent")
	settled()
	send("background")
	dshEventually(t, "the command in the background", func() bool {
		return state(func(r *runtime) bool {
			for _, task := range tasksOf(r) {
				if task.Kind == "shell" && task.Status == "completed" && task.Source == "dsh" && task.Output {
					return true
				}
			}
			return false
		})
	})
	settled()
	send("DO:slow END")
	dshEventually(t, "the turn", func() bool { return state(func(r *runtime) bool { return r.dshTurn }) })
	if err := m.Interrupt(id); err != nil {
		t.Fatal(err)
	}
	settled()

	record := writeDshRecord(t, home, dshTestSession, dshTestdata(t, "session.record.jsonl"))
	child := dshTestdata(t, "subagent.record.jsonl")
	var header struct{ ID string }
	_ = json.Unmarshal([]byte(strings.SplitN(child, "\n", 2)[0]), &header)
	writeDshRecord(t, home, header.ID, child)
	session, ok := cat.Find(id)
	if !ok {
		t.Fatal("the recorded session is not listed")
	}
	if sub, ok := cat.Find("dsh:" + header.ID); !ok || sub.ParentID != id || !sub.ReadOnly || sub.Title != "Look around" {
		t.Errorf("the subagent is listed as %+v", sub)
	}
	page, err := cat.dshHistory(session, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	events, err := store.Events(id, 0, 5000)
	if err != nil {
		t.Fatal(err)
	}
	live, past := dshRows(t, events), dshRows(t, page.Events)
	if !reflect.DeepEqual(live, past) {
		for i := range max(len(live), len(past)) {
			var a, b dshRow
			if i < len(live) {
				a = live[i]
			}
			if i < len(past) {
				b = past[i]
			}
			if a != b {
				t.Errorf("row %d\nlive    %+v\nhistory %+v", i, a, b)
			}
		}
	}
	all := ""
	for _, r := range past {
		all += r.Kind + " " + r.Text + "\n"
	}
	for _, want := range []string{"tool Shell completed", "tool Shell failed", "tool AskUserQuestion completed", "plan_proposal # Plan", `plan [{"content":"First"`, "tool Task completed Shell", "tool todo_write failed", "notice Interrupted by user"} {
		if !strings.Contains(all, want) {
			t.Errorf("no row %q in\n%s", want, all)
		}
	}

	// A record cut off while dsh writes it: the rest comes with the next read.
	b, _ := os.ReadFile(record)
	cut := &NativeCatalog{}
	other := t.TempDir()
	cut.SetHomes(other, other, other, other)
	writeDshRecord(t, other, header.ID, child)
	path := writeDshRecord(t, other, dshTestSession, "")
	if err := os.WriteFile(path, b[:len(b)-5], 0o600); err != nil {
		t.Fatal(err)
	}
	part, err := cut.dshHistory(Session{Agent: "dsh", ID: id, NativeID: dshTestSession}, "", 200)
	if err != nil || len(part.Events) >= len(page.Events) {
		t.Fatalf("a cut record: %d of %d rows, %v", len(part.Events), len(page.Events), err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	if whole, err := cut.dshHistory(Session{Agent: "dsh", ID: id, NativeID: dshTestSession}, "", 200); err != nil || !reflect.DeepEqual(whole.Events, page.Events) {
		t.Fatalf("read on: %d of %d rows, %v", len(whole.Events), len(page.Events), err)
	}
}

func replayAtRest(p *dshReplay) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.out) == 0
}

type dshInputs struct{ sent []map[string]any }

func (p *dshInputs) Input(v any) error { p.sent = append(p.sent, v.(map[string]any)); return nil }
func (p *dshInputs) Stop() error       { return nil }

// A session that exists is loaded, not created (dsh would make another one),
// and one dsh cannot open says why.
func TestDshResume(t *testing.T) {
	open := func() (*dshConn, *dshInputs, *[]map[string]any) {
		told := &[]map[string]any{}
		p := &dshInputs{}
		c := newDshConn(func(v map[string]any) { *told = append(*told, v) })
		c.proc = p
		c.receive(map[string]any{"ready": true})
		if err := c.Input(dshRequest("session", "session/resume", map[string]any{"cwd": "/work/app", "sessionId": "s1"})); err != nil {
			t.Fatal(err)
		}
		return c, p, told
	}
	c, p, told := open()
	asked := p.sent[len(p.sent)-1]
	if asked["call"] != "commands/list" || obj(asked["args"])["agentId"] != "s1" {
		t.Fatalf("asked %v", asked)
	}
	c.receive(map[string]any{"id": asked["id"], "value": []any{}})
	var follows map[string]any
	for _, v := range p.sent {
		if v["call"] == "session/create" {
			t.Error("the session was created again")
		}
		if v["open"] == "session/follow" {
			follows = obj(obj(obj(v["args"])["request"])["address"])
		}
	}
	if follows["sessionId"] != "s1" {
		t.Errorf("follows %v", follows)
	}
	c.receive(map[string]any{"id": "session", "item": map[string]any{"type": "snapshot", "projections": map[string]any{"values": map[string]any{}}}})
	if len(*told) == 0 || str(obj((*told)[0]["result"])["sessionId"]) != "s1" {
		t.Errorf("told %v", *told)
	}

	c, p, told = open()
	c.receive(map[string]any{"id": p.sent[len(p.sent)-1]["id"], "error": map[string]any{"code": "session/not-found", "message": "no such session"}})
	if len(*told) != 1 || !strings.Contains(rpcErrorText((*told)[0]["error"]), "no such session") {
		t.Errorf("told %v", *told)
	}
}

func TestDshVersions(t *testing.T) {
	for version, want := range map[string][2]bool{
		"0.3.0-rc.4": {true, true}, "0.3.0-rc.12\n": {true, true}, "v0.3.2": {true, true},
		"0.3.0-rc.3": {true, false}, "0.2.1-rc.2": {true, false}, "0.4.0": {true, false}, "1.3.0": {true, false},
		"dsh": {false, false}, "": {false, false},
	} {
		if known, ok := dshVersion(version); known != want[0] || ok != want[1] {
			t.Errorf("%q: known %v, supported %v", version, known, ok)
		}
	}
}

func TestDshOverlayQuotesPaths(t *testing.T) {
	s := string(dshOverlay("/data/it's here/bridge.mjs", "/data/it's here/storages"))
	for _, want := range []string{"name: 'file:///data/it%27s%20here/bridge.mjs'", "root: '/data/it''s here/storages'", "webserver, disabled: true"} {
		if !strings.Contains(s, want) && !strings.Contains(s, strings.ReplaceAll(want, "%27", "''")) {
			t.Errorf("no %q in\n%s", want, s)
		}
	}
}

// Records of other formats say why they cannot be shown; a side chat's is
// not in the list.
func TestDshRecordsNotShown(t *testing.T) {
	c, home := dshTestCatalog(t)
	turn := `{"type":"turn/start","seq":1,"time":1700000000000,"data":{"turn":1}}
{"type":"user/message","seq":2,"time":1700000000000,"data":{"content":[{"type":"text","text":"Hello"}],"source":{"kind":"user"},"role":"user"}}
`
	header := func(id, version, more string) string {
		return `{"type":"session","version":` + version + `,"id":"` + id + `","createdAt":1700000000000,"cwd":"/work/app"` + more + "}\n"
	}
	writeDshRecord(t, home, "session-old", header("session-old", "3", "")+turn)
	writeDshRecord(t, home, "session-new", header("session-new", "9", "")+turn)
	writeDshRecord(t, home, "session-side", header("session-side", "4", `,"origin":"side","parentSession":"session-old"`)+turn)
	list, err := c.List()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range list {
		_, err := c.dshHistory(s, "", 50)
		if err == nil {
			t.Fatal(s.NativeID, "was read")
		}
		got[s.NativeID] = err.Error()
	}
	if len(got) != 2 || !strings.Contains(got["session-old"], "older dsh") || strings.Contains(got["session-new"], "older dsh") {
		t.Errorf("%v", got)
	}
}

func TestDeleteDshRecord(t *testing.T) {
	c, home := dshTestCatalog(t)
	path := writeDshRecord(t, home, dshTestSession, dshTestdata(t, "session.record.jsonl"))
	kept := writeDshRecord(t, home, "session-kept", dshTestdata(t, "subagent.record.jsonl"))
	for _, id := range []string{"..", "", "session-kept/../session-kept", "*"} {
		if err := c.deleteDshRecord(Session{Agent: "dsh", ID: "dsh:" + id, NativeID: id}); err == nil {
			t.Errorf("deleted %q", id)
		}
	}
	if err := c.deleteDshRecord(Session{Agent: "dsh", ID: "dsh:" + dshTestSession, NativeID: dshTestSession}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Dir(path)); !os.IsNotExist(err) {
		t.Error("the session's folder is still there")
	}
	if _, err := os.Stat(kept); err != nil {
		t.Error("another session was deleted:", err)
	}
}

func TestDshGoals(t *testing.T) {
	for args, want := range map[string]bool{"": true, "pause": true, "Resume": true, "clear": true, "edit ship it": true, "edit\nship it": true, "edit": true, "editorial": false, "clear the queue": false, "make it green": false} {
		if got := dshGoalControl(args); got != want {
			t.Errorf("/goal %s: control %v", args, got)
		}
	}
	if g := dshGoal(map[string]any{"goal": nil}); g != nil {
		t.Errorf("no goal reads as %+v", g)
	}
	g := dshGoal(map[string]any{"goal": map[string]any{"objective": "ship", "phase": "paused"}, "roundsStarted": 3.0})
	if g == nil || g.Objective != "ship" || g.Status != "paused" || g.Checks != 3 {
		t.Errorf("%+v", g)
	}
}

// A rule matches a request of dsh's only by what the request itself names.
func TestDshRequestsForRules(t *testing.T) {
	ask := func(tool string, args map[string]any) approvalRequest {
		return describeRequest("dsh", map[string]any{"method": "session/request_permission", "params": map[string]any{"cwd": "/work/app", "toolCall": map[string]any{
			"name": dshToolName(tool), "title": tool, "rawInput": args}}})
	}
	rules := []ApprovalRule{{ID: "edits", Kind: "tool", Tool: "Edit", Cwd: "/work/app"}}
	allowed := func(req approvalRequest) bool {
		_, ok := toolRule(rules, "dsh", "/work/app", req, nil)
		return ok
	}
	if !allowed(ask("edit", map[string]any{"file_path": "/work/app/a.txt"})) {
		t.Error("an edit the rule covers was not allowed")
	}
	for name, req := range map[string]approvalRequest{
		"outside":  ask("edit", map[string]any{"file_path": "/work/other/a.txt"}),
		"a host":   ask("edit", map[string]any{"file_path": "/work/app/a.txt", "host": "far"}),
		"a patch":  ask("apply_patch", map[string]any{"patch": "*** Update File: /work/other/a.txt"}),
		"no path":  ask("edit", map[string]any{}),
		"its .dsh": ask("edit", map[string]any{"file_path": "/work/app/.dsh/web.yml"}),
	} {
		if allowed(req) {
			t.Errorf("%s was allowed", name)
		}
	}
	if !allowed(ask("edit", map[string]any{"file_path": "a.txt"})) {
		t.Error("a file named from the session's folder was not allowed")
	}
	for name, args := range map[string]map[string]any{"up": {"file_path": "/work/app/link/../a.txt"}, "home": {"file_path": "~/a.txt"}} {
		if allowed(ask("edit", args)) {
			t.Errorf("%s was allowed", name)
		}
	}
	if req := ask("bash", map[string]any{"command": "ls", "workdir": "web"}); req.cwd != filepath.Join("/work/app", "web") || req.byHand {
		t.Errorf("a folder in the session's reads as %+v", req)
	}
	// On Windows too, where it is on the session's drive.
	if req := ask("bash", map[string]any{"command": "ls", "workdir": "/work/other"}); req.cwd != filepath.Clean("/work/other") {
		t.Errorf("a folder outside the session's reads as %+v", req)
	}
	// Kept in the log all the same.
	req := describeRequest("dsh", map[string]any{"method": "session/request_permission", "params": map[string]any{"toolCall": map[string]any{
		"name": "Shell", "title": "bash", "rawInput": map[string]any{"command": "ls"}}}})
	if req.kind != "tool" || req.command != "ls" || !forbidden(req, "/work/app", nil, true) {
		t.Errorf("a command in an unknown folder reads as %+v", req)
	}
}

// An approval says where dsh works at that moment, unless it is on another
// computer or a subagent's.
func TestDshApprovalFolder(t *testing.T) {
	var told []map[string]any
	c := newDshConn(func(v map[string]any) { told = append(told, v) })
	c.proc = &dshInputs{}
	c.session, c.view, c.init = "s1", newDshTranscript("s1"), "init"
	event := func(kind string, data map[string]any) {
		c.receive(map[string]any{"id": "session", "item": map[string]any{"type": "event", "event": map[string]any{"type": kind, "data": data}}})
	}
	n := 0
	folder := func(agent string) any {
		n++
		call := "call" + strconv.Itoa(n)
		event("tool/call", map[string]any{"callId": call, "name": "bash", "arguments": `{"command":"ls"}`})
		told = nil
		c.receive(map[string]any{"id": "events", "item": map[string]any{"type": "waterfall", "event": "approval/request", "eventId": call, "agentId": agent,
			"request": map[string]any{"toolName": "bash", "callId": call, "toolCallId": call}}})
		if len(told) != 1 {
			t.Fatalf("told %v", told)
		}
		return obj(told[0]["params"])["cwd"]
	}
	c.receive(map[string]any{"id": "session", "item": map[string]any{"type": "snapshot", "projections": map[string]any{"values": map[string]any{"workingDirectory": "/work/app", "workingDirectoryHost": nil}}}})
	if got := folder("s1"); got != "/work/app" {
		t.Errorf("folder %v", got)
	}
	if got := folder("child"); got != nil {
		t.Errorf("a subagent's folder %v", got)
	}
	event("workspace-root/change", map[string]any{"cwd": "/work/other"})
	if got := folder("s1"); got != "/work/other" {
		t.Errorf("folder after moving %v", got)
	}
	event("workspace-root/change", map[string]any{"cwd": "/work/other", "host": map[string]any{"id": "far", "cwd": "/srv"}})
	if got := folder("s1"); got != nil {
		t.Errorf("folder on another computer %v", got)
	}
}

func dshTestManager(t *testing.T) (*Manager, *runtime, *dshInputs) {
	t.Helper()
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	m, err := NewManager(store, nil, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	m.catalog, _ = dshTestCatalog(t)
	p := &dshInputs{}
	r := &runtime{session: Session{ID: "dsh:s1", NativeID: "s1", Agent: "dsh", Cwd: t.TempDir(), Status: "idle"}, pending: map[string]any{}, proc: p, ready: true}
	m.sessions["dsh:s1"] = r
	return m, r, p
}

// "Default" takes a setting back: dsh would keep the session as it was.
func TestDshSettingsGivenBack(t *testing.T) {
	m, r, _ := dshTestManager(t)
	m.probeMeta = func(string, string, bool) metadata {
		return metadata{Defaults: Options{Model: "p/m", Permissions: "read-only"}, Models: []any{map[string]any{"id": "p/m", "defaultReasoningEffort": "high"}}}
	}
	_ = m.store.setting("options:dsh:s1", Options{Model: "p/x", Effort: "low", Permissions: "danger-full-access", Mode: "plan"})
	cleared := func() (Options, error) {
		return m.dshCleared("dsh:s1", m.options("dsh:s1"), Options{})
	}
	if got, err := cleared(); err != nil || got != (Options{Model: "p/m", Effort: "high", Permissions: "read-only", Mode: "default"}) {
		t.Errorf("%+v %v", got, err)
	}
	_ = m.store.setting("options:dsh:s1", Options{})
	if got, err := cleared(); err != nil || got != (Options{}) {
		t.Errorf("a session never set was changed: %+v %v", got, err)
	}
	r.session.Agent = "codex"
	_ = m.store.setting("options:dsh:s1", Options{Permissions: ":danger-full-access"})
	if got, err := cleared(); err != nil || got != (Options{}) {
		t.Errorf("another agent's settings changed: %+v %v", got, err)
	}
}

// The user's own default effort goes before the model's, and defaults that
// cannot be read change nothing.
func TestDshOwnDefaults(t *testing.T) {
	m, _, _ := dshTestManager(t)
	own := metadata{Defaults: Options{Model: "p/m", Effort: "low", Permissions: "read-only"}, Models: []any{map[string]any{"id": "p/m", "defaultReasoningEffort": "high"}}}
	m.probeMeta = func(string, string, bool) metadata { return own }
	_ = m.store.setting("options:dsh:s1", Options{Model: "p/x"})
	if got, err := m.dshCleared("dsh:s1", m.options("dsh:s1"), Options{}); err != nil || got != (Options{Model: "p/m", Effort: "low"}) {
		t.Errorf("%+v %v", got, err)
	}

	m, _, _ = dshTestManager(t)
	m.probeMeta = func(string, string, bool) metadata { return metadata{Error: "no answer"} }
	set := Options{Permissions: "danger-full-access"}
	_ = m.store.setting("options:dsh:s1", set)
	if _, err := m.dshCleared("dsh:s1", set, Options{}); err == nil || m.options("dsh:s1") != set {
		t.Errorf("unknown defaults: %v", err)
	}
}

// A message dsh refuses after the turn it was sent into waits in the queue,
// and the turn that follows goes on.
func TestDshLateRefusedSteer(t *testing.T) {
	m, r, _ := dshTestManager(t)
	m.mu.Lock()
	defer m.mu.Unlock()
	r.turn, r.dshTurn = true, true
	r.agySteers = map[string]agySteer{"turn:late": {item: queued{ID: "q", Text: "and this"}, shown: "and this"}}
	m.dshTurnEnded(r, map[string]any{"reason": "completed"})
	r.turn, r.dshPrompt = true, "turn:next"
	m.dshReceive(r, map[string]any{"id": "turn:late", "error": map[string]any{"message": "too late"}})
	if len(r.queue) != 1 || r.queue[0].Text != "and this" || r.queuePaused {
		t.Errorf("queue %+v", r.queue)
	}
	m.dshReceive(r, map[string]any{"id": "turn:other", "error": map[string]any{"message": "no"}})
	if !r.turn {
		t.Error("another request's failure ended the turn")
	}
	m.dshReceive(r, map[string]any{"id": "turn:next", "error": map[string]any{"message": "no"}})
	if r.turn {
		t.Error("the turn dsh refused goes on")
	}
}

// After a turn the user stopped, the refused message waits for the user.
func TestDshRefusedSteerAfterStop(t *testing.T) {
	m, r, _ := dshTestManager(t)
	m.mu.Lock()
	defer m.mu.Unlock()
	r.turn, r.dshTurn = true, true
	r.agySteers = map[string]agySteer{"turn:late": {item: queued{ID: "q", Text: "and this"}, shown: "and this"}}
	m.dshTurnEnded(r, map[string]any{"reason": "aborted"})
	m.dshReceive(r, map[string]any{"id": "turn:late", "error": map[string]any{"message": "too late"}})
	if len(r.queue) != 1 || !r.queuePaused {
		t.Errorf("queue %+v, paused %v", r.queue, r.queuePaused)
	}
}

// A choice made while an earlier one still waits for dsh's defaults holds,
// also one that goes back, and a command changes only its own setting.
func TestDshLaterChoiceHolds(t *testing.T) {
	const full = "danger-full-access"
	later := map[string]struct {
		choose func(m *Manager) error
		want   Options
	}{
		"other": {func(m *Manager) error { return m.SetOptions("dsh:s1", Options{Permissions: "read-only"}) }, Options{Permissions: "read-only"}},
		"back":  {func(m *Manager) error { return m.SetOptions("dsh:s1", Options{Permissions: full}) }, Options{Permissions: full}},
		"page": {func(m *Manager) error {
			w := httptest.NewRecorder()
			(&Server{Manager: m}).api(w, httptest.NewRequest("PATCH", "/api/sessions/dsh:s1/options", strings.NewReader(`{"mode":"plan"}`)))
			if w.Code != 200 {
				return errors.New(w.Body.String())
			}
			return nil
		}, Options{Permissions: "workspace-write", Mode: "plan"}},
		"command": {func(m *Manager) error {
			_, err := m.RunCommand("dsh:s1", "model", "p/m")
			return err
		}, Options{Permissions: "workspace-write", Model: "p/m"}},
	}
	for name, c := range later {
		t.Run(name, func(t *testing.T) {
			m, r, _ := dshTestManager(t)
			r.proc, r.ready = nil, false
			asked, answer := make(chan bool, 9), make(chan bool)
			m.probeMeta = func(string, string, bool) metadata {
				asked <- true
				<-answer
				return metadata{Defaults: Options{Permissions: "workspace-write"}}
			}
			_ = m.store.setting("options:dsh:s1", Options{Permissions: full})
			first, second := make(chan error, 1), make(chan error, 1)
			go func() { first <- m.SetOptions("dsh:s1", Options{}) }()
			<-asked
			go func() { second <- c.choose(m) }()
			time.Sleep(50 * time.Millisecond)
			close(answer)
			for _, done := range []chan error{first, second} {
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			if got := m.options("dsh:s1"); got != c.want {
				t.Errorf("settings %+v", got)
			}
		})
	}
}

// An unfinished goal is replaced only if the user agreed to replace that one:
// the page may not know yet of a goal set in dsh itself.
func TestDshGoalNotShown(t *testing.T) {
	m, r, p := dshTestManager(t)
	r.goal = &Goal{Objective: "from dsh", Status: "paused"}
	for _, replaces := range []string{"", "an older one"} {
		if _, err := m.dshSetGoal("dsh:s1", "/goal new", replaces); err == nil || !strings.Contains(err.Error(), "from dsh") {
			t.Errorf("answered %v", err)
		}
	}
	if len(p.sent) != 0 || r.dshGoal {
		t.Errorf("sent %v", p.sent)
	}
}

// The turn dsh starts for the user's goal is the user's; one it starts while
// that goal is paused is its own.
func TestDshGoalTurn(t *testing.T) {
	for status, own := range map[string]bool{"active": false, "paused": true} {
		m, r, _ := dshTestManager(t)
		m.mu.Lock()
		// Set during a turn the user then stopped.
		r.turn, r.dshTurn, r.interrupted = true, true, true
		r.dshGoal, r.goal = true, &Goal{Objective: "ship", Status: status}
		m.dshReceive(r, map[string]any{"method": "dsh/turn", "params": map[string]any{"state": "ended", "reason": "aborted"}})
		m.dshReceive(r, map[string]any{"method": "dsh/turn", "params": map[string]any{"state": "started"}})
		if r.selfTurn != own || r.dshGoal {
			t.Errorf("%s: own turn %v", status, r.selfTurn)
		}
		m.mu.Unlock()
	}
}

// A side chat whose stream dsh ended goes on with the next question, which
// the end of the lost answer does not settle.
func TestDshSideStreamLost(t *testing.T) {
	var told []map[string]any
	c := newDshConn(func(v map[string]any) { told = append(told, v) })
	p := &dshInputs{}
	c.proc = p
	c.sides["side"] = &dshSide{view: newDshTranscript("side")}
	ask := func(id string) {
		if err := c.Input(dshRequest(id, "side/prompt", map[string]any{"sessionId": "side", "prompt": []any{}})); err != nil {
			t.Fatal(err)
		}
	}
	event := func(kind string) {
		c.receive(map[string]any{"id": "side:side", "item": map[string]any{"type": "event", "event": map[string]any{"type": kind, "data": map[string]any{}}}})
	}
	ask("a")
	event("turn/start")
	c.receive(map[string]any{"id": "side:side", "end": true})
	if len(told) != 1 || told[0]["id"] != "a" || told[0]["error"] == nil {
		t.Fatalf("told %v", told)
	}
	told = nil
	ask("b")
	if last := p.sent[len(p.sent)-2]; last["open"] != "session/follow" {
		t.Errorf("not followed again: %v", last)
	}
	event("turn/end")
	if len(told) != 0 {
		t.Errorf("settled by the lost answer's end: %v", told)
	}
	event("turn/start")
	event("turn/end")
	if len(told) != 1 || told[0]["id"] != "b" || told[0]["error"] != nil {
		t.Errorf("told %v", told)
	}
}

// Work whose end dsh does not say is not kept as running.
func TestDshWorkThatIsGone(t *testing.T) {
	m, r, _ := dshTestManager(t)
	m.mu.Lock()
	m.dshJobs(r, []any{map[string]any{"id": "j1", "status": "running", "label": "a build", "kind": "bash"}})
	if r.tasks["j1"].Status != "running" {
		t.Error("not running")
	}
	m.dshJobs(r, nil)
	if got := r.tasks["j1"].Status; got != "ended" {
		t.Errorf("a job no longer listed is %s", got)
	}
	m.mu.Unlock()

	told := []map[string]any{}
	c := newDshConn(func(v map[string]any) { told = append(told, v) })
	c.proc = &dshInputs{}
	c.children["child"] = newDshTranscript("child")
	c.receive(map[string]any{"id": "child:child", "end": true, "error": map[string]any{"message": "gone"}})
	if len(told) != 1 || told[0]["method"] != "dsh/child" || obj(told[0]["params"])["busy"] != false {
		t.Errorf("a subagent's lost stream told %v", told)
	}
	told = told[:0]
	o := &dshJobOutput{id: "1", total: 100}
	o.text.WriteString("so far")
	c.outputs["output:1"] = o
	c.receive(map[string]any{"id": "output:1", "end": true})
	if len(told) != 1 || str(obj(told[0]["result"])["text"]) != "so far" {
		t.Errorf("output told %v", told)
	}
}

// A record that cannot be read now is read with the next list.
func TestDshRecordReadLater(t *testing.T) {
	if os.Getuid() == 0 || os.PathSeparator == '\\' {
		t.Skip("needs a file its owner cannot read")
	}
	c, home := dshTestCatalog(t)
	path := writeDshRecord(t, home, dshTestSession, dshTestdata(t, "session.record.jsonl"))
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.dshRowsLocked()
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	c.dshRowsLocked()
	if len(c.dshRows) != 1 {
		t.Errorf("%d sessions", len(c.dshRows))
	}
}

func TestPruneDshCheckpoints(t *testing.T) {
	data := t.TempDir()
	dir := dshCheckpoints(data)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"old.json", "new.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-10 * 24 * time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "old.json"), past, past); err != nil {
		t.Fatal(err)
	}
	pruneDshCheckpoints(data, time.Now().Add(-eventRetention))
	left, _ := os.ReadDir(dir)
	if len(left) != 1 || left[0].Name() != "new.json" {
		t.Errorf("left %v", left)
	}
}
