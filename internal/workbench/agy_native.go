package workbench

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Native records, history, models, quota and cleanup helpers for Antigravity CLI (agy).

type agyClient struct {
	cmd     *exec.Cmd
	group   *procGroup
	in      io.WriteCloser
	enc     *json.Encoder
	msgs    chan map[string]any
	readErr error
	mu      sync.Mutex
}

func startAgyClient(name string) (*agyClient, error) {
	run, err := runFor("agy", AgentSetup{})
	if err != nil {
		return nil, err
	}
	return startAgyClientWith(run, name)
}

func (m *Manager) startAgyClient(name string) (*agyClient, error) {
	run, err := m.cli("agy")
	if err != nil {
		return nil, err
	}
	return startAgyClientWith(run, name)
}

func startAgyClientWith(run agentRun, name string) (*agyClient, error) {
	cmd := run.command("acp", "--disable-telemetry")
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	group, err := startGroup(cmd)
	if err != nil {
		return nil, err
	}
	c := &agyClient{cmd: cmd, group: group, in: in, enc: json.NewEncoder(in), msgs: make(chan map[string]any, 64)}
	go func() {
		scan := newLineReader(out)
		for scan.Scan() {
			var v map[string]any
			if json.Unmarshal(scan.Bytes(), &v) == nil {
				c.msgs <- v
			}
		}
		c.readErr = scan.Err()
		close(c.msgs)
	}()
	if _, _, err := c.request("init", "initialize", map[string]any{
		"protocolVersion":    1,
		"clientCapabilities": map[string]any{},
		"clientInfo":         map[string]any{"name": name, "version": Version},
	}, false); err != nil {
		c.Close()
		return nil, err
	}
	return c, nil
}

func (c *agyClient) request(id, method string, params any, collect bool) (map[string]any, []map[string]any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params}); err != nil {
		return nil, nil, err
	}
	timeout := time.After(30 * time.Second)
	var notifs []map[string]any
	for {
		select {
		case v, ok := <-c.msgs:
			if !ok {
				if c.readErr != nil {
					return nil, notifs, fmt.Errorf("reading agy acp: %w", c.readErr)
				}
				return nil, notifs, errors.New("agy acp exited")
			}
			if str(v["id"]) == id && v["method"] == nil {
				if v["error"] != nil {
					return nil, notifs, fmt.Errorf("agy %s: %v", method, v["error"])
				}
				return obj(v["result"]), notifs, nil
			}
			if collect && str(v["method"]) == "session/update" {
				notifs = append(notifs, v)
			}
		case <-timeout:
			return nil, notifs, fmt.Errorf("agy %s timed out", method)
		}
	}
}

func (c *agyClient) Close() {
	c.in.Close()
	c.group.Kill(c.group.PIDs())
	_ = c.cmd.Wait()
	c.group.Release()
	for range c.msgs {
	}
}

func (c *NativeCatalog) withAgyClient(name string, fn func(*agyClient) error) error {
	start := c.startAgy
	if start == nil {
		start = startAgyClient
	}
	client, err := start(name)
	if err != nil {
		return err
	}
	defer client.Close()
	return fn(client)
}

func (c *NativeCatalog) agyStatePath() string {
	return filepath.Join(c.AgyHome, "conversation_summaries.db")
}

func fileURIToPath(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.HasPrefix(raw, "file://") {
		return raw
	}
	u, err := url.Parse(raw)
	if err != nil {
		return strings.TrimPrefix(raw, "file://")
	}
	p := u.Path
	if goruntime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' {
		p = p[1:]
	}
	return filepath.FromSlash(p)
}

func parseAgyTime(raw string, fallbackPath string) string {
	raw = strings.TrimSpace(raw)
	if raw != "" && !strings.HasPrefix(raw, "0001-01-01") {
		for _, layout := range []string{
			time.RFC3339Nano,
			time.RFC3339,
			"2006-01-02 15:04:05.999999999-07:00",
			"2006-01-02 15:04:05.999999999+00:00",
			"2006-01-02 15:04:05-07:00",
			"2006-01-02 15:04:05+00:00",
			"2006-01-02 15:04:05",
		} {
			if t, err := time.Parse(layout, raw); err == nil && !t.IsZero() {
				return t.UTC().Format(time.RFC3339)
			}
		}
	}
	if fallbackPath != "" {
		if info, err := os.Stat(fallbackPath); err == nil {
			return info.ModTime().UTC().Format(time.RFC3339)
		}
	}
	return ""
}

