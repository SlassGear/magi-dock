package workbench

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/klauspost/compress/zstd"
)

// dsh's records: $DSH_HOME/sessions/--<folder>--/<session>/, each with
// session.v<N>.jsonl.zstd (a header line, then one event a line) and
// session.lock, locked while a dsh has the session open. dsh appends whole
// zstd frames, so a record read before is read on from where it ended.

// dshRecordVersion is the record format this reads.
const dshRecordVersion = 4

var dshRecordName = regexp.MustCompile(`^session\.v(\d+)\.jsonl\.zstd$`)

var errDshRewritten = errors.New("the dsh record was written anew")

// dshReader reads a record's lines, each once.
type dshReader struct {
	path   string
	offset int64
	rest   []byte
}

// zstdFrame is the length of the zstd frame at the start of b, 0 while it is
// incomplete.
func zstdFrame(b []byte) (int, error) {
	var h zstd.Header
	if err := h.Decode(b); err != nil {
		if errors.Is(err, io.ErrUnexpectedEOF) {
			return 0, nil
		}
		return 0, err
	}
	if h.Skippable {
		n := h.HeaderSize + int(h.SkippableSize)
		if n > len(b) {
			return 0, nil
		}
		return n, nil
	}
	at := h.HeaderSize
	for {
		if at+3 > len(b) {
			return 0, nil
		}
		block := int(b[at]) | int(b[at+1])<<8 | int(b[at+2])<<16
		at += 3
		if size := block >> 3; block>>1&3 == 1 {
			at++ // one byte, repeated
		} else {
			at += size
		}
		if block&1 == 1 {
			break
		}
	}
	if h.HasCheckSum {
		at += 4
	}
	if at > len(b) {
		return 0, nil
	}
	return at, nil
}

// dshDecoder decodes frames; it is safe for use by several readers at once.
var dshDecoder = sync.OnceValues(func() (*zstd.Decoder, error) {
	return zstd.NewReader(nil, zstd.WithDecoderConcurrency(1), zstd.WithDecoderLowmem(true), zstd.WithDecoderMaxMemory(1<<30))
})

