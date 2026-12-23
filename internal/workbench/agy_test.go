package workbench

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeAgyProc struct {
	mu      sync.Mutex
	inputs  []map[string]any
	onInput func(map[string]any)
	stopped bool
}

func (p *fakeAgyProc) Input(v any) error {
	b, _ := json.Marshal(v)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	p.mu.Lock()
	p.inputs = append(p.inputs, m)
	fn := p.onInput
	p.mu.Unlock()
	if fn != nil {
		go fn(m)
	}
	return nil
}

func (p *fakeAgyProc) Stop() error {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	return nil
}

func TestAgyEngineLifecycleApprovalAndQueue(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var proc *fakeAgyProc
	var onMsg func(map[string]any)
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		onMsg = msg
		proc = &fakeAgyProc{
			onInput: func(in map[string]any) {
				method := str(in["method"])
				id := in["id"]
				switch method {
				case "initialize":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					msg(map[string]any{
						"jsonrpc": "2.0",
						"id":      id,
						"result": map[string]any{
							"sessionId": "conv-123",
							"modes":     map[string]any{"currentModeId": "default"},
							"configOptions": []any{
								map[string]any{"id": "model", "category": "model", "currentValue": "gemini-4-neon"},
								map[string]any{"id": "thought_level", "category": "thought_level", "currentValue": "high"},
								map[string]any{"id": "mode", "category": "mode", "currentValue": "default"},
							},
						},
					})
				case "session/set_mode", "session/set_config_option":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				case "session/prompt":
					// Stream thought, tool call, permission request, wait for approval, then finish.
					msg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "conv-123",
							"update": map[string]any{
								"sessionUpdate": "agent_thought_chunk",
								"content":       map[string]any{"type": "text", "text": "Checking files"},
							},
						},
					})
					msg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "conv-123",
							"update": map[string]any{
								"sessionUpdate": "tool_call",
								"toolCallId":    "tc-1",
								"name":          "run_command",
								"kind":          "execute",
								"status":        "in_progress",
								"args":          map[string]any{"CommandLine": "ls"},
							},
						},
					})
					msg(map[string]any{
						"jsonrpc": "2.0",
						"id":      "perm-1",
						"method":  "session/request_permission",
						"params": map[string]any{
							"sessionId": "conv-123",
							"toolCall":  map[string]any{"toolCallId": "tc-1", "title": "ls", "kind": "execute"},
							"options": []any{
								map[string]any{"optionId": "allow_once", "kind": "allow_once", "name": "Allow once"},
								map[string]any{"optionId": "allow_always", "kind": "allow_always", "name": "Always allow"},
								map[string]any{"optionId": "reject_once", "kind": "reject_once", "name": "Reject"},
							},
						},
					})
				}
			},
		}
		return proc, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	s, err := m.CreateSession("agy", dir, "", "hello agy")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(s.ID, "hello agy"); err != nil {
		t.Fatal(err)
	}

	// Wait for native ID migration & permission request.
	deadline := time.Now().Add(3 * time.Second)
	var liveID string
	for time.Now().Before(deadline) {
		m.mu.Lock()
		r := m.find(s.ID)
		if r != nil && r.session.NativeID == "conv-123" && len(r.pending) == 1 {
			liveID = r.session.ID
			m.mu.Unlock()
			break
		}
		m.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if liveID != "agy:conv-123" {
		t.Fatalf("expected migrated session agy:conv-123 with pending approval, got %q", liveID)
	}

	// Mid-turn steer for agy should queue instead of failing.
	steerRes, err := m.Steer(liveID, "follow up")
	if err != nil {
		t.Fatalf("Steer: %v", err)
	}
	if !steerRes.Queued {
		t.Fatalf("expected agy steer to queue, got %+v", steerRes)
	}

	// Approve permission request.
	if err := m.ReplyDecision(liveID, "perm-1", "allowAlways", "", nil, ""); err != nil {
		t.Fatalf("ReplyDecision: %v", err)
	}
	proc.mu.Lock()
	var permReply map[string]any
	var turnID string
	for _, in := range proc.inputs {
		if str(in["id"]) == "perm-1" {
			permReply = in
		}
		if str(in["method"]) == "session/prompt" {
			turnID = str(in["id"])
		}
	}
	proc.mu.Unlock()
	if got := str(obj(obj(permReply["result"])["outcome"])["optionId"]); got != "allow_always" {
		t.Fatalf("expected allow_always optionId, got %+v", permReply)
	}

	// Finish turn via prompt response and verify idle transition + reply capture.
	onMsg(map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": "conv-123",
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "All done."},
			},
		},
	})
	onMsg(map[string]any{
		"jsonrpc": "2.0",
		"id":      turnID,
		"result":  map[string]any{"stopReason": "end_turn"},
	})

	// Interrupt should send session/cancel notification.
	if err := m.Interrupt(liveID); err != nil {
		t.Fatalf("Interrupt: %v", err)
	}
	proc.mu.Lock()
	sawCancel := false
	for _, in := range proc.inputs {
		if str(in["method"]) == "session/cancel" && str(obj(in["params"])["sessionId"]) == "conv-123" {
			sawCancel = true
		}
	}
	proc.mu.Unlock()
	if !sawCancel {
		t.Fatalf("expected session/cancel notification to be sent")
	}
}

