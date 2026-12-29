package workbench

import (
	"errors"
	"slices"
	"strings"
	"time"
)

// SidebarPrefs is workbench-only organisation of native sessions. It never
// changes native records; aliases only affect how titles are displayed.
type SidebarPrefs struct {
	PinnedSessions   []string `json:"pinnedSessions"`
	PinnedWorkspaces []string `json:"pinnedWorkspaces"`
	// Assistants (folders) kept under Moss in the sidebar.
	PinnedAssistants []string `json:"pinnedAssistants"`
	// Sessions put aside for later, the last one put there at the end.
	Later   []string          `json:"later"`
	Hidden  []string          `json:"hidden"`
	Aliases map[string]string `json:"aliases"`
}

const prefsLimit = 200

// hiddenLimit keeps far more hidden sessions: a folder's sessions are
// hidden at once (FolderSessions), and an older one dropped from the list
// would come back to the sidebar.
const hiddenLimit = 20000

// laterLimit is as generous: a session dropped from Later is one the user
// meant to find again.
const laterLimit = hiddenLimit

func (m *Manager) Prefs() SidebarPrefs {
	var p SidebarPrefs
	m.store.readSetting("sidebar", &p)
	if p.PinnedSessions == nil {
		p.PinnedSessions = []string{}
	}
	if p.PinnedWorkspaces == nil {
		p.PinnedWorkspaces = []string{}
	}
	if p.PinnedAssistants == nil {
		p.PinnedAssistants = []string{}
	}
	if p.Later == nil {
		p.Later = []string{}
	}
	if p.Hidden == nil {
		p.Hidden = []string{}
	}
	if p.Aliases == nil {
		p.Aliases = map[string]string{}
	}
	return p
}

func addUnique(list []string, id string) []string { return addUniqueMax(list, id, prefsLimit) }

func addUniqueMax(list []string, id string, max int) []string {
	for _, v := range list {
		if v == id {
			return list
		}
	}
	list = append(list, id)
	if len(list) > max {
		list = list[len(list)-max:]
	}
	return list
}

func without(list []string, id string) []string {
	out := list[:0:0]
	for _, v := range list {
		if v != id {
			out = append(out, v)
		}
	}
	return out
}

func (m *Manager) savePrefs(p SidebarPrefs) error {
	if err := m.store.setting("sidebar", p); err != nil {
		return err
	}
	m.emit("", "prefs", p)
	return nil
}

// UpdatePrefs applies one pin / later / hide operation atomically.
func (m *Manager) UpdatePrefs(op, id string) (SidebarPrefs, error) {
	id = strings.TrimSpace(id)
	if id == "" || len(id) > 4096 {
		return SidebarPrefs{}, errors.New("id is required")
	}
	m.prefsMu.Lock()
	defer m.prefsMu.Unlock()
	p := m.Prefs()
	switch op {
	case "pinSession", "unpinSession", "saveLater", "unsaveLater", "hide", "unhide":
		// What is kept under the first id may not have moved yet.
		if named := m.namedID(id); named != id {
			p.move(id, named)
			id = named
		}
	}
	switch op {
	case "pinSession":
		p.PinnedSessions = addUnique(p.PinnedSessions, id)
		p.Later = without(p.Later, id)
		p.Hidden = without(p.Hidden, id)
	case "unpinSession":
		p.PinnedSessions = without(p.PinnedSessions, id)
	case "saveLater":
		p.Later = addUniqueMax(p.Later, id, laterLimit)
		p.PinnedSessions = without(p.PinnedSessions, id)
		p.Hidden = without(p.Hidden, id)
	case "unsaveLater":
		p.Later = without(p.Later, id)
	case "pinWorkspace":
		p.PinnedWorkspaces = addUnique(p.PinnedWorkspaces, id)
	case "unpinWorkspace":
		p.PinnedWorkspaces = without(p.PinnedWorkspaces, id)
	case "pinAssistant":
		p.PinnedAssistants = addUnique(p.PinnedAssistants, id)
	case "unpinAssistant":
		p.PinnedAssistants = without(p.PinnedAssistants, id)
	case "hide":
		p.Hidden = addUniqueMax(p.Hidden, id, hiddenLimit)
		p.PinnedSessions = without(p.PinnedSessions, id)
		p.Later = without(p.Later, id)
	case "unhide":
		p.Hidden = without(p.Hidden, id)
	default:
		return p, errors.New("unknown sidebar operation")
	}
	return p, m.savePrefs(p)
}