// next calls fn with each line written since the last call. A frame still
// being written waits for the next one. fn must not keep the line.
func (r *dshReader) next(fn func(line []byte)) error {
	f, err := os.Open(r.path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() < r.offset {
		return errDshRewritten
	}
	if info.Size() == r.offset {
		return nil
	}
	dec, err := dshDecoder()
	if err != nil {
		return err
	}
	b := make([]byte, info.Size()-r.offset)
	n, err := f.ReadAt(b, r.offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	b = b[:n]
	var plain []byte
	for len(b) > 0 {
		size, err := zstdFrame(b)
		if err != nil {
			if r.offset > 0 {
				return errDshRewritten
			}
			return fmt.Errorf("unreadable dsh record: %w", err)
		}
		if size == 0 {
			return nil
		}
		if plain, err = dec.DecodeAll(b[:size], plain[:0]); err != nil {
			return fmt.Errorf("unreadable dsh record: %w", err)
		}
		b, r.offset = b[size:], r.offset+int64(size)
		for data := plain; ; {
			line, more, ok := bytes.Cut(data, []byte{'\n'})
			if !ok {
				r.rest = append(r.rest, data...)
				break
			}
			if len(r.rest) > 0 {
				line = append(r.rest, line...)
				r.rest = nil
			}
			if len(line) > 0 {
				fn(line)
			}
			data = more
		}
	}
	return nil
}

// dshLineType is an event's kind, read without decoding the line: dsh writes
// it first.
func dshLineType(line []byte) string {
	const head = `{"type":"`
	if !bytes.HasPrefix(line, []byte(head)) {
		return ""
	}
	kind, _, _ := bytes.Cut(line[len(head):], []byte{'"'})
	return string(kind)
}

// dshFile is what the session list needs of a record, for its size and time.
type dshFile struct {
	Size    int64  `json:"size"`
	Mod     int64  `json:"mod"`
	Offset  int64  `json:"offset"`
	Rest    []byte `json:"rest,omitempty"`
	Version int    `json:"version"`
	ID      string `json:"id"`
	Cwd     string `json:"cwd"`
	Parent  string `json:"parent,omitempty"`
	Origin  string `json:"origin,omitempty"`
	Title   string `json:"title,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
	Running bool   `json:"running,omitempty"`
	Since   string `json:"since,omitempty"`
	// When the last event was written.
	Last float64 `json:"last,omitempty"`
}

// read brings e up to date with the record at path.
func (e *dshFile) read(path string) error {
	r := &dshReader{path: path, offset: e.Offset, rest: e.Rest}
	err := r.next(e.line)
	if errors.Is(err, errDshRewritten) {
		*e = dshFile{}
		r = &dshReader{path: path}
		err = r.next(e.line)
	}
	e.Offset, e.Rest = r.offset, r.rest
	return err
}

func (e *dshFile) line(line []byte) {
	kind := dshLineType(line)
	switch kind {
	case "session", "session/title", "turn/start", "turn/end", "subagent/descriptor":
	case "user/message":
		if e.Prompt != "" {
			return
		}
	default:
		return
	}
	v, err := dshDecode(line)
	if err != nil {
		return
	}
	d := obj(v["data"])
	switch kind {
	case "session":
		e.Version, e.ID, e.Cwd = int(num(v["version"])), str(v["id"]), str(v["cwd"])
		e.Parent, e.Origin = str(v["parentSession"]), str(v["origin"])
		e.Last = num(v["createdAt"])
		return
	case "session/title":
		e.Title = str(d["title"])
	case "subagent/descriptor":
		for _, k := range []string{"label", "description", "name"} {
			if s := str(d[k]); s != "" && e.Title == "" {
				e.Title = s
			}
		}
	case "turn/start":
		e.Running, e.Since = true, dshTime(v["time"])
	case "turn/end":
		e.Running, e.Since = false, ""
	case "user/message":
		kind := str(obj(d["source"])["kind"])
		if kind != "user" && !(e.Origin == "subagent" && kind == "agent-message") {
			return
		}
		for _, c := range asList(d["content"]) {
			if t := sessionTitle(str(obj(c)["text"])); t != "" {
				e.Prompt = t
				break
			}
		}
		if e.Prompt == "" {
			e.Prompt = "Image"
		}
	}
	e.Last = max(e.Last, num(v["time"]))
}

// dshIndexKeeper keeps the list's readings across restarts: the first
// reading of a record reads all of it.
type dshIndexKeeper interface {
	dshIndex() map[string]dshFile
	keepDshIndex(map[string]dshFile)
}

type storeDshIndex struct{ s *Store }

func (k storeDshIndex) dshIndex() map[string]dshFile {
	out := map[string]dshFile{}
	k.s.cacheGet("dsh-index", &out)
	return out
}

func (k storeDshIndex) keepDshIndex(v map[string]dshFile) { _ = k.s.cacheSet("dsh-index", v) }

// dshRecordIn is the record in a session's folder: the newest format's.
func dshRecordIn(dir string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	best, name := -1, ""
	for _, e := range entries {
		if m := dshRecordName.FindStringSubmatch(e.Name()); m != nil {
			if v, _ := strconv.Atoi(m[1]); v > best {
				best, name = v, e.Name()
			}
		}
	}
	return filepath.Join(dir, name), name != ""
}

// dshRowsLocked reads the records that are new or changed (c.mu held).
func (c *NativeCatalog) dshRowsLocked() bool {
	if c.DshHome == "" {
		return false
	}
	if c.dshFiles == nil {
		c.dshFiles = map[string]dshFile{}
		if c.dshKept != nil {
			c.dshFiles = c.dshKept.dshIndex()
		}
	}
	seen := make(map[string]dshFile, len(c.dshFiles))
	changed := c.dshRows == nil
	dirs, _ := filepath.Glob(filepath.Join(c.DshHome, "sessions", "*", "*"))
	for _, dir := range dirs {
		path, ok := dshRecordIn(dir)
		if !ok {
			// Opened, but nothing written yet.
			continue
		}
		info, err := os.Stat(path)
		if err != nil {
			continue
		}
		e, had := c.dshFiles[path]
		if !had || e.Size != info.Size() || e.Mod != info.ModTime().UnixNano() {
			err := e.read(path)
			e.Size, e.Mod = info.Size(), info.ModTime().UnixNano()
			if errors.As(err, new(*fs.PathError)) {
				// Not read, for now: tried again with the next list.
				e.Size, e.Mod = 0, 0
			}
			changed = true
		}
		seen[path] = e
	}
	if !changed && len(seen) == len(c.dshFiles) {
		return false
	}
	c.dshFiles = seen
	if c.dshKept != nil && time.Since(c.dshSaved) > 30*time.Second {
		c.dshKept.keepDshIndex(seen)
		c.dshSaved = time.Now()
	}
	rows, paths := []Session{}, map[string]string{}
	for path, e := range seen {
		// A side chat shows beside its session, not in the list.
		if e.ID == "" || e.Cwd == "" || e.Origin == "side" || (e.Prompt == "" && e.Title == "") {
			continue
		}
		s := Session{
			Agent:    "dsh",
			NativeID: e.ID,
			ID:       nativeKey("dsh", e.ID),
			Cwd:      e.Cwd,
			Title:    e.Title,
			Updated:  time.UnixMilli(int64(e.Last)).UTC().Format(time.RFC3339),
			Status:   "sleeping",
			Source:   "cli",
		}
		if s.Title == "" {
			s.Title = e.Prompt
		}
		if e.Origin == "subagent" && e.Parent != "" {
			s.ParentID, s.Source, s.ReadOnly = nativeKey("dsh", e.Parent), "subagent", true
		}
		rows = append(rows, s)
		paths[s.ID] = path
	}
	c.dshRows, c.dshPaths = rows, paths
	return true
}

// dshLock is the file a dsh locks while it has the session open.
func (c *NativeCatalog) dshLock(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dshLockLocked(id)
}

func (c *NativeCatalog) dshLockLocked(id string) string {
	path := c.dshPaths[id]
	if path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(path), "session.lock")
}

// dshHeldBy counts the sessions pid has open.
func (c *NativeCatalog) dshHeldBy(pid int) int {
	c.mu.Lock()
	var dirs []string
	for _, path := range c.dshPaths {
		dirs = append(dirs, filepath.Dir(path))
	}
	c.mu.Unlock()
	n := 0
	for _, dir := range dirs {
		lock := filepath.Join(dir, "session.lock")
		if !fileLocked(lock) {
			continue
		}
		if held, err := lockHolders(dir); err == nil && held["session.lock"] == pid {
			n++
		}
	}
	return n
}

// dshRunning is whether a turn runs in the session, by its record.
func (c *NativeCatalog) dshRunning(id string) (bool, string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	path := c.dshPaths[id]
	e, ok := c.dshFiles[path]
	if !ok {
		return false, ""
	}
	if info, err := os.Stat(path); err == nil && (info.Size() != e.Size || info.ModTime().UnixNano() != e.Mod) {
		_ = e.read(path)
		// Size and time stay: the list has yet to take the change in.
		c.dshFiles[path] = e
	}
	return e.Running, e.Since
}

// dshRecord is a record as read for the page: its rows and its figures, kept
// up to date by reading on. The latest dshRecordsKept are held while pages
// look at them.
type dshRecord struct {
	mu     sync.Mutex
	reader dshReader
	view   *dshTranscript
	events []Event
	usage  Telemetry
	total  map[string]float64
	used   time.Time // under NativeCatalog.mu
}

const dshRecordsKept = 4

func (d *dshRecord) reset(path, native string) {
	d.reader = dshReader{path: path}
	d.view, d.events = newDshTranscript(native), nil
	d.usage, d.total = Telemetry{Effective: Options{Mode: "default"}, Scope: "Native CLI session totals"}, map[string]float64{}
}

// dshRead is the session's record, read to its end. The caller unlocks it.
func (c *NativeCatalog) dshRead(s Session) (*dshRecord, error) {
	c.mu.Lock()
	path, version := c.dshPathLocked(s.ID, s.NativeID)
	if path == "" {
		c.mu.Unlock()
		return nil, errNoTranscript
	}
	if version != dshRecordVersion {
		c.mu.Unlock()
		return nil, dshVersionError(version)
	}
	d := c.dshRecords[s.ID]
	if d == nil || d.reader.path != path {
		if c.dshRecords == nil {
			c.dshRecords = map[string]*dshRecord{}
		}
		d = &dshRecord{}
		d.reset(path, s.NativeID)
		c.dshRecords[s.ID] = d
		for len(c.dshRecords) > dshRecordsKept {
			oldest := ""
			for id, x := range c.dshRecords {
				if id != s.ID && (oldest == "" || x.used.Before(c.dshRecords[oldest].used)) {
					oldest = id
				}
			}
			delete(c.dshRecords, oldest)
		}
	}
	d.used = time.Now()
	c.mu.Unlock()
	d.mu.Lock()
	add := func(line []byte) { d.line(s, line) }
	err := d.reader.next(add)
	if errors.Is(err, errDshRewritten) {
		d.reset(path, s.NativeID)
		err = d.reader.next(add)
	}
	if err != nil {
		d.mu.Unlock()
		return nil, err
	}
	return d, nil
}

// dshPathLocked is a session's record and its format. The list is read only
// every few seconds, so a newer session is looked for by its id (c.mu held).
func (c *NativeCatalog) dshPathLocked(id, native string) (string, int) {
	if path := c.dshPaths[id]; path != "" {
		return path, c.dshFiles[path].Version
	}
	if c.DshHome == "" || !dshSessionID.MatchString(native) {
		return "", 0
	}
	dirs, _ := filepath.Glob(filepath.Join(c.DshHome, "sessions", "*", native))
	for _, dir := range dirs {
		if path, ok := dshRecordIn(dir); ok {
			var e dshFile
			_ = e.read(path)
			return path, e.Version
		}
	}
	return "", 0
}

func dshVersionError(version int) error {
	if version < dshRecordVersion {
		return fmt.Errorf("this session was recorded by an older dsh (format %d); open it once with dsh %s to convert it", version, dshVersions)
	}
	return fmt.Errorf("this session was recorded by a newer dsh (format %d), which this Magi Dock cannot read yet", version)
}

func (d *dshRecord) line(s Session, line []byte) {
	v, err := dshDecode(line)
	if err != nil {
		return
	}
	data := obj(v["data"])
	switch str(v["type"]) {
	case "assistant/message":
		u := obj(data["usage"])
		for k, n := range map[string]string{"input_tokens": "inputTokens", "output_tokens": "outputTokens", "cache_read_input_tokens": "cacheReadTokens", "cache_creation_input_tokens": "cacheWriteTokens"} {
			d.total[k] += num(u[n])
		}
		d.usage.Total, d.usage.Last = map[string]any{}, map[string]any{
			"input_tokens": num(u["inputTokens"]), "output_tokens": num(u["outputTokens"]),
			"cache_read_input_tokens": num(u["cacheReadTokens"]), "cache_creation_input_tokens": num(u["cacheWriteTokens"]),
		}
		for k, n := range d.total {
			d.usage.Total[k] = n
		}
		var window any
		if d.usage.Context != nil {
			window = d.usage.Context["window"]
		}
		if used := num(u["inputTokens"]) + num(u["cacheReadTokens"]) + num(u["cacheWriteTokens"]); used > 0 {
			d.usage.Context = withWindow(map[string]any{"used": used, "estimated": false}, window)
		}
		d.usage.Updated = dshTime(v["time"])
	case "request/context":
		if w := num(data["contextWindow"]); w > 0 {
			d.usage.Context = withWindow(d.usage.Context, w)
		}
	case "model/selection":
		d.usage.Effective.Model, d.usage.Effective.Effort = dshModel(data), str(data["reasoningEffort"])
	case "request/header":
		config := obj(obj(data["header"])["config"])
		if id := dshModel(config); id != "" {
			d.usage.Effective.Model, d.usage.Effective.Effort = id, str(config["reasoningEffort"])
		}
	case "permission/preset":
		d.usage.Effective.Permissions = str(data["preset"])
	case "plan/mode":
		d.usage.Effective.Mode = map[bool]string{true: "plan", false: "default"}[data["active"] == true]
	}
	for _, row := range d.view.show(v) {
		b, _ := json.Marshal(boundJSON(row.data))
		d.events = append(d.events, Event{Session: s.ID, Kind: row.kind, Data: b, Time: row.time})
	}
}

// dshHistory is a page of the session's transcript.
func (c *NativeCatalog) dshHistory(s Session, before string, limit int) (HistoryPage, error) {
	if limit <= 0 || limit > 200 {
		limit = 80
	}
	d, err := c.dshRead(s)
	if err != nil {
		return HistoryPage{}, err
	}
	page := sliceAgyHistory(d.events, before, limit)
	page.Events = append([]Event{}, page.Events...)
	d.mu.Unlock()
	page.Events = c.dshComplete(s, page.Events)
	return page, nil
}

// dshTail is the transcript's newest rows, for a session followed while
// another program runs it.
func (c *NativeCatalog) dshTail(s Session, limit int) ([]Event, error) {
	page, err := c.dshHistory(s, "", limit)
	return page.Events, err
}

// dshUsage is what the record says of tokens, context and settings.
func (c *NativeCatalog) dshUsage(s Session) (Telemetry, error) {
	d, err := c.dshRead(s)
	if err != nil {
		return Telemetry{}, err
	}
	defer d.mu.Unlock()
	return d.usage, nil
}

// dshComplete puts in what rows only name: images, what turns changed, and the steps of the
// subagents started on the page.
func (c *NativeCatalog) dshComplete(s Session, events []Event) []Event {
	budget := subagentPageBytes
	out := make([]Event, 0, len(events))
	for _, e := range events {
		if e.Kind == "changes" {
			var v struct{ ID string }
			_ = json.Unmarshal(e.Data, &v)
			if c.dshChanges != nil {
				if e.Data = c.dshChanges(s.ID, v.ID); e.Data != nil {
					out = append(out, e)
				}
			}
			continue
		}
		if e.Kind != "native" {
			out = append(out, e)
			continue
		}
		if bytes.Contains(e.Data, []byte(`"attachment"`)) {
			var v any
			if json.Unmarshal(e.Data, &v) == nil {
				e.Data, _ = json.Marshal(dshImages(c.dshHomeNow(), v))
			}
		}
		out = append(out, e)
		if bytes.Contains(e.Data, []byte(`"childSession"`)) {
			var v map[string]any
			_ = json.Unmarshal(e.Data, &v)
			u := obj(obj(v["params"])["update"])
			out = append(out, c.dshChildSteps(s, str(u["childSession"]), str(u["toolCallId"]), &budget)...)
		}
	}
	return out
}

func (c *NativeCatalog) dshHomeNow() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.DshHome
}

var dshAttachmentID = regexp.MustCompile(`^sha256:([0-9a-f]{64})$`)

// dshImages puts the images rows name by their attachment into them, as
// images inlined by the other agents are: a large one is only mentioned.
func dshImages(home string, v any) any {
	switch x := v.(type) {
	case []any:
		for i := range x {
			x[i] = dshImages(home, x[i])
		}
	case map[string]any:
		id := dshAttachmentID.FindStringSubmatch(str(x["attachment"]))
		if str(x["type"]) != "image" || id == nil {
			for k := range x {
				x[k] = dshImages(home, x[k])
			}
			return x
		}
		mime := str(x["mimeType"])
		if _, ok := uploadExt[mime]; !ok {
			return map[string]any{"type": "image", "omitted": true, "media_type": mime}
		}
		raw, err := os.ReadFile(filepath.Join(home, "attachments", "v1", "objects", id[1][:2], id[1]))
		if err != nil {
			return map[string]any{"type": "image", "omitted": true, "media_type": mime}
		}
		return boundImage(map[string]any{"type": "image", "mimeType": mime, "data": base64.StdEncoding.EncodeToString(raw)})
	}
	return v
}

// dshChildSteps are a subagent's latest tool calls as lines under the call
// that started it, within budget bytes.
func (c *NativeCatalog) dshChildSteps(s Session, child, call string, budget *int) []Event {
	id := nativeKey("dsh", child)
	c.mu.Lock()
	path, version := c.dshPathLocked(id, child)
	c.mu.Unlock()
	if path == "" || version != dshRecordVersion {
		return nil
	}
	view := newDshTranscript(child)
	var lines []Event
	r := dshReader{path: path}
	_ = r.next(func(line []byte) {
		if kind := dshLineType(line); kind != "tool/call" && kind != "tool/result" {
			return
		}
		v, err := dshDecode(line)
		if err != nil {
			return
		}
		for _, row := range view.show(v) {
			if u := dshChildLine(row, call); u != nil {
				b, _ := json.Marshal(u)
				lines = append(lines, Event{Session: s.ID, Kind: "native", Data: b, Time: row.time})
			}
		}
		// A call and its result each have a line.
		if len(lines) > 4*subagentTools {
			lines = append([]Event{}, lines[len(lines)-2*subagentTools:]...)
		}
	})
	if len(lines) > 2*subagentTools {
		lines = lines[len(lines)-2*subagentTools:]
	}
	start := len(lines)
	for start > 0 && len(lines[start-1].Data) <= *budget {
		start--
		*budget -= len(lines[start].Data)
	}
	return lines[start:]
}

// deleteDshRecord removes a session's own folder, once no dsh has it open.
// dsh has no way to delete a session.
func (c *NativeCatalog) deleteDshRecord(s Session) error {
	c.mu.Lock()
	home := c.DshHome
	path, _ := c.dshPathLocked(s.ID, s.NativeID)
	c.mu.Unlock()
	if path == "" {
		return errors.New("session record not found")
	}
	dir := filepath.Dir(path)
	// Only ever a session's folder: <home>/sessions/<project>/<id>.
	if filepath.Base(dir) != s.NativeID || filepath.Dir(filepath.Dir(dir)) != filepath.Join(home, "sessions") {
		return errors.New("unexpected place for a dsh session; not deleted")
	}
	if fileLocked(filepath.Join(dir, "session.lock")) {
		return conflictError{"the session is open in another program; close it there first"}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	c.mu.Lock()
	delete(c.dshRecords, s.ID)
	c.updated = time.Time{}
	c.mu.Unlock()
	return nil
}