func TestAgySideChatForkAndCleanup(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	var cleaned []string
	var cleanMu sync.Mutex
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		return &fakeAgyProc{
			onInput: func(in map[string]any) {
				id := in["id"]
				switch str(in["method"]) {
				case "initialize":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
				case "session/resume":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": s.NativeID}})
				case "session/fork":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "fork-999"}})
				case "session/prompt":
					msg(map[string]any{
						"jsonrpc": "2.0",
						"method":  "session/update",
						"params": map[string]any{
							"sessionId": "fork-999",
							"update": map[string]any{
								"sessionUpdate": "agent_message_chunk",
								"content":       map[string]any{"type": "text", "text": "Side answer"},
							},
						},
					})
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				case "session/close":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
				}
			},
		}, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	m.agyClean = func(ids []string) error {
		cleanMu.Lock()
		cleaned = append(cleaned, ids...)
		cleanMu.Unlock()
		return nil
	}

	parent := Session{ID: "agy:main-1", Agent: "agy", NativeID: "main-1", Cwd: dir, Status: "sleeping"}
	m.sessions[parent.ID] = &runtime{session: parent, pending: map[string]any{}, previews: map[string]*Preview{}, last: time.Now()}

	sc, err := m.OpenSide(parent.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.SendSide(sc.ID, "quick question", "req-1"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := m.Side(sc.ID)
		if cur.Status == "idle" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if err := m.CloseSide(sc.ID, true); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		cur, _ := m.Side(sc.ID)
		if cur.Status == "closed" {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	cleanMu.Lock()
	got := append([]string{}, cleaned...)
	cleanMu.Unlock()
	if len(got) != 1 || got[0] != "fork-999" {
		t.Fatalf("expected agyClean([fork-999]), got %v", got)
	}
	m.mu.Lock()
	recorded := m.find(parent.ID).closedForks["fork-999"]
	m.mu.Unlock()
	if !recorded {
		t.Fatal("expected fork-999 to be recorded in parent runtime.closedForks")
	}
}

func TestAgyNativeCatalogTranscriptAndDelete(t *testing.T) {
	home := t.TempDir()
	proj := t.TempDir()

	dbPath := filepath.Join(home, "conversation_summaries.db")
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`CREATE TABLE conversation_summaries (
		conversation_id text PRIMARY KEY,
		title text NOT NULL DEFAULT "",
		preview text NOT NULL DEFAULT "",
		step_count integer NOT NULL DEFAULT 0,
		last_modified_time datetime NOT NULL,
		workspace_uris text NOT NULL,
		status text NOT NULL DEFAULT "",
		agent_name text NOT NULL DEFAULT "",
		parent_conversation_id text NOT NULL DEFAULT ""
	)`)
	if err != nil {
		t.Fatal(err)
	}
	wsJSON, _ := json.Marshal([]string{"file://" + filepath.ToSlash(proj)})
	_, err = db.Exec(`INSERT INTO conversation_summaries VALUES
		('c-parent','Parent Chat','','4','2026-12-07 10:05:35+00:00',?,'','',''),
		('c-child','','','2','2026-12-07 10:06:00+00:00',?,'','research','c-parent')`,
		string(wsJSON), string(wsJSON))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	// Write transcript.jsonl for fallback history, usage scan and external status.
	logDir := filepath.Join(home, "brain", "c-parent", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lines := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-07T10:00:00Z","content":"<USER_REQUEST>\nFix bug\n</USER_REQUEST>\n<ADDITIONAL_METADATA>meta</ADDITIONAL_METADATA>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-07T10:00:01Z","model":"gemini-4-neon-high","input_tokens":1000,"cache_read_tokens":500,"output_tokens":120,"thinking":"Inspecting","content":"Working on it","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-07T10:00:02Z","content":"PASS"}`,
		`{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-07T10:00:03Z","model":"gemini-4-neon-high","input_tokens":1200,"cache_read_tokens":600,"output_tokens":80,"content":"Fixed."}`,
	}
	transcript := filepath.Join(logDir, "transcript.jsonl")
	if err := os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cat := NewNativeCatalog()
	cat.SetHomes(filepath.Join(home, "no-claude"), filepath.Join(home, "no-codex"), home, filepath.Join(home, "no-dsh"))
	list, err := cat.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("expected 2 agy sessions (parent + subagent), got %d: %+v", len(list), list)
	}
	var parent, child Session
	for _, s := range list {
		if s.NativeID == "c-parent" {
			parent = s
		}
		if s.NativeID == "c-child" {
			child = s
		}
	}
	if parent.Title != "Parent Chat" || child.ParentID != "agy:c-parent" || child.Source != "subagent" || !child.ReadOnly {
		t.Fatalf("unexpected sessions: parent=%+v child=%+v", parent, child)
	}

	// Fallback transcript history.
	events, err := readAgyTranscriptHistory(transcript, parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) < 5 {
		t.Fatalf("expected >=5 converted events, got %d", len(events))
	}
	if !strings.Contains(string(events[0].Data), `"Fix bug"`) || strings.Contains(string(events[0].Data), "ADDITIONAL_METADATA") {
		t.Fatalf("expected stripped USER_REQUEST, got %s", events[0].Data)
	}

	// Usage scan.
	u := &usageScan{}
	f, err := os.Open(transcript)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := u.scan(f, "agy"); err != nil {
		t.Fatal(err)
	}
	if u.t.Effective.Model != "gemini-4-neon" || u.t.Effective.Effort != "high" {
		t.Fatalf("expected gemini-4-neon/high, got %+v", u.t.Effective)
	}
	if u.t.Total["output_tokens"] != float64(200) || u.t.Context["used"] != float64(1800) {
		t.Fatalf("unexpected agy usage totals=%+v ctx=%+v", u.t.Total, u.t.Context)
	}

	// External activity state should settle to not running after final PLANNER_RESPONSE without tool calls.
	var st activityState
	for _, l := range lines {
		st.apply("agy", []byte(l))
	}
	if st.running || !st.decided {
		t.Fatalf("expected settled idle external state, got %+v", st)
	}

	// Native delete delegates to agyClean and forgets session.
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	m, err := NewManager(store, nil, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	m.catalog = cat
	var deleted []string
	m.agyClean = func(ids []string) error {
		deleted = append(deleted, ids...)
		return nil
	}
	if err := m.Archive("agy:c-parent"); err == nil {
		t.Fatal("expected Archive to fail for agy")
	}
	if err := m.Delete("agy:c-parent"); err != nil {
		t.Fatalf("Delete agy: %v", err)
	}
	if len(deleted) != 1 || deleted[0] != "c-parent" {
		t.Fatalf("expected deleted=[c-parent], got %v", deleted)
	}
}

func TestParseAgyModelsAndLogin(t *testing.T) {
	raw := "\r⠋ Fetching available models...\rgemini-4-neon-high             Gemini 4 Neon (High)\n" +
		"gemini-4-neon-low              Gemini 4 Neon (Low)\n" +
		"gemini-4-neon-xhigh            Gemini 4 Neon (XHigh)\n" +
		"claude-opus-5-5-medium         Claude Opus 5.5 (Medium)\n" +
		"claude-opus-5-5-high           Claude Opus 5.5 (High)\n"
	models := parseAgyModels(raw)
	if len(models) != 2 {
		t.Fatalf("expected 2 grouped models, got %d: %+v", len(models), models)
	}
	first := obj(models[0])
	if str(first["id"]) != "gemini-4-neon" || str(first["displayName"]) != "Gemini 4 Neon" {
		t.Fatalf("unexpected first model: %+v", first)
	}
	efforts, _ := first["supportedEffortLevels"].([]string)
	if strings.Join(efforts, ",") != "low,high,xhigh" {
		t.Fatalf("expected ordered efforts low,high,xhigh, got %v", efforts)
	}
	if str(first["defaultReasoningEffort"]) != "high" {
		t.Fatalf("expected the first line's effort as default, got %+v", first)
	}
	if _, ok := obj(models[1])["defaultReasoningEffort"]; ok {
		t.Fatalf("only the default model carries a default effort: %+v", models[1])
	}
	if got := agyDefaultEffort(models, "claude-opus-5-5"); got != "high" {
		t.Fatalf("agy keeps the default effort on another model, got %q", got)
	}
	noHigh := parseAgyModels("gemini-4-neon-high  Gemini 4 Neon (High)\nclaude-x-low  Claude X (Low)\ngemini-pro-orchestrator  Orchestrator\n")
	if got := agyDefaultEffort(noHigh, "claude-x"); got != "" {
		t.Fatalf("unsupported default effort should stay empty, got %q", got)
	}
	if got := agyDefaultEffort(noHigh, "gemini-pro-orchestrator"); got != "" {
		t.Fatalf("a model without efforts has no default effort, got %q", got)
	}

	if !versionLooksRight("agy", "1.5.25") || versionLooksRight("agy", "not-a-version") {
		t.Fatal("unexpected versionLooksRight for agy")
	}

	args, err := loginArgs("agy", "")
	if err != nil || strings.Join(args, " ") != "acp --login --disable-telemetry" {
		t.Fatalf("unexpected agy loginArgs: %v %v", args, err)
	}
	flow := &loginFlow{state: loginState{State: "starting"}}
	flow.read("agy", "Open this link in a browser to log in with Google:\n\n  https://accounts.google.com/o/oauth2/auth?client_id=123\n\nThen paste the authorization code, or the full URL of the page you land on, and press Enter:\n")
	if flow.state.State != "waiting" || !flow.state.NeedsCode || !strings.Contains(flow.state.URL, "accounts.google.com") {
		t.Fatalf("unexpected agy loginFlow state: %+v", flow.state)
	}
}

func TestAgyBackgroundArgsAndRun(t *testing.T) {
	posixOnly(t)
	args, err := agyBackgroundArgs("--check status", "/root/assistants", Options{Model: "gemini-4-neon", Effort: "high"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"--print=--check status", "--output-format", "json", "--mode", "accept-edits", "--sandbox", "--add-dir", "/root/assistants", "--model", "gemini-4-neon", "--effort", "high"}
	if len(args) != len(want) {
		t.Fatalf("args len=%d want=%d: %v", len(args), len(want), args)
	}
	for i := range want {
		if args[i] != want[i] {
			t.Fatalf("arg[%d]=%q want %q (all=%v)", i, args[i], want[i], args)
		}
	}
	if _, err := agyBackgroundArgs(strings.Repeat("a", agyMaxPromptArg+1), "/root", Options{}); err == nil {
		t.Fatal("expected error for oversized agy background prompt")
	}

	m, _ := fixture(t)
	dir := t.TempDir()
	argsFile := filepath.Join(dir, "argv.txt")
	fakeAgy := script(t, filepath.Join(dir, "agy"), `
for a in "$@"; do printf '%s\n' "$a" >> `+argsFile+`; done
printf '{"conversation_id":"bg-conv-1","response":"Updated notes\\nSummary: updated notes"}\n'
`)
	m.agents.Agy = AgentSetup{Path: fakeAgy}
	_ = m.store.setting("assistants", assistantsSetting{Root: dir})
	var cleaned []string
	m.agyClean = func(ids []string) error {
		cleaned = append(cleaned, ids...)
		return nil
	}
	a := Assistant{Dir: "main", Agent: "agy", Path: dir}
	out, err := m.backgroundAgent(a, "Summarize today")
	if err != nil {
		t.Fatalf("backgroundAgent: %v", err)
	}
	if !strings.Contains(out.Text, "Summary: updated notes") {
		t.Fatalf("unexpected background output: %q", out.Text)
	}
	if len(cleaned) != 1 || cleaned[0] != "bg-conv-1" {
		t.Fatalf("expected agyClean([bg-conv-1]), got %v", cleaned)
	}
	rawArgs, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	gotLines := strings.Split(strings.TrimSpace(string(rawArgs)), "\n")
	if len(gotLines) < 8 || gotLines[0] != "--print=Summarize today" || gotLines[1] != "--output-format" || gotLines[2] != "json" {
		t.Fatalf("unexpected argv passed to agy: %q", gotLines)
	}
}

func TestAgyTurnTokenUsageAccumulatesAndPersists(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	turnNum := 0
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		return &fakeAgyProc{
			onInput: func(in map[string]any) {
				method := str(in["method"])
				id := in["id"]
				switch method {
				case "initialize":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
				case "session/new":
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-usage"}})
				case "session/prompt":
					turnNum++
					switch turnNum {
					case 1:
						msg(map[string]any{
							"jsonrpc": "2.0",
							"id":      id,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage": map[string]any{
									"inputTokens":       float64(1000),
									"outputTokens":      float64(250),
									"cachedReadTokens":  float64(400),
									"cachedWriteTokens": float64(50),
									"thoughtTokens":     float64(80),
									"totalTokens":       float64(1780),
								},
							},
						})
					case 2:
						msg(map[string]any{
							"jsonrpc": "2.0",
							"id":      id,
							"result": map[string]any{
								"stopReason": "end_turn",
								"usage": map[string]any{
									"inputTokens":      float64(600),
									"outputTokens":     float64(150),
									"cachedReadTokens": float64(900),
									"totalTokens":      float64(1650),
								},
							},
						})
					case 3:
						// Failed turn with no usage should not wipe saved totals.
						msg(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": -1, "message": "boom"}})
					}
				}
			},
		}, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}

	s, err := m.CreateSession("agy", t.TempDir(), "", "t1")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(s.ID, "first"); err != nil {
		t.Fatal(err)
	}
	sid := "agy:conv-usage"
	waitIdle := func() {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			m.mu.Lock()
			r := m.find(sid)
			done := r != nil && !r.turn && r.session.Status == "idle"
			m.mu.Unlock()
			if done {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatal("timed out waiting for turn idle")
	}
	waitIdle()
	if err := m.Send(sid, "second"); err != nil {
		t.Fatal(err)
	}
	waitIdle()

	tel := m.Telemetry(sid)
	if tel.Total["input_tokens"] != float64(1600) || tel.Total["output_tokens"] != float64(400) || tel.Total["cache_read_input_tokens"] != float64(1300) || tel.Total["cache_creation_input_tokens"] != float64(50) {
		t.Fatalf("unexpected accumulated Total: %+v", tel.Total)
	}
	if tel.Last["input_tokens"] != float64(600) || tel.Last["output_tokens"] != float64(150) || tel.Last["cache_read_input_tokens"] != float64(900) {
		t.Fatalf("unexpected Last usage: %+v", tel.Last)
	}

	// Failed 3rd turn with no usage must preserve totals, even after sleeping.
	if err := m.Send(sid, "third"); err != nil {
		t.Fatal(err)
	}
	waitIdle()
	if err := m.Stop(sid, false); err != nil {
		t.Fatal(err)
	}
	sleeping := m.Telemetry(sid)
	if sleeping.Total["input_tokens"] != float64(1600) || sleeping.Total["output_tokens"] != float64(400) || sleeping.Total["cache_read_input_tokens"] != float64(1300) {
		t.Fatalf("sleeping telemetry lost totals: %+v", sleeping.Total)
	}
}

func TestAgyExternalTailDoesNotResendToolCalls(t *testing.T) {
	home := t.TempDir()
	logDir := filepath.Join(home, "brain", "ext-1", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(logDir, "transcript.jsonl")
	lines := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-07T10:00:00Z","content":"Run tests"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-07T10:00:01Z","content":"Running","tool_calls":[{"name":"run_command","args":{"CommandLine":"go test"}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","status":"DONE","created_at":"2026-12-07T10:00:02Z","content":"PASS"}`,
	}
	if err := os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Session{ID: "agy:ext-1", Agent: "agy", NativeID: "ext-1"}
	events, err := readAgyTranscriptHistory(transcript, s)
	if err != nil {
		t.Fatal(err)
	}
	// Verify tool_call and tool_call_update produce distinct keys.
	seenKeys := map[string]bool{}
	for _, e := range events {
		k := eventKey(e)
		if k == "" || seenKeys[k] {
			t.Fatalf("duplicate or empty eventKey %q in %s", k, e.Data)
		}
		seenKeys[k] = true
	}
	// Also verify fallback keys without historyIndex distinguish tool_call vs tool_call_update.
	k1 := eventKey(Event{Data: json.RawMessage(`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call","toolCallId":"tc-1"}}}`)})
	k2 := eventKey(Event{Data: json.RawMessage(`{"method":"session/update","params":{"update":{"sessionUpdate":"tool_call_update","toolCallId":"tc-1"}}}`)})
	if k1 == k2 {
		t.Fatalf("tool_call and tool_call_update collided on key %q", k1)
	}

	tail := &externalTail{sent: map[string]uint64{}}
	first, _ := tail.fresh(events)
	if len(first) != len(events) {
		t.Fatalf("first poll sent %d want %d", len(first), len(events))
	}
	second, _ := tail.fresh(events)
	if len(second) != 0 {
		t.Fatalf("second poll re-sent %d duplicate events: %+v", len(second), second)
	}
	// Appending a new planner response should send only the new event.
	lines = append(lines, `{"step_index":3,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-07T10:00:03Z","content":"All green"}`)
	if err := os.WriteFile(transcript, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	nextEvents, err := readAgyTranscriptHistory(transcript, s)
	if err != nil {
		t.Fatal(err)
	}
	third, _ := tail.fresh(nextEvents)
	if len(third) != 1 || !strings.Contains(string(third[0].Data), `"All green"`) {
		t.Fatalf("third poll sent %d events, want only new reply: %+v", len(third), third)
	}
}

func TestAgyHistoryCachesPaginationSkipsCloseAndPrefersTranscriptWhenActive(t *testing.T) {
	posixOnly(t)
	home := t.TempDir()
	logDir := filepath.Join(home, "brain", "h-1", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(logDir, "transcript.jsonl")
	if err := os.WriteFile(transcript, []byte(
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-07T10:00:00Z","content":"From transcript"}`+"\n"+
			`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-07T10:00:01Z","content":"Transcript reply"}`+"\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	methodsFile := filepath.Join(home, "methods.log")
	fakeACP := script(t, filepath.Join(home, "agy"), `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  method=$(printf '%s' "$line" | sed -n 's/.*"method":"\([^"]*\)".*/\1/p')
  printf '%s\n' "$method" >> `+methodsFile+`
  case "$method" in
    initialize)
      printf '{"jsonrpc":"2.0","id":"%s","result":{"protocolVersion":1}}\n' "$id"
      ;;
    session/load)
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"h-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Q1"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"h-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"A1"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"h-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Q2"}}}}\n'
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"h-1","update":{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"A2"}}}}\n'
      printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id"
      ;;
    session/close)
      printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id"
      ;;
  esac
done
`)

	cat := NewNativeCatalog()
	cat.SetHomes(filepath.Join(home, "no-claude"), filepath.Join(home, "no-codex"), home, filepath.Join(home, "no-dsh"))
	spawns := 0
	cat.startAgy = func(name string) (*agyClient, error) {
		spawns++
		return startAgyClientWith(agentRun{Binary: fakeACP}, name)
	}
	s := Session{ID: "agy:h-1", Agent: "agy", NativeID: "h-1", Cwd: home, Updated: "2026-12-07T10:00:01Z"}

	// Own engine with a turn actively running: reads transcript.jsonl directly with 0 ACP spawns.
	activePage, err := cat.HistoryWithState(s, "", 10, true, true)
	if err != nil {
		t.Fatalf("running own history: %v", err)
	}
	if spawns != 0 || len(activePage.Events) != 2 || !strings.Contains(string(activePage.Events[0].Data), `"From transcript"`) {
		t.Fatalf("running own history spawns=%d page=%+v", spawns, activePage)
	}

	// Hold presence/<id>.lock just as a live agy acp process does.
	presenceDir := filepath.Join(home, "presence")
	if err := os.MkdirAll(presenceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	lockFile, err := os.Create(filepath.Join(presenceDir, "h-1.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lockFile.Close()
	release := holdLock(lockFile)
	defer release()

	// Own engine but IDLE (turn ended / page reopen): even though our own process
	// holds the presence lock, history uses ACP session/load (no session/close)
	// and caches for pagination so reconcile sees full ACP fidelity.
	p1, err := cat.HistoryWithState(s, "", 2, true, false)
	if err != nil {
		t.Fatalf("own idle page 1: %v", err)
	}
	if spawns != 1 || len(p1.Events) != 2 || !p1.HasMore || p1.Before == "" || !strings.Contains(string(p1.Events[0].Data), `"Q2"`) {
		t.Fatalf("unexpected own idle page 1: spawns=%d page=%+v", spawns, p1)
	}
	p2, err := cat.HistoryWithState(s, p1.Before, 2, true, false)
	if err != nil {
		t.Fatalf("own idle page 2: %v", err)
	}
	if spawns != 1 || len(p2.Events) != 2 || p2.HasMore {
		t.Fatalf("expected cached page 2 without extra spawn: spawns=%d page=%+v", spawns, p2)
	}
	// Repeat page 1 while unchanged also uses cache.
	if _, err := cat.HistoryWithState(s, "", 2, true, false); err != nil || spawns != 1 {
		t.Fatalf("expected cached repeat page 1: spawns=%d err=%v", spawns, err)
	}
	rawMethods, err := os.ReadFile(methodsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(rawMethods), "session/close") {
		t.Fatalf("history must not send session/close; got methods:\n%s", rawMethods)
	}

	// Externally held session (own=false, presence/<id>.lock held): skips ACP and reads transcript directly.
	cat.mu.Lock()
	cat.agyHistoryCache = nil
	cat.mu.Unlock()
	extPage, err := cat.History(s, "", 10)
	if err != nil || spawns != 1 || len(extPage.Events) != 2 || !strings.Contains(string(extPage.Events[0].Data), `"From transcript"`) {
		t.Fatalf("externally held session spawned ACP or failed: spawns=%d err=%v page=%+v", spawns, err, extPage)
	}
}

func TestAgyDeltaSegmentItemIDs(t *testing.T) {
	m, _ := fixture(t)
	s, err := m.Create("agy", t.TempDir(), "seg")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[s.ID]
	gen := r.generation
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "init", "result": map[string]any{"protocolVersion": 1}})
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "session", "result": map[string]any{"sessionId": "seg-1"}})
	sid := "agy:seg-1"

	upd := func(u map[string]any) {
		m.receive(sid, gen, map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params":  map[string]any{"sessionId": "seg-1", "update": u},
		})
	}
	// Thinking (2 chunks) -> Reply -> Thinking -> Tool -> Thinking.
	upd(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "t1a"}})
	upd(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "t1b"}})
	upd(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "r1"}})
	upd(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "t2"}})
	upd(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "tc-1", "name": "read_file", "status": "in_progress"})
	upd(map[string]any{"sessionUpdate": "agent_thought_chunk", "content": map[string]any{"type": "text", "text": "t3"}})
	// The turn these updates belong to (started without a tracked prompt).
	m.mu.Lock()
	m.find(sid).turn = true
	m.mu.Unlock()
	m.receive(sid, gen, map[string]any{"jsonrpc": "2.0", "id": "turn:1", "result": map[string]any{"stopReason": "end_turn"}})

	rows, err := m.store.db.Query(`SELECT data FROM events WHERE session=? AND kind='delta' ORDER BY seq`, sid)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	type dRow struct {
		Item    string `json:"item"`
		Channel string `json:"channel"`
		Text    string `json:"text"`
	}
	var got []dRow
	for rows.Next() {
		var raw string
		_ = rows.Scan(&raw)
		var d dRow
		_ = json.Unmarshal([]byte(raw), &d)
		got = append(got, d)
	}
	want := []dRow{
		{Item: "delta:agy:1", Channel: "thinking", Text: "t1at1b"},
		{Item: "delta:agy:2", Channel: "text", Text: "r1"},
		{Item: "delta:agy:3", Channel: "thinking", Text: "t2"},
		{Item: "delta:agy:4", Channel: "thinking", Text: "t3"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("delta[%d]=%+v want %+v", i, got[i], want[i])
		}
	}
}

