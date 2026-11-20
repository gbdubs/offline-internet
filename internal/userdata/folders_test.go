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
