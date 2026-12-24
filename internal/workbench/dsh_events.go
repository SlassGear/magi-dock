package workbench

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// dsh writes a session as events ({type, seq, time, data}); the same ones go
// to its record and to its clients. dshTranscript turns them into what the
// page shows, for a running engine (dsh_conn.go) and for history
// (dsh_native.go) alike, so both show the same rows under the same keys: ACP
// session/update notifications, which the page draws as it does
// Antigravity's, and notices.

// dshShown is one thing to show: an event kind and its data.
type dshShown struct {
	kind string // native, notice
	data map[string]any
	time string
}

type dshTranscript struct {
	session string // the native id
	// The tool call each subagent was started by, and the subagents'
	// native ids, by the name dsh gave them.
	starts   map[string]string
	children map[string]string
	// Unfinished subagent calls whose child is not known yet.
	names map[string]string
	// The tools of calls that have no row unless they fail, by call id.
	hidden map[string]string
	// Commands shown by their result, by command id.
	commands map[string]bool
	// Replies already streamed to the page, by key.
	streamed map[string]bool
}

func newDshTranscript(session string) *dshTranscript {
	return &dshTranscript{session: session, starts: map[string]string{}, children: map[string]string{}, names: map[string]string{}, hidden: map[string]string{}, commands: map[string]bool{}, streamed: map[string]bool{}}
}

// dshBlockKey names a block of a reply: the same while it streams and in the
// record. "delta:" is what the page expects of streamed blocks.
func dshBlockKey(session string, turn, step float64, index int) string {
	return fmt.Sprintf("delta:dsh:%s:%.0f:%.0f:%d", session, turn, step, index)
}

func dshTime(ms any) string {
	if t := num(ms); t > 0 {
		return time.UnixMilli(int64(t)).UTC().Format(time.RFC3339Nano)
	}
	return ""
}

func (t *dshTranscript) update(u map[string]any) map[string]any {
	return map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": t.session, "update": u}}
}

// dshHiddenCommands change settings the page shows as such.
var dshHiddenCommands = map[string]bool{"permission": true, "plan": true}

