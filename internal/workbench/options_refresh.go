package workbench

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// What each agent offers (models, efforts, permissions, modes, defaults,
// commands and skills) comes from its CLI, which takes seconds to start and
// ask (agy: about ten, over the network). The page never waits for that:
// capabilities are served from a cache kept in the store, so they survive
// restarts, and refreshed for every place in use on a schedule (every 30
// minutes unless set otherwise), or at once from Settings. A place never
// asked about gets the agent's latest answer from elsewhere until its own
// arrives. Quotas move faster and are read apart (usage), as before.

const (
	optionsRefreshSetting = "options-refresh-minutes"
	optionsRefreshedAt    = "options-refreshed"
	defaultOptionsRefresh = 30
	minOptionsRefresh     = 5
	maxOptionsRefresh     = 24 * 60
	keptMetadataPrefix    = "metadata:"
)

// keptMetadata is one place's capabilities as the store keeps them.
type keptMetadata struct {
	Agent string   `json:"agent"`
	Cwd   string   `json:"cwd"`
	Meta  metadata `json:"meta"`
}

// optionsRefresh is the scheduled refresh: whether one runs, and a way to
// ask for one now.
type optionsRefresh struct {
	mu      sync.Mutex
	running bool
	now     chan struct{}
}

// OptionsRefreshState is what Settings shows.
type OptionsRefreshState struct {
	IntervalMinutes int    `json:"intervalMinutes"`
	LastRefreshed   string `json:"lastRefreshed,omitempty"`
	Refreshing      bool   `json:"refreshing"`
}

func (m *Manager) metadataKey(agent, cwd string, usageOnly bool) string {
	key := agent + ":" + cwd
	if k := m.cacheKey(agent); k != "" {
		// Models, skills and permissions come from the program and home.
		key = agent + ":" + k + ":" + cwd
	}
	if usageOnly {
		key += ":usage"
	}
	return key
}

// readMetadata: capabilities from the cache (see above), or quotas
// (usageOnly) read again when older than a minute or when asked to.
func (m *Manager) readMetadata(agent, cwd string, refresh, usageOnly bool) metadata {
	v := m.readMetadataKept(agent, cwd, refresh, usageOnly)
	if agent == "agy" && len(v.Permissions) > 0 {
		v.Permissions = agyPermissionChoices()
	}
	return v
}

func (m *Manager) readMetadataKept(agent, cwd string, refresh, usageOnly bool) metadata {
	key := m.metadataKey(agent, cwd, usageOnly)
	if usageOnly {
		m.metaMu.Lock()
		v, ok := m.metadata[key]
		m.metaMu.Unlock()
		if ok && !refresh && time.Since(v.at) < time.Minute {
			return v
		}
		return m.probeOnce(key, agent, cwd, true)
	}
	m.metaMu.Lock()
	v, ok := m.metadata[key]
	m.metaMu.Unlock()
	if ok {
		// A failed read (the CLI missing or signed out) is tried again,
		// at most once a minute, without waiting for it.
		if v.Error != "" && time.Since(v.at) > time.Minute {
			go m.refreshCapabilities(key, agent, cwd)
		}
		return v
	}
	var kept keptMetadata
	if m.store.cacheGet(keptMetadataPrefix+key, &kept) {
		kept.Meta.at = metadataTime(kept.Meta)
		m.rememberMetadata(key, kept.Meta)
		return kept.Meta
	}
	// A place not asked about yet: the agent's latest answer elsewhere, while
	// its own is read.
	if v, ok := m.agentMetadata(agent); ok {
		// A directory still being typed is neither read nor kept.
		if info, err := os.Stat(cwd); err == nil && info.IsDir() {
			go m.refreshCapabilities(key, agent, cwd)
		}
		v.Stale = true
		return v
	}
	return m.refreshCapabilities(key, agent, cwd)
}

