package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/winkidney/agent-workbench/internal/workbench"
)

// Agents asking and telling each other (docs/architecture.md#agent-messages).

const messageUsage = `usage:
  agent-workbench ask TARGET TEXT [--new] [--wait 10m]
  agent-workbench reply MESSAGE-ID TEXT
  agent-workbench sessions [--all]

TARGET is an assistant's folder (main or moss for Moss), a session id, or
the start of one (six characters at least): agent-workbench sessions lists
them. ask sends a message; every message expects a reply. The receiver
sends replies with reply, as often as it needs; each comes back to this
session as a new message. A receiver that goes idle without ever replying
has its last reply forwarded, marked automatic. --wait instead waits here
for the first reply, for a caller with no session, such as a terminal.
An assistant with a session per request starts a new session for the
first message; later asks from the same session to that assistant go on
in that one, so one piece of work stays in one conversation. --new starts
another session, for an unrelated task.
Messages and replies go into the receiver's current turn (a steer), or
start one when none runs; a receiver waiting for the user's approval gets
them after.
`

func messageCommand(action string, args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Print(messageUsage)
		return nil
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	flags.Usage = func() { fmt.Fprint(os.Stderr, messageUsage) }
	dataDir := os.Getenv(workbench.EnvDataDir)
	if dataDir == "" {
		dataDir = defaultDataDir()
	}
	flags.StringVar(&dataDir, "data-dir", dataDir, "the workbench's data directory")
	var wait time.Duration
	var all, fresh bool
	if action == "ask" {
		flags.DurationVar(&wait, "wait", 0, "wait here for the answer, at most this long")
		flags.BoolVar(&fresh, "new", false, "to an assistant with a session per request: start another session")
	}
	if action == "sessions" {
		flags.BoolVar(&all, "all", false, "every session, not only the latest 30")
	}
	var rest []string
	for {
		if err := flags.Parse(args); err != nil {
			return err
		}
		args = flags.Args()
		if len(args) == 0 {
			break
		}
		rest = append(rest, args[0])
		args = args[1:]
	}
	if wait > 30*time.Minute {
		return errors.New("--wait: at most 30m")
	}
	c, err := newLocalClient(dataDir)
	if err != nil {
		return err
	}
	switch action {
	case "sessions":
		var list []workbench.MessageTarget
		path := "targets"
		if all {
			path += "?all=1"
		}
		if err := c.call("GET", path, nil, &list); err != nil {
			return err
		}
		for _, t := range list {
			id := t.ID
			if t.Kind == "session" {
				// Its own part, as a target takes it.
				id = id[strings.Index(id, ":")+1:]
				if len(id) > 8 {
					id = id[:8]
				}
			}
			line := fmt.Sprintf("%-10s %-9s %s", id, t.Kind, t.Name)
			if t.Detail != "" {
				line += " · " + t.Detail
			}
			if t.Agent != "" {
				line += " · " + t.Agent
			}
			if t.Status != "" {
				line += " · " + t.Status
			}
			fmt.Println(line)
		}
		return nil
	case "reply":
		if len(rest) < 2 {
			return errors.New(`reply MESSAGE-ID "answer"`)
		}
		var v workbench.AgentMessage
		if err := c.call("POST", "messages/"+url.PathEscape(rest[0])+"/reply", map[string]string{"caller": c.caller, "text": strings.Join(rest[1:], " ")}, &v); err != nil {
			return err
		}
		switch v.ReplyStatus {
		case "undeliverable":
			fmt.Printf("Replied to %s, but its sender's session is gone: the reply is kept with the message.\n", v.ID)
		default:
			fmt.Printf("Replied to %s: sent back to %s. Reply again with more when you have it.\n", v.ID, v.FromLabel)
		}
		return nil
	}
	if len(rest) < 2 {
		return fmt.Errorf(`%s TARGET "message"`, action)
	}
	var res workbench.AgentMessageResult
	req := workbench.AgentMessageRequest{Caller: c.caller, To: rest[0], Text: strings.Join(rest[1:], " "), New: fresh}
	if err := c.call("POST", "messages", req, &res); err != nil {
		return err
	}
	where := res.Message.ToLabel
	switch res.State {
	case "queued":
		fmt.Printf("Queued for %s (message %s; %d ahead of it).\n", where, res.Message.ID, res.Ahead)
	case "held":
		fmt.Printf("Queued for %s (message %s), but its queue is paused: it waits for the user to resume it.\n", where, res.Message.ID)
	case "steered":
		fmt.Printf("Sent into %s's current turn (message %s).\n", where, res.Message.ID)
	default:
		fmt.Printf("Sent to %s (message %s).\n", where, res.Message.ID)
	}
	if sid := res.Message.ToSession; sid != "" && (res.Started || res.Continued) {
		if res.Continued {
			fmt.Printf("It went to session %s, the one your earlier message to %s started. Use --new only for an unrelated task.\n", sid, rest[0])
		} else {
			fmt.Printf("It started session %s; your later asks to %s go on there (--new starts another, for an unrelated task).\n", sid, rest[0])
		}
	}
	if wait == 0 {
		fmt.Println("Its replies come back to this session as new messages.")
		return nil
	}
	// Waiting here: asked often at first, then every few seconds; a restart
	// of the workbench in between is waited out.
	deadline := time.Now().Add(wait)
	pause := 500 * time.Millisecond
	for time.Now().Before(deadline) {
		time.Sleep(pause)
		if pause < 5*time.Second {
			pause *= 2
		}
		var v workbench.AgentMessage
		if err := c.call("GET", "messages/"+url.PathEscape(res.Message.ID), nil, &v); err != nil {
			if c2, err2 := newLocalClient(dataDir); err2 == nil {
				c = c2
			}
			continue
		}
		if v.Status == "answered" || v.Status == "failed" {
			how := "replied"
			if v.Auto {
				how = "did not reply; its last words, forwarded automatically"
			}
			fmt.Printf("\n%s %s:\n\n%s\n", where, how, v.Reply)
			if v.Status == "failed" {
				return errors.New("no answer")
			}
			return nil
		}
	}
	return fmt.Errorf("no reply from %s within %s (message %s; it may still come back to this session)", where, wait, res.Message.ID)
}

// mailboxCall leaves a request in the workbench's mailbox and waits for
// its answer (local_mailbox.go).
func mailboxCall(dir string, req workbench.MailboxRequest, timeout time.Duration) (workbench.MailboxResponse, error) {
	var res workbench.MailboxResponse
	b, err := json.Marshal(req)
	if err != nil {
		return res, err
	}
	id := fmt.Sprintf("%d-%d", os.Getpid(), time.Now().UnixNano())
	tmp := filepath.Join(dir, id+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return res, err
	}
	if err := os.Rename(tmp, filepath.Join(dir, id+".req")); err != nil {
		os.Remove(tmp)
		return res, err
	}
	answer := filepath.Join(dir, id+".res")
	// The workbench takes a request within moments; one still there after
	// a while means it is not running: taken back, so it never runs late.
	pickup := time.Now().Add(10 * time.Second)
	for time.Now().Before(pickup) {
		if _, err := os.Stat(filepath.Join(dir, id+".req")); err != nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if os.Remove(filepath.Join(dir, id+".req")) == nil {
		return res, errors.New("the workbench is not running (nothing took the request)")
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(answer); err == nil {
			os.Remove(answer)
			return res, json.Unmarshal(data, &res)
		}
		time.Sleep(150 * time.Millisecond)
	}
	return res, errors.New("the workbench did not answer")
}