func TestAgyIgnoresForeignSessionMessages(t *testing.T) {
	m, p := fixture(t)
	s, err := m.Create("agy", t.TempDir(), "Main Title")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[s.ID]
	gen := r.generation
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "init", "result": map[string]any{"protocolVersion": 1}})
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "session", "result": map[string]any{"sessionId": "main-1"}})
	sid := "agy:main-1"
	m.mu.Lock()
	r.closedForks = map[string]bool{"fork-closed": true}
	m.mu.Unlock()

	// Late title update and text delta from a closed side-chat fork.
	m.receive(sid, gen, map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": "fork-closed",
			"update":    map[string]any{"sessionUpdate": "session_info_update", "title": "Side Chat Title"},
		},
	})
	m.receive(sid, gen, map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": "fork-closed",
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "late fork text"},
			},
		},
	})
	// Late permission request from a closed fork must be auto-cancelled, not queued on main.
	m.receive(sid, gen, map[string]any{
		"jsonrpc": "2.0",
		"id":      "fork-perm-9",
		"method":  "session/request_permission",
		"params": map[string]any{
			"sessionId": "fork-closed",
			"toolCall":  map[string]any{"toolCallId": "tc-x", "kind": "execute"},
		},
	})

	m.mu.Lock()
	m.flushDelta(r)
	title := r.session.Title
	pendingCount := len(r.pending)
	status := r.session.Status
	m.mu.Unlock()
	if title != "Main Title" {
		t.Fatalf("closed-fork session_info_update overwrote main title: %q", title)
	}
	if pendingCount != 0 || status != "idle" {
		t.Fatalf("closed-fork permission polluted main session: pending=%d status=%s", pendingCount, status)
	}
	var deltaCount int
	_ = m.store.db.QueryRow(`SELECT count(*) FROM events WHERE session=? AND kind='delta'`, sid).Scan(&deltaCount)
	if deltaCount != 0 {
		t.Fatalf("closed-fork delta leaked into main session: count=%d", deltaCount)
	}
	p.mu.Lock()
	cancelled := false
	for _, msg := range p.in {
		if str(msg["id"]) == "fork-perm-9" && str(obj(obj(msg["result"])["outcome"])["outcome"]) == "cancelled" {
			cancelled = true
		}
	}
	p.mu.Unlock()
	if !cancelled {
		t.Fatalf("expected auto-cancel reply for closed-fork permission request, got %+v", p.in)
	}

	// Subagent permission request (not in closedForks) must NOT be cancelled and
	// must reach the approval card normally.
	m.receive(sid, gen, map[string]any{
		"jsonrpc": "2.0",
		"id":      "sub-perm-1",
		"method":  "session/request_permission",
		"params": map[string]any{
			"sessionId": "subagent-7",
			"toolCall":  map[string]any{"toolCallId": "tc-sub", "kind": "execute"},
			"options":   []any{map[string]any{"optionId": "allow_once", "kind": "allow_once"}},
		},
	})
	m.mu.Lock()
	_, subPending := r.pending["sub-perm-1"]
	subStatus := r.session.Status
	m.mu.Unlock()
	if !subPending || subStatus != "waiting" {
		t.Fatalf("subagent permission should reach approval card: pending=%v status=%s", subPending, subStatus)
	}
}

