package workbench

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// fakeCodexThread answers the history requests for turns (oldest first) as
// Codex does; with items false, as one without thread/items/list.
type fakeCodexThread struct {
	turns []any
	items bool
	most  int
}

func (f *fakeCodexThread) add(id string, n int) {
	items := []any{map[string]any{"type": "userMessage", "id": id + "-ask"}}
	for i := 1; i < n; i++ {
		kind := "agentMessage"
		if i == n/2 {
			kind = "userMessage"
		}
		items = append(items, map[string]any{"type": kind, "id": fmt.Sprint(id, "-", i)})
	}
	f.turns = append(f.turns, map[string]any{"id": id, "status": "completed", "items": items[:n]})
}

func (f *fakeCodexThread) request(_, method string, params any) (map[string]any, error) {
	p := params.(map[string]any)
	// Newest first; a cursor is what is left before it.
	page := func(all []any) map[string]any {
		end := len(all)
		if c := str(p["cursor"]); c != "" {
			end, _ = strconv.Atoi(c)
		}
		start := max(0, end-p["limit"].(int))
		data := slices.Clone(all[start:end])
		slices.Reverse(data)
		out := map[string]any{"data": data}
		if start > 0 {
			out["nextCursor"] = strconv.Itoa(start)
		}
		return out
	}
	switch method {
	case "thread/turns/list":
		out := page(f.turns)
		if p["itemsView"] == "notLoaded" {
			if !f.items {
				return nil, errors.New("unknown variant")
			}
			for i, raw := range out["data"].([]any) {
				out["data"].([]any)[i] = map[string]any{"id": obj(raw)["id"], "status": "completed", "items": []any{}}
			}
		}
		return out, nil
	case "thread/items/list":
		f.most = max(f.most, p["limit"].(int))
		for _, raw := range f.turns {
			if turn := obj(raw); turn["id"] == p["turnId"] {
				var all []any
				for _, item := range asList(turn["items"]) {
					all = append(all, map[string]any{"turnId": turn["id"], "item": item})
				}
				return page(all), nil
			}
		}
	}
	return nil, errors.New("unexpected " + method)
}

// rows names what a page holds: items (a steered message marked) and turn ends.
func codexRows(t *testing.T, events []Event) []string {
	t.Helper()
	var out []string
	for _, e := range events {
		var v map[string]any
		if err := json.Unmarshal(e.Data, &v); err != nil {
			t.Fatal(err)
		}
		p := obj(v["params"])
		if v["method"] == "turn/completed" {
			out = append(out, "end "+str(obj(p["turn"])["id"]))
			continue
		}
		name := str(obj(p["item"])["id"])
		if obj(p["item"])["workbenchSteered"] == true {
			name += " steered"
		}
		out = append(out, name)
	}
	return out
}

func TestCodexHistoryPagesInsideLongTurns(t *testing.T) {
	s := Session{ID: "codex:t", NativeID: "t", Agent: "codex"}
	for _, byItems := range []bool{true, false} {
		f := &fakeCodexThread{items: byItems}
		f.add("empty", 0)
		for i := 0; i < 25; i++ {
			f.add(fmt.Sprint("short", i), 3)
		}
		f.add("long", 3000)
		f.add("exact", 199)
		f.add("last", 2)
		want := codexRows(t, codexTurnEvents(s, f.turns))

		var got []string
		before := ""
		for n := 0; ; n++ {
			page, err := codexHistoryPage(f.request, s, before, 200)
			if err != nil {
				t.Fatal(err)
			}
			if len(page.Events) == 0 || len(page.Events) > 201 {
				t.Fatalf("items %v: page %d has %d events", byItems, n, len(page.Events))
			}
			got = append(codexRows(t, page.Events), got...)
			if n == 2 {
				// Turns that start while the user pages back move nothing.
				for i := 0; i < 12; i++ {
					f.add(fmt.Sprint("new", i), 4)
				}
			}
			if !page.HasMore {
				break
			}
			if before = page.Before; before == "" || n > 100 {
				t.Fatalf("items %v: page %d leads nowhere", byItems, n)
			}
		}
		if !slices.Equal(got, want) {
			t.Fatalf("items %v: %d rows, want %d", byItems, len(got), len(want))
		}
		if f.most > codexItemsPage {
			t.Fatalf("asked for %d items at once", f.most)
		}
	}
}

