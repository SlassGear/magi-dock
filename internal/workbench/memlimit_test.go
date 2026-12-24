package workbench

import "testing"

func TestMemoryLimitFollowsTheSessionsInUse(t *testing.T) {
	for _, c := range []struct {
		active, pinned int
		live, want     int64
	}{
		{0, 0, 0, 48},
		{6, 14, 0, 66},
		{0, 1000, 0, 128},
		// Never close to what the heap holds, up to the most.
		{0, 0, 50, 75},
		{0, 0, 500, 128},
	} {
		if got := memoryLimit(c.active, c.pinned, c.live<<20); got != c.want<<20 {
			t.Errorf("%d active, %d pinned, %d MB live: %d MB, want %d", c.active, c.pinned, c.live, got>>20, c.want)
		}
	}
}

func TestAdjustMemoryCountsAPinnedActiveSessionOnce(t *testing.T) {
	m, _ := fixture(t)
	m.mu.Lock()
	for _, id := range []string{"claude:a", "claude:b"} {
		m.sessions[id] = &runtime{session: Session{ID: id, Agent: "claude", Status: "running"}}
	}
	m.sessions["claude:asleep"] = &runtime{session: Session{ID: "claude:asleep", Agent: "claude", Status: "sleeping"}}
	m.mu.Unlock()
	limit := func() int64 {
		m.AdjustMemory()
		m.memMu.Lock()
		defer m.memMu.Unlock()
		return m.memLimit >> 20
	}
	for i := 0; i < 20; i++ {
		id := string(rune('a' + i))
		if _, err := m.UpdatePrefs("pinSession", "claude:"+id); err != nil {
			t.Fatal(err)
		}
	}
	// 40 + 2 active at 2 + 18 only pinned at 1, in steps of 4.
	if got := limit(); got != 64 {
		t.Fatalf("limit is %d MB, want 64", got)
	}
	for i := 0; i < 20; i++ {
		_, _ = m.UpdatePrefs("unpinSession", "claude:"+string(rune('a'+i)))
	}
	if got := limit(); got != 48 {
		t.Fatalf("limit is %d MB after unpinning, want 48", got)
	}
}
