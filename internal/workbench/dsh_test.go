package workbench

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// readDshFixture reads one of the sanitized real ACP captures from M0.
// Assertions use its structure, never real credentials or live model output.
func readDshFixture(t *testing.T, name string) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "dsh", "acp", name))
	if err != nil {
		t.Fatal(err)
	}
	var frames []map[string]any
	for _, raw := range splitNonEmptyLines(string(b)) {
		var v map[string]any
		if err := json.Unmarshal([]byte(raw), &v); err != nil {
			t.Fatalf("%s: bad fixture line: %v", name, err)
		}
		frames = append(frames, v)
	}
	return frames
}

func splitNonEmptyLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i <= len(s); i++ {
		if i == len(s) || s[i] == '\n' {
			if i > start {
				out = append(out, s[start:i])
			}
			start = i + 1
		}
	}
	return out
}

func cloneDshValue(t *testing.T, v any) any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestDshFeatureGateAndRegistration(t *testing.T) {
	t.Setenv("MAGI_DOCK_EXPERIMENTAL_DSH", "")
	if validAgent("dsh") {
		t.Fatal("dsh must not be a valid agent when the experiment is off")
	}
	if slices.Contains(activeAgents(), "dsh") {
		t.Fatal("dsh must not be listed when the experiment is off")
	}

	t.Setenv("MAGI_DOCK_EXPERIMENTAL_DSH", "1")
	if !validAgent("dsh") {
		t.Fatal("dsh should be valid with the experiment enabled")
	}
	if !slices.Contains(activeAgents(), "dsh") {
		t.Fatal("dsh should be listed with the experiment enabled")
	}
	setup := AgentsSetup{}
	want := AgentSetup{Path: "/tools/dsh", Home: "/tmp/dsh-home"}
	setup.set("dsh", want)
	if got := setup.of("dsh"); got != want {
		t.Fatalf("dsh setup did not round trip: %#v", got)
	}
	if homeVar["dsh"] != "DSH_HOME" {
		t.Fatalf("dsh home variable = %q", homeVar["dsh"])
	}
	if got := builtinDefaults("dsh"); got != (Options{}) {
		t.Fatalf("dsh must not inherit another agent's permission defaults: %#v", got)
	}
}

func TestDshAgentCommandAndVersion(t *testing.T) {
	t.Setenv("MAGI_DOCK_EXPERIMENTAL_DSH", "1")
	s := Session{Agent: "dsh", run: agentRun{Binary: "dsh-under-test"}}
	binary, args, err := agentCommand(s)
	if err != nil {
		t.Fatal(err)
	}
	if binary != "dsh-under-test" || !slices.Equal(args, []string{"--profile", "acp"}) {
		t.Fatalf("dsh command = %q %#v", binary, args)
	}
	// M0 only verified this version; M1 does not silently accept another one.
	if !versionLooksRight("dsh", "0.3.0-rc.4") {
		t.Fatal("the verified DSH version should be accepted")
	}
	for _, bad := range []string{"", "garbage", "0.3.0", "0.3.0-rc.3", "0.3.1"} {
		if versionLooksRight("dsh", bad) {
			t.Fatalf("unverified DSH version %q should not be accepted in M1", bad)
		}
	}
}

func TestDshConfigFromRealFixture(t *testing.T) {
	frames := readDshFixture(t, "prompt-text.jsonl")
	var optionSets [][]any
	var sid string
	for _, fr := range frames {
		res := obj(fr["result"])
		if id := str(res["sessionId"]); id != "" {
			sid = id
		}
		if opts := asList(res["configOptions"]); len(opts) > 0 {
			optionSets = append(optionSets, opts)
		}
	}
	if sid == "" || len(optionSets) != 3 {
		t.Fatalf("fixture: sid=%q configOptions responses=%d", sid, len(optionSets))
	}

	initial := dshConfigOptions(optionSets[0])
	if initial.Model != `["deepseek-official","deepseek-v4-flash"]` || initial.Effort != "high" {
		t.Fatalf("initial dsh options = %#v", initial)
	}
	updated := dshConfigOptions(optionSets[len(optionSets)-1])
	if updated.Model != `["deepseek-account","deepseek-flash"]` || updated.Effort != "low" {
		t.Fatalf("updated dsh options = %#v", updated)
	}

	models := dshModelsFromConfig(optionSets[0])
	if len(models) != 3 {
		t.Fatalf("expected three flattened model choices, got %d: %#v", len(models), models)
	}
	first := obj(models[0])
	if str(first["id"]) != `["deepseek-official","deepseek-v4-flash"]` ||
		str(first["displayName"]) != "deepseek-v4-flash" ||
		first["isDefault"] != true ||
		!slices.Equal(first["supportedEffortLevels"].([]string), []string{"off", "low", "high", "max"}) {
		t.Fatalf("first model choice = %#v", first)
	}
	foundAccount := false
	for _, raw := range models {
		m := obj(raw)
		if str(m["id"]) == `["deepseek-account","deepseek-flash"]` && str(m["displayName"]) == "DeepSeek-V4.1-Flash" {
			foundAccount = true
		}
	}
	if !foundAccount {
		t.Fatalf("grouped account model missing: %#v", models)
	}
}