// agyRowsLocked reads Antigravity conversations from conversation_summaries.db
// when the database or its WAL changed (c.mu held).
func (c *NativeCatalog) agyRowsLocked() (bool, error) {
	if c.AgyHome == "" {
		return false, nil
	}
	path := c.agyStatePath()
	stamp := path + "|" + codexStamp(path)
	if stamp == c.agySeen && c.agyRows != nil {
		return false, nil
	}
	rows, paths := []Session{}, map[string]string{}
	if db, err := openCodexState(path); err == nil {
		defer db.Close()
		list, err := db.Query(`SELECT conversation_id, title, preview, last_modified_time, workspace_uris, status, agent_name, parent_conversation_id FROM conversation_summaries ORDER BY last_modified_time DESC`)
		if err != nil {
			// Ignore schema drift gracefully rather than breaking claude/codex.
			c.agyRows, c.agyPaths, c.agySeen = rows, paths, stamp
			return true, nil
		}
		defer list.Close()
		for list.Next() {
			var id, title, preview, modified, uris, status, agentName, parent sql.NullString
			if err := list.Scan(&id, &title, &preview, &modified, &uris, &status, &agentName, &parent); err != nil || id.String == "" {
				continue
			}
			var wsList []string
			_ = json.Unmarshal([]byte(uris.String), &wsList)
			cwd := ""
			for _, u := range wsList {
				if p := fileURIToPath(u); p != "" {
					cwd = p
					break
				}
			}
			if cwd == "" {
				continue
			}
			transcript := filepath.Join(c.AgyHome, "brain", id.String, ".system_generated", "logs", "transcript.jsonl")
			s := Session{
				Agent:    "agy",
				NativeID: id.String,
				ID:       nativeKey("agy", id.String),
				Cwd:      cwd,
				Title:    strings.TrimSpace(title.String),
				Updated:  parseAgyTime(modified.String, transcript),
				Status:   "sleeping",
				Source:   "cli",
			}
			if parent.String != "" {
				s.ParentID = nativeKey("agy", parent.String)
				s.Source = "subagent"
				s.ReadOnly = true
			}
			if s.Title == "" {
				if p := sessionTitle(stripAgyUserTags(preview.String)); p != "" {
					s.Title = p
				} else if agentName.String != "" {
					s.Title = agentName.String
				} else {
					s.Title = id.String
				}
			}
			paths[s.ID] = transcript
			rows = append(rows, s)
		}
	}
	c.agyRows, c.agyPaths, c.agySeen = rows, paths, stamp
	return true, nil
}

type agyCachedHistory struct {
	stamp string
	// The log the events were read from (agyHistoryStamp of the full one),
	// for the sources other than "acp".
	log    string
	source string
	events []Event
	used   time.Time
	// When it was read: a transcript read after ACP failed ("fallback") is
	// reused for agyFallbackReuse before ACP is tried again.
	loaded time.Time
}

const agyHistoryCacheMax = 16

// agyFallbackReuse is how long a transcript read (ACP failed or timed out)
// is served before session/load is tried again: each try can wait 30-60 s.
const agyFallbackReuse = 10 * time.Minute

// agyKeptHistory is an ACP history as the store keeps it.
type agyKeptHistory struct {
	Stamp  string  `json:"stamp"`
	Events []Event `json:"events"`
}

// agyHistoryKeeper keeps ACP histories across restarts: session/load
// replays the whole conversation (seconds for a long one), and the record
// only changes when the conversation does.
type agyHistoryKeeper interface {
	keptAgyHistory(id string) (agyKeptHistory, bool)
	keepAgyHistory(id string, h agyKeptHistory)
}

type storeAgyHistory struct{ s *Store }

func (k storeAgyHistory) keptAgyHistory(id string) (agyKeptHistory, bool) {
	var h agyKeptHistory
	ok := k.s.cacheGet("agy-history:"+id, &h)
	return h, ok
}
func (k storeAgyHistory) keepAgyHistory(id string, h agyKeptHistory) {
	_ = k.s.cacheSet("agy-history:"+id, h)
}

