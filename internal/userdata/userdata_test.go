package userdata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStableLinksSurviveArchiveUpdates(t *testing.T) {
	cases := map[string]string{
		"/kiwix/content/devdocs_en_git_2026-10/git-rebase":   "/kiwix/content/devdocs_en_git/git-rebase",
		"/kiwix/content/gutenberg_en_lcc-s_2026-11a/A/x?y=1": "/kiwix/content/gutenberg_en_lcc-s/A/x?y=1",
		"/kiwix/content/wikipedia_en_all_nopic_2026-06":      "/kiwix/content/wikipedia_en_all_nopic",
		"/files/docs/survival/ATP.pdf":                       "/files/docs/survival/ATP.pdf",
	}
	for in, want := range cases {
		if got := StableLink(in); got != want {
			t.Errorf("%s: got %s", in, got)
		}
	}
	if BookStem("devdocs_en_git_2026-10") != "devdocs_en_git" {
		t.Error(BookStem("devdocs_en_git_2026-10"))
	}
}

func TestHistoryPlacesAndPersistence(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	s.Visit("/kiwix/content/a_2026-01/one", "One", "A")
	s.Visit("/kiwix/content/a_2026-01/one", "One again", "A")
	s.Visit("/files/docs/x.pdf", "Doc", "D")
	if err := s.Visit("https://example.com", "x", ""); err == nil {
		t.Error("outside links must be refused")
	}
	s.SetPlace("/kiwix/content/a_2026-02/one", Place{Fraction: .4, Section: "Middle"})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	r := Open(dir)
	h := r.History("", 10)
	if len(h) != 2 || h[0].Title != "Doc" || h[1].Title != "One again" || h[1].Fraction != .4 || h[1].Section != "Middle" {
		t.Fatalf("%+v", h)
	}
	if got := r.History("one", 10); len(got) != 1 {
		t.Errorf("search: %+v", got)
	}
	os.WriteFile(filepath.Join(dir, "history.json"), []byte("garbage"), 0o644)
	r.SetPlace("/files/docs/x.pdf", Place{Page: 3})
	if err := r.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if len(Open(dir).History("", 10)) != 0 {
		t.Error("history should be cleared")
	}
}

func TestDamagedHistoryFallsBackToBackup(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	s.Visit("/files/a.pdf", "A", "")
	s.Flush()
	s.Visit("/files/b.pdf", "B", "")
	s.Flush()
	os.WriteFile(filepath.Join(dir, "history.json"), []byte{0, 0, 0}, 0o644)
	if h := Open(dir).History("", 10); len(h) != 1 || h[0].Title != "A" {
		t.Errorf("%+v", h)
	}
}

func TestBookmarks(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	b, err := s.SaveBookmark(Bookmark{Link: "/kiwix/content/a_2026-01/p", Title: "P", Fraction: 2, Note: "n"})
	if err != nil || b.ID == "" || b.Fraction != 1 || b.Link != "/kiwix/content/a/p" {
		t.Fatalf("%v %+v", err, b)
	}
	b.Note = "edited"
	s.SaveBookmark(b)
	got := Open(dir).Bookmarks()
	if len(got) != 1 || got[0].Note != "edited" {
		t.Fatalf("%+v", got)
	}
	s.RemoveBookmark(b.ID)
	if len(Open(dir).Bookmarks()) != 0 {
		t.Error("not removed")
	}
}

func TestConversations(t *testing.T) {
	s := Open(t.TempDir())
	c := Conversation{ConversationInfo: ConversationInfo{ID: "chat-one", Title: "Water"}, Chat: []json.RawMessage{json.RawMessage(`{"role":"user","text":"hi"}`)}}
	if err := s.SaveConversation(c); err != nil {
		t.Fatal(err)
	}
	c.ID, c.Title = "chat-two", "Power"
	s.SaveConversation(c)
	if l := s.Conversations(); len(l) != 2 || l[0].ID != "chat-two" || l[1].Messages != 1 {
		t.Fatalf("%+v", l)
	}
	if got, err := s.Conversation("chat-one"); err != nil || got.Title != "Water" {
		t.Fatalf("%v %+v", err, got)
	}
	if _, err := s.Conversation("../../state"); err == nil {
		t.Error("path traversal accepted")
	}
	if err := s.SaveConversation(Conversation{ConversationInfo: ConversationInfo{ID: "../x"}}); err == nil {
		t.Error("bad id accepted")
	}
	s.DeleteConversation("chat-one")
	if l := s.Conversations(); len(l) != 1 {
		t.Errorf("%+v", l)
	}
}

func TestScreenBookmarks(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	const address = "ark://search?q=water+filter&type=article"
	b, err := s.SaveBookmark(Bookmark{Link: address, Title: "Water", Note: "Supplies"})
	if err != nil {
		t.Fatal(err)
	}
	got := Open(dir).Bookmarks()
	if len(got) != 1 || got[0].Link != address || got[0].ID != b.ID || got[0].Note != "Supplies" {
		t.Fatalf("bookmark did not survive restart: %+v", got)
	}
	if s.Visit(address, "Water", "") == nil {
		t.Fatal("screen bookmark became a reading history entry")
	}
	for _, bad := range []string{"https://example.org", "ark://", "ark://user@search", "ark://home:123", "ark:///api", "ark://bad name", "#/settings"} {
		if _, err := s.SaveBookmark(Bookmark{Link: bad}); err == nil {
			t.Errorf("saved invalid address %q", bad)
		}
	}
}