type fakeDshProc struct {
	mu      sync.Mutex
	inputs  []map[string]any
	onInput func(map[string]any)
	stopped bool
}

func (p *fakeDshProc) Input(v any) error {
	b, _ := json.Marshal(v)
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		return err
	}
	p.mu.Lock()
	p.inputs = append(p.inputs, m)
	fn := p.onInput
	p.mu.Unlock()
	if fn != nil {
		go fn(m)
	}
	return nil
}

func (p *fakeDshProc) Stop() error {
	p.mu.Lock()
	p.stopped = true
	p.mu.Unlock()
	return nil
}

func (p *fakeDshProc) countInputs() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.inputs)
}

func (p *fakeDshProc) input(i int) map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.inputs[i]
}

func TestDshM1ConfiguredTextTurn(t *testing.T) {
	t.Setenv("MAGI_DOCK_EXPERIMENTAL_DSH", "1")
	frames := readDshFixture(t, "prompt-text.jsonl")
	initResult := obj(frames[0]["result"])
	newResult := obj(frames[1]["result"])
	sid := str(newResult["sessionId"])
	if sid == "" || len(asList(newResult["configOptions"])) == 0 {
		t.Fatal("prompt-text fixture has no session result")
	}

	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	proc := &fakeDshProc{}
	var onMsg func(map[string]any)
	var optsMu sync.Mutex
	opts := cloneDshValue(t, asList(newResult["configOptions"])).([]any)
	proc.onInput = func(in map[string]any) {
		method := str(in["method"])
		id := in["id"]
		switch method {
		case "initialize":
			onMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": initResult})
		case "session/new":
			optsMu.Lock()
			cur := cloneDshValue(t, opts)
			optsMu.Unlock()
			onMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"sessionId": sid, "configOptions": cur}})
		case "session/set_config_option":
			p := obj(in["params"])
			optsMu.Lock()
			for _, raw := range opts {
				o := obj(raw)
				if str(o["id"]) == str(p["configId"]) {
					o["currentValue"] = p["value"]
				}
			}
			cur := cloneDshValue(t, opts)
			optsMu.Unlock()
			onMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"configOptions": cur}})
		case "session/prompt":
			// These are the M0 observed frame shapes: committed thought/text chunks,
			// context usage and a prompt result. No live model is involved.
			onMsg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": sid, "update": map[string]any{"sessionUpdate": "agent_thought_chunk", "messageId": "msg-1", "content": map[string]any{"type": "text", "text": "considering"}},
			}})
			onMsg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": sid, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "msg-2", "content": map[string]any{"type": "text", "text": "Hello"}},
			}})
			onMsg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": sid, "update": map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "msg-2", "content": map[string]any{"type": "text", "text": " world"}},
			}})
			onMsg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": sid, "update": map[string]any{"sessionUpdate": "usage_update", "used": float64(42), "size": float64(1000)},
			}})
			// Another session on the same process must not leak text or usage
			// into this managed session (M1 scoping review, finding 7).
			onMsg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": "foreign-session", "update": map[string]any{"sessionUpdate": "agent_message_chunk", "messageId": "foreign-msg", "content": map[string]any{"type": "text", "text": " LEAK"}},
			}})
			onMsg(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{
				"sessionId": "foreign-session", "update": map[string]any{"sessionUpdate": "usage_update", "used": float64(99999), "size": float64(5000)},
			}})
			onMsg(map[string]any{"jsonrpc": "2.0", "id": id, "result": map[string]any{"stopReason": "end_turn"}})
		}
	}
	m, err := NewManager(store, func(s Session, msg func(map[string]any), exit func(error)) (Process, error) {
		onMsg = msg
		return proc, nil
	}, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)

	wantModel := `["deepseek-account","deepseek-flash"]`
	session, err := m.CreateSession("dsh", t.TempDir(), "", "hello from the test")
	if err != nil {
		t.Fatal(err)
	}
	if err := m.SetOptions(session.ID, Options{Model: wantModel, Effort: "low"}); err != nil {
		t.Fatal(err)
	}
	if err := m.Send(session.ID, "hello"); err != nil {
		t.Fatal(err)
	}

	deadline := time.Now().Add(3 * time.Second)
	for {
		m.mu.Lock()
		r := m.find(session.ID)
		done := r != nil && r.ready && !r.turn && r.session.Status == "idle" && r.session.NativeID == sid
		m.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("dsh turn did not finish as idle")
		}
		time.Sleep(10 * time.Millisecond)
	}

	m.mu.Lock()
	r := m.find(session.ID)
	effective := r.effective
	nativeID := r.session.ID
	used, window := num(r.context["used"]), num(r.context["window"])
	m.mu.Unlock()
	if effective.Model != wantModel || effective.Effort != "low" {
		t.Fatalf("effective options after turn = %#v", effective)
	}
	if nativeID != nativeKey("dsh", sid) {
		t.Fatalf("native session id = %q", nativeID)
	}
	if used != 42 || window != 1000 {
		t.Fatalf("foreign usage leaked into context: used=%v window=%v", used, window)
	}

	count := proc.countInputs()
	if count != 5 {
		t.Fatalf("expected initialize, session/new, 2 config updates and prompt; got %d inputs", count)
	}
	wantMethods := []string{"initialize", "session/new", "session/set_config_option", "session/set_config_option", "session/prompt"}
	for i, want := range wantMethods {
		in := proc.input(i)
		if got := str(in["method"]); got != want {
			t.Fatalf("input %d method = %q, want %q", i, got, want)
		}
		if str(in["jsonrpc"]) != "2.0" {
			t.Fatalf("input %d is not JSON-RPC 2.0: %#v", i, in)
		}
	}
	modelSet := obj(proc.input(2)["params"])
	if str(modelSet["configId"]) != "model" || str(modelSet["value"]) != wantModel || str(modelSet["sessionId"]) != sid {
		t.Fatalf("model config input = %#v", modelSet)
	}
	effortSet := obj(proc.input(3)["params"])
	if str(effortSet["configId"]) != "reasoning_effort" || str(effortSet["value"]) != "low" {
		t.Fatalf("effort config input = %#v", effortSet)
	}
	prompt := obj(proc.input(4)["params"])
	blocks := asList(prompt["prompt"])
	if str(prompt["sessionId"]) != sid || len(blocks) != 1 || str(obj(blocks[0])["type"]) != "text" || str(obj(blocks[0])["text"]) != "hello" {
		t.Fatalf("prompt input = %#v", prompt)
	}

	events, err := store.Events(nativeID, 0, 1000)
	if err != nil {
		t.Fatal(err)
	}
	var thought, reply []string
	sawUser := false
	for _, e := range events {
		if e.Kind == "user" {
			sawUser = true
		}
		if e.Kind != "delta" {
			continue
		}
		var d map[string]any
		if err := json.Unmarshal(e.Data, &d); err != nil {
			t.Fatal(err)
		}
		switch str(d["channel"]) {
		case "thinking":
			thought = append(thought, str(d["text"]))
		case "text":
			reply = append(reply, str(d["text"]))
		}
	}
	if !sawUser || joinStrings(thought) != "considering" || joinStrings(reply) != "Hello world" {
		t.Fatalf("events user=%v thought=%q reply=%q", sawUser, joinStrings(thought), joinStrings(reply))
	}
}

