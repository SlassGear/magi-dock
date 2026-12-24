package workbench

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"
)

// One Codex turn can hold thousands of items (a long goal), so a page is
// counted in items and may start and end inside a turn. These mark such a
// turn, in the copy a page is made from.
const (
	// The turn has earlier items, on an earlier page.
	codexCutStart = "workbenchCutStart"
	// The turn's end, with its summary, is on a later page.
	codexCutEnd = "workbenchCutEnd"
)

// historyPageSize is the page the interface opens a session with.
const historyPageSize = 200

// Codex returns at most this many items at once.
const codexItemsPage = 100

// codexPlace is where an earlier page goes on: the request for turns
// (Turns: its cursor) that returned Turn, and what of that turn is left.
// The turn is named because the newest turns' request has no cursor, and
// returns newer turns first once there are some.
type codexPlace struct {
	Turns string `json:"t,omitempty"`
	Turn  string `json:"id,omitempty"`
	// Codex's cursor in the turn's items, "" for the whole turn.
	Item string `json:"i,omitempty"`
	// When whole turns are read: how many of its items are left, 0 for all.
	Left int `json:"n,omitempty"`
}

const (
	codexItemsPlace = "codex-items:"
	codexTurnsPlace = "codex-turns:"
)

func (p codexPlace) token(kind string) string {
	b, _ := json.Marshal(p)
	return kind + base64.RawURLEncoding.EncodeToString(b)
}

func parseCodexPlace(kind, before string) (codexPlace, error) {
	var p codexPlace
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(before, kind))
	if err == nil {
		err = json.Unmarshal(b, &p)
	}
	return p, err
}

var errCodexPlace = errors.New("this conversation changed; reload it to read its earlier messages")

// codexHistoryPage reads a page of about limit events. Codex lists turns
// newest first; their items are asked for apart, only as many as the page
// needs. Whole turns are read where that is not supported (Codex before
// thread/items/list, threads kept the old way).
func codexHistoryPage(request codexRequest, s Session, before string, limit int) (HistoryPage, error) {
	if strings.HasPrefix(before, "legacy:") {
		return codexLegacyPage(request, s, before, limit)
	}
	turns, next, err := codexTurnsPage(request, s, before, limit)
	if err != nil {
		if before != "" {
			return HistoryPage{}, err
		}
		return codexLegacyPage(request, s, before, limit)
	}
	events := withCodexSubagents(request, s, turns, codexTurnEvents(s, turns))
	return HistoryPage{Events: events, HasMore: next != "", Before: next}, nil
}

// codexTurnsPage reads the turns of a page, oldest first, the first and
// last possibly in part, and where the page before it starts.
func codexTurnsPage(request codexRequest, s Session, before string, limit int) ([]any, string, error) {
	var turns []any
	var next string
	err := errors.ErrUnsupported
	if before == "" || strings.HasPrefix(before, codexItemsPlace) {
		turns, next, err = codexPageByItems(request, s, before, limit)
	}
	if err != nil && !strings.HasPrefix(before, codexItemsPlace) {
		turns, next, err = codexPageByTurns(request, s, before, limit)
	}
	slices.Reverse(turns)
	return turns, next, err
}

// codexConversation reads a whole conversation, oldest first, without the
// subagents' lines, through one app-server.
func (c *NativeCatalog) codexConversation(s Session) ([]Event, error) {
	var events []Event
	err := c.withCodexClient("workbench_history", func(request codexRequest) error {
		var e error
		events, e = codexWhole(request, s)
		return e
	})
	return events, err
}

func codexWhole(request codexRequest, s Session) ([]Event, error) {
	var pages [][]Event
	for before := ""; ; {
		turns, next, err := codexTurnsPage(request, s, before, ingestPageSize)
		if err != nil {
			if before != "" {
				return nil, err
			}
			read, err := request("legacy", "thread/read", map[string]any{"threadId": s.NativeID, "includeTurns": true})
			if err != nil {
				return nil, err
			}
			turns = asList(obj(read["thread"])["turns"])
		}
		pages = append(pages, codexTurnEvents(s, turns))
		if next == "" {
			slices.Reverse(pages)
			return slices.Concat(pages...), nil
		}
		before = next
	}
}

