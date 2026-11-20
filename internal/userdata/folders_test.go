package userdata

import "testing"

func TestBookmarkFolders(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	a, err := s.SaveFolder(Folder{Name: "Medical"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := s.SaveFolder(Folder{Name: "Burns", Parent: a.ID})
	if _, err := s.SaveFolder(Folder{ID: a.ID, Name: "Medical", Parent: b.ID}); err == nil {
		t.Error("a folder went inside its own child")
	}
	m, err := s.SaveBookmark(Bookmark{Link: "/kiwix/content/x_2026-01/A", Title: "A", Folder: b.ID})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveFolder(b.ID); err != nil {
		t.Fatal(err)
	}
	r := Open(dir)
	if len(r.Folders()) != 1 || r.Bookmarks()[0].Folder != a.ID {
		t.Errorf("contents should move up: %+v %+v", r.Folders(), r.Bookmarks())
	}
	if err := r.MoveBookmarks([]string{m.ID}, ""); err != nil || r.Bookmarks()[0].Folder != "" {
		t.Errorf("move: %v %+v", err, r.Bookmarks())
	}
	if err := r.MoveBookmarks([]string{m.ID}, "missing"); err == nil {
		t.Error("moved into a missing folder")
	}
}

func TestConversationFolders(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	a, _ := s.SaveChatFolder(Folder{Name: "Garden"})
	b, err := s.SaveChatFolder(Folder{Name: "Seeds", Parent: a.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveChatFolder(Folder{ID: a.ID, Name: "Garden", Parent: b.ID}); err == nil {
		t.Error("a folder went inside its own child")
	}
	if len(s.Folders()) != 0 {
		t.Error("conversation folders mixed with bookmark folders")
	}
	if parent, err := s.RemoveChatFolder(a.ID); err != nil || parent != "" {
		t.Fatal(parent, err)
	}
	r := Open(dir)
	if f := r.ChatFolders(); len(f) != 1 || f[0].ID != b.ID || f[0].Parent != "" || !r.HasChatFolder(b.ID) {
		t.Errorf("Seeds should remain, moved up: %+v", f)
	}
}