func TestDshRejectsUnsupportedOptionsAndCleansOldDefaults(t *testing.T) {
	t.Setenv("MAGI_DOCK_EXPERIMENTAL_DSH", "1")
	m, _ := fixture(t)
	session, err := m.Create("dsh", t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Options{
		{Model: "ok", Mode: "plan"},
		{Model: "ok", Permissions: "auto"},
		{Model: "ok", Speed: "fast"},
	} {
		if err := m.SetOptions(session.ID, bad); err == nil {
			t.Fatalf("SetOptions accepted unsupported DSH option %#v", bad)
		}
	}
	if err := m.SetOptions(session.ID, Options{Model: "ok", Effort: "low"}); err != nil {
		t.Fatalf("supported DSH options rejected: %v", err)
	}
	if _, err := m.newSession("dsh", t.TempDir(), "", "", Options{Permissions: "auto"}, false); err == nil {
		t.Fatal("new DSH session accepted unsupported permissions")
	}
	if err := m.store.setting("defaults:dsh", Options{Model: "ok", Effort: "low", Mode: "plan", Permissions: "auto", Speed: "fast"}); err != nil {
		t.Fatal(err)
	}
	if got := m.newSessionDefaults("dsh"); got != (Options{Model: "ok", Effort: "low"}) {
		t.Fatalf("stale saved DSH defaults not cleaned: %#v", got)
	}
}

func TestDshProbePatchRedirectsPersistentState(t *testing.T) {
	dir := t.TempDir()
	patch := string(dshProbePatchYAML(dir))
	for _, want := range []string{"id: session-persistence-jsonl", "id: storage-json", filepath.ToSlash(filepath.Join(dir, "sessions")), filepath.ToSlash(filepath.Join(dir, "storages"))} {
		if !strings.Contains(patch, want) {
			t.Fatalf("probe patch missing %q:\n%s", want, patch)
		}
	}
	if strings.Contains(patch, "DSH_HOME") || strings.Contains(patch, "${") {
		t.Fatalf("probe patch is not rooted in the ephemeral dir:\n%s", patch)
	}
}

func TestDshHistoryComesFromOwnEventCache(t *testing.T) {
	store, err := OpenStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	m := &Manager{store: store}
	id := "dsh:history-test"
	for _, rec := range []struct {
		kind string
		data map[string]any
	}{
		{"user", map[string]any{"text": "hello"}},
		{"delta", map[string]any{"channel": "text", "text": "world"}},
		{"status", map[string]any{"status": "idle"}},
	} {
		if _, err := store.Append(id, rec.kind, rec.data); err != nil {
			t.Fatal(err)
		}
	}
	s := Session{ID: id, Agent: "dsh"}
	page, err := m.dshHistory(s, "", 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Events) != 2 || page.Events[0].Kind != "delta" || page.Events[1].Kind != "status" || !page.HasMore || page.Before == "" {
		t.Fatalf("newest dsh history page = %#v", page)
	}
	older, err := m.dshHistory(s, page.Before, 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(older.Events) != 1 || older.Events[0].Kind != "user" || older.HasMore {
		t.Fatalf("older dsh history page = %#v", older)
	}
}

func TestDshPermissionRequestDoesNotHangM1(t *testing.T) {
	proc := &fakeDshProc{}
	r := &runtime{
		session: Session{ID: "dsh:permission-boundary", Agent: "dsh", NativeID: "native-id"},
		pending: map[string]any{},
		turn:    true,
		proc:    proc,
	}
	m := &Manager{}
	m.dshReceive(r, map[string]any{
		"jsonrpc": "2.0",
		"id":      float64(0),
		"method":  "session/request_permission",
		"params":  map[string]any{"sessionId": "native-id", "toolCall": map[string]any{"toolCallId": "tc1"}},
	})
	if proc.countInputs() != 1 {
		t.Fatalf("permission request replies = %d, want one protocol error", proc.countInputs())
	}
	reply := proc.input(0)
	if reply["id"] != float64(0) || num(obj(reply["error"])["code"]) != -32601 {
		t.Fatalf("permission request reply = %#v", reply)
	}
	if !r.turn {
		t.Fatal("rejecting an approval request must not silently complete the turn")
	}
}

func TestDshModelCatalogSurvivesIncompleteRefresh(t *testing.T) {
	t.Setenv("MAGI_DOCK_EXPERIMENTAL_DSH", "1")
	m, _ := fixture(t)
	cwd := t.TempDir()
	official := map[string]any{"id": `["deepseek-official","deepseek-v4-flash"]`, "displayName": "deepseek-v4-flash", "isDefault": true}
	account := map[string]any{"id": `["deepseek-account","deepseek-flash"]`, "displayName": "DeepSeek-V4.1-Flash", "isDefault": false}
	calls := 0
	m.probeMeta = func(agent, cwd string, usageOnly bool) metadata {
		calls++
		now := time.Now()
		v := metadata{Defaults: Options{Model: str(official["id"]), Effort: "high"}, Updated: now.UTC().Format(time.RFC3339), at: now}
		if calls == 1 {
			v.Models = []any{official, account}
		} else {
			// While another DSH process is alive, session/new can temporarily
			// report only the official route. That must not erase the account
			// model's label or make the saved selection an unknown raw id.
			v.Models = []any{official}
		}
		return v
	}
	key := m.metadataKey("dsh", cwd, false)
	if first := m.refreshCapabilities(key, "dsh", cwd); len(first.Models) != 2 {
		t.Fatalf("initial DSH models = %#v", first.Models)
	}
	second := m.refreshCapabilities(key, "dsh", cwd)
	if len(second.Models) != 2 || str(obj(second.Models[1])["displayName"]) != "DeepSeek-V4.1-Flash" {
		t.Fatalf("incomplete refresh erased known DSH model: %#v", second.Models)
	}
	m2, err := NewManager(m.store, m.launch, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if kept := m2.readMetadata("dsh", cwd, false, false); len(kept.Models) != 2 {
		t.Fatalf("kept DSH catalog lost after restart: %#v", kept.Models)
	}
}

func joinStrings(parts []string) string {
	out := ""
	for _, p := range parts {
		out += p
	}
	return out
}