// agyLoad is a history read under way, shared by requests that come
// meanwhile.
type agyLoad struct {
	done   chan struct{}
	events []Event
	source string
	err    error
}

// agyFullTranscript is the log to read a conversation from. agy cuts long
// texts and tool arguments in transcript.jsonl and writes the same records
// whole to transcript_full.jsonl beside it, a moment later; versions without
// that file leave only the short one.
func agyFullTranscript(path string) string {
	full := filepath.Join(filepath.Dir(path), "transcript_full.jsonl")
	if path != "" && regularFile(full) {
		return full
	}
	return path
}

func agyHistoryStamp(transcriptPath, updated string) string {
	stamp := updated
	if transcriptPath != "" {
		if info, err := os.Stat(transcriptPath); err == nil {
			stamp += fmt.Sprintf("|%d:%d", info.Size(), info.ModTime().UnixNano())
		}
	}
	return stamp
}

// agyHistory reads an Antigravity session's history.
// When a turn is actively running in this workbench (own && running) or the
// session is held by an external client (!own && c.Busy(s)), it reads
// agy's log directly instead of spawning a second agy acp process.
// When idle (including when this workbench holds an idle agy acp engine, which
// owns the presence lock itself), it runs a single session/load (without
// session/close) and caches the result so turn-end reconciliation, page
// reopen, and pagination stay fast with full ACP fidelity and consistent keys.
func (c *NativeCatalog) agyHistory(s Session, before string, limit int, own, running bool) (HistoryPage, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	c.mu.Lock()
	path := c.paths[s.ID]
	if path == "" && c.AgyHome != "" {
		path = filepath.Join(c.AgyHome, "brain", s.NativeID, ".system_generated", "logs", "transcript.jsonl")
	}
	stamp := agyHistoryStamp(path, s.Updated)
	// Not part of stamp: kept replays compare that one.
	log := agyHistoryStamp(agyFullTranscript(path), "")
	preferTranscript := (own && running) || (!own && c.Busy(s))
	if c.agyHistoryCache != nil {
		if entry, ok := c.agyHistoryCache[s.ID]; ok {
			// Paginating backwards always serves from the cached snapshot so
			// historyIndex and toolCallId stay consistent across pages.
			fresh := entry.stamp == stamp && (entry.source == "acp" || (entry.log == log &&
				(preferTranscript || (entry.source == "fallback" && time.Since(entry.loaded) < agyFallbackReuse))))
			if before != "" || fresh {
				entry.used = time.Now()
				c.agyHistoryCache[s.ID] = entry
				events := entry.events
				c.mu.Unlock()
				return sliceAgyHistory(events, before, limit), nil
			}
		}
	}
	kept := c.agyKept
	c.mu.Unlock()
	if kept != nil && !preferTranscript {
		if h, ok := kept.keptAgyHistory(s.ID); ok && h.Stamp == stamp {
			c.rememberAgyHistory(s.ID, stamp, log, "acp", h.Events)
			return sliceAgyHistory(h.Events, before, limit), nil
		}
	}
	events, source, err := c.loadAgyHistory(s, path, preferTranscript)
	if err != nil {
		return HistoryPage{}, err
	}
	if source == "acp" && kept != nil {
		kept.keepAgyHistory(s.ID, agyKeptHistory{Stamp: stamp, Events: events})
	}
	c.rememberAgyHistory(s.ID, stamp, log, source, events)
	return sliceAgyHistory(events, before, limit), nil
}

// WarmAgyHistories reads the latest n Antigravity conversations ahead,
// one at a time, shortly after startup: the first open of each would wait
// for agy to replay it. Ones the store already keeps cost nothing.
func (m *Manager) WarmAgyHistories(ctx context.Context, n int) {
	select {
	case <-ctx.Done():
		return
	case <-time.After(10 * time.Second):
	}
	sessions, err := m.catalog.List()
	if err != nil {
		return
	}
	var agy []Session
	for _, s := range sessions {
		if s.Agent == "agy" && !s.Archived {
			agy = append(agy, s)
		}
	}
	sort.SliceStable(agy, func(i, j int) bool { return agy[i].Updated > agy[j].Updated })
	for _, s := range agy[:min(n, len(agy))] {
		if ctx.Err() != nil {
			return
		}
		// A session this workbench runs reads its own way.
		m.mu.Lock()
		r := m.find(s.ID)
		live := r != nil && r.proc != nil
		m.mu.Unlock()
		if !live {
			_, _ = m.catalog.HistoryWithState(s, "", 1, false, false)
		}
	}
}

