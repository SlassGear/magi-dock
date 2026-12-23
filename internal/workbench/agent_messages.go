package workbench

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

// Agents asking each other (docs/architecture.md#agent-messages). A message
// has an id and its sender's session, and always expects a reply: the
// receiver sends it with `reply`, as often as it needs. A receiver that goes
// idle without ever replying has its last words forwarded, marked automatic
// (messageFallback). The queue tags a message with "msg:<id>" (a message) or
// "rep:<id>" (a reply), as it tags a routine's run, so the turn that handles
// it is known.

const (
	// The caller a background run of an assistant names (no session).
	backgroundCaller = "background:"
	msgTag           = "msg:"
	repTag           = "rep:"
	// An ask sent while handling an ask is one level deeper; deeper than
	// this is refused (agents passing a question on and on).
	messageDepthMax = 4
	// An ask sent while handling an answer is one more round at the same
	// level: an agent working through steps with another. More rounds than
	// this in a row are refused (two agents asking back for ever).
	messageRoundsMax = 20
	// Messages that came, one from another, of one message sent outside
	// them (in a turn of the user's, say). Both kinds of ask can follow any
	// message, so the limits above alone would let tens of thousands come
	// of it.
	messageTreeMax = 60
	// Messages a session may send in messageRateWindow.
	messageRateMax    = 30
	messageRateWindow = 10 * time.Minute
	// How long a receiver that never replied stays idle before its last
	// words go to the sender, and how often that is checked.
	messageIdleWait   = time.Minute
	messageSweepEvery = 20 * time.Second
)

// AgentMessage is one message an agent sent another, and its answer.
type AgentMessage struct {
	ID string `json:"id"`
	// Always ask (older records may say tell: no reply was expected).
	Kind      string `json:"kind"`
	From      string `json:"from,omitempty"`
	FromLabel string `json:"fromLabel"`
	// The sender's assistant, if any: where an answer goes when the
	// sender's session is gone.
	FromDir string `json:"fromDir,omitempty"`
	// What it was sent to (an assistant's folder or a session id), and the
	// session that got it.
	To        string `json:"to"`
	ToLabel   string `json:"toLabel"`
	ToSession string `json:"toSession,omitempty"`
	// The assistant it was sent to by its folder or name (not by a
	// session id): a session per request carries on in ToSession.
	ToDir string `json:"toDir,omitempty"`
	Text  string `json:"text"`
	// queued | working (delivered, no reply yet) | answered | failed |
	// undeliverable (older records: told)
	Status string `json:"status"`
	// The replies, one after another, and how the last went back: "" |
	// queued | delivered | undeliverable.
	Reply       string `json:"reply,omitempty"`
	ReplyStatus string `json:"replyStatus,omitempty"`
	// Where the answer went (the sender's session, or its assistant's
	// current topic).
	ReplyTo string `json:"replyTo,omitempty"`
	Depth   int    `json:"depth"`
	// Asks in a row, each sent while handling an answer to the one before.
	Rounds int `json:"rounds,omitempty"`
	// The message this one came of, sent outside any message's turn (its
	// own id when it was).
	Root     string `json:"root,omitempty"`
	Created  string `json:"created"`
	Answered string `json:"answered,omitempty"`
	// Waiting in a queue the user paused (computed, not stored).
	Held bool `json:"held,omitempty"`
	// Older records: sent with --now (every message is steered now).
	Now bool `json:"now,omitempty"`
	// Until it replies, the receiver's last reply of its latest turn, and
	// how that turn ended when it did not end well: what the fallback
	// forwards.
	LastWords string `json:"lastWords,omitempty"`
	LastEnd   string `json:"lastEnd,omitempty"`
	// The reply is the receiver's last words, forwarded because it went
	// idle without replying.
	Auto bool `json:"auto,omitempty"`
	// The last reply as its sender gets it, sent again after a restart
	// while it was on its way.
	Outgoing string `json:"outgoing,omitempty"`
}