func TestCodexHistoryGoesOnFromAnOlderCursor(t *testing.T) {
	s := Session{ID: "codex:t", NativeID: "t", Agent: "codex"}
	f := &fakeCodexThread{items: true}
	f.add("a", 3)
	f.add("b", 3)
	f.add("c", 3)
	page, err := codexHistoryPage(f.request, s, "codex:2", 200)
	if err != nil || strings.Join(codexRows(t, page.Events), ",") != "a-ask,a-1 steered,a-2,end a,b-ask,b-1 steered,b-2,end b" || page.HasMore {
		t.Fatal(err, codexRows(t, page.Events))
	}
	// The turn a page goes on from was taken back.
	if _, err := codexHistoryPage(f.request, s, codexPlace{Turn: "gone"}.token(codexItemsPlace), 200); err == nil {
		t.Fatal("paged on from a turn that is gone")
	}
}

func TestCodexClientIgnoresALateAnswer(t *testing.T) {
	// An answer to a request given up on, then the one asked for.
	r, w := io.Pipe()
	c := &codexClient{enc: json.NewEncoder(w), lines: make(chan map[string]any, 16)}
	go func() {
		in := json.NewDecoder(r)
		for last := ""; ; {
			var v map[string]any
			if in.Decode(&v) != nil {
				return
			}
			if last != "" {
				c.lines <- map[string]any{"id": last, "result": map[string]any{"for": "the one before"}}
			}
			last = str(v["id"])
			c.lines <- map[string]any{"id": last, "result": map[string]any{"for": v["params"]}}
		}
	}()
	defer w.Close()
	for _, turn := range []string{"a", "b", "c"} {
		got, err := c.request("items", "thread/items/list", turn)
		if err != nil || got["for"] != turn {
			t.Fatal(turn, got, err)
		}
	}
}

func TestExternalTailReloadsForAnItemThatEndedOutOfIt(t *testing.T) {
	item := func(id, status string) Event {
		b, _ := json.Marshal(map[string]any{"method": "item/completed", "params": map[string]any{"item": map[string]any{"id": id, "status": status}}})
		return Event{Kind: "native", Data: b}
	}
	tail := &externalTail{sent: map[string]uint64{}}
	for i, step := range []struct {
		events  []Event
		running bool
		reload  bool
	}{
		{[]Event{item("slow", "inProgress"), item("a", "completed")}, true, false},
		{[]Event{item("slow", "completed"), item("b", "inProgress")}, true, false},
		{[]Event{item("c", "completed")}, true, false}, // b went out of sight
		{[]Event{item("d", "completed")}, false, true},
		{[]Event{item("d", "completed")}, false, false}, // once
	} {
		if got := tail.unfinished(step.events, step.running); got != step.reload {
			t.Fatalf("step %d: reload %v", i, got)
		}
	}
}

func TestCodexTailStaysWithinThePageLoaded(t *testing.T) {
	// Older items sent after the page would show below the newest ones.
	s := Session{ID: "codex:t", NativeID: "t", Agent: "codex"}
	f := &fakeCodexThread{items: true}
	f.add("long", 1000)
	page, err := codexHistoryPage(f.request, s, "", 200)
	if err != nil {
		t.Fatal(err)
	}
	loaded := codexRows(t, page.Events)
	turns, _, err := codexTurnsPage(f.request, s, "", historyPageSize)
	if err != nil {
		t.Fatal(err)
	}
	tail := codexRows(t, codexTurnEvents(s, turns))
	if !slices.Equal(tail, loaded) {
		t.Fatalf("%d rows followed", len(tail))
	}
}

func TestCodexConversationIsReadWhole(t *testing.T) {
	// 9,000 items: more than 40 pages of 200.
	f := &fakeCodexThread{items: true}
	for i := 0; i < 9; i++ {
		f.add(fmt.Sprint("t", i), 1000)
	}
	events, err := codexWhole(f.request, Session{ID: "codex:t", NativeID: "t", Agent: "codex"})
	if err != nil {
		t.Fatal(err)
	}
	if got, want := codexRows(t, events), codexRows(t, codexTurnEvents(Session{ID: "codex:t"}, f.turns)); !slices.Equal(got, want) {
		t.Fatalf("%d rows, want %d", len(got), len(want))
	}
}
