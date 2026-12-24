package workbench

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strconv"
)

var errNoCut = errors.New("this reply is not in the session's conversation; reload the page and try again")

var codexTurnID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,99}$`)

// forkCut finds the reply the page names in the session's own record and
// returns it as the agent wants it. Codex looks its turn up itself, and
// refuses one it does not know or that still runs.
func (c *NativeCatalog) forkCut(s Session, at string) (string, error) {
	switch s.Agent {
	case "claude":
		c.mu.Lock()
		path := c.paths[s.ID]
		c.mu.Unlock()
		if path == "" {
			return "", errNoTranscript
		}
		return at, claudeCut(path, s, at)
	case "codex":
		if !codexTurnID.MatchString(at) {
			return "", errNoCut
		}
		return at, nil
	case "agy":
		for before := ""; ; {
			page, err := c.agyHistory(s, before, 200, true, false)
			if err != nil {
				return "", err
			}
			for _, e := range page.Events {
				var v map[string]any
				if json.Unmarshal(e.Data, &v) != nil {
					continue
				}
				u := obj(obj(v["params"])["update"])
				if str(u["sessionUpdate"]) == "agent_message_chunk" && str(u["messageId"]) == at {
					return at, nil
				}
			}
			if before = page.Before; !page.HasMore || before == "" {
				return "", errNoCut
			}
		}
	case "dsh":
		return c.dshCut(s, at)
	}
	return "", errors.New("this agent cannot fork from a reply")
}

// claudeCut checks that the reply is on the conversation's newest branch,
// after its last compaction: Claude reads no further back.
func claudeCut(path string, s Session, at string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	x := newClaudeIndex(s)
	if err := x.scan(f, true); err != nil {
		return err
	}
	seen, compacted := map[string]bool{}, false
	for id := x.head; id != "" && !seen[id]; {
		seen[id] = true
		n, ok := x.nodes[id]
		if !ok {
			break
		}
		if id == at {
			if n.Kind != "assistant" || n.Hidden {
				break
			}
			if compacted {
				return errors.New("this reply is from before the conversation was compacted, where Claude cannot fork")
			}
			return nil
		}
		if n.Kind == "system" {
			line := make([]byte, n.Length)
			if _, err := f.ReadAt(line, n.Offset); err == nil && bytes.Contains(line, []byte(`"compact_boundary"`)) {
				compacted = true
			}
		}
		id = n.Parent
	}
	return errNoCut
}

// dshCut is the number of the event that ended the turn: dsh forks where a
// turn is complete. The page names the turn.
func (c *NativeCatalog) dshCut(s Session, turn string) (string, error) {
	want, err := strconv.Atoi(turn)
	if err != nil {
		return "", errNoCut
	}
	c.mu.Lock()
	path, version := c.dshPathLocked(s.ID, s.NativeID)
	c.mu.Unlock()
	if path == "" {
		return "", errNoTranscript
	}
	if version != dshRecordVersion {
		return "", dshVersionError(version)
	}
	seq := ""
	reader := dshReader{path: path}
	err = reader.next(func(line []byte) {
		if dshLineType(line) != "turn/end" {
			return
		}
		if v, err := dshDecode(line); err == nil && int(num(obj(v["data"])["turn"])) == want {
			seq = strconv.Itoa(int(num(v["seq"])))
		}
	})
	if err == nil && seq == "" {
		err = errNoCut
	}
	return seq, err
}
