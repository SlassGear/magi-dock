package workbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"time"
)

// The agents' mailbox (docs/architecture.md#agent-messages): a sandbox that blocks the network
// (Codex's workspace-write, which refuses even loopback and Unix sockets)
// still lets an agent write to the temporary directory. The command then
// leaves its request there as a file, and the workbench answers with one;
// the same token is checked as over HTTP. The folder is the user's alone.

// EnvMailbox names the folder for the magi-dock command.
const EnvMailbox = "MAGI_DOCK_MAILBOX"

// MailboxRequest is a request the command leaves in the mailbox.
type MailboxRequest struct {
	Method string          `json:"method"`
	Path   string          `json:"path"`
	Token  string          `json:"token"`
	Body   json.RawMessage `json:"body,omitempty"`
}

// MailboxResponse is the workbench's answer to one.
type MailboxResponse struct {
	Status int    `json:"status"`
	Body   string `json:"body"`
}

// mailboxDir is the mailbox of the workbench with this data directory
// ("" on Windows, whose agents reach the workbench over loopback).
func mailboxDir(dataDir string) string {
	if goruntime.GOOS == "windows" {
		return ""
	}
	sum := sha256.Sum256([]byte(dataDir))
	return filepath.Join(os.TempDir(), fmt.Sprintf("agent-workbench-%d", os.Getuid()), hex.EncodeToString(sum[:])[:12])
}

// prepareMailbox makes the folder, the user's only, refusing one that is
// a link or someone else's.
func prepareMailbox(dir string) error {
	parent := filepath.Dir(dir)
	for _, d := range []string{parent, dir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
		info, err := os.Lstat(d)
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !ownedByMe(info) {
			return fmt.Errorf("%s is not a folder of this user's", d)
		}
		if err := os.Chmod(d, 0o700); err != nil {
			return err
		}
	}
	return nil
}

// serveMailbox answers the mailbox's requests until ctx ends.
func (s *Server) serveMailbox(ctx context.Context) {
	dir := mailboxDir(s.Manager.store.dir)
	if dir == "" {
		return
	}
	if err := prepareMailbox(dir); err != nil {
		fmt.Fprintln(os.Stderr, "agent mailbox:", err)
		return
	}
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			name := e.Name()
			path := filepath.Join(dir, name)
			info, err := e.Info()
			if err != nil {
				continue
			}
			// Answers nobody took, and requests half written, go after a while.
			if !strings.HasSuffix(name, ".req") {
				if time.Since(info.ModTime()) > 10*time.Minute {
					os.Remove(path)
				}
				continue
			}
			// Too old: its command has given up (and may have tried again);
			// done now, it would surprise.
			if !info.Mode().IsRegular() || info.Size() > 1<<20 || time.Since(info.ModTime()) > 2*time.Minute {
				os.Remove(path)
				continue
			}
			data, err := os.ReadFile(path)
			os.Remove(path)
			if err != nil {
				continue
			}
			go s.answerMailbox(dir, strings.TrimSuffix(name, ".req"), data)
		}
	}
}

func (s *Server) answerMailbox(dir, id string, data []byte) {
	res := MailboxResponse{Status: 400, Body: "a request the workbench cannot read"}
	defer func() {
		// Whatever a request holds, it never takes the workbench down.
		if v := recover(); v != nil {
			res = MailboxResponse{Status: 500, Body: fmt.Sprint("the request failed: ", v)}
		}
		b, _ := json.Marshal(res)
		tmp := filepath.Join(dir, id+".res.tmp")
		if os.WriteFile(tmp, b, 0o600) == nil {
			os.Rename(tmp, filepath.Join(dir, id+".res"))
		}
	}()
	var req MailboxRequest
	if json.Unmarshal(data, &req) != nil || strings.Contains(req.Path, "..") {
		return
	}
	switch req.Method {
	case "GET", "POST", "PUT", "DELETE":
	default:
		return
	}
	body := []byte(req.Body)
	if len(body) == 0 {
		body = nil
	}
	r, err := http.NewRequest(req.Method, "http://127.0.0.1/api/local/"+strings.TrimPrefix(req.Path, "/"), bytes.NewReader(body))
	if err != nil {
		res.Body = err.Error()
		return
	}
	r.RemoteAddr = "127.0.0.1:1"
	r.Header.Set(agentHeader, req.Token)
	r.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	s.localAgentAPI(w, r)
	res = MailboxResponse{Status: w.Code, Body: w.Body.String()}
}