// loadAgyHistory reads a history once for all the requests that ask for
// it meanwhile (two tabs, a reconcile): one agy acp, not one each.
func (c *NativeCatalog) loadAgyHistory(s Session, path string, preferTranscript bool) ([]Event, string, error) {
	c.mu.Lock()
	if l := c.agyLoading[s.ID]; l != nil {
		c.mu.Unlock()
		<-l.done
		return l.events, l.source, l.err
	}
	if c.agyLoading == nil {
		c.agyLoading = map[string]*agyLoad{}
	}
	l := &agyLoad{done: make(chan struct{})}
	c.agyLoading[s.ID] = l
	c.mu.Unlock()
	l.events, l.source, l.err = c.readAgyHistory(s, path, preferTranscript)
	c.mu.Lock()
	delete(c.agyLoading, s.ID)
	c.mu.Unlock()
	close(l.done)
	return l.events, l.source, l.err
}

// readAgyHistory reads a history: agy's log when agy is busy with the
// session, else a session/load replay (the log when that fails).
func (c *NativeCatalog) readAgyHistory(s Session, path string, preferTranscript bool) ([]Event, string, error) {
	var events []Event
	source := ""
	if preferTranscript {
		fallback, ferr := readAgyTranscriptHistory(path, s)
		if ferr != nil {
			if errors.Is(ferr, os.ErrNotExist) {
				return nil, "", errNoTranscript
			}
			return nil, "", ferr
		}
		events = fallback
		source = "transcript"
	} else {
		err := c.withAgyClient("workbench_history", func(client *agyClient) error {
			cwd := s.Cwd
			if cwd == "" {
				cwd = os.TempDir()
			}
			_, notifs, err := client.request("load", "session/load", map[string]any{
				"sessionId":  s.NativeID,
				"cwd":        cwd,
				"mcpServers": []any{},
			}, true)
			if err != nil {
				return err
			}
			events = coalesceAgyUpdates(s, notifs)
			source = "acp"
			return nil
		})
		if err != nil {
			// Offline or unauthenticated fallback: read the log directly.
			if fallback, ferr := readAgyTranscriptHistory(path, s); ferr == nil {
				events = fallback
				source = "fallback"
			} else {
				return nil, "", err
			}
		}
	}

	return events, source, nil
}

// rememberAgyHistory keeps a history in memory (the latest
// agyHistoryCacheMax sessions).
func (c *NativeCatalog) rememberAgyHistory(id, stamp, log, source string, events []Event) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.agyHistoryCache == nil {
		c.agyHistoryCache = map[string]agyCachedHistory{}
	}
	if _, exists := c.agyHistoryCache[id]; !exists && len(c.agyHistoryCache) >= agyHistoryCacheMax {
		var oldestKey string
		var oldestTime time.Time
		for k, v := range c.agyHistoryCache {
			if oldestKey == "" || v.used.Before(oldestTime) {
				oldestKey, oldestTime = k, v.used
			}
		}
		delete(c.agyHistoryCache, oldestKey)
	}
	now := time.Now()
	c.agyHistoryCache[id] = agyCachedHistory{stamp: stamp, log: log, source: source, events: events, used: now, loaded: now}
}

func sliceAgyHistory(events []Event, before string, limit int) HistoryPage {
	end := len(events)
	if before != "" {
		if n, err := strconv.Atoi(before); err == nil && n >= 0 && n < end {
			end = n
		}
	}
	start := max(0, end-limit)
	page := HistoryPage{Events: events[start:end], HasMore: start > 0}
	if start > 0 {
		page.Before = strconv.Itoa(start)
	}
	if page.Events == nil {
		page.Events = []Event{}
	}
	return page
}

