package workbench

import (
	"errors"
	"fmt"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestSidebarPrefsOperations(t *testing.T) {
	m, _ := fixture(t)
	steps := []struct{ op, id string }{
		{"pinSession", "codex:a"}, {"pinSession", "claude:b"}, {"pinSession", "codex:a"},
		{"pinAssistant", "mail"}, {"pinAssistant", "news"}, {"unpinAssistant", "mail"},
		{"pinWorkspace", "/w/one"}, {"hide", "claude:b"}, {"hide", "codex:z"}, {"unhide", "codex:z"},
	}
	var p SidebarPrefs
	var err error
	for _, s := range steps {
		if p, err = m.UpdatePrefs(s.op, s.id); err != nil {
			t.Fatal(err)
		}
	}
	// Idempotent pins, hiding unpins, unhide restores.
	if strings.Join(p.PinnedSessions, ",") != "codex:a" || strings.Join(p.Hidden, ",") != "claude:b" || strings.Join(p.PinnedWorkspaces, ",") != "/w/one" || strings.Join(p.PinnedAssistants, ",") != "news" {
		t.Fatalf("prefs %+v", p)
	}
	if got := m.Prefs(); strings.Join(got.PinnedSessions, ",") != "codex:a" {
		t.Fatalf("not persisted: %+v", got)
	}
	if _, err := m.UpdatePrefs("explode", "x"); err == nil {
		t.Fatal("unknown op accepted")
	}
	if _, err := m.UpdatePrefs("pinSession", " "); err == nil {
		t.Fatal("empty id accepted")
	}
	events, _ := m.store.Events("", 0, 1000)
	prefsEvents := 0
	for _, e := range events {
		if e.Kind == "prefs" {
			prefsEvents++
		}
	}
	if prefsEvents != len(steps) {
		t.Fatalf("prefs events %d", prefsEvents)
	}
	for i := 0; i < prefsLimit+5; i++ {
		m.UpdatePrefs("pinWorkspace", fmt.Sprint("/w/", i))
	}
	if got := m.Prefs().PinnedWorkspaces; len(got) != prefsLimit || got[len(got)-1] != fmt.Sprint("/w/", prefsLimit+4) {
		t.Fatalf("cap: %d", len(got))
	}
}

func TestLaterAndPinnedExcludeEachOther(t *testing.T) {
	m, _ := fixture(t)
	// Saved before Later existed: read as empty, never null.
	m.store.setting("sidebar", map[string]any{"pinnedSessions": []string{"codex:a", "claude:b"}, "hidden": []string{"codex:h"}})
	if p := m.Prefs(); p.Later == nil || len(p.Later) != 0 || len(p.PinnedSessions) != 2 {
		t.Fatalf("old prefs %+v", p)
	}
	for _, s := range []struct{ op, id, pinned, later, hidden string }{
		{"saveLater", "codex:a", "claude:b", "codex:a", "codex:h"},
		{"saveLater", "codex:a", "claude:b", "codex:a", "codex:h"},
		{"saveLater", "codex:h", "claude:b", "codex:a,codex:h", ""},
		{"pinSession", "codex:a", "claude:b,codex:a", "codex:h", ""},
		{"hide", "codex:h", "claude:b,codex:a", "", "codex:h"},
		{"saveLater", "claude:b", "codex:a", "claude:b", "codex:h"},
		{"unsaveLater", "claude:b", "codex:a", "", "codex:h"},
	} {
		if _, err := m.UpdatePrefs(s.op, s.id); err != nil {
			t.Fatal(err)
		}
		p := m.Prefs()
		if strings.Join(p.PinnedSessions, ",") != s.pinned || strings.Join(p.Later, ",") != s.later || strings.Join(p.Hidden, ",") != s.hidden {
			t.Fatalf("%s %s: %+v", s.op, s.id, p)
		}
	}
	// Past the pins' limit nothing is dropped.
	for i := 0; i < prefsLimit+5; i++ {
		m.UpdatePrefs("saveLater", fmt.Sprint("codex:", i))
	}
	if got := m.Prefs().Later; len(got) != prefsLimit+5 || got[0] != "codex:0" {
		t.Fatalf("later: %d", len(got))
	}
}

func TestPrefsFollowASessionToItsNativeID(t *testing.T) {
	m, _ := fixture(t)
	for op, id := range map[string]string{"saveLater": "fork", "pinSession": "pin", "hide": "hid"} {
		m.UpdatePrefs(op, id)
	}
	m.UpdatePrefs("saveLater", "claude:other")
	p := m.Prefs()
	p.Aliases["fork"] = "Mine"
	m.savePrefs(p)
	for _, id := range []string{"fork", "pin", "hid", "unknown"} {
		m.prefsMoved(id, "claude:"+id)
	}
	// After /clear the first conversation keeps its place.
	m.prefsMoved("claude:other", "claude:cleared")
	p = m.Prefs()
	if strings.Join(p.Later, ",") != "claude:fork,claude:other" || strings.Join(p.PinnedSessions, ",") != "claude:pin" || strings.Join(p.Hidden, ",") != "claude:hid" || len(p.Aliases) != 1 || p.Aliases["claude:fork"] != "Mine" {
		t.Fatalf("prefs: %+v", p)
	}
}

func TestSidebarChangeWhileASessionIsNamed(t *testing.T) {
	m, _ := fixture(t)
	m.sessions["tok"] = &runtime{session: Session{ID: "claude:x", NativeID: "x"}}
	is := func(when, pinned, later string) {
		t.Helper()
		if p := m.Prefs(); strings.Join(p.PinnedSessions, ",") != pinned || strings.Join(p.Later, ",") != later {
			t.Fatalf("%s: %+v", when, p)
		}
	}
	pinnedByFirstID := func() {
		if err := m.savePrefs(SidebarPrefs{PinnedSessions: []string{"tok"}}); err != nil {
			t.Fatal(err)
		}
	}
	// The page still has the first id, and so has the pin.
	pinnedByFirstID()
	m.UpdatePrefs("saveLater", "tok")
	is("by the first id", "", "claude:x")
	pinnedByFirstID()
	m.UpdatePrefs("unpinSession", "tok")
	is("unpinned by the first id", "", "")
	// The page has the new id before the pin does: the newer choice holds.
	pinnedByFirstID()
	m.UpdatePrefs("saveLater", "claude:x")
	m.prefsMoved("tok", "claude:x")
	is("by the new id", "", "claude:x")
	// So does the newer name, and a name taken away.
	for _, name := range []string{"Final", ""} {
		m.savePrefs(SidebarPrefs{Aliases: map[string]string{"tok": "Draft"}})
		if _, err := m.Rename("tok", name); err != nil {
			t.Fatal(err)
		}
		m.prefsMoved("tok", "claude:x")
		if p := m.Prefs(); p.Aliases["claude:x"] != name || p.Aliases["tok"] != "" {
			t.Fatalf("renamed %q: %v", name, p.Aliases)
		}
	}
}

func TestAFailedSessionStaysFailedOnThePage(t *testing.T) {
	m, p := fixture(t)
	const cleared = "claude:11111111-1111-4111-8111-111111111111"
	at := time.Now().Add(-time.Minute)
	stamp := func(d time.Duration) string { return at.Add(d).UTC().Format(time.RFC3339) }
	cases := []struct {
		id, runs, kept string
		proc           Process
		listed         Session
		want, after    string
	}{
		{"codex:failed", "", "error", nil, Session{Status: "sleeping", Updated: stamp(time.Second)}, "error", "error"},
		{"codex:asleep", "", "sleeping", nil, Session{Status: "sleeping"}, "sleeping", "sleeping"},
		{"codex:loaded", "", "error", p, Session{Status: "error"}, "error", "error"},
		// A fork before its first message, listed as it is here; one that
		// failed while the list was read.
		{"claude:fork", "", "error", nil, Session{Status: "error"}, "error", "error"},
		{"codex:meanwhile", "", "error", nil, Session{Status: "running"}, "error", "error"},
		// Continued in another client, now or since.
		{"codex:held", "", "error", nil, Session{Status: "external"}, "external", "sleeping"},
		{"codex:went-on", "", "error", nil, Session{Status: "sleeping", Updated: stamp(30 * time.Second)}, "sleeping", "sleeping"},
		// After /clear the engine that failed ran another conversation.
		{cleared, "claude:22222222-2222-4222-8222-222222222222", "error", nil, Session{Status: "sleeping"}, "sleeping", "error"},
	}
	list := []Session{}
	for _, c := range cases {
		r := &runtime{session: Session{ID: c.id, NativeID: "n", Status: c.kept}, proc: c.proc, last: at}
		if c.runs != "" {
			r.session.ID = c.runs
		}
		m.sessions[c.id] = r
		c.listed.ID = c.id
		list = append(list, c.listed)
	}
	m.markFailed(list)
	for i, c := range cases {
		if list[i].Status != c.want || m.sessions[c.id].session.Status != c.after {
			t.Errorf("%s: listed %s, kept %s", c.id, list[i].Status, m.sessions[c.id].session.Status)
		}
	}
}

func TestSidebarPrefsConcurrentUpdates(t *testing.T) {
	m, _ := fixture(t)
	var wg sync.WaitGroup
	for i := 0; i < 40; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			m.UpdatePrefs("pinSession", fmt.Sprint("codex:", i))
		}(i)
	}
	wg.Wait()
	if n := len(m.Prefs().PinnedSessions); n != 40 {
		t.Fatalf("lost updates: %d", n)
	}
}

