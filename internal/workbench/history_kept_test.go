package workbench

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func keptEvents(t *testing.T, m *Manager, id string) (HistoryPage, bool) {
	t.Helper()
	raw, ok := m.kept.get(id)
	if !ok {
		return HistoryPage{}, false
	}
	z, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	var page HistoryPage
	if err := json.NewDecoder(z).Decode(&page); err != nil {
		t.Fatal(err)
	}
	return page, true
}

func textPage(text string) HistoryPage {
	data, _ := json.Marshal(map[string]any{"text": text})
	return HistoryPage{Events: []Event{{Session: "claude:a", Kind: "native", Data: data}}}
}

func TestHistoryIsKeptWithoutImages(t *testing.T) {
	m, _ := fixture(t)
	picture := strings.Repeat("QUJD", 5000)
	data, _ := json.Marshal(map[string]any{"message": map[string]any{"content": []any{
		map[string]any{"type": "text", "text": "look"},
		map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": picture}},
		map[string]any{"type": "tool_result", "content": []any{map[string]any{"type": "inputImage", "imageUrl": "data:image/png;base64," + picture}}},
		map[string]any{"type": "image", "url": "/api/uploads/x.png"},
	}}})
	page := HistoryPage{Events: []Event{{Session: "claude:a", Kind: "native", Data: data}}, HasMore: true, Before: "7"}
	if err := m.kept.keep("claude:a", page, m.kept.deletions()); err != nil {
		t.Fatal(err)
	}
	got, ok := keptEvents(t, m, "claude:a")
	if !ok || !got.HasMore || got.Before != "7" || len(got.Events) != 1 {
		t.Fatalf("kept %+v", got)
	}
	text := string(got.Events[0].Data)
	if strings.Contains(text, "QUJD") || strings.Count(text, `"later":true`) != 2 || !strings.Contains(text, "look") || !strings.Contains(text, "/api/uploads/x.png") {
		t.Fatal(text)
	}
	if !bytes.Equal(page.Events[0].Data, data) {
		t.Fatal("the page sent was changed")
	}
}

func TestKeptHistoryIsBounded(t *testing.T) {
	m, _ := fixture(t)
	r := rand.New(rand.NewSource(1))
	noise := func(n int) string {
		b := make([]byte, n)
		for i := range b {
			b[i] = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789+-"[r.Intn(64)]
		}
		return string(b)
	}
	keep := func(id string, n int) {
		t.Helper()
		if err := m.kept.keep(id, textPage(noise(n)), m.kept.deletions()); err != nil {
			t.Fatal(err)
		}
	}
	keep("claude:big", 1000)
	keep("claude:big", 4<<20)
	if _, ok := m.kept.get("claude:big"); ok {
		t.Fatal("kept a page over the limit, or the outdated one before it")
	}
	for i := 0; i < 24; i++ {
		keep(fmt.Sprint("claude:", i), 2<<20)
	}
	total, n := 0, len(m.kept.pages)
	for _, p := range m.kept.pages {
		total += len(p.gz)
	}
	if total > historyKeptTotal || total != m.kept.size || n < 5 || n >= 24 {
		t.Fatalf("%d pages, %d bytes", n, total)
	}
	if _, ok := m.kept.get("claude:23"); !ok {
		t.Fatal("the latest page is gone")
	}
	if _, ok := m.kept.get("claude:0"); ok {
		t.Fatal("the oldest page stayed")
	}
}

func TestKeptHistoryGoesWithItsSession(t *testing.T) {
	m, _ := fixture(t)
	m.catalog.ClaudeHome, m.catalog.CodexHome = t.TempDir(), t.TempDir()
	before := m.kept.deletions()
	for _, id := range []string{"claude:a", "claude:pinned", "claude:busy"} {
		if err := m.kept.keep(id, textPage("hi"), before); err != nil {
			t.Fatal(err)
		}
	}
	m.kept.forget("claude:a")
	// Read before the session was deleted, kept after.
	if err := m.kept.keep("claude:a", textPage("hi"), before); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.kept.get("claude:a"); ok {
		t.Fatal("a deleted session's page is kept")
	}
	_ = m.kept.keep("claude:old", textPage("hi"), m.kept.deletions())
	m.UpdatePrefs("pinSession", "claude:pinned")
	m.mu.Lock()
	m.sessions["claude:busy"] = &runtime{session: Session{ID: "claude:busy", Agent: "claude", NativeID: "busy", Status: "running"}, proc: &fakeProcess{}}
	m.mu.Unlock()
	if err := m.tidyHistoryPages(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]bool{"claude:pinned": true, "claude:busy": true, "claude:old": false} {
		if _, ok := m.kept.get(id); ok != want {
			t.Errorf("%s kept: %v", id, ok)
		}
	}
}

func TestKeptHistoryIsServedOnceRead(t *testing.T) {
	posixOnly(t)
	m, _ := fixture(t)
	home := t.TempDir()
	m.catalog.ClaudeHome, m.catalog.CodexHome = home, t.TempDir()
	dir := filepath.Join(home, "projects", "-work")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	line := `{"type":"user","uuid":"u1","sessionId":"one","cwd":"/work","timestamp":"2026-01-01T00:00:00Z","message":{"role":"user","content":"hello there"}}` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "one.jsonl"), []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	s := pairedServer(m, fstest.MapFS{"index.html": {Data: []byte("app")}}, "magi.localhost:17880", "pair")
	cookie := request(t, s, s.Host, "POST", "/api/login", `{"code":"pair"}`, nil).Result().Cookies()[0]
	kept := "/api/history?session=claude%3Aone&kept=1"
	if w := request(t, s, s.Host, "GET", kept, "", cookie); w.Code != 204 {
		t.Fatal(w.Code, w.Body.String())
	}
	w := request(t, s, s.Host, "GET", "/api/history?session=claude%3Aone&limit=200", "", cookie)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	fresh := w.Body.String()
	for i := 0; ; i++ {
		w = request(t, s, s.Host, "GET", kept, "", cookie)
		if w.Code == 200 {
			break
		}
		if i > 200 {
			t.Fatal("never kept", w.Code)
		}
		time.Sleep(10 * time.Millisecond)
	}
	// From another device, only once signed in, as the record itself.
	if w := lan(t, s, "GET", kept, "", nil); w.Code == 200 || w.Code == 204 || strings.Contains(w.Body.String(), "hello there") {
		t.Fatal("served without signing in", w.Code)
	}
	if strings.TrimSpace(w.Body.String()) != strings.TrimSpace(fresh) || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal(w.Header(), w.Body.String(), fresh)
	}
	m.mu.Lock()
	for _, r := range m.sessions {
		if r.proc != nil {
			t.Error("an engine was started")
		}
	}
	m.mu.Unlock()
}