// coalesceAgyUpdates merges consecutive streaming text/thought/user chunks from
// session/load into compact session/update events with deterministic history keys.
func coalesceAgyUpdates(s Session, notifs []map[string]any) []Event {
	var out []map[string]any
	var pendingKind, pendingID string
	var pendingBuf strings.Builder

	flush := func() {
		if pendingKind == "" {
			return
		}
		update := map[string]any{
			"sessionUpdate": pendingKind,
			"content":       map[string]any{"type": "text", "text": pendingBuf.String()},
		}
		// The last of the messages put together: where a fork can end.
		if pendingID != "" {
			update["messageId"] = pendingID
		}
		out = append(out, map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params":  map[string]any{"sessionId": s.NativeID, "update": update},
		})
		pendingKind, pendingID = "", ""
		pendingBuf.Reset()
	}

	for _, n := range notifs {
		u := obj(obj(n["params"])["update"])
		kind := str(u["sessionUpdate"])
		switch kind {
		case "agent_message_chunk", "agent_thought_chunk", "user_message_chunk":
			c := obj(u["content"])
			if str(c["type"]) == "text" || (str(c["type"]) == "" && str(c["text"]) != "") {
				if pendingKind != "" && pendingKind != kind {
					flush()
				}
				pendingKind = kind
				if id := str(u["messageId"]); id != "" {
					pendingID = id
				}
				pendingBuf.WriteString(str(c["text"]))
				continue
			}
			flush()
			out = append(out, n)
		case "usage_update", "available_commands_update", "config_option_update", "current_mode_update", "session_info_update":
			continue
		default:
			flush()
			out = append(out, n)
		}
	}
	flush()

	events := make([]Event, 0, len(out))
	for i, v := range out {
		// Tag a stable ordinal for chunk-based items so pagination merges cleanly.
		if p := obj(v["params"]); p != nil {
			if u := obj(p["update"]); u != nil {
				u["historyIndex"] = i
			}
		}
		b, _ := json.Marshal(boundJSON(v))
		events = append(events, Event{Session: s.ID, Kind: "native", Data: b})
	}
	return events
}

// stripAgyUserTags unwraps <USER_REQUEST>...</USER_REQUEST> when present in
// Antigravity's transcript.jsonl USER_INPUT entries.
func stripAgyUserTags(text string) string {
	const openTag, closeTag = "<USER_REQUEST>", "</USER_REQUEST>"
	if i := strings.Index(text, openTag); i >= 0 {
		rest := text[i+len(openTag):]
		if j := strings.Index(rest, closeTag); j >= 0 {
			return strings.TrimSpace(rest[:j])
		}
	}
	return strings.TrimSpace(text)
}

// readAgyTranscriptHistory converts agy's log (path is its transcript.jsonl;
// the full one beside it is read when there is one) into ACP-shaped
// session/update events when agy acp session/load is unavailable.
func readAgyTranscriptHistory(path string, s Session) ([]Event, error) {
	f, err := os.Open(agyFullTranscript(path))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var events []Event
	var pendingCalls []string
	idx := 0
	emit := func(createdAt string, update map[string]any) {
		update["historyIndex"] = idx
		idx++
		v := map[string]any{
			"jsonrpc": "2.0",
			"method":  "session/update",
			"params": map[string]any{
				"sessionId": s.NativeID,
				"update":    update,
			},
		}
		b, _ := json.Marshal(boundJSON(v))
		events = append(events, Event{Session: s.ID, Kind: "native", Data: b, Time: createdAt})
	}
	scan := newLineReader(f)
	for scan.Scan() {
		var row map[string]any
		if json.Unmarshal(scan.Bytes(), &row) != nil {
			continue
		}
		createdAt := str(row["created_at"])
		stepIndex := int(num(row["step_index"]))
		switch str(row["type"]) {
		case "USER_INPUT":
			pendingCalls = nil
			txt := stripAgyUserTags(str(row["content"]))
			if txt != "" {
				emit(createdAt, map[string]any{
					"sessionUpdate": "user_message_chunk",
					"content":       map[string]any{"type": "text", "text": txt},
				})
			}
		case "PLANNER_RESPONSE":
			pendingCalls = nil
			if th := strings.TrimSpace(str(row["thinking"])); th != "" {
				emit(createdAt, map[string]any{
					"sessionUpdate": "agent_thought_chunk",
					"content":       map[string]any{"type": "text", "text": th},
				})
			}
			if txt := strings.TrimSpace(str(row["content"])); txt != "" {
				emit(createdAt, map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": txt},
				})
			}
			for j, raw := range asList(row["tool_calls"]) {
				tc := obj(raw)
				callID := fmt.Sprintf("step_%d_call_%d", stepIndex, j)
				pendingCalls = append(pendingCalls, callID)
				name := str(tc["name"])
				emit(createdAt, map[string]any{
					"sessionUpdate": "tool_call",
					"toolCallId":    callID,
					"name":          name,
					"title":         name,
					"args":          tc["args"],
					"status":        "completed",
				})
			}
		case "GENERIC":
			if len(pendingCalls) > 0 {
				callID := pendingCalls[0]
				pendingCalls = pendingCalls[1:]
				emit(createdAt, map[string]any{
					"sessionUpdate": "tool_call_update",
					"toolCallId":    callID,
					"status":        "completed",
					"content":       []any{map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": str(row["content"])}}},
				})
			}
		}
	}
	return events, scan.Err()
}