// namedID is a session's native id when the page still has its first one
// (its list is read every few seconds).
func (m *Manager) namedID(id string) string {
	if strings.Contains(id, ":") {
		return id
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if r := m.find(id); r != nil {
		return r.session.ID
	}
	return id
}

// prefsMoved keeps a session where the user put it when its agent names it:
// pinned, hidden, renamed or in Later under its first id (a fork before its
// first message). From one native id to another (/clear) there are two
// sessions, and the preferences stay with the first.
func (m *Manager) prefsMoved(oldID, newID string) {
	if strings.Contains(oldID, ":") {
		return
	}
	m.prefsMu.Lock()
	defer m.prefsMu.Unlock()
	if p := m.Prefs(); p.move(oldID, newID) {
		_ = m.savePrefs(p)
	}
}

// move puts a session's new id where its old one is, and reports whether it
// was anywhere. Where the user put it under the new id already, that holds.
func (p *SidebarPrefs) move(oldID, newID string) bool {
	changed := false
	lists := []*[]string{&p.PinnedSessions, &p.Later, &p.Hidden}
	placed := slices.ContainsFunc(lists, func(l *[]string) bool { return slices.Contains(*l, newID) })
	for _, list := range lists {
		at := slices.Index(*list, oldID)
		if at < 0 {
			continue
		}
		changed = true
		if placed {
			*list = without(*list, oldID)
		} else {
			(*list)[at] = newID
		}
	}
	if title, ok := p.Aliases[oldID]; ok {
		delete(p.Aliases, oldID)
		if _, renamed := p.Aliases[newID]; !renamed {
			p.Aliases[newID] = title
		}
		changed = true
	}
	return changed
}

// Rename changes the native Codex thread name when possible; otherwise (and
// always for Claude, whose transcript the workbench never writes) it stores a
// workbench display alias. An empty title clears the alias.
func (m *Manager) Rename(id, title string) (bool, error) {
	title = strings.Join(strings.Fields(title), " ")
	if len(title) > 200 {
		return false, errors.New("title must be at most 200 bytes")
	}
	if err := m.Attach(id); err != nil {
		return false, err
	}
	m.mu.Lock()
	r := m.find(id)
	s := r.session
	live := r.proc != nil && r.ready
	m.mu.Unlock()
	native := false
	if s.Agent == "codex" && s.NativeID != "" && title != "" {
		params := map[string]any{"threadId": s.NativeID, "name": title}
		var err error
		if live {
			_, err = m.rpc(s.ID, "thread/name/set", params)
		} else {
			err = m.renameCodex(params)
		}
		if err == nil {
			native = true
			m.mu.Lock()
			if r := m.find(id); r != nil {
				r.session.Title = title
			}
			m.mu.Unlock()
			m.catalog.mu.Lock()
			m.catalog.updated = time.Time{}
			m.catalog.mu.Unlock()
		}
	}
	// dsh renames a session it has open; asleep, the name is the workbench's.
	if s.Agent == "dsh" && live && title != "" {
		_, err := m.rpc(s.ID, "session/rename", map[string]any{"title": title})
		native = err == nil
	}
	m.prefsMu.Lock()
	defer m.prefsMu.Unlock()
	p := m.Prefs()
	if !strings.Contains(id, ":") && id != s.ID {
		// Else its first name would come back with prefsMoved.
		p.move(id, s.ID)
	}
	if native || title == "" {
		delete(p.Aliases, s.ID)
	} else {
		p.Aliases[s.ID] = title
	}
	return native, m.savePrefs(p)
}

func (m *Manager) codexRename(params map[string]any) error {
	return m.catalog.withCodexClient("workbench_rename", func(request codexRequest) error {
		_, err := request("rename", "thread/name/set", params)
		return err
	})
}
