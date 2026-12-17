package userdata

import (
	"strings"
	"testing"
)

func TestSheetsSaveReplaceAndRemove(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	if got := s.Sheets(); got == nil || len(got) != 0 {
		t.Fatalf("empty store should list no sheets, got %v", got)
	}
	a, err := s.SaveSheet(Sheet{Title: "  Water  ", Text: "stock = 36 L"})
	if err != nil || a.ID == "" || a.Title != "Water" {
		t.Fatal(a, err)
	}
	b, err := s.SaveSheet(Sheet{Text: "1 + 1"})
	if err != nil || b.Title != "Untitled calculation" {
		t.Fatal(b, err)
	}
	a.Text = "stock = 40 L"
	if a, err = s.SaveSheet(a); err != nil {
		t.Fatal(err)
	}
	list := Open(dir).Sheets()
	if len(list) != 2 || list[0].ID != a.ID || list[0].Text != "stock = 40 L" {
		t.Fatalf("most recent first, kept after reopening: %+v", list)
	}
	if _, err := s.SaveSheet(Sheet{ID: "sheet-missing", Text: "x"}); err == nil {
		t.Error("saving a deleted sheet should fail rather than recreate it")
	}
	if _, err := s.SaveSheet(Sheet{Text: strings.Repeat("x", maxSheetText+1)}); err == nil {
		t.Error("oversized sheet accepted")
	}
	if _, err := s.SaveSheet(Sheet{Title: strings.Repeat("é", maxSheetTitle+1)}); err == nil {
		t.Error("oversized title accepted")
	}
	if err := s.RemoveSheet(b.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSheet(b.ID); err == nil {
		t.Error("removing twice should fail")
	}
	if list := Open(dir).Sheets(); len(list) != 1 || list[0].ID != a.ID {
		t.Fatalf("%+v", list)
	}
}

func TestSheetFoldersRenameMoveAndCopy(t *testing.T) {
	s := Open(t.TempDir())
	trip, _ := s.SaveSheetFolder(Folder{Name: "Trip"})
	food, err := s.SaveSheetFolder(Folder{Name: "Food", Parent: trip.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSheetFolder(Folder{ID: trip.ID, Name: "Trip", Parent: food.ID}); err == nil {
		t.Fatal("a folder went inside itself")
	}
	sh, _ := s.SaveSheet(Sheet{Title: "Rice", Text: "rice = 1 kg\n", Folder: food.ID})
	if sh.Folder != food.ID {
		t.Fatalf("a new sheet should start in its folder: %+v", sh)
	}
	before := sh.Updated
	if sh, err = s.RenameSheet(sh.ID, "  Rice and beans "); err != nil || sh.Title != "Rice and beans" || !sh.Updated.Equal(before) {
		t.Fatalf("%v %+v", err, sh)
	}
	if _, err := s.RenameSheet(sh.ID, " "); err == nil {
		t.Fatal("renamed to nothing")
	}
	if _, err := s.MoveSheet(sh.ID, "sf-gone"); err == nil {
		t.Fatal("moved into a missing folder")
	}
	if sh, _ = s.MoveSheet(sh.ID, trip.ID); sh.Folder != trip.ID {
		t.Fatalf("%+v", sh)
	}
	// Saving as you type keeps the sheet where it was moved.
	if sh, _ = s.SaveSheet(Sheet{ID: sh.ID, Title: sh.Title, Text: "rice = 2 kg\n"}); sh.Folder != trip.ID {
		t.Fatalf("saving moved the sheet: %+v", sh)
	}
	cp, err := s.CopySheet(sh.ID)
	if err != nil || cp.ID == sh.ID || cp.Title != "Rice and beans copy" || cp.Text != "rice = 2 kg\n" || cp.Folder != trip.ID {
		t.Fatalf("%v %+v", err, cp)
	}
	// Removing a folder moves what it held up a level.
	if err := s.RemoveSheetFolder(trip.ID); err != nil {
		t.Fatal(err)
	}
	for _, x := range s.Sheets() {
		if x.Folder != "" {
			t.Fatalf("%+v", x)
		}
	}
	if fs := s.SheetFolders(); len(fs) != 1 || fs[0].ID != food.ID || fs[0].Parent != "" {
		t.Fatalf("%+v", fs)
	}
}