// agyUsageLine reports whether a transcript.jsonl line carries token usage.
func agyUsageLine(line []byte) bool {
	return bytes.Contains(line, []byte(`"PLANNER_RESPONSE"`))
}

func (u *usageScan) addAgy(line []byte) {
	if !agyUsageLine(line) {
		return
	}
	var v struct {
		Type            string  `json:"type"`
		Model           string  `json:"model"`
		InputTokens     float64 `json:"input_tokens"`
		CacheReadTokens float64 `json:"cache_read_tokens"`
		OutputTokens    float64 `json:"output_tokens"`
	}
	if json.Unmarshal(line, &v) != nil || v.Type != "PLANNER_RESPONSE" {
		return
	}
	t := &u.t
	if v.Model != "" {
		m, e := agySplitModelEffort(v.Model)
		t.Effective.Model = m
		if e != "" {
			t.Effective.Effort = e
		}
	}
	if v.InputTokens == 0 && v.OutputTokens == 0 && v.CacheReadTokens == 0 {
		return
	}
	if t.Total == nil {
		t.Total = map[string]any{}
	}
	add := func(k string, n float64) {
		old, _ := t.Total[k].(float64)
		t.Total[k] = old + n
	}
	add("input_tokens", v.InputTokens)
	add("output_tokens", v.OutputTokens)
	add("cache_read_input_tokens", v.CacheReadTokens)
	t.Last = map[string]any{
		"input_tokens":            v.InputTokens,
		"output_tokens":           v.OutputTokens,
		"cache_read_input_tokens": v.CacheReadTokens,
	}
	if used := v.InputTokens + v.CacheReadTokens; used > 0 {
		t.Context = map[string]any{"used": used, "estimated": false}
	}
}

// agyExternalApply updates activityState from one transcript.jsonl line.
func (st *activityState) applyAgy(line []byte) {
	if !bytes.Contains(line, []byte(`"USER_INPUT"`)) && !bytes.Contains(line, []byte(`"PLANNER_RESPONSE"`)) && !bytes.Contains(line, []byte(`"GENERIC"`)) {
		return
	}
	var v struct {
		Type      string `json:"type"`
		Status    string `json:"status"`
		CreatedAt string `json:"created_at"`
		ToolCalls []any  `json:"tool_calls"`
	}
	if json.Unmarshal(line, &v) != nil {
		return
	}
	switch v.Type {
	case "USER_INPUT":
		st.running, st.since, st.decided = true, v.CreatedAt, true
	case "PLANNER_RESPONSE":
		if len(v.ToolCalls) > 0 || (v.Status != "" && v.Status != "DONE") {
			st.running = true
		} else {
			st.running, st.since, st.decided = false, "", true
		}
	case "GENERIC":
		st.running = true
	}
}

