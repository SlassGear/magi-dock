package workbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type grant struct {
	preview string
	expires time.Time
}
type Server struct {
	Manager    *Manager
	Assets     fs.FS
	Host       string
	Pairing    string
	initErr    error
	creationMu sync.Mutex
	mu         sync.Mutex
	// remote is how other devices sign in (auth.go); user and pass are the
	// password sign-in, empty until first turned on.
	remote     string
	user, pass string
	// fileGrants sign in file previews on the workbench's own address;
	// signinGen ends those (and pairing sessions) when sign-in rules change.
	fileGrants map[string]fileGrant
	signinGen  uint64
	// authChanged wakes open terminal sockets to check their sign-in again
	// when sign-ins end (terminal.go).
	authChanged *notifier
	// localSignin makes this computer sign in too, for a workbench reached
	// through a tunnel here (read without the lock by hostAccess).
	localSignin atomic.Bool
	// allowedOrigins may make changes besides the page's own host (auth.go).
	allowedOrigins []string
	// base is the path prefix the pages are served under, prevBase the one
	// before a change from Settings (basepath.go).
	base, prevBase atomic.Value
	auth           map[string]time.Time
	grants         map[string]grant
	attempts       map[string][]time.Time
	// build identifies the embedded web build, so open pages can tell
	// they run an older one.
	build string
	// stopToken and stop serve the command's local shutdown (control.go).
	stopToken string
	// agentToken authorizes the agents' commands (local_agent.go).
	agentToken string
	stop       func()
	// Where and how this workbench runs, for the About tab (about.go).
	listen, mode string
	started      time.Time
	// The session lists pages last had, and the compression of what is
	// sent (sessionlist.go).
	lists    sessionLists
	compress func(http.Handler) http.HandlerFunc
}

// assetBuild hashes the embedded index page; Vite renames the bundles it
// links whenever the web build changes.
func assetBuild(assets fs.FS) string {
	if assets == nil {
		return ""
	}
	data, err := fs.ReadFile(assets, "index.html")
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:6])
}

func NewServer(m *Manager, assets fs.FS, host, pairing string) *Server {
	s := &Server{Manager: m, Assets: assets, Host: host, Pairing: pairing, auth: map[string]time.Time{}, grants: map[string]grant{}, attempts: map[string][]time.Time{}, fileGrants: map[string]fileGrant{}, build: assetBuild(assets), compress: compressor(), authChanged: newNotifier()}
	if h, port, err := net.SplitHostPort(host); err == nil {
		m.mu.Lock()
		m.previewHost = h
		m.previewPort = port
		m.mu.Unlock()
	}
	// On errors other devices stay refused.
	s.remote, s.initErr = loadRemoteAccess(m.store.db)
	if s.initErr == nil {
		s.initErr = s.loadCredentialsLocked()
	}
	if s.initErr == nil {
		var on bool
		on, s.initErr = loadLocalSignin(m.store.db)
		// Without a sign-in method nobody could get in.
		s.localSignin.Store(on && s.remote != remoteOff)
	}
	if s.initErr == nil {
		s.allowedOrigins, s.initErr = loadAllowedOrigins(m.store.db)
	}
	if s.initErr == nil {
		var base string
		base, s.initErr = loadBasePath(m.store.db)
		s.base.Store(base)
	}
	if s.initErr == nil {
		switch s.remote {
		case remotePairing:
			s.initErr = s.ensurePairingCode()
		case remotePassword:
			s.initErr = s.ensureCredentialsLocked()
		}
	}
	return s
}
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
func bad(w http.ResponseWriter, err error) { http.Error(w, err.Error(), http.StatusBadRequest) }
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(w, r.Body, 2*1024*1024)).Decode(v)
}
func (s *Server) validSessionLocked(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	expires := s.auth[c.Value]
	if time.Now().After(expires) {
		delete(s.auth, c.Value)
		return false
	}
	return true
}

// authorized: this computer always; other devices by the remote access mode.
func (s *Server) authorized(r *http.Request) bool {
	switch s.hostAccess(r) {
	case hostLocal:
		return true
	case hostAuth:
		s.mu.Lock()
		defer s.mu.Unlock()
		switch s.remote {
		case remotePassword:
			return s.validPasswordLocked(r)
		case remotePairing:
			return s.validSessionLocked(r)
		}
	}
	return false
}

// settings is what the Settings dialog shows; secrets are fetched apart.
func (s *Server) settings(r *http.Request) map[string]any {
	s.mu.Lock()
	out := map[string]any{"remoteAccess": s.remote, "localSignin": s.localSignin.Load(), "thisComputer": thisComputer(r), "allowedOrigins": s.allowedOrigins, "signedIn": s.signedInLocked(), "basePath": s.basePath()}
	if s.user != "" {
		out["username"] = s.user
	}
	s.mu.Unlock()
	// Local data: events are a delivery buffer, kept for a week.
	out["storageBytes"] = s.Manager.store.Size()
	out["retentionDays"] = int(eventRetention / (24 * time.Hour))
	return out
}
func (s *Server) ensurePairingCode() error {
	if s.Pairing != "" {
		return nil
	}
	code := token()
	if err := writePrivateFile(s.Manager.store.dir, "pairing-code", []byte(code)); err != nil {
		return err
	}
	s.Pairing = code
	return nil
}
func (s *Server) sessionCookie(w http.ResponseWriter, key string) {
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: key, HttpOnly: true, SameSite: http.SameSiteStrictMode, Path: s.cookiePath(), MaxAge: 43200})
}
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.URL.Path == "/api/local/shutdown" {
		// Before the host and origin rules: the command is not a page.
		s.localShutdown(w, r)
		return
	}
	if r.URL.Path == "/api/local/before-restart" {
		s.localBeforeRestart(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/local/") {
		s.localAgentAPI(w, r)
		return
	}
	if _, ok := s.previewID(r.Host); ok {
		s.preview(w, r)
		return
	}
	access := s.hostAccess(r)
	if access == hostDenied {
		http.Error(w, "unrecognized host", 403)
		return
	}
	// Previews and the agents' API above keep the root (basepath.go).
	if s.underBase(w, r) {
		return
	}
	if strings.HasPrefix(r.URL.Path, filesPrefix) {
		// Signed in by a file grant the sign-in issued (files.go).
		s.serveFiles(w, r, access)
		return
	}
	if access == hostAuth {
		s.mu.Lock()
		mode := s.remote
		s.mu.Unlock()
		switch mode {
		case remotePairing:
			// The app is served; its API needs the pairing session.
		case remotePassword:
			if !s.checkPassword(w, r) {
				return
			}
		default:
			remotePage(w, http.StatusForbidden, "off", "Access from other devices is off", "This Magi Dock only answers on the computer that runs it. To use it from here, open Settings there and choose a pairing code or a password for other devices.")
			return
		}
	}
	w.Header().Set("Referrer-Policy", "strict-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'; frame-src 'self' http://*.localhost:*; frame-ancestors 'none'")
	// Changes must come from a page on the same host the request names, or
	// an allowed origin (auth.go).
	if r.Method != "GET" && r.Method != "HEAD" && !s.originAllowed(r, access) {
		http.Error(w, originRefusal(r, access), 403)
		return
	}
	if r.URL.Path == "/api/auth/status" && r.Method == "GET" {
		authenticated := s.authorized(r)
		s.mu.Lock()
		mode := s.remote
		s.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		// thisComputer: a browser on the workbench computer, where "Show in
		// Files" opens; elsewhere paths download.
		writeJSON(w, map[string]any{"authenticated": authenticated, "local": access == hostLocal, "thisComputer": thisComputer(r), "method": mode})
		return
	}
	if r.URL.Path == "/api/login" && r.Method == "POST" {
		s.mu.Lock()
		now := time.Now()
		limited := s.limitedLocked("pairing", r.RemoteAddr, now)
		if !limited {
			s.attemptLocked("pairing", r.RemoteAddr, now)
		}
		s.mu.Unlock()
		if limited {
			http.Error(w, "try again in a minute", 429)
			return
		}
		var input struct {
			Code string `json:"code"`
		}
		if err := decode(w, r, &input); err != nil {
			bad(w, err)
			return
		}
		s.mu.Lock()
		if s.remote != remotePairing || s.Pairing == "" || !sameSecret(input.Code, s.Pairing) {
			s.mu.Unlock()
			http.Error(w, "invalid pairing code", 401)
			return
		}
		key := token()
		for k, t := range s.auth {
			if now.After(t) {
				delete(s.auth, k)
			}
		}
		s.auth[key] = now.Add(12 * time.Hour)
		s.mu.Unlock()
		s.sessionCookie(w, key)
		writeJSON(w, map[string]any{"ok": true})
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") {
		w.Header().Set("Cache-Control", "no-store")
		if !s.authorized(r) {
			http.Error(w, "pair this browser first", 401)
			return
		}
		if r.URL.Path == "/api/events" {
			// A stream: sent as it comes.
			s.api(w, r)
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/terminals/") && strings.HasSuffix(r.URL.Path, "/socket") && r.Method == "GET" {
			// A WebSocket: taken over from the HTTP server (terminal.go).
			s.terminalSocket(w, r, access)
			return
		}
		s.compress(http.HandlerFunc(s.api)).ServeHTTP(w, r)
		return
	}
	s.compress(http.HandlerFunc(s.static)).ServeHTTP(w, r)
}

