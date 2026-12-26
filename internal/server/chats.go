package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

// The assistant answers on the Mac, in the background, one question at a time
// across every conversation. An answer keeps going when the person moves to
// another screen or closes the window; questions sent while one is being
// answered wait their turn; and a finished answer is marked unread until its
// conversation is seen. Pages watch a conversation through
// /api/conversations/events rather than holding the answer themselves.

type chatMessage struct {
	Imperial *llm.ImperialUnits `json:"imperial,omitempty"`
	Role     string             `json:"role"`
	Text     string             `json:"text"`
	Images   []string           `json:"images,omitempty"`
	Files    []llm.File         `json:"files,omitempty"` // attached files, as text; pages see only their names
	Calc     *llm.SheetDraft    `json:"calc,omitempty"`  // the calculator sheet open when this was asked from the calculator
	Sheet    *llm.SheetDraft    `json:"sheet,omitempty"` // a calculator sheet the assistant wrote
	Steps    []string           `json:"steps,omitempty"`
	Notices  []string           `json:"notices,omitempty"` // what the model had no room for
	Sources  []llm.Source       `json:"sources,omitempty"`
	Reading  *llm.Reading       `json:"reading,omitempty"`
	Thinking string             `json:"thinking,omitempty"`
	Error    string             `json:"error,omitempty"`
	Memory   *llm.MemoryWarning `json:"memory,omitempty"`
	Pending  bool               `json:"pending,omitempty"` // the answer being written
	Queued   bool               `json:"queued,omitempty"`  // a question waiting its turn
}

const (
	interruptedAnswer = "Ark stopped before this answer finished."
	unansweredInStop  = "Ark stopped before answering this."
	stoppedEarly      = "Stopped before answering."
	keepIdleChats     = 16      // finished conversations kept in memory for pages watching them
	maxSavedPhotos    = 4000000 // characters of photos saved with one conversation
)

type liveChat struct {
	model   string
	info    userdata.ConversationInfo
	msgs    []chatMessage
	ver     int
	deleted bool
}

type chatTurn struct {
	conv   string
	choice llm.ModelChoice
}

type answerFunc func(ctx context.Context, model llm.ModelChoice, history []llm.UIMessage, emit func(llm.Event)) error

type chatRunner struct {
	store  *userdata.Store
	answer answerFunc
	track  func(link string) (done func())

	mu      sync.Mutex
	live    map[string]*liveChat
	queue   []chatTurn
	current string // the conversation being answered
	stop    context.CancelFunc
	stopped bool // the person stopped the current answer
	ver     int  // counts every change, so watchers know what they've missed
	listVer int  // counts changes that show in the conversation list
	changed chan struct{}
	wake    chan struct{}
	started bool
}

func newChatRunner(store *userdata.Store, answer answerFunc, track func(string) func()) *chatRunner {
	return &chatRunner{store: store, answer: answer, track: track, live: map[string]*liveChat{},
		changed: make(chan struct{}), wake: make(chan struct{}, 1)}
}

// changedLocked tells watchers something changed; list is whether the
// conversation list shows it too.
func (r *chatRunner) changedLocked(c *liveChat, list bool) {
	r.ver++
	if c != nil {
		c.ver = r.ver
	}
	if list {
		r.listVer++
	}
	close(r.changed)
	r.changed = make(chan struct{})
}

func activeFrom(msgs []chatMessage) int {
	for i, m := range msgs {
		if m.Pending || m.Queued {
			return i
		}
	}
	return len(msgs)
}

func (r *chatRunner) stateLocked(id string, msgs []chatMessage) string {
	if r.current == id {
		return "answering"
	}
	if activeFrom(msgs) < len(msgs) {
		return "queued"
	}
	return ""
}