// parseAgyModels parses `agy models` output into workbench model entries grouped
// by base model with their supported effort levels.
func parseAgyModels(raw string) []any {
	effortRank := map[string]int{"low": 1, "medium": 2, "high": 3, "xhigh": 4, "max": 5}
	type entry struct {
		id      string
		name    string
		efforts map[string]bool
	}
	order := []string{}
	byID := map[string]*entry{}
	defaultEffort := ""
	clean := stripANSI(raw)
	for _, line := range strings.Split(clean, "\n") {
		// Spinner frames precede the first real line separated by \r.
		if i := strings.LastIndex(line, "\r"); i >= 0 {
			line = line[i+1:]
		}
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "Fetching") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		fullID := fields[0]
		display := strings.TrimSpace(strings.TrimPrefix(line, fullID))
		if strings.ContainsAny(fullID, " \t:") || !strings.Contains(fullID, "-") {
			continue
		}
		base, effort := agySplitModelEffort(fullID)
		if effort != "" {
			// Strip trailing "(High)" / "(XHigh)" / "(Medium)" / "(Low)" / "(Max)" from display name.
			for _, tag := range []string{" (Low)", " (Medium)", " (High)", " (XHigh)", " (Max)"} {
				display = strings.TrimSuffix(display, tag)
			}
		}
		e, ok := byID[base]
		if !ok {
			e = &entry{id: base, name: display, efforts: map[string]bool{}}
			byID[base] = e
			order = append(order, base)
			if len(order) == 1 {
				defaultEffort = effort
			}
		}
		if effort != "" {
			e.efforts[effort] = true
		}
	}
	out := make([]any, 0, len(order))
	for i, id := range order {
		e := byID[id]
		m := map[string]any{
			"id":          e.id,
			"displayName": e.name,
			"isDefault":   i == 0,
		}
		// The first line is the CLI default model at its default effort.
		// agy keeps the effort across model switches, so other models have no
		// default of their own.
		if i == 0 && defaultEffort != "" {
			m["defaultReasoningEffort"] = defaultEffort
		}
		if len(e.efforts) > 0 {
			levels := make([]string, 0, len(e.efforts))
			for lvl := range e.efforts {
				levels = append(levels, lvl)
			}
			sort.Slice(levels, func(a, b int) bool { return effortRank[levels[a]] < effortRank[levels[b]] })
			m["supportedEffortLevels"] = levels
		}
		out = append(out, m)
	}
	return out
}

// agyDefaultEffort is the effort agy starts a session at: the CLI default
// (the first model's), when the chosen model supports it.
func agyDefaultEffort(models []any, model string) string {
	if len(models) == 0 {
		return ""
	}
	effort := str(obj(models[0])["defaultReasoningEffort"])
	if effort == "" {
		return ""
	}
	for _, raw := range models {
		m := obj(raw)
		if str(m["id"]) != model {
			continue
		}
		levels, _ := m["supportedEffortLevels"].([]string)
		if slices.Contains(levels, effort) {
			return effort
		}
		return ""
	}
	return ""
}

func probeAgyModels(ctx context.Context, run agentRun, cwd string) ([]any, error) {
	cmd := run.commandContext(ctx, "models")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	return parseAgyModels(string(out)), nil
}

func probeAgyUsage(ctx context.Context, run agentRun, cwd string) (map[string]any, error) {
	cmd := run.commandContext(ctx, "usage", "--json")
	cmd.Dir = cwd
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var env struct {
		Status  string `json:"status"`
		Command struct {
			Name string         `json:"name"`
			Data map[string]any `json:"data"`
		} `json:"command"`
	}
	if err := json.Unmarshal(out, &env); err != nil {
		return nil, err
	}
	if len(env.Command.Data) == 0 {
		return nil, errors.New("agy usage returned no quota data")
	}
	return env.Command.Data, nil
}

// agyCleanConversations deletes saved Antigravity conversations on disk via
// `agy conversations clean --yes <id...>`, then their brain/<id> folders,
// which clean leaves behind (transcripts, step outputs).
func (m *Manager) agyCleanConversations(ids []string) error {
	if len(ids) == 0 {
		return nil
	}
	run, err := m.cli("agy")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	args := append([]string{"conversations", "clean", "--yes"}, ids...)
	out, err := run.commandContext(ctx, args...).CombinedOutput()
	if err != nil {
		msg := strings.TrimSpace(stripANSI(string(out)))
		if msg != "" {
			return fmt.Errorf("agy conversations clean: %s", clip(msg, 200))
		}
		return err
	}
	removeAgyBrains(m.catalog.AgyHome, ids)
	return nil
}

// removeAgyBrains removes brain/<id> for each conversation id, skipping ids
// that are not a plain folder name.
func removeAgyBrains(home string, ids []string) {
	if home == "" {
		return
	}
	for _, id := range ids {
		if id == "" || id == "." || id == ".." || filepath.Base(id) != id || strings.ContainsAny(id, `/\`) {
			continue
		}
		_ = os.RemoveAll(filepath.Join(home, "brain", id))
	}
}
