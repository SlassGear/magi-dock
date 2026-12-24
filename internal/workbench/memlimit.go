package workbench

import (
	"runtime/debug"
	"runtime/metrics"
)

// The Go heap's soft limit follows the sessions in use. A fixed one is
// either too close to what a busy workbench holds, so the collector runs all
// the time, or lets a quiet one keep memory it does not need. Engines are
// processes of their own: not counted.
const (
	memBase   = 40 << 20
	memActive = 2 << 20
	memPinned = 1 << 20
	memLeast  = 48 << 20
	memMost   = 128 << 20
)

// memoryLimit is the limit for this many sessions, pinned being those not
// active (a page of each is kept, history_kept.go), and at least half as much again as what the heap holds (live).
func memoryLimit(active, pinned int, live int64) int64 {
	want := int64(memBase + active*memActive + pinned*memPinned)
	return min(max(want, live+live/2, memLeast), memMost)
}

// liveHeap is what the last collection found in use.
func liveHeap() int64 {
	s := []metrics.Sample{{Name: "/gc/heap/live:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return int64(s[0].Value.Uint64())
}

// activeSessions are the sessions with an engine, a turn or something
// waiting for the user, by id (m.mu held).
func (m *Manager) activeSessions() map[string]bool {
	out := map[string]bool{}
	for _, r := range m.sessions {
		busy := r.proc != nil || r.session.Attention != ""
		switch r.session.Status {
		case "starting", "running", "waiting":
			busy = true
		}
		if busy {
			out[r.session.ID] = true
		}
	}
	return out
}

// AdjustMemory sets the limit for the sessions in use now (neither m.mu nor
// memMu held).
func (m *Manager) AdjustMemory() {
	m.mu.Lock()
	active := m.activeSessions()
	m.mu.Unlock()
	pinned := 0
	for _, id := range m.Prefs().PinnedSessions {
		if !active[id] {
			pinned++
		}
	}
	m.memMu.Lock()
	defer m.memMu.Unlock()
	// In steps of 4 MB: the live heap differs a little at every look, and
	// setting the limit stops the world.
	const step = 4 << 20
	want := (memoryLimit(len(active), pinned, liveHeap()) + step - 1) / step * step
	if want != m.memLimit {
		m.memLimit = want
		debug.SetMemoryLimit(want)
	}
}