// readDisk loads a saved conversation. One saved mid-answer, because Ark
// stopped, is shown as stopped rather than as still working.
func (r *chatRunner) readDisk(id string) (*liveChat, error) {
	c, err := r.store.Conversation(id)
	if err != nil {
		return nil, err
	}
	lc := &liveChat{info: c.ConversationInfo, model: c.Model}
	for _, raw := range c.Chat {
		var m chatMessage
		if json.Unmarshal(raw, &m) != nil {
			return nil, errors.New("invalid message in conversation")
		}
		m.Images = slices.DeleteFunc(m.Images, func(src string) bool { return !inlinePhoto.MatchString(src) })
		for i, src := range m.Sources {
			if id, ok := strings.CutPrefix(src.Link, documentLink); ok {
				if current := c.References[id]; current != "" {
					m.Sources[i].Link = documentLink + current
				}
			}
		}
		switch {
		case m.Pending:
			m.Pending, m.Error = false, interruptedAnswer
		case m.Queued:
			m.Queued = false
			lc.msgs = append(lc.msgs, m)
			m = chatMessage{Role: "assistant", Error: unansweredInStop}
		}
		lc.msgs = append(lc.msgs, m)
	}
	return lc, nil
}

// getLocked finds a conversation in memory, or reads it into memory to change it.
func (r *chatRunner) getLocked(id string) (*liveChat, error) {
	if c := r.live[id]; c != nil && r.stateLocked(id, c.msgs) != "" {
		return c, nil
	}
	c, err := r.readDisk(id)
	if err != nil {
		return nil, err
	}
	r.live[id] = c // forgotten again by evictLocked once it's finished with
	return c, nil
}

// evictLocked forgets the least recently changed finished conversations.
func (r *chatRunner) evictLocked() {
	var idle []*liveChat
	for id, c := range r.live {
		if r.stateLocked(id, c.msgs) == "" {
			idle = append(idle, c)
		}
	}
	if len(idle) <= keepIdleChats {
		return
	}
	slices.SortFunc(idle, func(a, b *liveChat) int { return a.ver - b.ver })
	for _, c := range idle[:len(idle)-keepIdleChats] {
		delete(r.live, c.info.ID)
	}
}

var inlinePhoto = regexp.MustCompile(`(?i)^data:image/(png|jpeg|webp|gif);base64,`)

func (r *chatRunner) saveLocked(c *liveChat) error {
	if c.deleted {
		return nil
	}
	conv := userdata.Conversation{ConversationInfo: c.info, Model: c.model, References: map[string]string{}}
	photos := 0
	for _, m := range c.msgs {
		for _, img := range m.Images {
			photos += len(img)
		}
		if photos > maxSavedPhotos {
			m.Images = nil
		}
		for _, src := range m.Sources {
			if id, ok := strings.CutPrefix(src.Link, documentLink); ok {
				conv.References[id] = id
			}
		}
		b, _ := json.Marshal(m)
		conv.Chat = append(conv.Chat, b)
	}
	info, err := r.store.WriteConversation(conv)
	if err == nil {
		c.info = info
	}
	c.info.Messages = len(c.msgs)
	return err
}

var readingNote = regexp.MustCompile(`^\(I'm reading[^\n]*\n+`)

// Send adds a question to a conversation, starting the conversation if it's
// new (in folder), and queues it to be answered.
func (r *chatRunner) Send(id, folder, model, text string, images []string, files []llm.File) error {
	return r.SendFrom(id, folder, model, text, images, files, nil, nil)
}

