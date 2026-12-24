package workbench

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// The newest page of a conversation is kept compressed in memory as it was
// last read, so opening the session shows it at once while the record is
// read again. It is only ever the first thing shown: the record's own page
// replaces it. Nothing is written to disk, and no record is read or engine
// started for it.
const (
	historyKeptPage  = 2 << 20
	historyKeptTotal = 16 << 20
)

// keptPages are the pages kept, by session; its own lock, taken last.
type keptPages struct {
	mu    sync.Mutex
	pages map[string]keptPage
	size  int
	// Sessions deleted so far: a page read before its session was deleted
	// is not kept after.
	deleted int64
}

type keptPage struct {
	gz   []byte
	sum  [sha256.Size]byte
	used time.Time
}

// inlineMedia is how long a string in an image has to be to hold its data.
const inlineMedia = 1024

// withoutImages is a record with the images it holds left out: the page
// loads them with the record, when they come into view.
func withoutImages(raw json.RawMessage) json.RawMessage {
	if len(raw) < inlineMedia || !bytes.Contains(raw, []byte(`mage"`)) {
		return raw
	}
	var v any
	if json.Unmarshal(raw, &v) != nil {
		return raw
	}
	changed := false
	var holds func(v any) bool
	holds = func(v any) bool {
		switch x := v.(type) {
		case string:
			return len(x) > inlineMedia
		case map[string]any:
			for _, e := range x {
				if holds(e) {
					return true
				}
			}
		}
		return false
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			if kind := str(x["type"]); (kind == "image" || kind == "inputImage") && holds(x) {
				changed = true
				return map[string]any{"type": kind, "omitted": true, "later": true}
			}
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	v = walk(v)
	if !changed {
		return raw
	}
	b, err := json.Marshal(v)
	if err != nil {
		return raw
	}
	return b
}

func (k *keptPages) deletions() int64 {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.deleted
}

// keep keeps a session's newest page; since is what deletions said before
// it was read.
func (k *keptPages) keep(id string, page HistoryPage, since int64) error {
	events := make([]Event, len(page.Events))
	for i, e := range page.Events {
		e.Data = withoutImages(e.Data)
		events[i] = e
	}
	page.Events = events
	raw, err := json.Marshal(page)
	if err != nil {
		return err
	}
	sum := sha256.Sum256(raw)
	k.mu.Lock()
	had, ok := k.pages[id]
	if ok && had.sum == sum {
		had.used = time.Now()
		k.pages[id] = had
		k.mu.Unlock()
		return nil
	}
	k.mu.Unlock()
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed)
	if _, err := z.Write(raw); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.deleted != since {
		return nil
	}
	// The one before is outdated, even when this one is too large.
	k.dropLocked(id)
	if buf.Len() > historyKeptPage {
		return nil
	}
	if k.pages == nil {
		k.pages = map[string]keptPage{}
	}
	// A copy of the exact size: the buffer has room to spare.
	k.pages[id] = keptPage{gz: bytes.Clone(buf.Bytes()), sum: sum, used: time.Now()}
	k.size += buf.Len()
	for k.size > historyKeptTotal {
		oldest := ""
		for other, p := range k.pages {
			if oldest == "" || p.used.Before(k.pages[oldest].used) {
				oldest = other
			}
		}
		k.dropLocked(oldest)
	}
	return nil
}

func (k *keptPages) dropLocked(id string) {
	k.size -= len(k.pages[id].gz)
	delete(k.pages, id)
}

func (k *keptPages) drop(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dropLocked(id)
}

// forget drops a deleted session's page.
func (k *keptPages) forget(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.deleted++
	k.dropLocked(id)
}

// get is a session's kept page, compressed.
func (k *keptPages) get(id string) ([]byte, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	p, ok := k.pages[id]
	if ok {
		p.used = time.Now()
		k.pages[id] = p
	}
	return p.gz, ok
}

// keptHistory answers with a session's kept page, 204 without one.
func (m *Manager) keptHistory(w http.ResponseWriter, r *http.Request, id string) {
	m.mu.Lock()
	if rt := m.find(id); rt != nil {
		id = rt.session.ID
	}
	m.mu.Unlock()
	page, ok := m.kept.get(id)
	if !ok {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Add("Vary", "Accept-Encoding")
	if strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		w.Header().Set("Content-Encoding", "gzip")
		_, _ = w.Write(page)
		return
	}
	z, err := gzip.NewReader(bytes.NewReader(page))
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	_, _ = io.Copy(w, z)
}

// tidyHistoryPages drops the pages of sessions neither pinned nor active.
func (m *Manager) tidyHistoryPages() error {
	list, err := m.NativeList()
	if err != nil {
		return err
	}
	keep := map[string]bool{}
	for _, id := range m.Prefs().PinnedSessions {
		keep[id] = true
	}
	for _, s := range list {
		if s.Attention != "" || (s.Status != "sleeping" && s.Status != "stopped") {
			keep[s.ID] = true
		}
	}
	m.kept.mu.Lock()
	defer m.kept.mu.Unlock()
	for id := range m.kept.pages {
		if !keep[id] {
			m.kept.dropLocked(id)
		}
	}
	return nil
}

func (m *Manager) keepHistory(id string, page HistoryPage, since int64) {
	if err := m.kept.keep(id, page, since); err != nil {
		fmt.Fprintln(os.Stderr, "keep a conversation's page:", err)
	}
}