func TestRenameUsesNativeCodexOrAlias(t *testing.T) {
	m, _ := fixture(t)
	var calls []map[string]any
	fail := false
	m.renameCodex = func(p map[string]any) error {
		calls = append(calls, p)
		if fail {
			return errors.New("thread not loaded")
		}
		return nil
	}
	codex, _ := m.Create("codex", t.TempDir(), "c")
	m.sessions[codex.ID].session.NativeID = "thread-1"
	claude, _ := m.Create("claude", t.TempDir(), "k")

	if native, err := m.Rename(codex.ID, "  Native   name "); err != nil || !native || len(calls) != 1 || calls[0]["name"] != "Native name" || calls[0]["threadId"] != "thread-1" {
		t.Fatalf("codex native rename: %v %v %v", native, err, calls)
	}
	if _, ok := m.Prefs().Aliases[codex.ID]; ok {
		t.Fatal("native rename left an alias")
	}
	fail = true
	if native, _ := m.Rename(codex.ID, "Fallback"); native || m.Prefs().Aliases[codex.ID] != "Fallback" {
		t.Fatal("failed native rename did not fall back to alias")
	}
	if native, _ := m.Rename(claude.ID, "Display only"); native || m.Prefs().Aliases[claude.ID] != "Display only" {
		t.Fatal("claude alias missing")
	}
	if len(calls) != 2 {
		t.Fatal("claude rename touched codex")
	}
	m.Rename(claude.ID, "")
	if _, ok := m.Prefs().Aliases[claude.ID]; ok {
		t.Fatal("empty title did not clear alias")
	}
	if _, err := m.Rename(claude.ID, strings.Repeat("x", 201)); err == nil {
		t.Fatal("long title accepted")
	}
}

func TestSidebarRoutesRequireAuthAndOrigin(t *testing.T) {
	m, _ := fixture(t)
	s := pairedServer(m, nil, "magi.localhost:17880", "pair")
	if w := lan(t, s, "GET", "/api/sidebar", "", nil); w.Code != 401 {
		t.Fatalf("unauthenticated: %d", w.Code)
	}
	cookie := request(t, s, s.Host, "POST", "/api/login", `{"code":"pair"}`, nil).Result().Cookies()[0]
	if w := request(t, s, s.Host, "POST", "/api/sidebar", `{"op":"pinSession","id":"codex:a"}`, cookie); w.Code != 200 || !strings.Contains(w.Body.String(), "codex:a") {
		t.Fatalf("pin: %d %s", w.Code, w.Body.String())
	}
	r := httptest.NewRequest("POST", "http://"+s.Host+"/api/sidebar", strings.NewReader(`{"op":"hide","id":"codex:a"}`))
	r.RemoteAddr = "127.0.0.1:1234"
	r.Host = s.Host
	r.Header.Set("Origin", "http://evil.localhost:17880")
	r.AddCookie(cookie)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatalf("cross-origin accepted: %d", w.Code)
	}
}