// SendFrom is Send from the calculator, with the sheet that is open there.
func (r *chatRunner) SendFrom(id, folder, model, text string, images []string, files []llm.File, calc *llm.SheetDraft, imperial *llm.ImperialUnits) error {
	if !validChatID(id) {
		return errors.New("bad conversation id")
	}
	if strings.TrimSpace(text) == "" && len(images) == 0 && len(files) == 0 {
		return errors.New("nothing to send")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.getLocked(id)
	if err != nil { // a new conversation
		title := []rune(strings.TrimSpace(readingNote.ReplaceAllString(text, "")))
		if folder != "" && !r.store.HasChatFolder(folder) {
			folder = ""
		}
		c = &liveChat{info: userdata.ConversationInfo{ID: id, Title: string(title[:min(len(title), 80)]), Folder: folder}}
		if c.info.Title == "" {
			c.info.Title = "Photo"
		}
		r.live[id] = c
	}
	before := *c
	c.model = model
	c.msgs = append(c.msgs, chatMessage{Role: "user", Text: text, Images: images, Files: files, Calc: calc, Imperial: imperial, Queued: true})
	c.info.Updated = time.Now()
	return r.enqueueLocked(c, before, llm.ModelChoice{Model: model})
}

// Never start a turn if its question could not be written.
func (r *chatRunner) enqueueLocked(c *liveChat, before liveChat, model llm.ModelChoice) error {
	if err := r.saveLocked(c); err != nil {
		*c = before
		return err
	}
	r.queue = append(r.queue, chatTurn{c.info.ID, model})
	r.changedLocked(c, true)
	r.startLocked()
	return nil
}

func validChatID(id string) bool { return chatID.MatchString(id) }

var chatID = regexp.MustCompile(`^[a-z0-9-]{6,48}$`)

// Retry asks again after an answer failed or was stopped.
func (r *chatRunner) Retry(id string, model llm.ModelChoice) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.getLocked(id)
	if err != nil {
		return err
	}
	n := len(c.msgs)
	if r.stateLocked(id, c.msgs) != "" || n < 2 || c.msgs[n-1].Role != "assistant" || c.msgs[n-2].Role != "user" {
		return errors.New("there's nothing to ask again")
	}
	before := *c
	before.msgs = slices.Clone(c.msgs)
	c.model = model.Model
	c.msgs = c.msgs[:n-1]
	c.msgs[n-2].Queued = true
	c.info.Updated = time.Now()
	return r.enqueueLocked(c, before, model)
}

// Unqueue takes back a question that hasn't been answered yet.
func (r *chatRunner) Unqueue(id string, index int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.live[id]
	if c == nil || index < 0 || index >= len(c.msgs) || !c.msgs[index].Queued {
		return errors.New("that question is no longer waiting")
	}
	// Remove the matching turn so its model and approval can't pass to
	// a later question in the same conversation.
	position := 0
	for _, m := range c.msgs[:index] {
		if m.Queued {
			position++
		}
	}
	c.msgs = slices.Delete(c.msgs, index, index+1)
	for i, turn := range r.queue {
		if turn.conv != id {
			continue
		}
		if position == 0 {
			r.queue = slices.Delete(r.queue, i, i+1)
			break
		}
		position--
	}
	r.changedLocked(c, true)
	return r.saveLocked(c)
}

// Stop ends the answer being written in a conversation. Questions queued
// after it are still answered.
func (r *chatRunner) Stop(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.current == id && r.stop != nil {
		r.stopped = true
		r.stop()
	}
}

// Rename gives a conversation a new title.
func (r *chatRunner) Rename(id, title string) error {
	title = strings.TrimSpace(title)
	if title == "" {
		return errors.New("give the conversation a name")
	}
	return r.edit(id, func(info *userdata.ConversationInfo) {
		info.Title = string([]rune(title)[:min(len([]rune(title)), 200)])
	})
}

// Move files a conversation in a folder; "" takes it out of folders.
func (r *chatRunner) Move(id, folder string) error {
	if folder != "" && !r.store.HasChatFolder(folder) {
		return errors.New("that folder no longer exists")
	}
	return r.edit(id, func(info *userdata.ConversationInfo) { info.Folder = folder })
}

// RemoveFolder deletes a conversation folder. What it held moves up one level.
func (r *chatRunner) RemoveFolder(id string) error {
	parent, err := r.store.RemoveChatFolder(id)
	if err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.live {
		if c.info.Folder == id {
			c.info.Folder = parent
		}
	}
	r.changedLocked(nil, true)
	return nil
}

// edit changes how a conversation is listed, without moving it in the list.
func (r *chatRunner) edit(id string, change func(*userdata.ConversationInfo)) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.getLocked(id)
	if err != nil {
		return err
	}
	change(&c.info)
	r.changedLocked(c, true)
	err = r.saveLocked(c)
	r.evictLocked()
	return err
}

// listChanged tells pages showing the conversation list to fetch it again.
func (r *chatRunner) listChanged() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.changedLocked(nil, true)
}