// static serves the web app's files.
func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != "GET" && r.Method != "HEAD" {
		// A change sent to a page address (an API call that missed): not
		// the page, which the caller would read as its answer.
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-cache")
	path := strings.TrimPrefix(r.URL.Path, "/")
	if path == "" {
		path = "index.html"
	}
	data, err := fs.ReadFile(s.Assets, path)
	if err == nil && strings.HasPrefix(path, "assets/") {
		// Named by their content (Vite): a new build has new names, which
		// index.html (always checked) points to. Kept by the browser alone.
		w.Header().Set("Cache-Control", "private, max-age=31536000, immutable")
	}
	if err != nil && strings.HasPrefix(path, "assets/") {
		// A file of another build (a page loaded before an update asks for
		// a chunk by its old name): the page would read itself as a script.
		http.NotFound(w, r)
		return
	}
	if err != nil {
		// Any other address is the page's own (a session's, an assistant's;
		// docs/architecture.md#http-api), which finds what it names or says it is not there.
		path = "index.html"
		data, err = fs.ReadFile(s.Assets, path)
	}
	if err != nil {
		http.Error(w, "Build the web frontend first", 503)
		return
	}
	if strings.HasSuffix(path, ".js") {
		w.Header().Set("Content-Type", "text/javascript")
	}
	if strings.HasSuffix(path, ".css") {
		w.Header().Set("Content-Type", "text/css")
	}
	if strings.HasSuffix(path, ".html") {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		data = basePage(data, s.basePath())
	}
	// The tab icon: with nosniff, browsers show it only by its own type.
	if strings.HasSuffix(path, ".svg") {
		w.Header().Set("Content-Type", "image/svg+xml")
	}
	_, _ = w.Write(data)
}
func (s *Server) api(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/api/")
	m := s.Manager
	switch {
	case strings.HasPrefix(path, "messages/") && r.Method == "GET":
		// An agent's message, for the page's links (docs/architecture.md#agent-messages).
		v, err := m.AgentMessageNow(strings.TrimPrefix(path, "messages/"))
		if err != nil {
			http.Error(w, err.Error(), 404)
			return
		}
		writeJSON(w, v)
	case strings.HasPrefix(path, "sessions/") && strings.HasSuffix(path, "/asks") && r.Method == "GET":
		// What a session asked other agents and waits for.
		list := m.PendingAsks(strings.TrimSuffix(strings.TrimPrefix(path, "sessions/"), "/asks"))
		if list == nil {
			list = []AgentMessage{}
		}
		writeJSON(w, list)
	case path == "agents/setup":
		// Which program runs each agent and where it keeps its data.
		switch r.Method {
		case "GET":
		case "PUT":
			var v AgentsSetup
			if err := decode(w, r, &v); err != nil {
				bad(w, err)
				return
			}
			if err := m.SetAgents(v); err != nil {
				var conflict conflictError
				if errors.As(err, &conflict) {
					http.Error(w, err.Error(), http.StatusConflict)
					return
				}
				bad(w, err)
				return
			}
		default:
			http.Error(w, "method not allowed", 405)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, m.AgentsView())
	case strings.HasPrefix(path, "agents/") && (strings.HasSuffix(path, "/check") || strings.Contains(path, "/login")):
		parts := strings.Split(path, "/")
		if len(parts) < 3 || !validAgent(parts[1]) {
			http.NotFound(w, r)
			return
		}
		agent := parts[1]
		switch {
		case len(parts) == 3 && parts[2] == "check" && r.Method == "POST":
			var v AgentSetup
			if err := decode(w, r, &v); err != nil {
				bad(w, err)
				return
			}
			view, err := m.CheckAgent(agent, v)
			if err != nil {
				bad(w, err)
				return
			}
			writeJSON(w, view)
		case len(parts) == 3 && parts[2] == "login":
			switch r.Method {
			case "POST":
				var v struct{ Method string }
				if err := decode(w, r, &v); err != nil {
					bad(w, err)
					return
				}
				st, err := m.StartLogin(agent, v.Method)
				if err != nil {
					bad(w, err)
					return
				}
				writeJSON(w, st)
			case "GET":
				w.Header().Set("Cache-Control", "no-store")
				if st := m.loginState(agent); st != nil {
					writeJSON(w, st)
				} else {
					writeJSON(w, loginState{State: "none"})
				}
			case "DELETE":
				m.CancelLogin(agent)
				writeJSON(w, map[string]any{"ok": true})
			default:
				http.Error(w, "method not allowed", 405)
			}
		case len(parts) == 4 && parts[2] == "login" && parts[3] == "code" && r.Method == "POST":
			var v struct{ Code string }
			if err := decode(w, r, &v); err != nil {
				bad(w, err)
				return
			}
			st, err := m.LoginCode(agent, v.Code)
			if err != nil {
				bad(w, err)
				return
			}
			writeJSON(w, st)
		default:
			http.NotFound(w, r)
		}
	case path == "agents/codex/usage/reset":
		if r.Method != "POST" {
			http.Error(w, "method not allowed", 405)
			return
		}
		var v resetRequest
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		result, err := m.consumeReset(v)
		if err != nil {
			outcome := "notAttempted"
			if result.Attempted {
				outcome = "uncertain"
			}
			writeJSON(w, map[string]any{"outcome": outcome, "message": err.Error()})
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, result)
	case strings.HasPrefix(path, "agents/"):
		parts := strings.Split(path, "/")
		if len(parts) != 3 || !validAgent(parts[1]) {
			http.NotFound(w, r)
			return
		}
		agent := parts[1]
		if parts[2] == "defaults" {
			if r.Method != "GET" && r.Method != "PUT" {
				http.Error(w, "method not allowed", 405)
				return
			}
			key := "defaults:" + agent
			if r.Method == "PUT" {
				var o Options
				if err := decode(w, r, &o); err != nil {
					bad(w, err)
					return
				}
				if err := m.store.setting(key, o); err != nil {
					bad(w, err)
					return
				}
			}
			// What new sessions start with: the built-in defaults (automatic
			// approvals) under the saved ones.
			writeJSON(w, m.newSessionDefaults(agent))
			return
		}
		if parts[2] == "commands" && r.Method == "GET" {
			// The new session box's "/" commands and "$" skills, before a
			// session exists (commands.go, freshFor).
			cwd := r.URL.Query().Get("cwd")
			if cwd == "" {
				cwd = os.TempDir()
			}
			writeJSON(w, freshCatalog(agent, m.readMetadata(agent, cwd, false, false)))
			return
		}
		if r.Method != "GET" || (parts[2] != "capabilities" && parts[2] != "usage") {
			http.NotFound(w, r)
			return
		}
		cwd := r.URL.Query().Get("cwd")
		if cwd == "" {
			cwd = os.TempDir()
		}
		v := m.readMetadata(agent, cwd, parts[2] == "usage" && r.URL.Query().Get("refresh") == "1", parts[2] == "usage")
		// Polled every minute: unchanged, not sent again.
		writeJSONCached(w, r, v)
	case strings.HasPrefix(path, "sessions/") && strings.HasSuffix(path, "/preview-tabs") && strings.Count(path, "/") == 2:
		// What the session's preview panel had open (preview_tabs.go).
		id := strings.TrimSuffix(strings.TrimPrefix(path, "sessions/"), "/preview-tabs")
		if _, ok := m.catalog.Find(id); !ok && m.findUnlocked(id) == nil {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		switch r.Method {
		case "GET":
			writeJSON(w, m.PreviewTabsOf(id))
		case "PUT":
			var v PreviewTabs
			if err := decode(w, r, &v); err != nil {
				bad(w, err)
				return
			}
			out, err := m.SetPreviewTabs(id, v)
			if err != nil {
				bad(w, err)
				return
			}
			writeJSON(w, out)
		default:
			http.Error(w, "method not allowed", 405)
		}
	case strings.HasPrefix(path, "side-chats/") || (strings.HasPrefix(path, "sessions/") && strings.HasSuffix(path, "/side-chats")):
		s.sideAPI(w, r, path)
	case strings.HasPrefix(path, "terminals/") || (strings.HasPrefix(path, "sessions/") && strings.HasSuffix(path, "/terminals")):
		s.terminalAPI(w, r, path, s.hostAccess(r))
	case path == "terminal-audit" && r.Method == "GET":
		list, err := m.TerminalAudit(100)
		if err != nil {
			http.Error(w, err.Error(), 500)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, list)
	case strings.HasPrefix(path, "sessions/") && (r.Method == "GET" || r.Method == "PATCH"):
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			http.NotFound(w, r)
			return
		}
		id := parts[1]
		if parts[2] == "live" && r.Method == "GET" {
			writeJSON(w, m.Live(id))
			return
		}
		if parts[2] == "holder" && r.Method == "GET" {
			h, err := m.SessionHolder(id)
			if err != nil {
				bad(w, err)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeJSON(w, h)
			return
		}
		if parts[2] == "background-output" && r.Method == "GET" {
			text, err := m.TaskOutput(id, r.URL.Query().Get("task"))
			if err != nil {
				bad(w, err)
				return
			}
			// Not kept by the browser (command output can hold anything);
			// compressed on the way.
			writeJSON(w, map[string]any{"text": text})
			return
		}
		if parts[2] == "commands" && r.Method == "GET" {
			// "/" commands and "$" skills for the composer.
			cat, err := m.Catalog(id)
			if err != nil {
				bad(w, err)
				return
			}
			writeJSON(w, cat)
			return
		}
		if parts[2] == "telemetry" && r.Method == "GET" {
			m.ContextUsage(id)
			writeJSON(w, m.Telemetry(id))
			return
		}
		if parts[2] == "options" && r.Method == "PATCH" {
			// Only the settings that change: the page may not know yet
			// of others chosen elsewhere.
			var change json.RawMessage
			err := decode(w, r, &change)
			if err == nil {
				err = json.Unmarshal(change, &Options{})
			}
			if err != nil {
				bad(w, err)
				return
			}
			if _, err := m.changeOptions(id, func(o *Options) { _ = json.Unmarshal(change, o) }, true); err != nil {
				bad(w, err)
				return
			}
			writeJSON(w, m.Telemetry(id))
			return
		}
		http.NotFound(w, r)
	case path == "options-refresh":
		// The agents' capabilities: how often they are read again, and a
		// refresh now (options_refresh.go).
		switch r.Method {
		case "GET":
		case "PUT":
			var v struct{ IntervalMinutes int }
			if err := decode(w, r, &v); err != nil {
				bad(w, err)
				return
			}
			if err := m.SetOptionsRefreshEvery(v.IntervalMinutes); err != nil {
				bad(w, err)
				return
			}
		case "POST":
			m.RefreshOptionsNow()
		default:
			http.NotFound(w, r)
			return
		}
		st := m.OptionsRefreshState()
		if r.Method == "POST" {
			st.Refreshing = true
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, st)
	case path == "settings" && r.Method == "GET":
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, s.settings(r))
	case path == "settings" && r.Method == "PUT":
		var input struct {
			RemoteAccess *string `json:"remoteAccess"`
			LocalSignin  *bool   `json:"localSignin"`
			// Allowed origins, replaced as a whole when given.
			AllowedOrigins *[]string `json:"allowedOrigins"`
			Username       *string   `json:"username"`
			Password       *string   `json:"password"`
		}
		if err := decode(w, r, &input); err != nil {
			bad(w, err)
			return
		}
		if input.RemoteAccess == nil || !validRemoteAccess(*input.RemoteAccess) {
			bad(w, errors.New("remoteAccess must be off, pairing or password"))
			return
		}
		mode := *input.RemoteAccess
		s.mu.Lock()
		before, user, pass := s.remote, s.user, s.pass
		localBefore := s.localSignin.Load()
		local := localBefore
		if input.LocalSignin != nil {
			local = *input.LocalSignin
		}
		if local && mode == remoteOff {
			s.mu.Unlock()
			bad(w, errors.New("signing in on this computer needs a pairing code or a password"))
			return
		}
		origins := s.allowedOrigins
		if input.AllowedOrigins != nil {
			var err error
			if origins, err = cleanOrigins(*input.AllowedOrigins); err != nil {
				s.mu.Unlock()
				bad(w, err)
				return
			}
		}
		if input.Username != nil {
			user = *input.Username
		}
		if input.Password != nil {
			pass = *input.Password
		}
		changed := user != s.user || pass != s.pass
		var err error
		switch {
		case changed:
			if err = checkCredentials(user, pass); err == nil {
				err = s.saveCredentialsLocked(user, pass)
			}
		case mode == remotePassword:
			err = s.ensureCredentialsLocked()
		}
		if err == nil && mode == remotePairing {
			err = s.ensurePairingCode()
		}
		if err == nil {
			list, _ := json.Marshal(origins)
			err = saveSettings(m.store.db, map[string]string{"remote_access": mode, "local_signin": strconv.FormatBool(local), "allowed_origins": string(list)})
		}
		if err != nil {
			s.mu.Unlock()
			bad(w, err)
			return
		}
		s.remote = mode
		s.localSignin.Store(local)
		s.allowedOrigins = origins
		if mode != before || changed || local != localBefore {
			// Sign-ins under the old rules end, file grants with them.
			s.auth = map[string]time.Time{}
			s.signinGen++
			defer s.authChanged.Broadcast()
		}
		if mode == remotePairing && s.hostAccess(r) == hostAuth && !s.validSessionLocked(r) {
			// The device that saved stays connected where pairing applies.
			key := token()
			s.auth[key] = time.Now().Add(12 * time.Hour)
			s.sessionCookie(w, key)
		}
		s.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, s.settings(r))
	case path == "settings/base-path" && r.Method == "PUT":
		var input struct {
			BasePath string `json:"basePath"`
		}
		if err := decode(w, r, &input); err != nil {
			bad(w, err)
			return
		}
		base, err := SaveBasePath(m.store, input.BasePath)
		if err != nil {
			bad(w, err)
			return
		}
		// Pages move to the new address; the old one moves there too.
		if old := s.basePath(); old != base {
			s.prevBase.Store(old)
		}
		s.base.Store(base)
		// The device that saved stays signed in under the new prefix.
		s.mu.Lock()
		if s.validSessionLocked(r) {
			c, _ := r.Cookie(sessionCookie)
			s.sessionCookie(w, c.Value)
		}
		s.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, s.settings(r))
	case path == "settings/signout-others" && r.Method == "POST":
		s.mu.Lock()
		if s.remote != remotePairing {
			s.mu.Unlock()
			bad(w, errors.New("only pairing sign-ins end here; a new password signs every device out"))
			return
		}
		ended := s.signOutOthersLocked(r)
		s.mu.Unlock()
		s.authChanged.Broadcast()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, map[string]any{"ended": ended, "settings": s.settings(r)})
	case path == "about" && r.Method == "GET":
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, s.about())
	case path == "update" && r.Method == "POST":
		s.startUpdate(w, r)
	case path == "updates" && r.Method == "GET":
		tag, link, err := LatestRelease()
		if err != nil {
			http.Error(w, "could not check for updates: "+err.Error(), http.StatusBadGateway)
			return
		}
		writeJSON(w, map[string]any{"current": Version, "latest": tag, "url": link})
	case path == "settings/secrets" && r.Method == "GET":
		s.mu.Lock()
		secrets := map[string]any{}
		if s.remote == remotePairing {
			secrets["pairingCode"] = s.Pairing
		}
		if s.user != "" {
			secrets["username"], secrets["password"] = s.user, s.pass
		}
		s.mu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, secrets)
	case path == "dirs" && r.Method == "GET":
		v, err := listDirs(r.URL.Query().Get("path"))
		switch {
		case errors.Is(err, errOutsideHome):
			http.Error(w, err.Error(), http.StatusForbidden)
		case errors.Is(err, fs.ErrNotExist):
			http.Error(w, "folder not found", http.StatusNotFound)
		case err != nil:
			bad(w, err)
		default:
			writeJSON(w, v)
		}
	case path == "assistants" || strings.HasPrefix(path, "assistants/"):
		s.assistantsAPI(w, r, strings.TrimPrefix(strings.TrimPrefix(path, "assistants"), "/"))
	case path == "routines" || strings.HasPrefix(path, "routines/"):
		s.routinesAPI(w, r, strings.TrimPrefix(strings.TrimPrefix(path, "routines"), "/"))
	case path == "preferences" && r.Method == "GET":
		writeJSON(w, m.PreferencesView())
	case path == "preferences" && r.Method == "PATCH":
		var v struct {
			Suggestions         *bool        `json:"suggestions"`
			PreventSleep        *bool        `json:"preventSleep"`
			PreventLock         *bool        `json:"preventLock"`
			ContinueAfterUpdate *bool        `json:"continueAfterUpdate"`
			ModelCheck          *bool        `json:"modelCheck"`
			AssistantDetail     *DetailLevel `json:"assistantDetail"`
			SessionDetail       *DetailLevel `json:"sessionDetail"`
		}
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		for _, d := range []*DetailLevel{v.AssistantDetail, v.SessionDetail} {
			if d != nil && !d.valid() {
				bad(w, fmt.Errorf("unknown level of detail %q", *d))
				return
			}
		}
		p := m.Preferences()
		if v.Suggestions != nil {
			p.Suggestions = *v.Suggestions
		}
		if v.PreventSleep != nil {
			p.PreventSleep = *v.PreventSleep
		}
		if v.PreventLock != nil {
			p.PreventLock = *v.PreventLock
		}
		if v.ContinueAfterUpdate != nil {
			p.ContinueAfterUpdate = *v.ContinueAfterUpdate
		}
		if v.ModelCheck != nil {
			p.ModelCheck = *v.ModelCheck
		}
		if v.AssistantDetail != nil {
			p.AssistantDetail = *v.AssistantDetail
		}
		if v.SessionDetail != nil {
			p.SessionDetail = *v.SessionDetail
		}
		if err := m.SetPreferences(p); err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, m.PreferencesView())
	case path == "sidebar" && r.Method == "GET":
		writeJSON(w, m.Prefs())
	case path == "sidebar" && r.Method == "POST":
		var v struct{ Op, ID string }
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		p, err := m.UpdatePrefs(v.Op, v.ID)
		if err != nil {
			bad(w, err)
			return
		}
		m.AdjustMemory()
		writeJSON(w, p)
	case path == "workspaces" && r.Method == "GET":
		v, err := m.catalog.Workspaces()
		if err != nil {
			bad(w, err)
			return
		}
		writeJSONCached(w, r, v)
	case path == "sessions" && r.Method == "GET":
		v, err := m.NativeList()
		if err != nil {
			bad(w, err)
			return
		}
		m.markFailed(v)
		if q := r.URL.Query(); q.Has("since") {
			// What changed since the list the page has (sessionlist.go).
			d, err := s.lists.delta(v, q.Get("since"))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			writeJSON(w, d)
			return
		}
		if size, _ := strconv.Atoi(r.URL.Query().Get("limit")); size > 0 {
			if size > 200 {
				size = 200
			}
			start, _ := strconv.Atoi(r.URL.Query().Get("cursor"))
			if start < 0 {
				start = 0
			}
			if start > len(v) {
				start = len(v)
			}
			end := start + size
			if end > len(v) {
				end = len(v)
			}
			next := ""
			if end < len(v) {
				next = strconv.Itoa(end)
			}
			writeJSON(w, map[string]any{"data": v[start:end], "nextCursor": next})
			return
		}
		writeJSON(w, v)
	case path == "folders/sessions" && r.Method == "POST":
		// Archive or delete a project folder's sessions (archive.go).
		var v struct {
			Path, Op string
			DryRun   bool
		}
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		res, err := m.FolderSessions(v.Path, v.Op, v.DryRun)
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, res)
	case path == "sessions" && r.Method == "POST":
		var v struct {
			Agent, Cwd, Title, InitialMessage, RequestID string
			Options                                      *Options `json:",omitempty"`
			// A command that starts the session instead of a first message
			// (Codex /goal, /review: commands.go, freshCommand).
			Command *struct{ Name, Args string } `json:",omitempty"`
			// Upload ids of the images and files added to the first message.
			Images []string `json:",omitempty"`
			Files  []string `json:",omitempty"`
		}
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		if v.Command != nil && (!freshCommand(v.Agent, v.Command.Name) || v.InitialMessage != "" || len(v.Images) > 0 || len(v.Files) > 0) {
			bad(w, fmt.Errorf("/%s cannot start a session", v.Command.Name))
			return
		}
		if v.Command == nil && strings.TrimSpace(v.InitialMessage) == "" && len(v.Images) == 0 && len(v.Files) == 0 {
			bad(w, errors.New("first message is required"))
			return
		}
		files, err := m.uploads.Files(v.Files)
		if err != nil {
			bad(w, err)
			return
		}
		s.creationMu.Lock()
		defer s.creationMu.Unlock()
		raw, _ := json.Marshal(v)
		hash := fmt.Sprintf("%x", sha256.Sum256(raw))
		if v.RequestID != "" {
			var savedHash, response string
			if m.store.db.QueryRow("SELECT payload_hash,response FROM native_creations WHERE request_id=?", v.RequestID).Scan(&savedHash, &response) == nil {
				if savedHash != hash {
					bad(w, errors.New("creation request changed; open a new creation dialog"))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(response))
				return
			}
		}
		// Named by the text; without one, by the first file or "Image".
		named := v.InitialMessage
		if strings.TrimSpace(named) == "" && len(files) > 0 {
			named = files[0].Name
		} else if strings.TrimSpace(named) == "" {
			named = "Image"
		}
		var created Session
		if v.Command != nil {
			named = strings.TrimSpace("/" + v.Command.Name + " " + v.Command.Args)
			created, err = m.createWithCommand(v.Agent, v.Cwd, v.Title, named, v.Command.Name, v.Command.Args, v.Options)
		} else {
			created, err = m.createWithMessage(v.Agent, v.Cwd, v.Title, named, fileLines(v.InitialMessage, files), v.Images, v.Options, "")
		}
		if err != nil {
			bad(w, err)
			return
		}
		if v.RequestID != "" {
			data, _ := json.Marshal(created)
			if _, err := m.store.db.Exec("INSERT INTO native_creations(request_id,payload_hash,response,created) VALUES(?,?,?,?)", v.RequestID, hash, string(data), nowStamp()); err != nil {
				bad(w, err)
				return
			}
		}
		writeJSON(w, created)
	case path == "engines/warm" && r.Method == "POST":
		// The first message of a new session is being written.
		var v struct {
			Agent, Cwd string
			Options    *Options `json:",omitempty"`
		}
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		if err := m.WarmNew(v.Agent, v.Cwd, v.Options); err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	case path == "engines/starting" && r.Method == "GET":
		writeJSON(w, m.EngineStarting(r.URL.Query().Get("agent"), r.URL.Query().Get("cwd")))
	case path == "events" && r.Method == "GET":
		s.events(w, r)
	case path == "uploads" && r.Method == "POST":
		// An image for a message: its bytes, nothing else.
		data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, uploadMax))
		if err != nil {
			http.Error(w, fmt.Sprintf("an image can be at most %.2f MB", float64(uploadMax)/(1<<20)), http.StatusRequestEntityTooLarge)
			return
		}
		up, err := m.uploads.Save(data)
		if errors.Is(err, errUnsupportedImage) {
			http.Error(w, err.Error(), http.StatusUnsupportedMediaType)
			return
		}
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, up)
	case path == "uploads/files" && r.Method == "POST":
		// A file of any kind for a message: its bytes, its name in the query.
		up, err := m.uploads.SaveFile(http.MaxBytesReader(w, r.Body, uploadFileMax), r.URL.Query().Get("name"))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			http.Error(w, fmt.Sprintf("a file can be at most %d MB", uploadFileMax>>20), http.StatusRequestEntityTooLarge)
			return
		}
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, up)
	case strings.HasPrefix(path, "uploads/") && (r.Method == "GET" || r.Method == "HEAD"):
		s.serveUpload(w, r, strings.TrimPrefix(path, "uploads/"))
	case path == "history" && r.Method == "GET":
		id := r.URL.Query().Get("session")
		if r.URL.Query().Get("kept") != "" {
			m.keptHistory(w, r, id)
			return
		}
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 500 {
			limit = 200
		}
		if err := m.Attach(id); err != nil {
			bad(w, err)
			return
		}
		m.mu.Lock()
		rt := m.find(id)
		native := rt.session
		live := rt.turn
		own := rt.proc != nil
		var fork *forkSource
		if native.Agent == "claude" && native.NativeID == "" && rt.fork != nil {
			f := *rt.fork
			fork = &f
		}
		m.mu.Unlock()
		deletions := m.kept.deletions()
		var v HistoryPage
		var err error
		if fork != nil {
			v, err = m.catalog.pendingForkHistory(native, *fork, r.URL.Query().Get("before"), limit)
		} else {
			v, err = m.catalog.HistoryWithState(native, r.URL.Query().Get("before"), limit, own, live)
		}
		if errors.Is(err, errNoTranscript) && (own || fork != nil) {
			// A new session's engine runs here but Claude has not written
			// its transcript yet: nothing to show before the live events.
			v, err = HistoryPage{Events: []Event{}}, nil
		}
		if err != nil {
			bad(w, err)
			return
		}
		if native.Agent == "codex" {
			// Codex's history leaves out goal changes (codex_goals.go).
			v.Events = withGoalChanges(v.Events, m.codexGoalChanges(native.ID), !v.HasMore, native.ID)
		}
		if !live && m.isExternal(native) {
			live, _ = m.externalRunning(native)
		}
		// A running turn's unfinished tools are still running, and the
		// separate reader reports a running Codex turn as interrupted.
		v.Running = live
		if live {
			v.Events = dropLiveTurnSummary(v.Events)
		}
		writeJSON(w, v)
		// The next time this session is opened it shows at once
		// (history_kept.go).
		if fork == nil && native.NativeID != "" && limit == historyPageSize && r.URL.Query().Get("before") == "" && len(v.Events) > 0 {
			go m.keepHistory(native.ID, v, deletions)
		}
	case path == "download" && (r.Method == "GET" || r.Method == "HEAD"):
		s.download(w, r)
	case (path == "media" || path == "thumb") && r.Method == "GET":
		if err := m.Attach(r.URL.Query().Get("session")); err != nil {
			bad(w, err)
			return
		}
		if path == "thumb" {
			s.thumb(w, r)
		} else {
			s.media(w, r)
		}
	case path == "text" && (r.Method == "GET" || r.Method == "PUT"):
		s.textFile(w, r)
	case path == "snippets" && (r.Method == "GET" || r.Method == "PUT"):
		s.snippetsAPI(w, r)
	case path == "wiki" || path == "wiki/media":
		s.wikiAPI(w, r, path)
	case path == "resolve" && r.Method == "GET":
		// Where a path a session wrote is, relative to its directory, so the
		// page can show it in its file list.
		q := r.URL.Query()
		if err := m.Attach(q.Get("session")); err != nil {
			bad(w, err)
			return
		}
		full, rel, err := m.ResolvePath(q.Get("session"), q.Get("base"), q.Get("path"))
		if errors.Is(err, os.ErrNotExist) {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		} else if err != nil {
			bad(w, err)
			return
		}
		info, err := os.Stat(full)
		if err != nil {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		writeJSON(w, map[string]any{"path": filepath.ToSlash(rel), "directory": info.IsDir()})
	case path == "files" && r.Method == "GET":
		if err := m.Attach(r.URL.Query().Get("session")); err != nil {
			bad(w, err)
			return
		}
		s.files(w, r)
	case path == "previews" && r.Method == "GET":
		m.mu.Lock()
		list := []*Preview{}
		for _, session := range m.sessions {
			for _, p := range session.previews {
				list = append(list, p)
			}
		}
		m.mu.Unlock()
		writeJSONCached(w, r, list)
	case strings.HasPrefix(path, "previews/") && strings.HasSuffix(path, "/authorize") && r.Method == "POST":
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			http.NotFound(w, r)
			return
		}
		p := m.FindPreview(parts[1])
		if p == nil {
			http.NotFound(w, r)
			return
		}
		s.previewResponse(w, r, p)
	case path == "previews" && r.Method == "POST":
		var v struct {
			Session, Kind, Path, Base, Target, Command string
			Port                                       int
		}
		if err := decode(w, r, &v); err != nil {
			bad(w, err)
			return
		}
		if err := m.Attach(v.Session); err != nil {
			bad(w, err)
			return
		}
		p, err := m.CreatePreview(v.Session, v.Kind, v.Path, v.Base, v.Target, v.Command, v.Port, s.Host)
		if err != nil {
			bad(w, err)
			return
		}
		s.previewResponse(w, r, p)
	case strings.HasPrefix(path, "previews/") && r.Method == "DELETE":
		if err := m.RemovePreview(strings.TrimPrefix(path, "previews/")); err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	case strings.HasPrefix(path, "sessions/") && r.Method == "DELETE":
		parts := strings.Split(path, "/")
		if len(parts) != 4 || parts[2] != "queue" {
			http.NotFound(w, r)
			return
		}
		if err := m.RemoveQueued(parts[1], parts[3]); err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	case strings.HasPrefix(path, "sessions/") && r.Method == "POST" && strings.HasSuffix(path, "/steer") && strings.Count(path, "/") == 4:
		// sessions/{id}/queue/{qid}/steer: send a queued message into the turn.
		parts := strings.Split(path, "/")
		if parts[2] != "queue" {
			http.NotFound(w, r)
			return
		}
		res, err := m.SteerQueued(parts[1], parts[3])
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, res)
	case strings.HasPrefix(path, "sessions/") && r.Method == "POST":
		parts := strings.Split(path, "/")
		if len(parts) != 3 {
			http.NotFound(w, r)
			return
		}
		id, action := parts[1], parts[2]
		var err error
		switch action {
		case "send":
			var v struct {
				Text  string
				Queue bool
				// Steer: into the running turn now (a plain send when idle).
				Steer bool
				// Upload ids of the images and files added to the message.
				Images, Files []string
			}
			err = decode(w, r, &v)
			var files []attached
			if err == nil {
				// Files go as lines that say where they are.
				files, err = m.uploads.Files(v.Files)
				v.Text = fileLines(v.Text, files)
			}
			if err == nil && v.Steer {
				var res SteerResult
				if res, err = m.SteerWith(id, v.Text, v.Images); err == nil {
					writeJSON(w, res)
					return
				}
			} else if err == nil && v.Queue {
				var wasQueued bool
				if wasQueued, err = m.EnqueueWith(id, v.Text, v.Images); err == nil {
					writeJSON(w, map[string]any{"ok": true, "queued": wasQueued})
					return
				}
			} else if err == nil {
				// The page shows the message until its echo: tell it when
				// the agent gets other text, or none ("sent": "").
				sent, ok := m.Outgoing(id, v.Text)
				if !ok {
					writeJSON(w, map[string]any{"ok": true, "sent": ""})
					return
				}
				pending := m.pendingFork(id)
				if err = m.SendWith(id, sent, v.Images); err == nil && pending {
					// A Claude fork becomes its native session with this
					// message: the page follows it there.
					writeJSON(w, map[string]any{"ok": true, "session": m.forkedAs(id)})
					return
				}
				if err == nil && sent != v.Text {
					writeJSON(w, map[string]any{"ok": true, "sent": sent})
					return
				}
			}
		case "queue-resume":
			err = m.ResumeQueue(id)
		case "send-now":
			// Claude: take a steered message that is still waiting in now.
			var v struct{ UUID string }
			if err = decode(w, r, &v); err == nil {
				var answer string
				if answer, err = m.SendNow(id, v.UUID); err == nil {
					writeJSON(w, map[string]any{"ok": true, "sendNow": answer})
					return
				}
			}
		case "end-elsewhere":
			// Ends what holds the session in another client (docs/architecture.md#forks).
			var v struct{ PID int }
			_ = json.NewDecoder(r.Body).Decode(&v)
			h, endErr := m.EndElsewhere(id, v.PID)
			if errors.Is(endErr, errHeldElsewhere) {
				http.Error(w, endErr.Error(), http.StatusConflict)
				return
			}
			if endErr == nil {
				writeJSON(w, h)
				return
			}
			err = endErr
		case "command":
			var v struct{ Name, Args, Replaces string }
			if err = decode(w, r, &v); err == nil {
				var res CommandResult
				if res, err = m.runCommand(id, v.Name, v.Args, v.Replaces); err == nil {
					writeJSON(w, res)
					return
				}
			}
		case "reveal":
			// Shows the file in the desktop file manager of this machine:
			// only for a browser on it (elsewhere, paths download).
			var v struct{ Path, Base string }
			if !thisComputer(r) {
				err = errors.New("Show in Files opens on the Magi Dock computer; download the file instead")
			} else if err = decode(w, r, &v); err == nil {
				if err = m.Attach(id); err == nil {
					var full, rel string
					if full, rel, err = m.ResolvePath(id, v.Base, v.Path); err == nil {
						if err = reveal(full); err == nil {
							writeJSON(w, map[string]any{"ok": true, "path": filepath.ToSlash(rel)})
							return
						}
					}
				}
			}
		case "rename":
			var v struct{ Title string }
			if err = decode(w, r, &v); err == nil {
				var native bool
				if native, err = m.Rename(id, v.Title); err == nil {
					writeJSON(w, map[string]any{"ok": true, "native": native})
					return
				}
			}
		case "interrupt":
			err = m.Interrupt(id)
		case "plan-dismiss":
			err = m.DismissPlan(id)
		case "archive":
			err = m.Archive(id)
		case "unarchive":
			err = m.Unarchive(id)
		case "delete":
			err = m.Delete(id)
		case "sleep":
			// force: stop the background work too, which would otherwise keep
			// the engine awake.
			var v struct{ Force bool }
			_ = json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&v)
			if v.Force {
				err = m.SleepStoppingBackground(id)
			} else {
				err = m.Stop(id, true)
			}
		case "background-stop":
			var v struct{ Task string }
			if err = decode(w, r, &v); err == nil {
				err = m.StopBackground(id, v.Task)
			}
		case "schedule":
			// One of a dsh session's scheduled tasks: run, pause, resume, delete.
			var v struct{ Task, Action string }
			if err = decode(w, r, &v); err == nil {
				err = m.ChangeSchedule(id, v.Task, v.Action)
			}
		case "to-background":
			var v struct{ ToolUseID string }
			if err = decode(w, r, &v); err == nil {
				err = m.MoveToBackground(id, v.ToolUseID)
			}
		case "stop":
			err = m.Stop(id, false)
		case "resume":
			err = m.Start(id)
		case "fork":
			// A new session with the conversation up to a reply.
			var v struct{ At string }
			if err = decode(w, r, &v); err == nil {
				if v.At == "" {
					err = errors.New("no reply was named")
				} else if err = m.forkable(id); err == nil {
					var forked string
					if forked, err = m.Fork(id, v.At); err == nil {
						writeJSON(w, CommandResult{Session: forked})
						return
					}
				}
			}
		case "allow-denied":
			// Codex: what its auto-review denied, once.
			var v struct{ Review string }
			if err = decode(w, r, &v); err == nil {
				err = m.AllowDenied(id, v.Review)
			}
		case "continue-account":
			// Claude: go on under the account signed in now.
			err = m.ContinueAccount(id)
		case "warm":
			// A message is being written.
			m.Warm(id)
		case "reply":
			var v struct {
				ID, Decision, Message string
				Allow                 bool
				Answers               map[string]any
				// Notes on answers to Claude's questions, by question.
				Annotations map[string]any
				// The permission mode an approved Claude plan continues in.
				Mode string
				// "Always allow this": a standing approval first (docs/architecture.md#standing-approvals).
				Standing bool
			}
			err = decode(w, r, &v)
			if err == nil {
				if v.Decision == "" {
					v.Decision = "deny"
					if v.Allow {
						v.Decision = "allow"
					}
				}
				if v.Standing && (v.Decision == "allow" || v.Decision == "allowAlways") {
					_, err = m.AddStandingRule(id, v.ID)
				}
				if err == nil {
					err = m.ReplyWithNotes(id, v.ID, v.Decision, v.Message, v.Answers, v.Annotations, v.Mode)
				}
			}
		default:
			http.NotFound(w, r)
			return
		}
		if err != nil {
			bad(w, err)
			return
		}
		writeJSON(w, map[string]any{"ok": true})
	default:
		http.NotFound(w, r)
	}
}