func TestAgyPostTurnWakeupPermissionReturnsToIdle(t *testing.T) {
	m, _ := fixture(t)
	s, err := m.Create("agy", t.TempDir(), "Wake")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[s.ID]
	gen := r.generation
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "init", "result": map[string]any{"protocolVersion": 1}})
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "session", "result": map[string]any{"sessionId": "wake-1"}})
	sid := "agy:wake-1"

	// Turn 1 ends -> idle (r.turn == false).
	m.mu.Lock()
	r.turn = true
	r.reply = "main answer"
	m.mu.Unlock()
	m.receive(sid, gen, map[string]any{"jsonrpc": "2.0", "id": "turn:1", "result": map[string]any{"stopReason": "end_turn"}})

	// Post-turn background wakeup arrives with a reply, a tool call, and two permission prompts.
	m.receive(sid, gen, map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": "wake-1",
			"update": map[string]any{
				"sessionUpdate": "agent_message_chunk",
				"content":       map[string]any{"type": "text", "text": "Background job done"},
			},
		},
	})
	m.receive(sid, gen, map[string]any{
		"jsonrpc": "2.0",
		"method":  "session/update",
		"params": map[string]any{
			"sessionId": "wake-1",
			"update": map[string]any{
				"sessionUpdate": "tool_call",
				"toolCallId":    "bg-tc-1",
				"name":          "run_command",
				"status":        "in_progress",
			},
		},
	})
	for _, permID := range []string{"wake-perm-1", "wake-perm-2"} {
		m.receive(sid, gen, map[string]any{
			"jsonrpc": "2.0",
			"id":      permID,
			"method":  "session/request_permission",
			"params": map[string]any{
				"sessionId": "wake-1",
				"toolCall":  map[string]any{"toolCallId": "bg-tc-1", "kind": "execute"},
				"options":   []any{map[string]any{"optionId": "allow_once", "kind": "allow_once"}},
			},
		})
	}
	if r.session.Status != "waiting" {
		t.Fatalf("expected waiting status for post-turn approvals, got %q", r.session.Status)
	}
	if err := m.Reply(sid, "wake-perm-1", true, nil); err != nil {
		t.Fatal(err)
	}
	if r.session.Status != "waiting" {
		t.Fatalf("expected waiting while second approval still pending, got %q", r.session.Status)
	}
	if err := m.Reply(sid, "wake-perm-2", true, nil); err != nil {
		t.Fatal(err)
	}
	if r.session.Status != "idle" {
		t.Fatalf("expected idle after post-turn approvals resolved (not stranded in running), got %q", r.session.Status)
	}
	if r.reply != "" {
		t.Fatalf("post-turn chunk polluted r.reply: %q", r.reply)
	}
}

func TestAgyMetadataDefaultsEffortAndBorrowsCommands(t *testing.T) {
	posixOnly(t)
	m, _ := fixture(t)
	dir := t.TempDir()
	fakeAgy := script(t, filepath.Join(dir, "agy"), `
case "$1" in
  models) printf 'gemini-4-neon-high  Gemini 4 Neon (High)\ngemini-4-neon-low  Gemini 4 Neon (Low)\n' ;;
  usage) printf '{}\n' ;;
  *) printf 'agy 1.5.25\n' ;;
esac
`)
	m.agents.Agy = AgentSetup{Path: fakeAgy}
	other, fresh := filepath.Join(dir, "other"), filepath.Join(dir, "fresh")
	if err := os.Mkdir(fresh, 0o755); err != nil {
		t.Fatal(err)
	}
	cmds := []any{map[string]any{"name": "goal", "description": "Run until the goal is done"}}
	if err := m.store.cacheSet(m.agyCommandsKey(other), cmds); err != nil {
		t.Fatal(err)
	}
	if err := m.store.cacheSet(m.agyCommandsKey(""), cmds); err != nil {
		t.Fatal(err)
	}
	meta := m.readMetadata("agy", fresh, true, false)
	if meta.Defaults.Model != "gemini-4-neon" || meta.Defaults.Effort != "high" {
		t.Fatalf("defaults = %+v, want gemini-4-neon at high (error %q, models %v)", meta.Defaults, meta.Error, meta.Models)
	}
	cat := buildCatalog("agy", meta)
	found := false
	for _, c := range cat.Commands {
		found = found || (c.Name == "goal" && c.Source == "native")
	}
	if !found {
		t.Fatalf("a project agy has not run in should borrow /goal: %+v", cat.Commands)
	}
}

