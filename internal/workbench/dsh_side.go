package workbench

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
)

// runDshSide asks a side question of dsh: in a fork of the session that dsh
// marks as a side chat, in the session's own engine.
func (m *Manager) runDshSide(ctx, running context.Context, sc *sideRuntime, text string) error {
	m.mu.Lock()
	native := sc.native
	m.mu.Unlock()
	if native == "" {
		res, err := m.rpcContext(ctx, sc.Parent, "side/open", map[string]any{}, nil)
		if err != nil {
			return err
		}
		if native = str(res["sessionId"]); native == "" {
			return errors.New("dsh opened no side chat")
		}
		m.mu.Lock()
		sc.native = native
		sc.threads[native] = true
		if r := m.find(sc.Parent); r != nil {
			r.dshSides = append(r.dshSides, native)
		}
		m.mu.Unlock()
	}
	m.mu.Lock()
	closing := sc.Status != "running" || sc.stopped
	m.mu.Unlock()
	if closing {
		return nil
	}
	_, err := m.rpcContext(running, sc.Parent, "side/prompt", map[string]any{"sessionId": native, "prompt": dshPromptBlocks(text, nil)}, func(key string) { sc.request = key })
	m.mu.Lock()
	m.flushDelta(sc.rt)
	m.mu.Unlock()
	return err
}

// dropDshSides deletes the records of an engine's side chats once it has
// exited (m.mu held).
func (m *Manager) dropDshSides(r *runtime) {
	if len(r.dshSides) > 0 {
		m.catalog.deleteDshSides(r.dshSides)
		r.dshSides = nil
	}
}

// A session's folder is named by its id.
var dshSessionID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// deleteDshSides removes the records of side chats, which dsh keeps, once the
// engine they ran in has exited. The workbench has its own copy of them.
func (c *NativeCatalog) deleteDshSides(natives []string) {
	c.mu.Lock()
	home := c.DshHome
	c.mu.Unlock()
	for _, id := range natives {
		if home == "" || !dshSessionID.MatchString(id) {
			continue
		}
		dirs, _ := filepath.Glob(filepath.Join(home, "sessions", "*", id))
		for _, dir := range dirs {
			path, ok := dshRecordIn(dir)
			if !ok {
				continue
			}
			var e dshFile
			if e.read(path) != nil || e.Origin != "side" || fileLocked(filepath.Join(dir, "session.lock")) {
				continue
			}
			_ = os.RemoveAll(dir)
		}
	}
}