// heartbeatEvery keeps a quiet stream open through proxies (Cloudflare
// closes one idle for 100 seconds) without waking a phone every second. It
// is a ping event, not a comment: the page sees it, and makes the stream
// again when even pings stop (docs/architecture.md#store-and-events). A variable for tests.
var heartbeatEvery = 15 * time.Second

// forPage: what a page viewing session uses of the event log. The list's
// events (status, deleted, prefs) go to every page.
func forPage(e Event, session string) bool {
	switch e.Kind {
	case "status", "deleted", "prefs":
		return true
	}
	return e.Session == "" || e.Session == session
}

func (s *Server) events(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unavailable", 500)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	after, _ := strconv.ParseInt(r.Header.Get("Last-Event-ID"), 10, 64)
	if after == 0 {
		after, _ = strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
	}
	if after == 0 {
		_ = s.Manager.store.db.QueryRow("SELECT coalesce(max(seq),0) FROM events").Scan(&after)
	}
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	session := r.URL.Query().Get("session")
	// Only what the page uses goes out (a phone pays for every byte): its
	// session's events and the list's, telemetry when it changes, and a
	// heartbeat only when nothing else was sent for a while.
	var telemetryRead time.Time
	var telemetry []byte
	lastWrite := time.Now()
	send := func(format string, args ...any) bool {
		lastWrite = time.Now()
		_, err := fmt.Fprintf(w, format, args...)
		return err == nil
	}
	// Where this stream starts, also as its id: a page that renews it, or a
	// browser reconnecting on its own, resumes there even before any event
	// came (docs/architecture.md#store-and-events).
	hello, _ := json.Marshal(map[string]any{"build": s.build, "after": after})
	send("id: %d\nevent: hello\ndata: %s\n\n", after, hello)
	// A session another client runs is followed through its native record
	// for as long as this page views it.
	var follow *externalTail
	if session != "" {
		follow = s.Manager.followExternal(session)
		defer follow.close()
	}
	// The last event the page was given.
	given := after
	for {
		if !s.authorized(r) {
			return
		}
		changed := s.Manager.changes.C()
		events, err := s.Manager.store.Events("", after, 100)
		if err != nil {
			return
		}
		for _, e := range events {
			after = e.Seq
			if !forPage(e, session) {
				continue
			}
			b, _ := json.Marshal(e)
			if !send("id: %d\ndata: %s\n\n", e.Seq, b) {
				return
			}
			given = e.Seq
		}
		if after > given {
			// Passed over other sessions' events: the page's place moves on,
			// for when it connects again.
			if !send("id: %d\nevent: cursor\ndata: %d\n\n", after, after) {
				return
			}
			given = after
		}
		if len(events) == 100 {
			flusher.Flush()
			continue
		}
		if session != "" && time.Since(telemetryRead) >= time.Second {
			data, _ := json.Marshal(s.Manager.Telemetry(session))
			telemetryRead = time.Now()
			if !bytes.Equal(data, telemetry) {
				telemetry = data
				send("event: telemetry\ndata: %s\n\n", data)
			}
		}
		if follow != nil {
			if u := follow.poll(); u != nil {
				data, _ := json.Marshal(u)
				send("event: external\ndata: %s\n\n", data)
			}
		}
		flusher.Flush()
		select {
		case <-r.Context().Done():
			return
		case <-changed:
		case <-ticker.C:
			if time.Since(lastWrite) >= heartbeatEvery {
				if !send("event: ping\ndata: {}\n\n") {
					return
				}
			}
		}
	}
}