func metadataTime(v metadata) time.Time {
	t, _ := time.Parse(time.RFC3339, v.Updated)
	return t
}

func (m *Manager) rememberMetadata(key string, v metadata) {
	m.metaMu.Lock()
	defer m.metaMu.Unlock()
	if m.metadata == nil {
		m.metadata = map[string]metadata{}
	}
	m.metadata[key] = v
}

// probeOnce probes a key once for all who ask meanwhile; a slow agent
// holds up only its own key.
func (m *Manager) probeOnce(key, agent, cwd string, usageOnly bool) metadata {
	m.metaMu.Lock()
	if wait, ok := m.metaLoading[key]; ok {
		m.metaMu.Unlock()
		<-wait
		m.metaMu.Lock()
		defer m.metaMu.Unlock()
		return m.metadata[key]
	}
	if m.metaLoading == nil {
		m.metaLoading = map[string]chan struct{}{}
	}
	done := make(chan struct{})
	m.metaLoading[key] = done
	probe := m.probeMeta
	m.metaMu.Unlock()
	if probe == nil {
		probe = m.probeMetadata
	}
	v := probe(agent, cwd, usageOnly)
	m.metaMu.Lock()
	if m.metadata == nil {
		m.metadata = map[string]metadata{}
	}
	// A failed read keeps the last good capabilities.
	if old, had := m.metadata[key]; !usageOnly && v.Error != "" && had && old.Error == "" {
		v = old
	}
	m.metadata[key] = v
	delete(m.metaLoading, key)
	close(done)
	m.metaMu.Unlock()
	return v
}

// refreshCapabilities reads a place's capabilities from the CLI, keeps
// them, and tells the pages when they changed.
func (m *Manager) refreshCapabilities(key, agent, cwd string) metadata {
	m.metaMu.Lock()
	before, had := m.metadata[key]
	m.metaMu.Unlock()
	if !had {
		var kept keptMetadata
		if m.store.cacheGet(keptMetadataPrefix+key, &kept) {
			before, had = kept.Meta, true
		}
	}
	v := m.probeOnce(key, agent, cwd, false)
	if agent == "dsh" && v.Error == "" && had {
		// session/new can omit providers that are temporarily busy elsewhere.
		// Keep their last-known display names and effort metadata; fresh
		// entries still win, and restoring the catalog does not overwrite the
		// user's chosen model.
		v.Models = dshMergeModels(before.Models, v.Models, v.Defaults.Model)
		m.metaMu.Lock()
		if current, ok := m.metadata[key]; ok {
			current.Models = v.Models
			m.metadata[key] = current
		}
		m.metaMu.Unlock()
	}
	if v.Error == "" {
		_ = m.store.cacheSet(keptMetadataPrefix+key, keptMetadata{Agent: agent, Cwd: cwd, Meta: v})
	}
	if !had || !sameCapabilities(before, v) {
		m.emit("", "capabilities", map[string]any{"agent": agent, "cwd": cwd})
	}
	return v
}

// sameCapabilities: the same offer, whenever it was read.
func sameCapabilities(a, b metadata) bool {
	strip := func(v metadata) []byte {
		v.Updated, v.Usage, v.UsageError, v.Stale = "", nil, "", false
		out, _ := json.Marshal(v)
		return out
	}
	return string(strip(a)) == string(strip(b))
}

// agentMetadata is the agent's latest capabilities anywhere (this program
// and home).
func (m *Manager) agentMetadata(agent string) (metadata, bool) {
	prefix := m.metadataKey(agent, "", false)
	var best metadata
	found := false
	m.metaMu.Lock()
	for k, v := range m.metadata {
		if strings.HasPrefix(k, prefix) && !strings.HasSuffix(k, ":usage") && v.Error == "" && (!found || v.at.After(best.at)) {
			best, found = v, true
		}
	}
	m.metaMu.Unlock()
	if found {
		return best, true
	}
	for _, raw := range m.store.cacheValues(keptMetadataPrefix + prefix) {
		var kept keptMetadata
		if json.Unmarshal(raw, &kept) == nil && kept.Agent == agent && kept.Meta.Error == "" {
			return kept.Meta, true
		}
	}
	return metadata{}, false
}

