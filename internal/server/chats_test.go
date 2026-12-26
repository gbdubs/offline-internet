package server

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/llm"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

// fakeAssistant answers each question with "re: <question>", once it is let go.
type fakeAssistant struct {
	asked   chan []llm.UIMessage
	release chan struct{}
}

func newFakeRunner(t *testing.T) (*chatRunner, *fakeAssistant, *userdata.Store) {
	t.Helper()
	f := &fakeAssistant{asked: make(chan []llm.UIMessage, 10), release: make(chan struct{})}
	store := userdata.Open(t.TempDir())
	r := newChatRunner(store, func(ctx context.Context, model llm.ModelChoice, h []llm.UIMessage, emit func(llm.Event)) error {
		f.asked <- h
		emit(llm.Event{Type: "tool", Text: "Searching"})
		select {
		case <-f.release:
		case <-ctx.Done():
			return ctx.Err()
		}
		emit(llm.Event{Type: "delta", Text: "re: " + h[len(h)-1].Text})
		emit(llm.Event{Type: "done"})
		return nil
	}, func(string) func() { return func() {} })
	return r, f, store
}

func (f *fakeAssistant) next(t *testing.T) []llm.UIMessage {
	t.Helper()
	select {
	case h := <-f.asked:
		return h
	case <-time.After(2 * time.Second):
		t.Fatal("the assistant wasn't asked")
		return nil
	}
}