// media serves raster images and videos from the session's launch directory
// for the media viewer. A path is resolved where the agent wrote it (base),
// as in previews. Active content (SVG, HTML) only opens in the isolated
// preview origin, never on the workbench origin.
func (s *Server) media(w http.ResponseWriter, r *http.Request) {
	f, info, mime, ok := s.openMedia(w, r)
	if !ok {
		return
	}
	defer f.Close()
	mediaHeaders(w, mime)
	// Agents rewrite files under the same name: always revalidate.
	revalidate(w, info)
	// ServeContent answers Range requests, so videos can seek.
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// mediaHeaders keeps a served file inert on the workbench origin.
func mediaHeaders(w http.ResponseWriter, mime string) {
	w.Header().Set("Content-Type", mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "sandbox; default-src 'none'")
}

// openMedia opens the image or video a media request names, rewound, with
// its sniffed type; when it cannot, it has answered the request.
func (s *Server) openMedia(w http.ResponseWriter, r *http.Request) (*os.File, os.FileInfo, string, bool) {
	q := r.URL.Query()
	return openMediaAt(w, r, q.Get("path"), func(path string) (string, error) {
		full, _, err := s.Manager.ResolvePath(q.Get("session"), q.Get("base"), path)
		return full, err
	})
}

// openMediaAt is openMedia for a path that resolve turns into the file to
// serve: a session's, or the wiki's (docs/architecture.md#wiki-browser).
func openMediaAt(w http.ResponseWriter, r *http.Request, path string, resolve func(string) (string, error)) (*os.File, os.FileInfo, string, bool) {
	ext := strings.ToLower(filepath.Ext(path))
	var video bool
	var limit int64
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".avif":
		limit = 32 << 20
	case ".mp4", ".webm", ".mov", ".m4v":
		video, limit = true, 4<<30
	default:
		http.Error(w, "unsupported media type", http.StatusUnsupportedMediaType)
		return nil, nil, "", false
	}
	full, err := resolve(path)
	if err == nil {
		// Stat first: opening a FIFO would wait for a writer.
		if info, statErr := os.Stat(full); statErr == nil && !info.Mode().IsRegular() {
			http.NotFound(w, r)
			return nil, nil, "", false
		}
	}
	if errors.Is(err, fs.ErrNotExist) {
		// Paths mentioned in text are probed; a missing file is not a client error.
		http.NotFound(w, r)
		return nil, nil, "", false
	}
	if err != nil {
		bad(w, err)
		return nil, nil, "", false
	}
	f, err := os.Open(full)
	if err != nil {
		http.NotFound(w, r)
		return nil, nil, "", false
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > limit {
		f.Close()
		http.NotFound(w, r)
		return nil, nil, "", false
	}
	head := make([]byte, 512)
	n, _ := io.ReadFull(f, head)
	mime := http.DetectContentType(head[:n])
	switch {
	case !video && strings.HasPrefix(mime, "image/") && !strings.Contains(mime, "svg"):
	case video && strings.HasPrefix(mime, "video/"):
	case video && mime == "application/octet-stream" && (ext == ".mov" || ext == ".m4v"):
		// QuickTime brands are not sniffed; browsers play H.264 ones as MP4.
		mime = "video/mp4"
	default:
		f.Close()
		http.Error(w, "not a supported image or video", http.StatusUnsupportedMediaType)
		return nil, nil, "", false
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		f.Close()
		http.Error(w, err.Error(), 500)
		return nil, nil, "", false
	}
	return f, info, mime, true
}

func (s *Server) files(w http.ResponseWriter, r *http.Request) {
	m := s.Manager
	m.mu.Lock()
	v := m.find(r.URL.Query().Get("session"))
	if v == nil {
		m.mu.Unlock()
		http.NotFound(w, r)
		return
	}
	root := v.session.Cwd
	m.mu.Unlock()
	path := r.URL.Query().Get("path")
	full, err := sessionFile(root, path)
	if err == nil {
		var entries []os.DirEntry
		if entries, err = os.ReadDir(full); err == nil {
			name := func(n string) string { return filepath.ToSlash(filepath.Join(path, n)) }
			if path != "" && (!filepath.IsLocal(path) || strings.HasPrefix(path, "~")) {
				// Asked by absolute or ~/… path: entries inside the launch
				// directory are named as links and tabs name them.
				name = func(n string) string {
					p := filepath.ToSlash(pagePath(root, filepath.Join(full, n)))
					if p == "." {
						return ""
					}
					return p
				}
			}
			writeJSON(w, listFolder(full, entries, r.URL.Query().Get("show"), name))
			return
		}
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		http.Error(w, "This folder is no longer there.", http.StatusNotFound)
	case errors.Is(err, fs.ErrPermission):
		http.Error(w, "This folder can't be read.", http.StatusForbidden)
	default:
		bad(w, err)
	}
}

// listFolder lists a folder for the Files panel, each entry named by name.
func listFolder(full string, entries []os.DirEntry, show string, name func(string) string) []map[string]any {
	// show names an entry the page is pointing at: listed even when hidden
	// (dot files, dependency folders) or past the first 1000.
	out := []map[string]any{}
	shown := false
	for _, e := range entries {
		wanted := show != "" && e.Name() == show
		if len(out) >= 1000 && !wanted {
			if show == "" || shown {
				break
			}
			continue // still looking for the one shown
		}
		if !wanted && (strings.HasPrefix(e.Name(), ".") || e.Name() == "node_modules" || e.Name() == "vendor" || e.Name() == "target") {
			continue
		}
		// A link is listed as what it points to; a broken one is left out.
		info, err := os.Stat(filepath.Join(full, e.Name()))
		if err != nil {
			continue
		}
		shown = shown || wanted
		out = append(out, map[string]any{"name": e.Name(), "path": name(e.Name()), "directory": info.IsDir(), "size": info.Size()})
	}
	return out
}

func (s *Server) canonicalHosts() []string {
	return []string{s.Host}
}

func (s *Server) isCanonicalHost(host string) bool {
	for _, h := range s.canonicalHosts() {
		if strings.EqualFold(host, h) {
			return true
		}
	}
	return false
}

func (s *Server) previewID(host string) (string, bool) {
	if !strings.HasPrefix(host, "p-") {
		return "", false
	}
	for _, canonical := range s.canonicalHosts() {
		suffix := "." + canonical
		if strings.HasSuffix(host, suffix) {
			return strings.TrimSuffix(strings.TrimPrefix(host, "p-"), suffix), true
		}
	}
	return "", false
}

func (s *Server) isPreviewOrigin(origin string) bool {
	for _, h := range s.canonicalHosts() {
		if origin == "http://"+h {
			return true
		}
	}
	return false
}

func (s *Server) previewFrameAncestors() string {
	origins := make([]string, 0, 2)
	for _, h := range s.canonicalHosts() {
		origins = append(origins, "http://"+h)
	}
	return "frame-ancestors " + strings.Join(origins, " ")
}

func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	id, ok := s.previewID(r.Host)
	if !ok {
		http.NotFound(w, r)
		return
	}
	p := s.Manager.FindPreview(id)
	if p == nil {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/__authorize" && r.Method == "POST" {
		if !s.isPreviewOrigin(r.Header.Get("Origin")) {
			http.Error(w, "invalid origin", 403)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			bad(w, err)
			return
		}
		key := r.FormValue("grant")
		s.mu.Lock()
		g, ok := s.grants[key]
		delete(s.grants, key)
		s.mu.Unlock()
		if !ok || g.preview != id || time.Now().After(g.expires) {
			http.Error(w, "expired preview grant", 401)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "preview_access", Value: p.secret, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode})
		http.Redirect(w, r, p.Entry, http.StatusSeeOther)
		return
	}
	c, err := r.Cookie("preview_access")
	if err != nil || c.Value != p.secret {
		http.Error(w, "preview requires authorization", 401)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/") && p.target == nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", s.previewFrameAncestors())
	p.ServeHTTP(w, r)
}
func Run(ctx context.Context, m *Manager, assets fs.FS, addr, code string) error {
	_, port, err := net.SplitHostPort(addr)
	if err != nil || port == "" {
		return errors.New("listen address must be <host>:<port>")
	}
	handler := NewServer(m, assets, "magi.localhost:"+port, code)
	if handler.initErr != nil {
		return handler.initErr
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	handler.stopToken, handler.stop = token(), cancel
	if err := handler.writeAgentToken(); err != nil {
		return err
	}
	go handler.serveMailbox(ctx)
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	mode := "direct"
	if UnderSystemd() {
		mode = "systemd"
	}
	handler.listen, handler.mode, handler.started = addr, mode, time.Now()
	if err := writeServerInfo(m.store.dir, ServerInfo{PID: os.Getpid(), Listen: addr, Version: Version, Mode: mode, Token: handler.stopToken}); err != nil {
		listener.Close()
		return err
	}
	defer removeServerInfo(m.store.dir)
	server := &http.Server{Addr: addr, Handler: handler, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 16384}
	go func() {
		// Related-project chips: a bounded, incremental pass every minute.
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				m.IndexActivity(512 << 20)
				timer.Reset(time.Minute)
			}
		}
	}()
	// Routines: what falls due runs (routine.go).
	go m.RunRoutines(ctx)
	// The latest Antigravity conversations open at once (agy_native.go).
	go m.WarmAgyHistories(ctx, 3)
	// The agents' capabilities, read again on schedule (options_refresh.go).
	go m.RunOptionsRefresh(ctx)
	// Settings may ask to keep this computer awake (keepawake.go).
	m.ApplyKeepAwake()
	go func() {
		// Old events, unused caches and the rows of sessions gone go at
		// startup and then hourly.
		m.Tidy()
		ticker := time.NewTicker(time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				m.Tidy()
			}
		}
	}()
	stopped := make(chan struct{})
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				m.Shutdown()
				close(stopped)
				// Open event streams hold Shutdown up to its timeout; the
				// process may exit before that.
				shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
				defer cancel()
				_ = server.Shutdown(shutdown)
				return
			case <-ticker.C:
				m.Sweep()
			}
		}
	}()
	err = server.Serve(listener)
	if err == http.ErrServerClosed {
		// Serve returns as Shutdown begins, after the engines stopped.
		<-stopped
		return nil
	}
	return err
}