// show is what an event adds to the transcript: nothing for most kinds.
func (t *dshTranscript) show(e map[string]any) []dshShown {
	d := obj(e["data"])
	at := dshTime(e["time"])
	seq := strconv.FormatInt(int64(num(e["seq"])), 10)
	var out []dshShown
	add := func(u map[string]any) {
		out = append(out, dshShown{"native", t.update(u), at})
	}
	notice := func(text, tone string) {
		if text = strings.TrimSpace(text); text == "" {
			return
		}
		n := map[string]any{"id": "dsh:" + t.session + ":" + seq, "text": text}
		if tone != "" {
			n["tone"] = tone
		}
		out = append(out, dshShown{"notice", n, at})
	}
	switch str(e["type"]) {
	case "workspace/changes":
		// Only that there are some: dshComplete puts them in.
		out = append(out, dshShown{"changes", map[string]any{"id": dshChangesID(t.session, d["turn"])}, at})
	case "user/message":
		source := obj(d["source"])
		if str(source["kind"]) != "user" {
			// Context dsh adds for the model, except what it says of itself
			// in one line, such as a subagent that finished.
			if str(source["form"]) == "notice" {
				notice(str(source["summary"]), "")
			}
			if str(source["kind"]) == "schedule" {
				for _, prompt := range dshReminders(d["content"]) {
					notice("Scheduled task: "+clip(prompt, 500), "")
				}
			}
			return out
		}
		var texts []string
		images := []any{}
		for _, raw := range asList(d["content"]) {
			c := obj(raw)
			switch str(c["type"]) {
			case "text":
				texts = append(texts, str(c["text"]))
			case "image":
				a := obj(c["attachment"])
				images = append(images, map[string]any{"type": "image", "mimeType": a["mediaType"], "attachment": a["attachmentId"]})
			}
		}
		u := map[string]any{"sessionUpdate": "user_message_chunk", "itemId": "dsh:" + t.session + ":" + seq, "content": map[string]any{"type": "text", "text": strings.Join(texts, "\n")}}
		if len(images) > 0 {
			u["images"] = images
		}
		add(u)
	case "assistant/message":
		for i, raw := range asList(obj(d["message"])["content"]) {
			c := obj(raw)
			kind := map[string]string{"text": "agent_message_chunk", "reasoning": "agent_thought_chunk"}[str(c["type"])]
			key := dshBlockKey(t.session, num(d["turn"]), num(d["step"]), i)
			if kind == "" || strings.TrimSpace(str(c["text"])) == "" {
				continue
			}
			if t.streamed[key] {
				// The whole block, for a page that opened while it was
				// being written; not one more piece of it.
				delete(t.streamed, key)
				kind = strings.TrimSuffix(kind, "_chunk")
			}
			add(map[string]any{"sessionUpdate": kind, "itemId": key, "content": map[string]any{"type": "text", "text": c["text"]}})
		}
	case "tool/call":
		id, name := str(d["callId"]), str(d["name"])
		args := dshArguments(d["arguments"])
		if name == "exit_plan_mode" && strings.TrimSpace(str(args["plan"])) != "" {
			t.hidden[id] = name
			add(map[string]any{"sessionUpdate": "plan_proposal", "itemId": "dsh:plan:" + id, "text": args["plan"]})
			return out
		}
		if name == "todo_write" {
			// The list itself is shown (todo/write), its call only if it fails.
			t.hidden[id] = name
			return out
		}
		u := map[string]any{"sessionUpdate": "tool_call", "toolCallId": id, "name": dshToolName(name), "title": name, "args": args, "status": "in_progress"}
		add(u)
	case "todo/write":
		entries := []any{}
		for _, raw := range asList(d["todos"]) {
			e := obj(raw)
			entries = append(entries, map[string]any{"content": e["content"], "status": e["status"]})
		}
		add(map[string]any{"sessionUpdate": "plan", "itemId": "dsh:" + t.session + ":" + seq, "entries": entries})
	case "subagent/catalog":
		if name, child := str(d["name"]), str(d["childId"]); name != "" && child != "" {
			t.children[name] = child
			if call := t.names[name]; call != "" {
				out = append(out, t.childStarted(call, child, at)...)
			}
		}
	case "tool/result":
		out = append(out, t.result(d, at)...)
	case "command/run":
		name, id := str(d["name"]), str(d["commandId"])
		if dshHiddenCommands[name] {
			return nil
		}
		t.commands[id] = true
		if name == "goal" && dshGoalControl(strings.TrimSpace(str(d["args"]))) {
			// Not a message; what it did shows.
			return nil
		}
		add(map[string]any{"sessionUpdate": "user_message_chunk", "itemId": "dsh:" + t.session + ":" + seq, "content": map[string]any{"type": "text", "text": strings.TrimSpace("/" + name + " " + strings.TrimSpace(str(d["args"])))}})
	case "command/done":
		id := str(d["commandId"])
		tone := ""
		if str(d["kind"]) != "success" {
			tone = "warn"
		}
		if t.commands[id] || tone != "" {
			notice(str(d["text"]), tone)
		}
		delete(t.commands, id)
	case "compaction/end":
		// One the user asked for reports its own result (command/done).
		if str(d["sourceCommandId"]) == "" {
			notice("Context compacted.", "")
		}
	case "turn/end":
		reason := obj(d["reason"])
		switch str(reason["kind"]) {
		case "error":
			notice(dshFailure(reason["error"]), "warn")
		case "max-tokens":
			notice("The reply reached the model's output limit.", "warn")
		case "blocked":
			notice("dsh stopped the turn before it finished.", "warn")
		case "aborted":
			// The words the page knows a stopped turn by.
			if str(obj(reason["reason"])["kind"]) == "user" {
				notice("Interrupted by user", "")
			}
		}
	}
	return out
}