func TestRemoveAgyBrainsOnlyRemovesNamedConversations(t *testing.T) {
	home := t.TempDir()
	for _, id := range []string{"c-1", "c-2"} {
		logs := filepath.Join(home, "brain", id, ".system_generated", "logs")
		if err := os.MkdirAll(logs, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(logs, "transcript.jsonl"), []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	removeAgyBrains(home, []string{"c-1", "..", "", "../brain", "c-2/.system_generated"})
	if _, err := os.Stat(filepath.Join(home, "brain", "c-1")); !os.IsNotExist(err) {
		t.Fatalf("brain/c-1 should be removed, stat err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "brain", "c-2", ".system_generated", "logs", "transcript.jsonl")); err != nil {
		t.Fatalf("brain/c-2 must stay: %v", err)
	}
}

func TestAgyReviewRunsCodeReviewSkill(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var proc *fakeAgyProc
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		proc = &fakeAgyProc{onInput: func(in map[string]any) {
			id := in["id"]
			switch str(in["method"]) {
			case "initialize":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-r", "modes": map[string]any{"currentModeId": "default"}}})
			case "session/set_mode", "session/set_config_option":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			}
		}}
		return proc, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateSession("agy", dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	res, err := m.RunCommand(s.ID, "review", "focus on error paths")
	if err != nil || !res.Sent {
		t.Fatalf("RunCommand review: %+v %v", res, err)
	}
	deadline := time.Now().Add(3 * time.Second)
	text := ""
	for time.Now().Before(deadline) && text == "" {
		proc.mu.Lock()
		for _, in := range proc.inputs {
			if str(in["method"]) == "session/prompt" {
				for _, b := range asList(obj(in["params"])["prompt"]) {
					text += str(obj(b)["text"])
				}
			}
		}
		proc.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	if text != "/code-review focus on error paths" {
		t.Fatalf("agy /review sent %q", text)
	}
}

func TestAgyGoalFollowsCommandAndDoneMarker(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var (
		mu      sync.Mutex
		prompts []string
	)
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		return &fakeAgyProc{onInput: func(in map[string]any) {
			id := in["id"]
			switch str(in["method"]) {
			case "initialize":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-g", "modes": map[string]any{"currentModeId": "default"}}})
			case "session/set_mode", "session/set_config_option":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				text := str(obj(asList(obj(in["params"])["prompt"])[0])["text"])
				mu.Lock()
				prompts = append(prompts, text)
				mu.Unlock()
				reply := "Working on it."
				if strings.Contains(text, "finish") {
					reply = "Created a.txt. <!-- GOAL_COMPLETE\n -->"
				}
				go func() {
					msg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "conv-g", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": reply}}}})
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn", "usage": map[string]any{"inputTokens": 100.0, "outputTokens": 20.0}}})
				}()
			}
		}}, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateSession("agy", dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	goalAfterTurn := func(text string) (string, *Goal) {
		t.Helper()
		if err := m.Send(s.ID, text); err != nil {
			t.Fatalf("Send %q: %v", text, err)
		}
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			m.mu.Lock()
			r := m.find("agy:conv-g")
			done := r != nil && !r.turn && r.session.Status == "idle"
			var g *Goal
			if r != nil && r.goal != nil {
				c := *r.goal
				g = &c
			}
			m.mu.Unlock()
			if done {
				return "agy:conv-g", g
			}
		}
		t.Fatalf("turn for %q did not end", text)
		return "", nil
	}
	id, g := goalAfterTurn("/goal make a.txt")
	if g == nil || g.Objective != "make a.txt" || g.Status != "active" || g.TokensUsed != 120 {
		t.Fatalf("goal after a turn without the marker: %+v", g)
	}
	_, g = goalAfterTurn("please finish")
	if g == nil || g.Status != "met" || g.TokensUsed != 240 {
		t.Fatalf("goal after the done marker: %+v", g)
	}
	var saved *Goal
	m.store.readSetting("goal:"+id, &saved)
	if saved == nil || saved.Status != "met" {
		t.Fatalf("saved goal: %+v", saved)
	}
	if err := m.Send(id, "/goal clear"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	cleared := m.find(id).goal == nil
	m.mu.Unlock()
	mu.Lock()
	sent := strings.Join(prompts, "|")
	mu.Unlock()
	if !cleared || sent != "/goal make a.txt|please finish" {
		t.Fatalf("/goal clear must clear locally and send nothing: cleared=%v prompts=%q", cleared, sent)
	}
	if obj, ok := agyGoalCommand("/goals x"); ok {
		t.Fatalf("/goals is not /goal: %q", obj)
	}
}

func TestAgyQuestionsArriveAsElicitation(t *testing.T) {
	caps := obj(obj(agyInitializeRequest()["params"])["clientCapabilities"])
	if _, ok := obj(caps["elicitation"])["form"]; !ok {
		t.Fatalf("form elicitation must be advertised: %+v", caps)
	}
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var proc *fakeAgyProc
	ask := map[string]any{"jsonrpc": "2.0", "id": "7", "method": "elicitation/create", "params": map[string]any{
		"sessionId": "conv-q", "mode": "form", "message": "The agent has a question.",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{
			"q1":       map[string]any{"type": "string", "oneOf": []any{map[string]any{"const": "1", "title": "Red"}}},
			"q1_other": map[string]any{"type": "string", "title": "Other"},
			"q2":       map[string]any{"type": "string", "oneOf": []any{map[string]any{"const": "1", "title": "Small"}}},
			"q2_other": map[string]any{"type": "string", "title": "Other"},
		}},
	}}
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		proc = &fakeAgyProc{onInput: func(in map[string]any) {
			id := in["id"]
			switch str(in["method"]) {
			case "initialize":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-q", "modes": map[string]any{"currentModeId": "default"}}})
			case "session/set_mode", "session/set_config_option":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				go msg(ask)
			}
		}}
		return proc, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateSession("agy", dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(s.ID, "ask me"); err != nil {
		t.Fatal(err)
	}
	id := "agy:conv-q"
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		r := m.find(id)
		got := r != nil && len(r.pending) == 1
		kind := ""
		if got {
			kind = attentionOf(r)
		}
		m.mu.Unlock()
		if got {
			if kind != "question" {
				t.Fatalf("attention = %q, want question", kind)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("elicitation never became pending")
		}
	}
	// A question left open would reach agy as "User Skipped": refused, and
	// the request still waits.
	if err := m.ReplyDecision(id, "7", "allow", "", map[string]any{"q1": "1", "q2_other": "  "}, ""); err == nil {
		t.Fatal("an accept with q2 unanswered must be refused")
	}
	m.mu.Lock()
	waiting := len(m.find(id).pending)
	m.mu.Unlock()
	if waiting != 1 {
		t.Fatalf("pending after a refused reply: %d", waiting)
	}
	if err := m.ReplyDecision(id, "7", "allow", "", map[string]any{"q1": "1", "q2_other": "Medium"}, ""); err != nil {
		t.Fatalf("ReplyDecision: %v", err)
	}
	proc.mu.Lock()
	defer proc.mu.Unlock()
	var reply map[string]any
	for _, in := range proc.inputs {
		if str(in["id"]) == "7" {
			reply = in
		}
	}
	res := obj(reply["result"])
	if str(reply["jsonrpc"]) != "2.0" || str(res["action"]) != "accept" || str(obj(res["content"])["q1"]) != "1" {
		t.Fatalf("elicitation reply: %+v", reply)
	}
}

func TestAgyPlanWithAutoAllowsCommandsButAsksForEdits(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	perm := func(id, kind string) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": map[string]any{
			"sessionId": "conv-p",
			"toolCall":  map[string]any{"toolCallId": "tc-" + id, "kind": kind, "title": kind, "rawInput": map[string]any{"CommandLine": "ls -la", "Path": "/w/" + id + ".go"}},
			"options":   []any{map[string]any{"kind": "allow_once", "optionId": "allow"}, map[string]any{"kind": "reject_once", "optionId": "deny"}},
		}}
	}
	var proc *fakeAgyProc
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		proc = &fakeAgyProc{onInput: func(in map[string]any) {
			id := in["id"]
			switch str(in["method"]) {
			case "initialize":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-p", "modes": map[string]any{"currentModeId": "plan"}}})
			case "session/set_mode", "session/set_config_option":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				go func() {
					msg(perm("p1", "execute"))
					msg(perm("p2", "edit"))
				}()
			}
		}}
		return proc, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateSession("agy", dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetOptions(s.ID, Options{Mode: "plan", Permissions: "auto"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send(s.ID, "plan it"); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		r := m.find("agy:conv-p")
		asked := false
		if r != nil {
			_, asked = r.pending["p2"]
		}
		m.mu.Unlock()
		if asked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the edit request should wait for the user")
		}
	}
	m.mu.Lock()
	_, commandAsked := m.find("agy:conv-p").pending["p1"]
	m.mu.Unlock()
	proc.mu.Lock()
	allowed := ""
	for _, in := range proc.inputs {
		if str(in["id"]) == "p1" {
			allowed = str(obj(obj(in["result"])["outcome"])["optionId"])
		}
	}
	proc.mu.Unlock()
	if commandAsked || allowed != "allow" {
		t.Fatalf("plan+auto should allow the command itself: asked=%v reply=%q", commandAsked, allowed)
	}
	// The user approves the edit and denies another: only the approval is
	// kept, next to what Plan with Auto allowed
	// (docs/architecture.md#standing-approvals).
	if err := m.ReplyDecision("agy:conv-p", "p2", "allowAlways", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	r := m.find("agy:conv-p")
	m.mu.Unlock()
	m.receive(r.session.ID, r.generation, perm("p3", "edit"))
	if err := m.ReplyDecision("agy:conv-p", "p3", "deny", "", nil, ""); err != nil {
		t.Fatal(err)
	}
	log, err := m.ApprovalLogSince(1)
	if err != nil {
		t.Fatal(err)
	}
	// The session's folder as stored: resolved (/private/var on macOS, long
	// names on Windows), not the temporary folder as given.
	cwd := r.session.Cwd
	want := []ApprovalLog{
		{Session: "agy:conv-p", Agent: "agy", Rule: AgyPlanAutoRule, Kind: "tool", Tool: "Bash", Detail: "ls -la", Cwd: cwd},
		{Session: "agy:conv-p", Agent: "agy", Kind: "tool", Tool: "Edit", Detail: "/w/p2.go", Cwd: cwd},
	}
	for i := range log {
		log[i].Time = ""
	}
	if !reflect.DeepEqual(log, want) {
		t.Fatalf("log:\n got %+v\nwant %+v", log, want)
	}
}

func TestAgyGoalCancelAndPlanHandback(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var (
		mu      sync.Mutex
		prompts []string
	)
	update := func(u map[string]any) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "conv-c", "update": u}}
	}
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		return &fakeAgyProc{onInput: func(in map[string]any) {
			id := in["id"]
			switch str(in["method"]) {
			case "initialize":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-c", "modes": map[string]any{"currentModeId": "default"}}})
			case "session/set_mode", "session/set_config_option":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				text := str(obj(asList(obj(in["params"])["prompt"])[0])["text"])
				mu.Lock()
				prompts = append(prompts, text)
				mu.Unlock()
				go func() {
					switch {
					case strings.Contains(text, "say stop"):
						msg(update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Stopping. <!-- GOAL_CANCELLED -->"}}))
					case strings.Contains(text, "plan it"):
						msg(update(map[string]any{"sessionUpdate": "tool_call", "toolCallId": "c1", "name": "write_file", "kind": "edit", "status": "in_progress",
							"args": map[string]any{"ArtifactMetadata": map[string]any{"RequestFeedback": true}, "Content": "# Plan"}}))
						msg(update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "Approve?"}}))
					default:
						msg(update(map[string]any{"sessionUpdate": "agent_message_chunk", "content": map[string]any{"type": "text", "text": "ok"}}))
					}
					msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
				}()
			}
		}}, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateSession("agy", dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	const id = "agy:conv-c"
	turn := func(sid, text string) (goal *Goal, planReady bool) {
		t.Helper()
		if err := m.Send(sid, text); err != nil {
			t.Fatalf("Send %q: %v", text, err)
		}
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
			m.mu.Lock()
			r := m.find(id)
			if r != nil && !r.turn && r.session.Status == "idle" {
				if r.goal != nil {
					g := *r.goal
					goal = &g
				}
				planReady = r.planReady
				m.mu.Unlock()
				return goal, planReady
			}
			m.mu.Unlock()
		}
		t.Fatalf("turn for %q did not end", text)
		return nil, false
	}
	if g, _ := turn(s.ID, "/goal ship it"); g == nil || g.Status != "active" {
		t.Fatalf("goal after /goal: %+v", g)
	}
	// The goal bar's Stop: agy is asked to cancel, and the goal ends with
	// that turn even if the reply has no marker.
	if g, _ := turn(id, "/goal clear"); g != nil {
		t.Fatalf("goal after /goal clear: %+v", g)
	}
	if g, _ := turn(id, "/goal again"); g == nil || g.Status != "active" {
		t.Fatalf("second goal: %+v", g)
	}
	// What the page waits to see echoed: the cancel request while a goal
	// runs, nothing once it is over, other text as typed.
	if out, ok := m.Outgoing(id, "/goal clear"); out != agyGoalCancel || !ok {
		t.Fatalf("Outgoing during a goal: %q %v", out, ok)
	}
	// After a workbench restart the goal is only in the store.
	m.mu.Lock()
	m.find(id).goal = nil
	m.mu.Unlock()
	if out, ok := m.Outgoing(id, "/goal clear"); out != agyGoalCancel || !ok {
		t.Fatalf("Outgoing for a stored goal: %q %v", out, ok)
	}
	if g, _ := turn(id, "say stop"); g != nil {
		t.Fatalf("GOAL_CANCELLED should end the goal: %+v", g)
	}
	if out, ok := m.Outgoing(id, "/goal clear"); out != "" || ok {
		t.Fatalf("Outgoing with no goal: %q %v", out, ok)
	}
	if out, ok := m.Outgoing(id, "hello"); out != "hello" || !ok {
		t.Fatalf("Outgoing of a plain message: %q %v", out, ok)
	}
	mu.Lock()
	if prompts[1] != agyGoalCancel {
		t.Fatalf("/goal clear sent %q", prompts[1])
	}
	mu.Unlock()

	// Plan mode: a turn that only talks is not a plan waiting for approval;
	// one that hands a plan back is.
	if err := m.SetOptions(id, Options{Mode: "plan", Permissions: "auto"}); err != nil {
		t.Fatal(err)
	}
	if _, ready := turn(id, "just chat"); ready {
		t.Fatal("a plan-mode reply without a handed-back plan is not a plan")
	}
	if _, ready := turn(id, "plan it"); !ready {
		t.Fatal("a handed-back plan should wait for a decision")
	}
}