// Read marks a conversation as seen.
func (r *chatRunner) Read(id string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c, err := r.getLocked(id)
	if err != nil || !c.info.Unread {
		return err
	}
	c.info.Unread = false
	r.changedLocked(c, true)
	err = r.saveLocked(c)
	r.evictLocked()
	return err
}

// Forget stops any work on a conversation that is being deleted.
func (r *chatRunner) Forget(id string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c := r.live[id]; c != nil {
		c.deleted = true
		delete(r.live, id)
	}
	r.queue = slices.DeleteFunc(r.queue, func(t chatTurn) bool { return t.conv == id })
	if r.current == id && r.stop != nil {
		r.stop()
	}
	r.changedLocked(nil, true)
}

func (r *chatRunner) startLocked() {
	if !r.started {
		r.started = true
		go r.work()
	}
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func (r *chatRunner) work() {
	for {
		r.mu.Lock()
		for len(r.queue) == 0 {
			r.mu.Unlock()
			<-r.wake
			r.mu.Lock()
		}
		t := r.queue[0]
		r.queue = r.queue[1:]
		c := r.live[t.conv]
		q := -1
		if c != nil {
			q = activeFrom(c.msgs)
		}
		if q < 0 || q >= len(c.msgs) || !c.msgs[q].Queued {
			r.mu.Unlock()
			continue
		}
		c.msgs[q].Queued = false
		history := uiHistory(c.msgs[:q+1])
		at := q + 1
		c.msgs = slices.Insert(c.msgs, at, chatMessage{Role: "assistant", Pending: true})
		ctx, cancel := context.WithCancel(context.Background())
		r.current, r.stop, r.stopped = t.conv, cancel, false
		r.changedLocked(c, true)
		r.saveLocked(c)
		r.mu.Unlock()

		done := r.track("#/ask?c=" + t.conv)
		err := r.answer(context.WithValue(ctx, answeringChat{}, t.conv), t.choice, history, func(e llm.Event) {
			r.mu.Lock()
			defer r.mu.Unlock()
			m := &c.msgs[at]
			switch e.Type {
			case "status", "tool":
				m.Steps = append(m.Steps, e.Text)
			case "thinking":
				m.Thinking += e.Text
			case "delta":
				m.Text += e.Text
			case "reset":
				// What it wrote before using a tool joins its reasoning.
				if note := strings.TrimSpace(m.Text); note != "" {
					if m.Thinking != "" {
						m.Thinking += "\n\n"
					}
					m.Thinking += note + "\n\n"
				}
				m.Text = ""
			case "sources", "done":
				m.Reading = e.Reading
				if e.Sources != nil {
					m.Sources = e.Sources
				}
			case "notice":
				m.Notices = append(m.Notices, e.Text)
			case "sheet":
				m.Sheet = e.Sheet
			case "error":
				m.Error = e.Text
			default:
				return
			}
			r.changedLocked(c, false)
		})
		done()

		r.mu.Lock()
		m := &c.msgs[at]
		m.Pending = false
		switch {
		case r.stopped:
			if m.Text == "" && m.Error == "" {
				m.Error = stoppedEarly
			}
		case err != nil:
			m.Error = err.Error()
			if errors.As(err, &m.Memory) {
				m.Steps = nil
			}
			c.info.Unread = true
		default:
			c.info.Unread = true
		}
		if !r.stopped {
			c.info.Updated = time.Now()
		}
		r.current, r.stop = "", nil
		cancel()
		if err := r.saveLocked(c); err != nil {
			// An external editor may have changed the file mid-answer.
			// Keep both versions and tell the open window where the answer went.
			copyChat := *c
			copyChat.info.ID = fmt.Sprintf("recovered-%x", time.Now().UnixNano())
			copyChat.info.Title += " (recovered)"
			copyChat.info.Folder, copyChat.info.Revision = "", ""
			if saveErr := r.saveLocked(&copyChat); saveErr != nil {
				m.Error = "Answer could not be saved. Copy it before leaving. " + saveErr.Error()
			} else {
				m.Error = "The original changed. Saved this answer in Documents as " + copyChat.info.Title + ".chat.json"
			}
		}
		r.changedLocked(c, true)
		r.evictLocked()
		r.mu.Unlock()
	}
}

// uiHistory is what the assistant is given: the conversation so far, with
// photos only on the newest question, and every attached file.
func uiHistory(msgs []chatMessage) []llm.UIMessage {
	var out []llm.UIMessage
	for i, m := range msgs {
		u := llm.UIMessage{Role: m.Role, Text: m.Text, Files: m.Files, Calc: m.Calc, Sheet: m.Sheet, Reading: m.Reading}
		if i == len(msgs)-1 {
			u.Images = m.Images
			u.Imperial = m.Imperial
		}
		if m.Role == "assistant" {
			for _, src := range m.Sources {
				if src.Created && strings.HasPrefix(src.Link, documentLink) {
					u.Saved = append(u.Saved, src)
				}
			}
			if m.Text == "" && len(u.Saved) == 0 {
				continue // failed before answering or saving a file
			}
		}
		out = append(out, u)
	}
	return out
}

// chatView is a conversation as pages see it.
type chatView struct {
	userdata.ConversationInfo
	State string        `json:"state"` // answering, queued or empty
	From  int           `json:"from"`  // in events, where Chat starts
	Chat  []chatMessage `json:"chat"`
}

func (r *chatRunner) viewLocked(id string, c *liveChat, from int) chatView {
	from = min(from, len(c.msgs))
	chat := c.msgs[from:]
	if slices.ContainsFunc(chat, func(m chatMessage) bool { return len(m.Files) > 0 || m.Reading != nil }) {
		chat = slices.Clone(chat) // pages need only the files' names, not their text each time
		for i, m := range chat {
			names := make([]llm.File, len(m.Files))
			for j, f := range m.Files {
				names[j] = llm.File{Name: f.Name}
			}
			chat[i].Files = names
			chat[i].Reading = nil // the browser only needs the source cards
		}
	}
	return chatView{ConversationInfo: c.info, State: r.stateLocked(id, c.msgs), From: from, Chat: chat}
}

// View returns a conversation, from memory while it's being worked on.
func (r *chatRunner) View(id string) (chatView, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.live[id]
	if c == nil || r.stateLocked(id, c.msgs) == "" {
		var err error
		if c, err = r.readDisk(id); err != nil {
			return chatView{}, err
		}
	}
	return r.viewLocked(id, c, 0), nil
}

type chatRow struct {
	userdata.ConversationInfo
	State string `json:"state,omitempty"`
}

// List is the saved conversations, with which are being answered.
func (r *chatRunner) List() []chatRow {
	list := r.store.Conversations()
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]chatRow, 0, len(list))
	for _, info := range list {
		row := chatRow{ConversationInfo: info}
		if c := r.live[info.ID]; c != nil && r.stateLocked(info.ID, c.msgs) != "" {
			row.ConversationInfo, row.State = c.info, r.stateLocked(info.ID, c.msgs)
		}
		out = append(out, row)
	}
	return out
}