// OptionsRefreshEvery is how often the capabilities are read again.
func (m *Manager) OptionsRefreshEvery() time.Duration {
	minutes := defaultOptionsRefresh
	m.store.readSetting(optionsRefreshSetting, &minutes)
	if minutes < minOptionsRefresh || minutes > maxOptionsRefresh {
		minutes = defaultOptionsRefresh
	}
	return time.Duration(minutes) * time.Minute
}

// SetOptionsRefreshEvery sets it, in minutes.
func (m *Manager) SetOptionsRefreshEvery(minutes int) error {
	if minutes < minOptionsRefresh || minutes > maxOptionsRefresh {
		return errors.New("the refresh interval is 5 to 1440 minutes")
	}
	return m.store.setting(optionsRefreshSetting, minutes)
}

func (m *Manager) OptionsRefreshState() OptionsRefreshState {
	st := OptionsRefreshState{IntervalMinutes: int(m.OptionsRefreshEvery() / time.Minute)}
	m.store.readSetting(optionsRefreshedAt, &st.LastRefreshed)
	m.optRefresh.mu.Lock()
	st.Refreshing = m.optRefresh.running
	m.optRefresh.mu.Unlock()
	return st
}

// RefreshOptionsNow asks for a refresh at once (Settings).
func (m *Manager) RefreshOptionsNow() {
	select {
	case m.optRefresh.now <- struct{}{}:
	default:
	}
}

// RunOptionsRefresh refreshes the capabilities on schedule, and when asked.
func (m *Manager) RunOptionsRefresh(ctx context.Context) {
	check := time.NewTicker(time.Minute)
	defer check.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-m.optRefresh.now:
			m.RefreshOptions(ctx)
		case <-check.C:
			var last string
			m.store.readSetting(optionsRefreshedAt, &last)
			at, err := time.Parse(time.RFC3339, last)
			if err != nil || time.Since(at) >= m.OptionsRefreshEvery() {
				m.RefreshOptions(ctx)
			}
		}
	}
}

// RefreshOptions reads the capabilities of every place kept again: the
// agents side by side, each agent's places one at a time.
func (m *Manager) RefreshOptions(ctx context.Context) {
	m.optRefresh.mu.Lock()
	if m.optRefresh.running {
		m.optRefresh.mu.Unlock()
		return
	}
	m.optRefresh.running = true
	m.optRefresh.mu.Unlock()
	defer func() {
		m.optRefresh.mu.Lock()
		m.optRefresh.running = false
		m.optRefresh.mu.Unlock()
	}()
	byAgent := map[string][]keptMetadata{}
	for _, raw := range m.store.cacheValues(keptMetadataPrefix) {
		var kept keptMetadata
		if json.Unmarshal(raw, &kept) != nil || kept.Agent == "" {
			continue
		}
		byAgent[kept.Agent] = append(byAgent[kept.Agent], kept)
	}
	var wg sync.WaitGroup
	for agent, places := range byAgent {
		sort.Slice(places, func(i, j int) bool { return places[i].Cwd < places[j].Cwd })
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, p := range places {
				if ctx.Err() != nil {
					return
				}
				// Kept for a program or home no longer in use, or a folder
				// gone: not read again, and pruned once unused.
				if info, err := os.Stat(p.Cwd); err != nil || !info.IsDir() {
					continue
				}
				m.refreshCapabilities(m.metadataKey(agent, p.Cwd, false), agent, p.Cwd)
			}
		}()
	}
	wg.Wait()
	_ = m.store.setting(optionsRefreshedAt, time.Now().UTC().Format(time.RFC3339))
}