// A teamwork subagent's request outlives the main prompt: it still waits for
// an answer, and the engine is not put to sleep under it.
func TestAgySubagentRequestOutlivesTheTurn(t *testing.T) {
	m, _ := fixture(t)
	s, err := m.Create("agy", t.TempDir(), "Team")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[s.ID]
	gen := r.generation
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "init", "result": map[string]any{"protocolVersion": 1}})
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "session", "result": map[string]any{"sessionId": "main-2"}})
	sid := "agy:main-2"
	m.mu.Lock()
	r.turn = true
	m.mu.Unlock()
	ask := func(id, session string) {
		m.receive(sid, gen, map[string]any{
			"jsonrpc": "2.0", "id": id, "method": "session/request_permission",
			"params": map[string]any{
				"sessionId": session,
				"toolCall":  map[string]any{"toolCallId": "tc-" + id, "kind": "execute"},
				"options":   []any{map[string]any{"optionId": "allow_once", "kind": "allow_once"}},
			},
		})
	}
	ask("main-perm", "main-2")
	ask("sub-perm", "subagent-3")
	m.receive(sid, gen, map[string]any{"jsonrpc": "2.0", "id": "turn:1", "result": map[string]any{"stopReason": "end_turn"}})
	m.mu.Lock()
	_, mainLeft := r.pending["main-perm"]
	_, subLeft := r.pending["sub-perm"]
	status := r.session.Status
	m.mu.Unlock()
	if mainLeft || !subLeft || status != "waiting" {
		t.Fatalf("after the turn: main=%v sub=%v status=%s", mainLeft, subLeft, status)
	}
	if !sweptAwake(m, r, time.Hour) {
		t.Fatal("a waiting subagent request should keep the engine awake")
	}
}

// A woken agy engine starts from what the new process reports, so options
// applied to the last process (Plan mode, say) are sent again.
func TestAgyWakeForgetsOptionsAppliedToTheLastProcess(t *testing.T) {
	m, _ := fixture(t)
	s, err := m.Create("agy", t.TempDir(), "Wake")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Start(s.ID); err != nil {
		t.Fatal(err)
	}
	r := m.sessions[s.ID]
	m.mu.Lock()
	r.applied = Options{Mode: "plan", Permissions: "manual"}
	m.mu.Unlock()
	gen := r.generation
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "init", "result": map[string]any{"protocolVersion": 1}})
	m.receive(s.ID, gen, map[string]any{"jsonrpc": "2.0", "id": "session", "result": map[string]any{
		"sessionId": "main-3", "modes": map[string]any{"currentModeId": "default"}}})
	m.mu.Lock()
	applied := r.applied
	m.mu.Unlock()
	if agyModeID(applied) == "plan" {
		t.Fatalf("applied still holds the last process's mode: %+v", applied)
	}
}