// Unread counts conversations with answers not yet seen.
func (r *chatRunner) Unread() int {
	n := 0
	for _, c := range r.List() {
		if c.Unread {
			n++
		}
	}
	return n
}

// Waiting counts questions queued behind the one being answered.
func (r *chatRunner) Waiting() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.queue)
}

// watch reports what a watcher of conversation id hasn't seen: whether the
// list changed, and the conversation from the first message that may have
// changed. It returns a channel closed at the next change.
func (r *chatRunner) watch(id string, seen *chatSeen) (list bool, view *chatView, next <-chan struct{}) {
	r.mu.Lock()
	defer r.mu.Unlock()
	next = r.changed
	if seen.list != r.listVer {
		seen.list, list = r.listVer, true
	}
	if id == "" {
		return
	}
	c := r.live[id]
	if c == nil || seen.ver < 0 && r.stateLocked(id, c.msgs) == "" {
		if seen.ver >= 0 {
			return
		}
		var err error
		if c, err = r.readDisk(id); err != nil {
			c = &liveChat{info: userdata.ConversationInfo{ID: id}}
		}
	} else if c.ver == seen.ver {
		return
	}
	from := min(seen.from, activeFrom(c.msgs))
	// A retry may finish between events, replacing the last answer without
	// changing the number of messages.
	if from > 0 && from == len(c.msgs) && c.msgs[from-1].Role == "assistant" {
		from--
	}
	v := r.viewLocked(id, c, from)
	seen.ver, seen.from = c.ver, activeFrom(c.msgs)
	return list, &v, next
}