func waitIdle(t *testing.T, r *chatRunner, id string) chatView {
	t.Helper()
	for i := 0; i < 200; i++ {
		if v, err := r.View(id); err == nil && v.State == "" {
			return v
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still working")
	return chatView{}
}

func TestChatsAnswerInOrderAcrossConversations(t *testing.T) {
	r, f, store := newFakeRunner(t)
	if err := r.Send("chat-a", "", "", "First question", nil, nil); err != nil {
		t.Fatal(err)
	}
	f.next(t)
	// While the first is answered, another conversation and a follow-up wait.
	r.Send("chat-b", "", "", "Other question", nil, nil)
	r.Send("chat-a", "", "", "Follow-up", nil, nil)
	if v, _ := r.View("chat-a"); v.State != "answering" || len(v.Chat) != 3 || !v.Chat[1].Pending || !v.Chat[2].Queued {
		t.Fatalf("%+v", v)
	}
	if v, _ := r.View("chat-b"); v.State != "queued" {
		t.Fatalf("%+v", v)
	}
	if r.Waiting() != 2 {
		t.Fatalf("waiting %d", r.Waiting())
	}
	f.release <- struct{}{}
	if h := f.next(t); h[len(h)-1].Text != "Other question" {
		t.Fatalf("answered out of order: %+v", h)
	}
	f.release <- struct{}{}
	h := f.next(t)
	if len(h) != 3 || h[1].Text != "re: First question" || h[2].Text != "Follow-up" {
		t.Fatalf("the follow-up should see the first answer: %+v", h)
	}
	f.release <- struct{}{}
	v := waitIdle(t, r, "chat-a")
	if len(v.Chat) != 4 || v.Chat[3].Text != "re: Follow-up" || !v.Unread || v.Title != "First question" {
		t.Fatalf("%+v", v)
	}
	// It was saved, and reading it clears the mark without moving it in the list.
	if r.Unread() != 2 {
		t.Fatalf("unread %d", r.Unread())
	}
	before := store.Conversations()[0]
	r.Read(before.ID)
	after := store.Conversations()[0]
	if after.ID != before.ID || after.Unread || !after.Updated.Equal(before.Updated) || r.Unread() != 1 {
		t.Fatalf("%+v %+v", before, after)
	}
	saved, _ := store.Conversation("chat-a")
	if len(saved.Chat) != 4 {
		t.Fatalf("%d saved", len(saved.Chat))
	}
}

func TestChatsStopUnqueueAndRetry(t *testing.T) {
	r, f, _ := newFakeRunner(t)
	r.Send("chat-a", "", "", "One", nil, nil)
	f.next(t)
	r.Send("chat-a", "", "", "Two", nil, nil)
	r.Send("chat-a", "", "", "Three", nil, nil)
	if err := r.Unqueue("chat-a", 3); err != nil {
		t.Fatal(err)
	}
	if err := r.Unqueue("chat-a", 0); err == nil {
		t.Error("removed a question already answered")
	}
	r.Stop("chat-a")
	h := f.next(t) // "Two" is answered after "One" is stopped
	if h[len(h)-1].Text != "Two" || len(h) != 2 {
		t.Fatalf("%+v", h)
	}
	f.release <- struct{}{}
	v := waitIdle(t, r, "chat-a")
	if len(v.Chat) != 4 || v.Chat[1].Error != stoppedEarly || v.Chat[3].Text != "re: Two" {
		t.Fatalf("%+v", v.Chat)
	}
	if err := r.Retry("chat-a", llm.ModelChoice{}); err != nil {
		t.Fatal(err)
	}
	f.next(t)
	f.release <- struct{}{}
	if v := waitIdle(t, r, "chat-a"); len(v.Chat) != 4 || v.Chat[3].Text != "re: Two" {
		t.Fatalf("%+v", v.Chat)
	}
}

func TestChatsSavedMidAnswerShowAsStopped(t *testing.T) {
	store := userdata.Open(t.TempDir())
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	store.SaveConversation(userdata.Conversation{ConversationInfo: userdata.ConversationInfo{ID: "chat-a"}, Chat: []json.RawMessage{
		raw(`{"role":"user","text":"One"}`), raw(`{"role":"assistant","text":"Half","pending":true}`), raw(`{"role":"user","text":"Two","queued":true}`)}})
	r := newChatRunner(store, nil, nil)
	v, err := r.View("chat-a")
	if err != nil || v.State != "" || len(v.Chat) != 4 || v.Chat[1].Error != interruptedAnswer || v.Chat[3].Error != unansweredInStop {
		t.Fatalf("%v %+v", err, v)
	}
}

func TestChatEventsSendOnlyWhatChanged(t *testing.T) {
	r, f, _ := newFakeRunner(t)
	seen := chatSeen{list: -1, ver: -1}
	list, v, _ := r.watch("chat-a", &seen)
	if !list || v == nil || len(v.Chat) != 0 {
		t.Fatalf("%v %+v", list, v)
	}
	if list, v, _ = r.watch("chat-a", &seen); list || v != nil {
		t.Fatal("repeated an unchanged conversation")
	}
	r.Send("chat-a", "", "", "One", nil, nil)
	f.next(t)
	_, v, _ = r.watch("chat-a", &seen)
	if v == nil || v.From != 0 || len(v.Chat) != 2 {
		t.Fatalf("%+v", v)
	}
	f.release <- struct{}{}
	waitIdle(t, r, "chat-a")
	if _, v, _ = r.watch("chat-a", &seen); v == nil || v.From != 1 || len(v.Chat) != 1 || !strings.HasPrefix(v.Chat[0].Text, "re:") {
		t.Fatalf("%+v", v)
	}
}

func TestChatsRenameAndFolders(t *testing.T) {
	r, f, store := newFakeRunner(t)
	r.Send("chat-a", "", "", "Water", nil, nil)
	f.next(t)
	f.release <- struct{}{}
	waitIdle(t, r, "chat-a")
	r.Send("chat-b", "", "", "Power", nil, nil)
	f.next(t)
	f.release <- struct{}{}
	waitIdle(t, r, "chat-b")

	outer, _ := store.SaveChatFolder(userdata.Folder{Name: "Home"})
	inner, _ := store.SaveChatFolder(userdata.Folder{Name: "Kitchen", Parent: outer.ID})
	if err := r.Move("chat-a", inner.ID); err != nil {
		t.Fatal(err)
	}
	if err := r.Move("chat-a", "missing"); err == nil {
		t.Error("moved into a missing folder")
	}
	if err := r.Rename("chat-a", "  Drinking water "); err != nil {
		t.Fatal(err)
	}
	if err := r.Rename("chat-a", " "); err == nil {
		t.Error("accepted an empty name")
	}
	l := store.Conversations()
	if l[0].ID != "chat-b" || l[1].Title != "Drinking water" || l[1].Folder != inner.ID {
		t.Fatalf("renaming shouldn't move it up the list: %+v", l)
	}
	// A conversation started in a folder is kept there.
	r.Send("chat-c", inner.ID, "", "Gas", nil, nil)
	f.next(t)
	f.release <- struct{}{}
	waitIdle(t, r, "chat-c")
	if err := r.RemoveFolder(inner.ID); err != nil {
		t.Fatal(err)
	}
	for _, c := range store.Conversations() {
		if c.ID != "chat-b" && c.Folder != outer.ID {
			t.Errorf("should have moved up to Home: %+v", c)
		}
	}
	if v, _ := r.View("chat-a"); v.Folder != outer.ID || v.Title != "Drinking water" {
		t.Errorf("%+v", v.ConversationInfo)
	}
	if fs := store.ChatFolders(); len(fs) != 1 {
		t.Errorf("%+v", fs)
	}
}

func TestChatsKeepAttachedFiles(t *testing.T) {
	r, f, store := newFakeRunner(t)
	cabin := llm.File{Name: "cabin.docx", Text: "The spare key is under the blue flowerpot."}
	r.Send("chat-a", "", "", "Where is the key?", nil, []llm.File{cabin})
	if h := f.next(t); len(h) != 1 || len(h[0].Files) != 1 || h[0].Files[0] != cabin {
		t.Fatalf("the assistant should get the file: %+v", h)
	}
	// Pages are shown the file's name, not its text.
	if v, _ := r.View("chat-a"); len(v.Chat[0].Files) != 1 || v.Chat[0].Files[0] != (llm.File{Name: "cabin.docx"}) {
		t.Fatalf("view: %+v", v.Chat[0].Files)
	}
	f.release <- struct{}{}
	waitIdle(t, r, "chat-a")
	// A follow-up still has the file, from the saved conversation.
	r.Forget("chat-a")
	r.Send("chat-a", "", "", "And the fuel?", nil, nil)
	if h := f.next(t); len(h) != 3 || len(h[0].Files) != 1 || h[0].Files[0] != cabin || h[2].Files != nil {
		t.Fatalf("follow-up: %+v", h)
	}
	f.release <- struct{}{}
	waitIdle(t, r, "chat-a")
	if saved, _ := store.Conversation("chat-a"); !strings.Contains(string(saved.Chat[0]), "blue flowerpot") {
		t.Fatalf("saved: %s", saved.Chat[0])
	}
	if err := r.Send("chat-b", "", "", " ", nil, []llm.File{cabin}); err != nil {
		t.Fatalf("a file alone can be sent: %v", err)
	}
	f.next(t)
	f.release <- struct{}{}
	waitIdle(t, r, "chat-b")
}

func TestChatsKeepDraftedSheets(t *testing.T) {
	store := userdata.Open(t.TempDir())
	asked := make(chan []llm.UIMessage, 4)
	r := newChatRunner(store, func(ctx context.Context, model llm.ModelChoice, h []llm.UIMessage, emit func(llm.Event)) error {
		asked <- h
		// What it wrote before using a tool is kept with its reasoning, not in the reply.
		emit(llm.Event{Type: "delta", Text: "I'll draft a sheet."})
		emit(llm.Event{Type: "reset"})
		emit(llm.Event{Type: "sheet", Sheet: &llm.SheetDraft{Title: "Water", Text: "stock = 36 L\n", Checked: true}})
		emit(llm.Event{Type: "delta", Text: "It lasts 3 days."})
		emit(llm.Event{Type: "done"})
		return nil
	}, func(string) func() { return func() {} })
	open := &llm.SheetDraft{Title: "Water", Text: "stock = 30 L\n"}
	units := &llm.ImperialUnits{Temperature: true, Other: true}
	if err := r.SendFrom("chat-a", "", "", "Make it 36 L", nil, nil, open, units); err != nil {
		t.Fatal(err)
	}
	if h := <-asked; h[0].Calc == nil || h[0].Calc.Text != open.Text || h[0].Imperial == nil || *h[0].Imperial != *units {
		t.Fatalf("the open sheet should reach the assistant: %+v", h)
	}
	v := waitIdle(t, r, "chat-a")
	if len(v.Chat) != 2 || v.Chat[0].Calc == nil || v.Chat[1].Sheet == nil || v.Chat[1].Sheet.Text != "stock = 36 L\n" {
		t.Fatalf("%+v", v.Chat)
	}
	if v.Chat[1].Text != "It lasts 3 days." || !strings.Contains(v.Chat[1].Thinking, "I'll draft a sheet.") {
		t.Fatalf("reply %q, reasoning %q", v.Chat[1].Text, v.Chat[1].Thinking)
	}
	// Saved, and read back by a fresh runner.
	v, err := newChatRunner(store, nil, nil).View("chat-a")
	if err != nil || v.Chat[1].Sheet == nil || v.Chat[0].Calc == nil {
		t.Fatalf("%v %+v", err, v.Chat)
	}
	// A follow-up sees the sheet the assistant wrote, so it can change it.
	r.Send("chat-a", "", "", "Now in weeks", nil, nil)
	if h := <-asked; len(h) != 3 || h[0].Imperial != nil || h[2].Imperial != nil || h[1].Sheet == nil || !strings.Contains(h[1].Sheet.Text, "stock = 36 L") || h[1].Text != "It lasts 3 days." {
		t.Fatalf("%+v", h)
	}
	waitIdle(t, r, "chat-a")
}

func TestConversationCopiedWithCitations(t *testing.T) {
	r, f, s := newFakeRunner(t)
	doc, err := s.NewDocument("", "Well.md", []byte("depth"))
	if err != nil {
		t.Fatal(err)
	}
	c := &liveChat{info: userdata.ConversationInfo{ID: "chat-one", Title: "Water"}, msgs: []chatMessage{{Role: "assistant", Text: "well [1]", Sources: []llm.Source{{N: 1, Link: documentLink + doc.ID}}}}}
	if err = r.saveLocked(c); err != nil {
		t.Fatal(err)
	}
	_, file, err := s.DocumentFile("chat-one", true)
	if err != nil {
		t.Fatal(err)
	}
	folder, err := s.SaveFolder(userdata.Folder{Name: "Copy"})
	if err != nil {
		t.Fatal(err)
	}
	copyDoc, err := s.NewDocument(folder.ID, "Well.md", []byte("new depth"))
	if err != nil {
		t.Fatal(err)
	}
	chat, err := s.NewDocument(folder.ID, "Water.chat copy.json", file)
	if err != nil {
		t.Fatal(err)
	}
	v, err := r.View(chat.ID)
	if err != nil || v.Chat[0].Sources[0].Link != documentLink+copyDoc.ID {
		t.Fatal(v, err)
	}
	if err := r.Send(chat.ID, "", "model", "follow up", nil, nil); err != nil {
		t.Fatal(err)
	}
	if h := f.next(t); len(h) != 2 || h[0].Text != "well [1]" {
		t.Fatal(h)
	}
	path, _, _ := s.DocumentFile(chat.ID, false)
	if err := os.WriteFile(path, []byte(`{"chat":[{"role":"user","text":"external edit"}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	close(f.release)
	for range 200 {
		if len(s.Conversations()) == 3 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got, err := r.View(chat.ID); err != nil || got.Chat[0].Text != "external edit" {
		t.Fatal(got, err)
	}
	for _, c := range s.Conversations() {
		if strings.Contains(c.Title, "recovered") {
			got, err := r.View(c.ID)
			if err != nil || got.Chat[2].Text != "re: follow up" {
				t.Fatal(got, err)
			}
			return
		}
	}
	t.Fatal("missing recovered answer")
}

func TestChatKeepsReadingForFollowUpsOnly(t *testing.T) {
	store := userdata.Open(t.TempDir())
	reading := &llm.Reading{Queries: []string{"lookup"}, Excerpts: []llm.Excerpt{{Title: "Manual", Link: "/files/manual.pdf", Text: "Selected fact"}}}
	answer := func(ctx context.Context, model llm.ModelChoice, h []llm.UIMessage, emit func(llm.Event)) error {
		emit(llm.Event{Type: "delta", Text: "Reply [1]"})
		emit(llm.Event{Type: "done", Sources: []llm.Source{{N: 1, Title: "Manual", Link: "/files/manual.pdf"}}, Reading: reading})
		return nil
	}
	track := func(string) func() { return func() {} }
	r := newChatRunner(store, answer, track)
	if err := r.Send("chat-a", "", "", "Question", nil, nil); err != nil {
		t.Fatal(err)
	}
	v := waitIdle(t, r, "chat-a")
	if len(v.Chat) != 2 || len(v.Chat[1].Sources) != 1 || v.Chat[1].Reading != nil {
		t.Fatalf("browser view: %+v", v.Chat)
	}

	// Restart with an empty in-memory cache. Only the same conversation
	// should see the saved search, even after serving a browser view.
	f := &fakeAssistant{asked: make(chan []llm.UIMessage, 2)}
	r = newChatRunner(store, func(ctx context.Context, model llm.ModelChoice, h []llm.UIMessage, emit func(llm.Event)) error {
		f.asked <- h
		return answer(ctx, model, h, emit)
	}, track)
	for _, id := range []string{"chat-a", "chat-b"} {
		if err := r.Send(id, "", "", "Next", nil, nil); err != nil {
			t.Fatal(err)
		}
		h := f.next(t)
		waitIdle(t, r, id)
		if id == "chat-a" {
			if len(h) != 3 || h[1].Reading == nil || len(h[1].Reading.Excerpts) != 1 || h[1].Reading.Excerpts[0] != reading.Excerpts[0] || len(h[1].Reading.Queries) != 1 {
				t.Fatalf("lost reading: %+v", h)
			}
		} else if len(h) != 1 || h[0].Reading != nil {
			t.Fatalf("leaked reading: %+v", h)
		}
	}
}

func TestChatMemoryRetry(t *testing.T) {
	r := newChatRunner(userdata.Open(t.TempDir()), func(ctx context.Context, choice llm.ModelChoice, h []llm.UIMessage, emit func(llm.Event)) error {
		if !choice.LoadAnyway {
			return &llm.MemoryWarning{Model: choice.Model, Message: "Quit other apps."}
		}
		emit(llm.Event{Type: "delta", Text: choice.Model + ": " + h[len(h)-1].Text})
		return nil
	}, func(string) func() { return func() {} })
	if err := r.Send("chat-a", "", "big", "first", nil, nil); err != nil {
		t.Fatal(err)
	}
	v := waitIdle(t, r, "chat-a")
	if len(v.Chat) != 2 || v.Chat[1].Memory == nil || v.Chat[1].Memory.Model != "big" {
		t.Fatalf("missing warning: %+v", v.Chat)
	}
	seen := chatSeen{list: -1, ver: -1}
	r.watch("chat-a", &seen)
	if err := r.Retry("chat-a", llm.ModelChoice{Model: "big", LoadAnyway: true}); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, r, "chat-a")
	_, update, _ := r.watch("chat-a", &seen)
	if update == nil || len(update.Chat) != 1 || update.Chat[0].Text != "big: first" || update.Chat[0].Memory != nil {
		t.Fatalf("retry didn't replace warning: %+v", update)
	}
	if err := r.Send("chat-a", "", "big", "second", nil, nil); err != nil {
		t.Fatal(err)
	}
	if v := waitIdle(t, r, "chat-a"); len(v.Chat) != 4 || v.Chat[3].Memory == nil {
		t.Fatalf("approval carried over: %+v", v.Chat)
	}
}

func TestUnqueueRemovesOnlyThatApproval(t *testing.T) {
	r, f, _ := newFakeRunner(t)
	if err := r.Send("chat-a", "", "big", "First", nil, nil); err != nil {
		t.Fatal(err)
	}
	f.next(t)
	f.release <- struct{}{}
	waitIdle(t, r, "chat-a")
	// Hold a different chat open while the approved retry waits in the queue.
	r.Send("chat-b", "", "small", "Other", nil, nil)
	f.next(t)
	if err := r.Retry("chat-a", llm.ModelChoice{Model: "big", LoadAnyway: true}); err != nil {
		t.Fatal(err)
	}
	r.Send("chat-a", "", "small", "Second", nil, nil)
	if err := r.Unqueue("chat-a", 0); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	if len(r.queue) != 1 || r.queue[0].choice != (llm.ModelChoice{Model: "small"}) {
		t.Errorf("wrong turn left in queue: %+v", r.queue)
	}
	r.mu.Unlock()
	f.release <- struct{}{}
	f.next(t)
	f.release <- struct{}{}
	waitIdle(t, r, "chat-a")
}