type memAgyKeeper struct {
	mu   sync.Mutex
	kept map[string]agyKeptHistory
}

func (k *memAgyKeeper) keptAgyHistory(id string) (agyKeptHistory, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	h, ok := k.kept[id]
	return h, ok
}
func (k *memAgyKeeper) keepAgyHistory(id string, h agyKeptHistory) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.kept[id] = h
}

// agyHistoryHome is an agy home with one conversation (k-1): its
// transcript, and an agy acp that replays it after delay.
func agyHistoryHome(t *testing.T, delay string) (home, fake string) {
	t.Helper()
	home = t.TempDir()
	logDir := filepath.Join(home, "brain", "k-1", ".system_generated", "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(logDir, "transcript.jsonl"), []byte(
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","status":"DONE","created_at":"2026-12-07T10:00:00Z","content":"From transcript"}`+"\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	fake = script(t, filepath.Join(home, "agy"), `
while IFS= read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":"\([^"]*\)".*/\1/p')
  method=$(printf '%s' "$line" | sed -n 's/.*"method":"\([^"]*\)".*/\1/p')
  case "$method" in
    initialize)
      printf '{"jsonrpc":"2.0","id":"%s","result":{"protocolVersion":1}}\n' "$id"
      ;;
    session/load)
      sleep `+delay+`
      printf '{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"k-1","update":{"sessionUpdate":"user_message_chunk","content":{"type":"text","text":"Q1"}}}}\n'
      printf '{"jsonrpc":"2.0","id":"%s","result":{}}\n' "$id"
      ;;
  esac
done
`)
	return home, fake
}

// session/load replays a whole conversation: its result outlives a restart,
// and requests that come while it runs share it.
func TestAgyHistoryIsKeptAndLoadedOnce(t *testing.T) {
	posixOnly(t)
	home, fake := agyHistoryHome(t, "0.3")
	keeper := &memAgyKeeper{kept: map[string]agyKeptHistory{}}
	var spawns atomic.Int32
	catalog := func() *NativeCatalog {
		c := NewNativeCatalog()
		c.SetHomes(filepath.Join(home, "no-claude"), filepath.Join(home, "no-codex"), home, filepath.Join(home, "no-dsh"))
		c.agyKept = keeper
		c.startAgy = func(name string) (*agyClient, error) {
			spawns.Add(1)
			return startAgyClientWith(agentRun{Binary: fake}, name)
		}
		return c
	}
	s := Session{ID: "agy:k-1", Agent: "agy", NativeID: "k-1", Cwd: home, Updated: "2026-12-07T10:00:01Z"}
	c := catalog()
	var wg sync.WaitGroup
	pages := make([]HistoryPage, 3)
	for i := range pages {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			pages[i], _ = c.History(s, "", 10)
		}(i)
	}
	wg.Wait()
	for i, p := range pages {
		if len(p.Events) != 1 || !strings.Contains(string(p.Events[0].Data), `"Q1"`) {
			t.Fatalf("page %d: %+v", i, p)
		}
	}
	if n := spawns.Load(); n != 1 {
		t.Fatalf("three requests at once started %d agy acp", n)
	}
	// A restarted workbench (a new catalog) reads it from the store.
	if p, err := catalog().History(s, "", 10); err != nil || len(p.Events) != 1 || spawns.Load() != 1 {
		t.Fatalf("after restart: spawns=%d err=%v page=%+v", spawns.Load(), err, p)
	}
	// A changed conversation is read again.
	s.Updated = "2026-12-07T11:00:00Z"
	if _, err := catalog().History(s, "", 10); err != nil || spawns.Load() != 2 {
		t.Fatalf("changed conversation: spawns=%d err=%v", spawns.Load(), err)
	}
}