type chatSeen struct{ list, ver, from int }

// apiChatEvents streams changes to one conversation, and a note whenever the
// conversation list changes, as server-sent events.
func (s *Server) apiChatEvents(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("c")
	if id != "" && !validChatID(id) {
		writeJSON(w, 400, map[string]string{"error": "bad conversation id"})
		return
	}
	flusher, _ := w.(http.Flusher)
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(200)
	seen := chatSeen{list: -1, ver: -1}
	for {
		list, view, next := person(r).chats.watch(id, &seen)
		if list {
			fmt.Fprint(w, "data: {\"type\":\"list\"}\n\n")
		}
		if view != nil {
			b, _ := json.Marshal(struct {
				Type string `json:"type"`
				*chatView
			}{"chat", view})
			fmt.Fprintf(w, "data: %s\n\n", b)
		}
		if flusher != nil {
			flusher.Flush()
		}
		select {
		case <-next:
		case <-r.Context().Done():
			return
		case <-s.quit:
			return
		}
		select { // gather changes that come close together
		case <-time.After(120 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
	}
}

func (s *Server) apiChatSend(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Model    string             `json:"model"`
		Text     string             `json:"text"`
		Images   []string           `json:"images"`
		Files    []llm.File         `json:"files"`
		Folder   string             `json:"folder"` // for a new conversation
		Imperial *llm.ImperialUnits `json:"imperial"`
		Calc     *llm.SheetDraft    `json:"calc"` // sent from the calculator, with its open sheet
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	id := r.PathValue("id")
	if !validChatID(id) {
		return nil, errors.New("bad conversation id")
	}
	if req.Calc != nil {
		if len(req.Calc.Text) > 200_000 {
			return nil, errors.New("the sheet is too long to send")
		}
		req.Calc.Problems, req.Calc.Checked = 0, false
	}
	return map[string]bool{"ok": true}, person(r).chats.SendFrom(id, req.Folder, req.Model, req.Text, req.Images, req.Files, req.Calc, req.Imperial)
}

func (s *Server) apiChatRetry(w http.ResponseWriter, r *http.Request) (any, error) {
	var req llm.ModelChoice
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).chats.Retry(r.PathValue("id"), req)
}

func (s *Server) apiChatUnqueue(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Index int `json:"index"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).chats.Unqueue(r.PathValue("id"), req.Index)
}

func (s *Server) apiChatStop(w http.ResponseWriter, r *http.Request) (any, error) {
	person(r).chats.Stop(r.PathValue("id"))
	return map[string]bool{"ok": true}, nil
}

func (s *Server) apiChatRead(w http.ResponseWriter, r *http.Request) (any, error) {
	return map[string]bool{"ok": true}, person(r).chats.Read(r.PathValue("id"))
}

func (s *Server) apiChatRename(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Title string `json:"title"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).chats.Rename(r.PathValue("id"), req.Title)
}

func (s *Server) apiChatMove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Folder string `json:"folder"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).chats.Move(r.PathValue("id"), req.Folder)
}

// apiChatFolderSave creates, renames or moves a conversation folder.
func (s *Server) apiChatFolderSave(w http.ResponseWriter, r *http.Request) (any, error) {
	var f userdata.Folder
	if err := decode(r, &f); err != nil {
		return nil, err
	}
	f, err := person(r).saved.SaveChatFolder(f)
	if err == nil {
		person(r).chats.listChanged()
	}
	return f, err
}

func (s *Server) apiChatFolderRemove(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		ID string `json:"id"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	return map[string]bool{"ok": true}, person(r).chats.RemoveFolder(req.ID)
}