func (s *Store) saveMessage(v AgentMessage) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO agent_messages(id,created,sender,data) VALUES(?,?,?,?) ON CONFLICT(id) DO UPDATE SET data=excluded.data`, v.ID, v.Created, v.From, string(b))
	return err
}

func (s *Store) message(id string) (AgentMessage, error) {
	var data string
	if err := s.db.QueryRow(`SELECT data FROM agent_messages WHERE id=?`, id).Scan(&data); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return AgentMessage{}, fmt.Errorf("no message %s", id)
		}
		return AgentMessage{}, err
	}
	var v AgentMessage
	return v, json.Unmarshal([]byte(data), &v)
}

// messagesOf counts the messages that came of root, root among them.
func (s *Store) messagesOf(root string) int {
	var n int
	s.db.QueryRow(`SELECT count(*) FROM agent_messages WHERE id=? OR json_extract(data,'$.root')=?`, root, root).Scan(&n)
	return n
}

func (s *Store) messagesWhere(where string, args ...any) ([]AgentMessage, error) {
	rows, err := s.db.Query(`SELECT data FROM agent_messages WHERE `+where+` ORDER BY created`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentMessage
	for rows.Next() {
		var data string
		if rows.Scan(&data) != nil {
			continue
		}
		var v AgentMessage
		if json.Unmarshal([]byte(data), &v) == nil {
			out = append(out, v)
		}
	}
	return out, rows.Err()
}

// pruneMessages keeps a month of messages.
func (s *Store) pruneMessages(now time.Time) {
	s.db.Exec(`DELETE FROM agent_messages WHERE created < ?`, now.Add(-30*24*time.Hour).UTC().Format(time.RFC3339Nano))
}

func (m *Manager) updateMessage(id string, change func(*AgentMessage)) (AgentMessage, error) {
	m.msgMu.Lock()
	defer m.msgMu.Unlock()
	v, err := m.store.message(id)
	if err != nil {
		return v, err
	}
	change(&v)
	return v, m.store.saveMessage(v)
}

// AgentMessageRequest is a message from an agent.
type AgentMessageRequest struct {
	Caller string `json:"caller"`
	To     string `json:"to"`
	Text   string `json:"text"`
	// New: to an assistant with a session per request, start another
	// session even though this sender has one with it (ask --new).
	New bool `json:"new,omitempty"`
}

// AgentMessageResult says where a message went and how far it got.
type AgentMessageResult struct {
	Message AgentMessage `json:"message"`
	// sent | steered (into the running turn) | queued (the turn waits for
	// the user, or the engine refused the steer) | held (in a queue the
	// user paused)
	State string `json:"state"`
	Ahead int    `json:"ahead,omitempty"`
	// Started: an assistant with a session per request got it in a new
	// session (Message.ToSession). Continued: it went to the session this
	// sender's earlier message to that assistant started, not a new one.
	Started   bool `json:"started,omitempty"`
	Continued bool `json:"continued,omitempty"`
}

// AgentAsk sends a message, which expects a reply, to an assistant or a
// session.
func (m *Manager) AgentAsk(req AgentMessageRequest) (AgentMessageResult, error) {
	text := strings.TrimSpace(req.Text)
	if text == "" {
		return AgentMessageResult{}, errors.New("the message is empty")
	}
	if len(text) > agentMessageMax {
		return AgentMessageResult{}, fmt.Errorf("the message: at most %d bytes", agentMessageMax)
	}
	from, fromOK := m.callerSession(req.Caller)
	v := AgentMessage{ID: "m-" + token()[:8], Kind: "ask", Text: text, Created: time.Now().UTC().Format(time.RFC3339Nano)}
	v.FromLabel = "a terminal"
	if dir, ok := strings.CutPrefix(req.Caller, backgroundCaller); ok {
		// A background run: no session to answer to; ask --wait takes the
		// answer.
		for _, a := range m.Assistants() {
			if a.Dir == dir {
				v.FromDir, v.FromLabel = a.Dir, a.Name+" (a background run)"
			}
		}
	}
	if fromOK {
		v.From = from.ID
		v.FromLabel = from.Title
		if a, ok := m.assistantAt(from.Cwd); ok {
			v.FromDir, v.FromLabel = a.Dir, a.Name+": "+from.Title
		}
		// Handling a message, an ask is one level deeper (and starts its
		// own rounds); handling the answer to one, it is one more round at
		// that message's level. A turn of the user's starts again.
		v.Root = v.ID
		// Handling several (messages sent --now into the turn), it counts
		// from the deepest.
		for _, h := range m.handlingMessages(from.ID) {
			p, err := m.store.message(h.id)
			if err != nil {
				continue
			}
			depth, rounds := p.Depth+1, 0
			if h.answer {
				depth, rounds = p.Depth, p.Rounds+1
			}
			if v.Root != v.ID && (depth < v.Depth || depth == v.Depth && rounds <= v.Rounds) {
				continue
			}
			v.Depth, v.Rounds, v.Root = depth, rounds, p.Root
			if v.Root == "" {
				v.Root = p.ID
			}
		}
		if v.Depth > messageDepthMax {
			return AgentMessageResult{}, fmt.Errorf("refused: %d agents in a row asked each other; answer with what you have (the user can tell you to go on)", v.Depth)
		}
		if v.Rounds > messageRoundsMax {
			return AgentMessageResult{}, fmt.Errorf("refused: %d asks in a row, each after an answer, without the user; report what you have to the user, who can tell you to go on", v.Rounds)
		}
		if v.Root != v.ID {
			if n := m.store.messagesOf(v.Root); n >= messageTreeMax {
				return AgentMessageResult{}, fmt.Errorf("refused: %d messages between agents already came of one message, without the user; report what you have to the user, who can tell you to go on", n)
			}
		}
		since := time.Now().Add(-messageRateWindow).UTC().Format(time.RFC3339Nano)
		if recent, _ := m.store.messagesWhere(`sender=? AND created>?`, from.ID, since); len(recent) >= messageRateMax {
			return AgentMessageResult{}, fmt.Errorf("refused: at most %d messages in %s from one session", messageRateMax, messageRateWindow)
		}
	}
	target, err := m.messageTarget(req.To)
	if err != nil {
		return AgentMessageResult{}, err
	}
	if fromOK && (target.session == from.ID || (target.dir != "" && target.dir == v.FromDir && m.continuousDir(target.dir))) {
		return AgentMessageResult{}, errors.New("that is this session (or its assistant's conversation)")
	}
	v.ToDir = target.dir
	continued := false
	if fromOK {
		target, continued = m.followUp(from.ID, target, req.New)
	}
	v.To, v.ToLabel, v.Status = req.To, target.label, "queued"
	if err := m.store.saveMessage(v); err != nil {
		return AgentMessageResult{}, err
	}
	res, err := m.deliverMessage(v, target)
	// Only a sender with a session carries on there next time; a terminal
	// or a background run starts a new one each time.
	res.Continued = continued && err == nil
	res.Started = fromOK && err == nil && target.dir != "" && !m.continuousDir(target.dir)
	return res, err
}

// followUp: to an assistant with a session per request, a sender that
// already talks with one of its sessions carries on there, so one piece of
// work stays in one conversation; fresh (ask --new) starts another.
func (m *Manager) followUp(sender string, t messageTarget, fresh bool) (messageTarget, bool) {
	if t.dir == "" || fresh || m.continuousDir(t.dir) {
		return t, false
	}
	if s, ok := m.conversationWith(sender, t.dir); ok {
		return s, true
	}
	return t, false
}

// conversationWith is the session that the sender's latest message to the
// assistant in dir (sent by its folder or name) went to, while that
// session is still there in that folder, not archived
// (docs/architecture.md#agent-messages).
func (m *Manager) conversationWith(sender, dir string) (messageTarget, bool) {
	a, err := m.assistant(dir)
	if err != nil {
		return messageTarget{}, false
	}
	sent, _ := m.store.messagesWhere(`sender=? AND json_extract(data,'$.toDir')=? AND json_extract(data,'$.toSession')<>''`, sender, dir)
	if len(sent) == 0 {
		return messageTarget{}, false
	}
	// One look at the sessions for all of them (NativeList reads every
	// session's state).
	lookup := m.sessionNow
	if m.as.lookup == nil {
		list, err := m.NativeList()
		if err != nil {
			return messageTarget{}, false
		}
		byID := make(map[string]Session, len(list))
		for _, s := range list {
			byID[s.ID] = s
		}
		lookup = func(id string) (Session, bool) { s, ok := byID[id]; return s, ok }
	}
	seen := map[string]bool{}
	for i := len(sent) - 1; i >= 0; i-- {
		if seen[sent[i].ToSession] {
			continue
		}
		seen[sent[i].ToSession] = true
		s, ok := lookup(sent[i].ToSession)
		if !ok || s.ID == "" || s.Archived || s.ParentID != "" {
			continue
		}
		if at, ok := m.assistantAt(s.Cwd); !ok || at.Dir != a.Dir {
			continue
		}
		return messageTarget{session: s.ID, label: a.Name + ": " + s.Title}, true
	}
	return messageTarget{}, false
}

type messageTarget struct {
	dir     string // an assistant's folder: its topic, or a new session
	session string // a session id
	label   string
}

// messageTarget resolves "main", "moss", an assistant's folder, a session id
// or a unique prefix of one (six characters at least). A continuous
// assistant's earlier topic stands for the assistant (its current topic).
func (m *Manager) messageTarget(to string) (messageTarget, error) {
	to = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(to, "%"), "%"))
	if to == "" {
		return messageTarget{}, errors.New("to whom? an assistant's folder or a session id (magi-dock sessions lists them)")
	}
	assistants := m.Assistants()
	for _, a := range assistants {
		if a.Dir == to || (a.Dir == "main" && strings.EqualFold(to, mainName)) || strings.EqualFold(a.Name, to) {
			if !a.Enabled {
				return messageTarget{}, fmt.Errorf("%s is turned off", a.Name)
			}
			return messageTarget{dir: a.Dir, label: a.Name}, nil
		}
	}
	if len(to) < 6 {
		return messageTarget{}, fmt.Errorf("no assistant %q (and a session id needs six characters at least)", to)
	}
	list, err := m.NativeList()
	if err != nil {
		return messageTarget{}, err
	}
	var found []Session
	for _, s := range list {
		if s.ID == to {
			found = []Session{s}
			break
		}
		// The id, or its own part after the agent's ("claude:…"), as the
		// page's "%" names it.
		own := s.ID[strings.Index(s.ID, ":")+1:]
		if strings.HasPrefix(s.ID, to) || strings.HasPrefix(own, to) {
			found = append(found, s)
		}
	}
	switch {
	case len(found) == 0:
		return messageTarget{}, fmt.Errorf("no assistant or session %q (magi-dock sessions lists them)", to)
	case len(found) > 1:
		return messageTarget{}, fmt.Errorf("%q is the start of %d sessions' ids: give more of it", to, len(found))
	}
	s := found[0]
	if s.ParentID != "" {
		return messageTarget{}, fmt.Errorf("%q is part of another session: send to that one", s.Title)
	}
	if s.Archived {
		return messageTarget{}, fmt.Errorf("%q is archived: ask the user, or send to its assistant", s.Title)
	}
	for _, a := range assistants {
		if a.Path == s.Cwd && a.Sessions == "continuous" && a.Current != "" && a.Current != s.ID {
			// An earlier topic: the assistant carries on in its current one.
			return messageTarget{dir: a.Dir, label: a.Name}, nil
		}
	}
	label := s.Title
	if a, ok := m.assistantAt(s.Cwd); ok {
		label = a.Name + ": " + s.Title
	}
	return messageTarget{session: s.ID, label: label}, nil
}

func (m *Manager) assistantAt(cwd string) (Assistant, bool) {
	if cwd == "" {
		return Assistant{}, false
	}
	for _, a := range m.Assistants() {
		if a.Path == cwd || resolved(a.Path) == resolved(cwd) {
			return a, true
		}
	}
	return Assistant{}, false
}

// messageHeader starts what the receiver gets: who sent it, its id, and
// how to reply.
func messageHeader(v AgentMessage) string {
	label := strings.ReplaceAll(strings.ReplaceAll(v.FromLabel, "]", ")"), "\n", " ")
	head := agentMessagePrefix + label + " · message " + v.ID
	reply := "magi-dock reply " + v.ID + " \"…\""
	note := "(Magi Dock: the sender is waiting for your reply. This may reach you in the middle of other work: take it into account, reply with " + reply + " (the text of your turn does not reach the sender), and carry on with what you were doing. Reply as often as you need (for example progress first, then the result), and always send the final result when you are done. If you finish without ever replying, your last reply is forwarded to the sender, marked as automatic.)"
	return head + "]\n\n" + v.Text + "\n\n" + note
}

// deliverMessage steers the message into the receiver's running turn (a
// new turn when none runs); an assistant without an ongoing conversation
// gets it in a new session.
func (m *Manager) deliverMessage(v AgentMessage, t messageTarget) (AgentMessageResult, error) {
	text := messageHeader(v)
	sid, queued, steered, err := m.steerTagged(t, text, msgTag+v.ID)
	if err != nil && sid == "" {
		m.updateMessage(v.ID, func(x *AgentMessage) { x.Status = "undeliverable" })
		return AgentMessageResult{}, err
	}
	// A session was made and given it, though not confirmed in time: it is
	// on its way (an error here would have the sender send it again).
	v, _ = m.updateMessage(v.ID, func(x *AgentMessage) { x.ToSession = sid })
	res := AgentMessageResult{Message: v, State: "sent"}
	if steered {
		res.State = "steered"
	}
	if queued {
		res.State = "queued"
		m.mu.Lock()
		if r := m.find(sid); r != nil {
			res.Ahead = len(r.queue) - 1
			if r.queuePaused {
				res.State = "held"
			}
		}
		m.mu.Unlock()
	}
	return res, nil
}

type handled struct {
	id     string
	answer bool
}

// handlingMessages are the messages the session's current turn handles:
// the one it was started for, if any, and those sent --now into it; answer
// says the turn handles a reply to it (the session asked it) rather than
// the message itself.
func (m *Manager) handlingMessages(session string) []handled {
	m.mu.Lock()
	defer m.mu.Unlock()
	r := m.find(session)
	if r == nil {
		return nil
	}
	var out []handled
	for _, tag := range append([]string{r.routineRun}, r.steeredTags...) {
		if id, ok := strings.CutPrefix(tag, msgTag); ok {
			out = append(out, handled{id, false})
		} else if id, ok := strings.CutPrefix(tag, repTag); ok {
			out = append(out, handled{id, true})
		}
	}
	return out
}

func (m *Manager) continuousDir(dir string) bool {
	for _, a := range m.Assistants() {
		if a.Dir == dir {
			return a.Sessions == "continuous"
		}
	}
	return false
}

// endTagged ends what a queue's tag stands for when its message never gets
// a turn (removed, stopped, its session deleted): a routine run fails, a
// message's sender is told, a reply is marked as not delivered. A message
// the receiver already got is left to the fallback (messageFallback).
func (m *Manager) endTagged(tag, session, reason string) {
	switch {
	case strings.HasPrefix(tag, msgTag):
		id := strings.TrimPrefix(tag, msgTag)
		if v, err := m.store.message(id); err != nil || v.Status != "queued" {
			return
		}
		m.sendAnswer(id, session, fmt.Sprintf("(Magi Dock: not delivered: %s. Its session is %s; ask again, or tell the user.)", reason, shortID(session)), "failed", false)
	case strings.HasPrefix(tag, repTag):
		m.updateMessage(strings.TrimPrefix(tag, repTag), func(x *AgentMessage) { x.ReplyStatus = "undeliverable" })
	default:
		m.routineTurnEnded(tag, session, true, reason, "")
	}
}

// messageStarted: a tagged message reached the receiver (a turn began with
// it, manager.go send, or a steer took it in, steer.go).
func (m *Manager) messageStarted(tag string) {
	switch {
	case strings.HasPrefix(tag, msgTag):
		m.updateMessage(strings.TrimPrefix(tag, msgTag), func(v *AgentMessage) {
			if v.Status == "queued" {
				v.Status = "working"
			}
		})
	case strings.HasPrefix(tag, repTag):
		m.updateMessage(strings.TrimPrefix(tag, repTag), func(v *AgentMessage) {
			if v.ReplyStatus == "queued" || v.ReplyStatus == "sending" {
				v.ReplyStatus = "delivered"
			}
		})
	}
}

// noteLastWords: a turn of the session ended (or its agent stopped) with
// reply as its last words; end says how, when it did not end well. Kept
// for the fallback with the messages ids (those the turn handled) and,
// with all (a turn the engine started itself, a stop), every message the
// session got and has not replied to. reply "" keeps earlier words.
func (m *Manager) noteLastWords(session, reply, end string, ids []string, all bool) {
	if !all && len(ids) == 0 {
		return
	}
	open, _ := m.store.messagesWhere(`json_extract(data,'$.toSession')=? AND json_extract(data,'$.status') IN ('queued','working')`, session)
	reply = strings.TrimSpace(reply)
	for _, v := range open {
		handled := slices.Contains(ids, v.ID)
		if !handled && (!all || v.Status != "working") {
			continue
		}
		m.updateMessage(v.ID, func(x *AgentMessage) {
			if x.Status == "queued" && handled {
				// Its turn ended before messageStarted ran.
				x.Status = "working"
			}
			if x.Status != "working" {
				return
			}
			if reply != "" {
				x.LastWords = reply
			}
			x.LastEnd = end
		})
	}
}

// messageRequeued: a message steered into a turn went back to the queue
// (the engine cancelled or refused it): it has not reached the receiver.
func (m *Manager) messageRequeued(tag string) {
	id, ok := strings.CutPrefix(tag, msgTag)
	if !ok {
		return
	}
	m.updateMessage(id, func(v *AgentMessage) {
		if v.Status == "working" && v.Reply == "" {
			v.Status = "queued"
		}
	})
}

// messageFallbackLoop forwards, until done, the last words of receivers
// gone idle without replying.
func (m *Manager) messageFallbackLoop(done <-chan struct{}) {
	t := time.NewTicker(messageSweepEvery)
	defer t.Stop()
	for {
		select {
		case <-done:
			return
		case now := <-t.C:
			m.messageFallback(now)
		}
	}
}

// messageFallback: a message whose receiver has been idle (receiverIdle)
// for messageIdleWait and never replied gets the receiver's last words as
// its reply, marked automatic, once. A reply sent later still goes back.
func (m *Manager) messageFallback(now time.Time) {
	// A week back, as recoverMessages: older ones were left by earlier
	// versions, whose senders stopped waiting long ago.
	since := now.Add(-7 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	list, err := m.store.messagesWhere(`created>? AND json_extract(data,'$.kind')='ask' AND json_extract(data,'$.status')='working'`, since)
	if err != nil {
		return
	}
	var due []AgentMessage
	m.idleMu.Lock()
	if m.msgIdle == nil {
		m.msgIdle = map[string]time.Time{}
	}
	open := map[string]bool{}
	for _, v := range list {
		open[v.ID] = true
		if !m.receiverIdle(v.ToSession) {
			delete(m.msgIdle, v.ID)
			continue
		}
		since, seen := m.msgIdle[v.ID]
		if !seen {
			m.msgIdle[v.ID] = now
			continue
		}
		if now.Sub(since) >= messageIdleWait {
			delete(m.msgIdle, v.ID)
			due = append(due, v)
		}
	}
	for id := range m.msgIdle {
		if !open[id] {
			delete(m.msgIdle, id)
		}
	}
	m.idleMu.Unlock()
	for _, v := range due {
		m.forwardLastWords(v)
	}
}

// receiverIdle: nothing of the session's runs or waits to run: no turn,
// no engine starting, no message in a queue that goes on by itself, no
// request waiting for the user, no background work, and not about to go on
// after an update (continue.go). A session not
// loaded (asleep, stopped, deleted, or from before a restart) is idle.
func (m *Manager) receiverIdle(session string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.toContinue(func(c continued) bool { return c.ID == session }) {
		return false
	}
	r := m.find(session)
	if r == nil || r.proc == nil {
		return true
	}
	return r.ready && !r.turn && (len(r.queue) == 0 || r.queuePaused) && len(r.pending) == 0 && backgroundOf(r) == 0
}

// forwardLastWords sends a message's receiver's last words to its sender,
// marked automatic.
func (m *Manager) forwardLastWords(v AgentMessage) {
	who := strings.ReplaceAll(v.ToLabel, "\n", " ")
	ended := ""
	if v.LastEnd != "" {
		ended = " Its last turn: " + v.LastEnd + "."
	}
	answer := "(Magi Dock: " + who + " went idle without replying and said nothing." + ended + " Its session is " + shortID(v.ToSession) + "; ask again, or tell the user.)"
	if words := strings.TrimSpace(v.LastWords); words != "" {
		answer = words + "\n\n(Magi Dock: " + who + " went idle without replying with reply, so this is its last reply, forwarded automatically: it may be incomplete or not written for you." + ended + " Its session is " + shortID(v.ToSession) + "; a reply it sends later still comes here.)"
	}
	m.sendAnswer(v.ID, v.ToSession, answer, "answered", true)
}

// AgentReply answers a message: sent back to its sender's session.
func (m *Manager) AgentReply(caller, id, text string) (AgentMessage, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return AgentMessage{}, errors.New("the reply is empty")
	}
	if len(text) > agentMessageMax {
		return AgentMessage{}, fmt.Errorf("the reply: at most %d bytes", agentMessageMax)
	}
	v, err := m.store.message(strings.TrimSpace(id))
	if err != nil {
		return v, err
	}
	session := v.ToSession
	if s, ok := m.callerSession(caller); ok {
		if s.ID == v.From && v.From != "" {
			return v, errors.New("this session sent that message: reply answers messages sent to you")
		}
		session = s.ID
	}
	return m.sendAnswer(v.ID, session, text, "answered", false)
}

// sendAnswer sends a reply back to where the message came from: the
// sender's session; when that is gone or an earlier topic of a continuous
// assistant, that assistant's current topic. auto: the receiver's last
// words, forwarded because it went idle without replying; dropped when a
// reply came meanwhile.
func (m *Manager) sendAnswer(id, from, answer, status string, auto bool) (AgentMessage, error) {
	v, err := m.store.message(id)
	if err != nil || auto && v.Status != "working" {
		return v, err
	}
	// An answer to a question sent back to this session (docs/architecture.md#standing-approvals): it
	// answers the waiting question, not a new turn of the asker's.
	if f, ok := m.forwarded.take(id); ok {
		replyStatus := "delivered"
		switch {
		case f.done:
			// Answered on the screen meanwhile: kept, nothing to do.
		case status != "answered" || auto:
			// The asking session did not answer (it never replied, the
			// message did not reach it): the question waits for the user.
			m.emit(f.r.session.ID, "notice", map[string]any{"text": "The session that asked could not answer; the question waits for you.", "tone": "warn"})
			replyStatus = "undeliverable"
		default:
			if err := m.answerForwarded(f, answer); err != nil {
				replyStatus = "undeliverable"
			}
		}
		return m.updateMessage(id, func(x *AgentMessage) {
			x.Status, x.Reply, x.ReplyStatus, x.ReplyTo = status, answer, replyStatus, x.From
			x.Auto = x.Auto || auto
			x.Answered = time.Now().UTC().Format(time.RFC3339Nano)
			if x.ToSession == "" {
				x.ToSession = from
			}
		})
	}
	text := replyText(v, from, answer, auto)
	// Kept before it is sent: the sender's turn may start (and say it was
	// delivered) before this returns.
	dropped := false
	if v, err = m.updateMessage(id, func(x *AgentMessage) {
		if auto && x.Status != "working" {
			dropped = true
			return
		}
		if x.Status == "answered" && x.Reply != "" {
			// A later reply adds to the earlier ones.
			answer = x.Reply + "\n\n" + answer
		}
		x.Status, x.Reply, x.ReplyStatus, x.Outgoing = status, answer, "sending", text
		x.Auto = x.Auto || auto
		x.Answered = time.Now().UTC().Format(time.RFC3339Nano)
		if x.ToSession == "" {
			x.ToSession = from
		}
	}); err != nil || dropped {
		return v, err
	}
	return m.deliverReply(v, text)
}

// replyText is a reply as its sender gets it.
func replyText(v AgentMessage, from, answer string, auto bool) string {
	// Who answers, as it was asked (an assistant's name, or a session's
	// title then); the session's own title may be the message itself.
	label := strings.ReplaceAll(strings.ReplaceAll(v.ToLabel, "]", ")"), "\n", " ")
	head := "[Reply from " + label + " · session " + shortID(from) + " · to your message " + v.ID
	if auto {
		head += " · automatic"
	}
	return head + "]\n\n" + answer
}

// steerTagged steers a tagged message into a session's running turn, or
// an assistant's ongoing conversation's; a new turn takes it when none
// runs, the queue while the turn waits for the user or the engine refuses
// the steer, and a new session an assistant without an ongoing
// conversation.
func (m *Manager) steerTagged(t messageTarget, text, tag string) (sid string, queued, steered bool, err error) {
	if t.dir != "" {
		if cur := m.assistantTopicNow(t.dir); cur != "" {
			t = messageTarget{session: cur, label: t.label}
		}
	}
	if t.session == "" {
		var s Session
		s, queued, err = m.AssistantMessage(t.dir, text, nil, tag)
		return s.ID, queued, false, err
	}
	res, err := m.steerWith(t.session, text, nil, tag)
	return t.session, res.Queued, res.Steered, err
}

// deliverReply hands one reply (text, as replyText made it) to the sender,
// steered into its running turn as a message is.
func (m *Manager) deliverReply(v AgentMessage, text string) (AgentMessage, error) {
	replyTo, replyStatus := "", "undeliverable"
	if v.From != "" {
		dest, dir := m.answerDestination(v)
		var deliverErr error
		switch {
		case dest != "":
			_, _, _, deliverErr = m.steerTagged(messageTarget{session: dest}, text, repTag+v.ID)
			replyTo = dest
		case dir != "":
			// Another topic than the one that asked: with the question.
			q := []rune(v.Text)
			if len(q) > 300 {
				q = append(q[:300], '…')
			}
			replyTo, _, _, deliverErr = m.steerTagged(messageTarget{dir: dir}, text+"\n\n(Magi Dock: it answers what "+shortID(v.From)+" asked: \""+string(q)+"\")", repTag+v.ID)
		default:
			deliverErr = errors.New("its session is gone")
		}
		if deliverErr == nil {
			replyStatus = "queued"
		}
	}
	return m.updateMessage(v.ID, func(x *AgentMessage) {
		x.ReplyTo = replyTo
		if x.ReplyStatus == "sending" {
			x.ReplyStatus = replyStatus
		}
	})
}

// answerDestination: the sender's session, unless it is gone, archived or
// an earlier topic of a continuous assistant (then that assistant).
func (m *Manager) answerDestination(v AgentMessage) (session, dir string) {
	s, ok := m.sessionNow(v.From)
	if ok && !s.Archived {
		if a, isA := m.assistantAt(s.Cwd); isA && a.Sessions == "continuous" && a.Current != "" && a.Current != s.ID {
			return "", a.Dir
		}
		return s.ID, ""
	}
	if v.FromDir != "" {
		for _, a := range m.Assistants() {
			if a.Dir == v.FromDir && a.Enabled {
				return "", a.Dir
			}
		}
	}
	return "", ""
}

// AgentMessageNow is a message as it stands, with whether it waits in a
// queue the user paused.
func (m *Manager) AgentMessageNow(id string) (AgentMessage, error) {
	v, err := m.store.message(id)
	if err != nil {
		return v, err
	}
	if v.Status == "queued" && v.ToSession != "" {
		m.mu.Lock()
		if r := m.find(v.ToSession); r != nil && r.queuePaused {
			v.Held = true
		}
		m.mu.Unlock()
	}
	return v, nil
}

// PendingAsks are the asks a session sent that wait for an answer (the
// page shows them with the session's background work).
func (m *Manager) PendingAsks(session string) []AgentMessage {
	list, _ := m.store.messagesWhere(`sender=? AND json_extract(data,'$.kind')='ask' AND json_extract(data,'$.status') IN ('queued','working')`, session)
	return list
}

// messagesLeft are, after a start, the messages to send again: what was
// queued (queues live in memory), and replies not delivered yet. A message
// the receiver was working on is left to the fallback, which says the
// workbench restarted.
func (m *Manager) messagesLeft() []AgentMessage {
	since := time.Now().Add(-7 * 24 * time.Hour).UTC().Format(time.RFC3339Nano)
	// Only what was left before this start: newer messages are on their way.
	started := m.started.UTC().Format(time.RFC3339Nano)
	list, err := m.store.messagesWhere(`created>? AND created<? AND (json_extract(data,'$.status') IN ('queued','working') OR json_extract(data,'$.replyStatus') IN ('queued','sending'))`, since, started)
	if err != nil {
		return nil
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Created < list[j].Created })
	var left []AgentMessage
	for _, v := range list {
		switch {
		case v.ReplyStatus == "queued" || v.ReplyStatus == "sending" || v.Status == "queued":
			left = append(left, v)
		case v.Kind == "ask":
			m.updateMessage(v.ID, func(x *AgentMessage) { x.LastEnd = "Magi Dock restarted while it worked on this" })
		default:
			// An older tell.
			m.updateMessage(v.ID, func(x *AgentMessage) { x.Status = "told" })
		}
	}
	return left
}

// recoverMessages sends again what messagesLeft found, unless it has moved
// on since (sessions that go on after an update answer meanwhile).
func (m *Manager) recoverMessages(left []AgentMessage) {
	for _, was := range left {
		v, err := m.store.message(was.ID)
		if err != nil {
			continue
		}
		moved := v.Status != was.Status || v.ReplyStatus != was.ReplyStatus
		if was.ReplyStatus == "queued" || was.ReplyStatus == "sending" {
			// A later reply went out by itself; this one is still missing.
			if moved && v.Outgoing == was.Outgoing {
				continue
			}
			// Only the reply on its way, as it was (older records: all).
			text := was.Outgoing
			if text == "" {
				text = replyText(was, was.ToSession, was.Reply, was.Auto)
			}
			if v.Outgoing == was.Outgoing {
				m.updateMessage(v.ID, func(x *AgentMessage) { x.ReplyStatus = "sending" })
			}
			m.deliverReply(v, text)
			continue
		}
		if moved {
			continue
		}
		t, err := m.messageTarget(v.To)
		if err != nil {
			m.sendAnswer(v.ID, v.ToSession, fmt.Sprintf("(Magi Dock: not delivered after a restart: %v.)", err), "failed", false)
			continue
		}
		m.deliverMessage(v, t)
	}
}

// shortID is a session's short name: the start of its own id, after the
// agent's "claude:" or "codex:" (a target agents and "%" accept).
func shortID(id string) string {
	own := id[strings.Index(id, ":")+1:]
	if len(own) > 8 {
		return own[:8]
	}
	return own
}

// MessageTarget is one an agent can send to (magi-dock sessions).
type MessageTarget struct {
	ID      string `json:"id"`
	Kind    string `json:"kind"` // assistant | session
	Name    string `json:"name"`
	Detail  string `json:"detail,omitempty"`
	Agent   string `json:"agent,omitempty"`
	Status  string `json:"status,omitempty"`
	Updated string `json:"updated,omitempty"`
}

// AgentTargets lists the assistants and the latest sessions (all with all).
func (m *Manager) AgentTargets(all bool) ([]MessageTarget, error) {
	var out []MessageTarget
	for _, a := range m.Assistants() {
		if !a.Enabled || a.Error != "" {
			continue
		}
		detail := "a session per request; your later asks continue it (--new for another)"
		if a.Sessions == "continuous" {
			detail = "one ongoing conversation"
		}
		out = append(out, MessageTarget{ID: a.Dir, Kind: "assistant", Name: a.Name, Detail: detail, Agent: a.Agent})
	}
	list, err := m.NativeList()
	if err != nil {
		return out, err
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Updated > list[j].Updated })
	n := 0
	for _, s := range list {
		if s.Archived || s.ParentID != "" {
			continue
		}
		if !all && n >= 30 {
			break
		}
		n++
		detail := s.Workspace
		if a, ok := m.assistantAt(s.Cwd); ok {
			detail = a.Name
		}
		out = append(out, MessageTarget{ID: s.ID, Kind: "session", Name: s.Title, Detail: detail, Agent: s.Agent, Status: s.Status, Updated: s.Updated})
	}
	return out, nil
}

// userFromPrefix starts a message the user sent with "%name" from another
// session (web/src/composer/targets.ts).
const userFromPrefix = "[From the user, sent from "

// messageTitleOf names a session an agent's message starts: who sent it
// and the message's first line ("" for other text).
func messageTitleOf(text string) string {
	var who, rest string
	switch {
	case strings.HasPrefix(text, agentMessagePrefix):
		head, body, ok := strings.Cut(strings.TrimPrefix(text, agentMessagePrefix), "]\n\n")
		if !ok {
			return ""
		}
		who, _, _ = strings.Cut(head, " · message ")
		rest = "From " + who + ": " + body
	case strings.HasPrefix(text, userFromPrefix):
		// The user's "%name" message from another session (the page).
		head, body, ok := strings.Cut(strings.TrimPrefix(text, userFromPrefix), "]\n\n")
		if !ok {
			return ""
		}
		rest = strings.Trim(head, `"`) + " → " + body
	case strings.HasPrefix(text, "[Reply from "):
		head, body, ok := strings.Cut(strings.TrimPrefix(text, "[Reply from "), "]\n\n")
		if !ok {
			return ""
		}
		who, _, _ = strings.Cut(head, " · session ")
		rest = "Answer from " + who + ": " + body
	default:
		return ""
	}
	line, _, _ := strings.Cut(rest, "\n")
	if r := []rune(line); len(r) > 80 {
		line = string(r[:80]) + "…"
	}
	return line
}