// agy cuts long texts in transcript.jsonl and writes them whole to
// transcript_full.jsonl a moment later: histories read from the log and pages
// following another client's turn show the whole text.
func TestAgyLogHistoryIsNotCut(t *testing.T) {
	home := t.TempDir()
	logDir := filepath.Join(home, "brain", "cut-1", ".system_generated", "logs")
	presence := filepath.Join(home, "presence")
	for _, d := range []string{logDir, presence} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	db, err := sql.Open("sqlite", filepath.Join(home, "conversation_summaries.db"))
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := json.Marshal([]string{"file://" + filepath.ToSlash(home)})
	for _, q := range []string{
		`CREATE TABLE conversation_summaries (conversation_id text PRIMARY KEY, title text NOT NULL DEFAULT "", preview text NOT NULL DEFAULT "", step_count integer NOT NULL DEFAULT 0, last_modified_time datetime NOT NULL, workspace_uris text NOT NULL, status text NOT NULL DEFAULT "", agent_name text NOT NULL DEFAULT "", parent_conversation_id text NOT NULL DEFAULT "")`,
		`INSERT INTO conversation_summaries VALUES ('cut-1','Cut','','4','2026-12-07 10:05:35+00:00','` + string(ws) + `','','','')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	appendTo := func(name, line string) {
		t.Helper()
		f, err := os.OpenFile(filepath.Join(logDir, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if _, err := f.WriteString(line + "\n"); err != nil {
			t.Fatal(err)
		}
	}
	short := func(line string) { t.Helper(); appendTo("transcript.jsonl", line) }
	full := func(line string) { t.Helper(); appendTo("transcript_full.jsonl", line) }
	reply := func(step int, text string) string {
		return fmt.Sprintf(`{"step_index":%d,"type":"PLANNER_RESPONSE","status":"DONE","created_at":"2026-12-07T10:00:0%dZ","content":%q}`, step, step, text)
	}
	user := `{"step_index":0,"type":"USER_INPUT","status":"DONE","created_at":"2026-12-07T10:00:00Z","content":"Go"}`
	const cut = "start <truncated 9 bytes>"
	short(user)
	short(reply(1, cut))

	m, _ := fixture(t)
	m.catalog.SetHomes(filepath.Join(home, "no-claude"), filepath.Join(home, "no-codex"), home, filepath.Join(home, "no-dsh"))
	acp := false
	m.catalog.startAgy = func(string) (*agyClient, error) {
		acp = true
		return nil, errors.New("offline")
	}
	s, ok := m.catalog.Find("agy:cut-1")
	if !ok {
		t.Fatal("conversation not listed")
	}
	last := func(events []Event) string {
		t.Helper()
		if len(events) == 0 {
			t.Fatal("no events")
		}
		var v map[string]any
		if err := json.Unmarshal(events[len(events)-1].Data, &v); err != nil {
			t.Fatal(err)
		}
		return str(obj(obj(obj(v["params"])["update"])["content"])["text"])
	}
	history := func(own, running bool) string {
		t.Helper()
		p, err := m.catalog.HistoryWithState(s, "", 10, own, running)
		if err != nil {
			t.Fatal(err)
		}
		return last(p.Events)
	}

	// An agy without the full log: the short one is all there is.
	if got := history(true, true); got != cut {
		t.Fatalf("without the full log: %q", got)
	}
	// The full log arrives, the short one unchanged: read again.
	full(user)
	full(reply(1, "start and the end"))
	if got := history(true, true); got != "start and the end" {
		t.Fatalf("a turn running here: %q", got)
	}
	if acp {
		t.Fatal("agy acp started during a turn")
	}
	// The replay fails: the log stands in, whole as well.
	m.catalog.mu.Lock()
	m.catalog.agyHistoryCache = nil
	m.catalog.mu.Unlock()
	if got := history(true, false); got != "start and the end" || !acp {
		t.Fatalf("after a failed replay (tried: %v): %q", acp, got)
	}

	// Another client holds it.
	lock, err := os.Create(filepath.Join(presence, "cut-1.lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	defer holdLock(lock)()
	if got := history(false, false); got != "start and the end" {
		t.Fatalf("held by another client: %q", got)
	}
	tail := m.followExternal(s.ID)
	defer tail.close()
	poll := func() *externalUpdate {
		tail.polled = time.Time{}
		return tail.poll()
	}
	if u := poll(); u == nil || !u.External || u.Events != nil {
		t.Fatalf("first poll: %+v", u)
	}
	// A poll between the two writes must not miss the later one.
	short(reply(2, cut))
	if u := poll(); u != nil && len(u.Events) > 0 && last(u.Events) == cut {
		t.Fatalf("sent the cut text: %+v", u)
	}
	full(reply(2, "start and the second end"))
	if u := poll(); u == nil || last(u.Events) != "start and the second end" {
		t.Fatalf("after the full record: %+v", u)
	}
}

// When session/load fails, the transcript read stands in for a while rather
// than every open waiting for agy again.
func TestAgyHistoryFallbackIsReused(t *testing.T) {
	posixOnly(t)
	home, _ := agyHistoryHome(t, "0")
	c := NewNativeCatalog()
	c.SetHomes(filepath.Join(home, "no-claude"), filepath.Join(home, "no-codex"), home, filepath.Join(home, "no-dsh"))
	tries := 0
	c.startAgy = func(string) (*agyClient, error) {
		tries++
		return nil, errors.New("offline")
	}
	s := Session{ID: "agy:k-1", Agent: "agy", NativeID: "k-1", Cwd: home, Updated: "2026-12-07T10:00:01Z"}
	for i := 0; i < 2; i++ {
		p, err := c.History(s, "", 10)
		if err != nil || len(p.Events) != 1 || !strings.Contains(string(p.Events[0].Data), `"From transcript"`) {
			t.Fatalf("read %d: err=%v page=%+v", i, err, p)
		}
	}
	if tries != 1 {
		t.Fatalf("agy was tried %d times", tries)
	}
	// After a while, ACP is tried again.
	c.mu.Lock()
	e := c.agyHistoryCache[s.ID]
	e.loaded = e.loaded.Add(-agyFallbackReuse)
	c.agyHistoryCache[s.ID] = e
	c.mu.Unlock()
	_, _ = c.History(s, "", 10)
	if tries != 2 {
		t.Fatalf("agy was tried %d times after the wait", tries)
	}
}

// Full access: agy runs in its auto mode and the workbench allows every
// request itself, edits too, in Plan too, and logs them.
func TestAgyFullAccessAllowsToolsNotQuestions(t *testing.T) {
	dir := t.TempDir()
	store, err := OpenStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	perm := func(id, kind string) map[string]any {
		return map[string]any{"jsonrpc": "2.0", "id": id, "method": "session/request_permission", "params": map[string]any{
			"sessionId": "conv-f",
			"toolCall":  map[string]any{"toolCallId": "tc-" + id, "kind": kind, "title": kind, "rawInput": map[string]any{"CommandLine": "rm -rf build", "Path": "/w/" + id + ".go"}},
			"options":   []any{map[string]any{"kind": "allow_once", "optionId": "allow"}, map[string]any{"kind": "reject_once", "optionId": "deny"}},
		}}
	}
	var proc *fakeAgyProc
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		proc = &fakeAgyProc{onInput: func(in map[string]any) {
			id := in["id"]
			switch str(in["method"]) {
			case "initialize":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"protocolVersion": 1}})
			case "session/new":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": "conv-f", "modes": map[string]any{"currentModeId": "auto"}}})
			case "session/set_mode", "session/set_config_option":
				msg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{}})
			case "session/prompt":
				go func() {
					msg(perm("p1", "execute"))
					msg(perm("p2", "edit"))
				}()
			}
		}}
		return proc, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	s, err := m.CreateSession("agy", dir, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Send(s.ID, "do it"); err != nil {
		t.Fatal(err)
	}
	// Asked under Auto, the requests wait; switching to Full access lets
	// them through.
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		m.mu.Lock()
		n := len(m.find("agy:conv-f").pending)
		m.mu.Unlock()
		if n == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("waiting requests: %d", n)
		}
	}
	if err := m.SetOptions("agy:conv-f", Options{Mode: "default", Permissions: "full-access"}); err != nil {
		t.Fatal(err)
	}
	replies := func() map[string]string {
		proc.mu.Lock()
		defer proc.mu.Unlock()
		out := map[string]string{}
		for _, in := range proc.inputs {
			if id := str(in["id"]); id != "" && in["result"] != nil {
				out[id] = str(obj(obj(in["result"])["outcome"])["optionId"])
			}
		}
		return out
	}
	for deadline := time.Now().Add(3 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := replies()
		if got["p1"] == "allow" && got["p2"] == "allow" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("full access should allow both requests: %v", got)
		}
	}
	proc.mu.Lock()
	mode := ""
	for _, in := range proc.inputs {
		if str(in["method"]) == "session/set_mode" {
			mode = str(obj(in["params"])["modeId"])
		}
	}
	proc.mu.Unlock()
	if mode != "" || agyModeID(Options{Permissions: "full-access"}) != "auto" {
		t.Fatalf("full access runs in agy's auto mode, set %q", mode)
	}
	m.mu.Lock()
	r := m.find("agy:conv-f")
	pending := len(r.pending)
	m.mu.Unlock()
	if pending != 0 {
		t.Fatalf("pending=%d", pending)
	}
	m.receive(r.session.ID, r.generation, map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "conv-f", "update": map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "auto"}}})
	m.receive(r.session.ID, r.generation, map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "conv-f", "update": map[string]any{"sessionUpdate": "config_option_update", "configOptions": []any{map[string]any{"id": "mode", "currentValue": "auto"}}}}})
	m.mu.Lock()
	effective := r.effective.Permissions
	m.mu.Unlock()
	if effective != "full-access" {
		t.Fatalf("effective=%q", effective)
	}
	// In Plan, an edit is allowed too.
	if err := m.SetOptions(r.session.ID, Options{Mode: "plan", Permissions: "full-access"}); err != nil {
		t.Fatal(err)
	}
	m.receive(r.session.ID, r.generation, perm("p3", "edit"))
	if got := replies()["p3"]; got != "allow" {
		t.Fatalf("plan with full access: %q", got)
	}
	m.receive(r.session.ID, r.generation, map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": "conv-f", "update": map[string]any{"sessionUpdate": "current_mode_update", "currentModeId": "plan"}}})
	m.mu.Lock()
	effective = r.effective.Permissions
	m.mu.Unlock()
	if effective != "full-access" {
		t.Fatalf("plan: effective=%q", effective)
	}
	// Questions, and requests offering more than allow and reject, wait for
	// the user even in Full access.
	m.receive(r.session.ID, r.generation, map[string]any{"jsonrpc": "2.0", "id": "q9", "method": "elicitation/create", "params": map[string]any{
		"sessionId": "conv-f", "mode": "form", "message": "The agent has a question.",
		"requestedSchema": map[string]any{"type": "object", "properties": map[string]any{"q1": map[string]any{"type": "string", "oneOf": []any{map[string]any{"const": "1", "title": "(Recommended) Publish now"}}}}},
	}})
	odd := perm("p4", "other")
	obj(odd["params"])["options"] = []any{map[string]any{"kind": "allow_once", "optionId": "a"}, map[string]any{"kind": "choice", "optionId": "b"}}
	m.receive(r.session.ID, r.generation, odd)
	m.mu.Lock()
	_, q9 := r.pending["q9"]
	_, p4 := r.pending["p4"]
	m.mu.Unlock()
	got := replies()
	if _, answered := got["q9"]; answered || !q9 {
		t.Fatalf("full access answered a question: replies=%v pending=%v", got, q9)
	}
	if _, answered := got["p4"]; answered || !p4 {
		t.Fatalf("full access answered a request with other options: replies=%v pending=%v", got, p4)
	}
	log, err := m.ApprovalLogSince(1)
	if err != nil {
		t.Fatal(err)
	}
	if len(log) != 3 {
		t.Fatalf("log: %+v", log)
	}
	for _, e := range log {
		if e.Rule != AgyFullAccessRule || e.Agent != "agy" {
			t.Fatalf("log: %+v", log)
		}
	}
}

// Capabilities kept by an older build offer the current permissions.
func TestAgyKeptCapabilitiesOfferFullAccess(t *testing.T) {
	m, _ := fixture(t)
	cwd := t.TempDir()
	key := m.metadataKey("agy", cwd, false)
	old := metadata{Models: []any{}, Modes: []any{}, Permissions: []any{map[string]any{"id": "manual", "name": "Ask"}, map[string]any{"id": "auto", "name": "Auto"}}}
	if err := m.store.cacheSet(keptMetadataPrefix+key, keptMetadata{Agent: "agy", Cwd: cwd, Meta: old}); err != nil {
		t.Fatal(err)
	}
	got := m.readMetadata("agy", cwd, false, false).Permissions
	if len(got) != 4 || str(obj(got[3])["id"]) != "full-access" {
		t.Fatalf("permissions: %v", got)
	}
}

// agy is answered only with an option it offered: none to allow is an
// error, none to reject cancels.
func TestAgyPermissionReplyUsesOfferedOptions(t *testing.T) {
	req := map[string]any{"jsonrpc": "2.0", "id": "9", "method": "session/request_permission", "params": map[string]any{
		"options": []any{map[string]any{"kind": "reject_once", "optionId": "no"}},
	}}
	if _, err := agyPermissionReply(req, "allow"); err == nil {
		t.Fatal("allow without an allow option must fail")
	}
	rep, err := agyPermissionReply(req, "deny")
	if err != nil || str(obj(obj(rep["result"])["outcome"])["optionId"]) != "no" {
		t.Fatalf("deny: %v %+v", err, rep)
	}
	obj(req["params"])["options"] = []any{}
	rep, err = agyPermissionReply(req, "deny")
	if err != nil || str(obj(obj(rep["result"])["outcome"])["outcome"]) != "cancelled" {
		t.Fatalf("deny without a reject option: %v %+v", err, rep)
	}
	if agyPlainPermission(req) {
		t.Fatal("no options is not a plain permission")
	}
}