func codexPageByItems(request codexRequest, s Session, before string, limit int) ([]any, string, error) {
	var at codexPlace
	if before != "" {
		var err error
		if at, err = parseCodexPlace(codexItemsPlace, before); err != nil {
			return nil, "", err
		}
	}
	var out []any
	count := 0
	for {
		params := map[string]any{"threadId": s.NativeID, "limit": 10, "sortDirection": "desc", "itemsView": "notLoaded"}
		if at.Turns != "" {
			params["cursor"] = at.Turns
		}
		page, err := request("turns", "thread/turns/list", params)
		if err != nil {
			return nil, "", err
		}
		for _, raw := range asList(page["data"]) {
			turn := obj(raw)
			id := str(turn["id"])
			if at.Turn != "" && id != at.Turn {
				continue
			}
			if count >= limit {
				return out, codexPlace{Turns: at.Turns, Turn: id}.token(codexItemsPlace), nil
			}
			cursor := at.Item
			at.Turn, at.Item = "", ""
			part := map[string]any{"id": turn["id"], "status": turn["status"], "error": turn["error"], "durationMs": turn["durationMs"]}
			if cursor != "" {
				part[codexCutEnd] = true
			} else {
				count++ // its summary
			}
			var items []any
			for first := true; first || cursor != ""; first = false {
				if !first && count >= limit {
					part[codexCutStart] = true
					break
				}
				ask := map[string]any{"threadId": s.NativeID, "turnId": id, "sortDirection": "desc", "limit": min(codexItemsPage, max(1, limit-count))}
				if cursor != "" {
					ask["cursor"] = cursor
				}
				res, err := request("items", "thread/items/list", ask)
				if err != nil {
					return nil, "", err
				}
				got := asList(res["data"])
				for _, entry := range got {
					items = append(items, obj(entry)["item"])
				}
				count += len(got)
				next := str(res["nextCursor"])
				if next == cursor {
					next = "" // would never end
				}
				cursor = next
			}
			slices.Reverse(items)
			part["items"] = items
			out = append(out, part)
			if part[codexCutStart] == true {
				return out, codexPlace{Turns: at.Turns, Turn: id, Item: cursor}.token(codexItemsPlace), nil
			}
		}
		next := str(page["nextCursor"])
		if next == "" || next == at.Turns {
			if at.Turn != "" {
				return nil, "", errCodexPlace
			}
			return out, "", nil
		}
		at.Turns = next
		if count >= limit {
			return out, at.token(codexItemsPlace), nil
		}
	}
}

func codexPageByTurns(request codexRequest, s Session, before string, limit int) ([]any, string, error) {
	var at codexPlace
	switch {
	case strings.HasPrefix(before, codexTurnsPlace):
		var err error
		if at, err = parseCodexPlace(codexTurnsPlace, before); err != nil {
			return nil, "", err
		}
	case before != "":
		// A page opened before an update of the workbench.
		at.Turns = strings.TrimPrefix(before, "codex:")
	}
	var out []any
	count := 0
	// A few turns at first: each comes with everything in it.
	for ask := 2; ; ask = min(ask*2, 10) {
		params := map[string]any{"threadId": s.NativeID, "limit": ask, "sortDirection": "desc", "itemsView": "full"}
		if at.Turns != "" {
			params["cursor"] = at.Turns
		}
		page, err := request("turns", "thread/turns/list", params)
		if err != nil {
			return nil, "", err
		}
		for _, raw := range asList(page["data"]) {
			turn := obj(raw)
			id := str(turn["id"])
			if at.Turn != "" && id != at.Turn {
				continue
			}
			if count >= limit {
				return out, codexPlace{Turns: at.Turns, Turn: id}.token(codexTurnsPlace), nil
			}
			items := asList(turn["items"])
			part := map[string]any{"id": turn["id"], "status": turn["status"], "error": turn["error"], "durationMs": turn["durationMs"]}
			if at.Left > 0 {
				items = items[:min(at.Left, len(items))]
				part[codexCutEnd] = true
			} else {
				count++
			}
			at.Turn, at.Left = "", 0
			start := max(0, len(items)-max(1, limit-count))
			part["items"] = items[start:]
			count += len(items) - start
			out = append(out, part)
			if start > 0 {
				part[codexCutStart] = true
				return out, codexPlace{Turns: at.Turns, Turn: id, Left: start}.token(codexTurnsPlace), nil
			}
		}
		next := str(page["nextCursor"])
		if next == "" || next == at.Turns {
			if at.Turn != "" {
				return nil, "", errCodexPlace
			}
			return out, "", nil
		}
		at.Turns = next
		if count >= limit {
			return out, at.token(codexTurnsPlace), nil
		}
	}
}

// codexLegacyPage reads the whole thread at once, where turns cannot be
// listed.
func codexLegacyPage(request codexRequest, s Session, before string, limit int) (HistoryPage, error) {
	read, err := request("legacy", "thread/read", map[string]any{"threadId": s.NativeID, "includeTurns": true})
	if err != nil {
		return HistoryPage{}, err
	}
	turns, _ := obj(read["thread"])["turns"].([]any)
	events := codexTurnEvents(s, turns)
	start, end := pageBounds(len(events), strings.TrimPrefix(before, "legacy:"), limit)
	page := HistoryPage{Events: events[start:end], HasMore: start > 0}
	if start > 0 {
		page.Before = "legacy:" + strconv.Itoa(start)
	}
	return page, nil
}