// result is a tool call's outcome.
func (t *dshTranscript) result(d map[string]any, at string) []dshShown {
	msg, meta := obj(d["message"]), obj(d["meta"])
	id := str(msg["toolCallId"])
	failed := msg["isError"] == true
	hidden := t.hidden[id]
	if hidden != "" {
		delete(t.hidden, id)
		if !failed || str(obj(d["error"])["code"]) == "" {
			return nil
		}
	}
	u := map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": id, "status": "completed"}
	if hidden != "" {
		u["name"], u["title"] = dshToolName(hidden), hidden
	}
	if failed {
		u["status"] = "failed"
		if strings.HasSuffix(str(obj(d["error"])["code"]), "_REJECTED") {
			u["status"] = "declined"
		}
	}
	content := []any{}
	for _, raw := range asList(msg["content"]) {
		c := obj(raw)
		switch str(c["type"]) {
		case "text":
			text := dshOutput(str(c["text"]))
			if code, rest, ok := dshExitCode(text); ok {
				u["exitCode"] = code
				text = rest
				if code != 0 {
					u["status"] = "failed"
				}
			}
			if text != "" {
				content = append(content, map[string]any{"type": "content", "content": map[string]any{"type": "text", "text": text}})
			}
		case "image":
			a := obj(c["attachment"])
			content = append(content, map[string]any{"type": "content", "content": map[string]any{"type": "image", "mimeType": a["mediaType"], "attachment": a["attachmentId"]}})
		}
	}
	for _, raw := range asList(meta["diffs"]) {
		f := obj(raw)
		content = append(content, map[string]any{"type": "diff", "path": f["path"], "oldText": f["oldText"], "newText": f["newText"]})
	}
	if len(content) > 0 {
		u["content"] = content
	}
	out := []dshShown{{"native", t.update(u), at}}
	if name := str(meta["name"]); str(meta["kind"]) == "activation" && name != "" {
		if child := t.children[name]; child != "" {
			out = append(out, t.childStarted(id, child, at)...)
		} else {
			t.names[name] = id
		}
	}
	return out
}

// childStarted ties a subagent to the call that started it, whose row then
// links to the subagent's session.
func (t *dshTranscript) childStarted(call, child, at string) []dshShown {
	if t.starts[child] != "" {
		return nil
	}
	t.starts[child] = call
	return []dshShown{{"native", t.update(map[string]any{"sessionUpdate": "tool_call_update", "toolCallId": call, "status": "completed", "childSession": child}), at}}
}

// dshToolName is the name the page draws a tool under: its own for the
// tools the other agents have too.
func dshToolName(name string) string {
	switch name {
	case "bash", "pwsh":
		return "Shell"
	case "read":
		return "Read"
	case "write":
		return "Write"
	case "edit", "apply_patch":
		return "Edit"
	case "grep":
		return "Grep"
	case "glob":
		return "Glob"
	case "web_search":
		return "WebSearch"
	case "web_fetch":
		return "WebFetch"
	case "subagent", "subagent_fork":
		return "Task"
	case "ask_user_question":
		return "AskUserQuestion"
	}
	return name
}

// dshArguments are a tool call's arguments, which dsh keeps as the model
// wrote them: JSON text, not always valid.
func dshArguments(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	out := map[string]any{}
	if s := str(v); s != "" && json.Unmarshal([]byte(s), &out) != nil {
		return map[string]any{"arguments": s}
	}
	return out
}

// dsh wraps what file tools say for the model:
// <path>…</path> <type>file</type> <content> … </content>.
var dshWrapped = regexp.MustCompile(`(?s)^<path>[^\n]*</path>\n<type>[^\n]*</type>\n<content>\n(.*?)\n?</content>\s*$`)

func dshOutput(text string) string {
	if m := dshWrapped.FindStringSubmatch(text); m != nil {
		return m[1]
	}
	return text
}

var dshExit = regexp.MustCompile(`\n?\[exit code: (-?\d+)\]\s*$`)

// dshExitCode takes the marker dsh ends a failed command's output with.
func dshExitCode(text string) (code int, rest string, ok bool) {
	at := dshExit.FindStringSubmatchIndex(text)
	if at == nil {
		return 0, text, false
	}
	code, err := strconv.Atoi(text[at[2]:at[3]])
	return code, text[:at[0]], err == nil
}

// dshFailure is a dsh error as one line.
func dshFailure(v any) string {
	e := obj(v)
	msg, code := str(e["message"]), str(e["code"])
	switch {
	case msg == "" && code == "":
		return "dsh reported an error."
	case msg == "":
		return code
	}
	return msg
}

// dshReminders are the prompts of the scheduled tasks dsh sent in one
// message, which holds them as JSON after a few lines for the model.
func dshReminders(content any) []string {
	var out []string
	for _, raw := range asList(content) {
		_, list, ok := strings.Cut(str(obj(raw)["text"]), "reminders_json: ")
		var reminders []struct {
			Prompt string `json:"reminder_prompt"`
		}
		if !ok || json.NewDecoder(strings.NewReader(list)).Decode(&reminders) != nil {
			continue
		}
		for _, r := range reminders {
			out = append(out, r.Prompt)
		}
	}
	if len(out) == 0 {
		out = append(out, "its message")
	}
	return out
}
