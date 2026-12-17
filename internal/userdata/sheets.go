package userdata

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Sheet is a saved calculation: lines of text the calculator reads, with
// their variables and units. Results are worked out again when it opens.
type Sheet struct {
	ID      string    `json:"id"`
	Title   string    `json:"title"`
	Text    string    `json:"text"`
	Chat    string    `json:"chat,omitempty"`   // the conversation that drafts and revises it
	Folder  string    `json:"folder,omitempty"` // the folder it is kept in, or "" for none
	Updated time.Time `json:"updated"`
}

const (
	maxSheets     = 1000
	maxSheetText  = 200_000
	maxSheetTitle = 200
)

func (s *Store) sheetPath() string       { return filepath.Join(s.dir, "sheets.json") }
func (s *Store) sheetFolderPath() string { return filepath.Join(s.dir, "sheet-folders.json") }

func (s *Store) loadSheetFoldersLocked() folderSet {
	var fs folderSet
	readJSON(s.sheetFolderPath(), &fs)
	return fs
}

func (s *Store) loadSheetsLocked() []Sheet {
	var list []Sheet
	readJSON(s.sheetPath(), &list)
	return list
}

// Sheets lists saved calculations, most recently changed first.
func (s *Store) Sheets() []Sheet {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadSheetsLocked()
	slices.SortStableFunc(list, func(a, b Sheet) int { return b.Updated.Compare(a.Updated) })
	if list == nil {
		list = []Sheet{}
	}
	return list
}

// SaveSheet adds a sheet when it has no ID, or replaces the one with its ID.
// A new sheet may name its folder; a saved one stays where it is (MoveSheet
// moves it), so saving as you type never undoes a move made elsewhere.
func (s *Store) SaveSheet(sh Sheet) (Sheet, error) {
	sh.Title = strings.TrimSpace(sh.Title)
	if utf8.RuneCountInString(sh.Title) > maxSheetTitle {
		return Sheet{}, errors.New("sheet title is too long")
	}
	if len(sh.Text) > maxSheetText {
		return Sheet{}, errors.New("sheet is too long")
	}
	if len(sh.Chat) > 64 {
		return Sheet{}, errors.New("bad conversation id")
	}
	if !utf8.ValidString(sh.Title) || !utf8.ValidString(sh.Text) {
		return Sheet{}, errors.New("sheet is not valid text")
	}
	if sh.Title == "" {
		sh.Title = "Untitled calculation"
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadSheetsLocked()
	sh.Updated = time.Now().UTC()
	if sh.ID == "" {
		if len(list) >= maxSheets {
			return Sheet{}, errors.New("too many saved sheets; delete some first")
		}
		if sh.Folder != "" && s.loadSheetFoldersLocked().find(sh.Folder) == nil {
			sh.Folder = ""
		}
		sh.ID = s.newID("sheet-")
		list = append(list, sh)
	} else {
		i := slices.IndexFunc(list, func(x Sheet) bool { return x.ID == sh.ID })
		if i < 0 {
			return Sheet{}, errors.New("sheet not found; it may have been deleted in another window")
		}
		sh.Folder = list[i].Folder
		list[i] = sh
	}
	return sh, writeJSON(s.sheetPath(), list)
}

func (s *Store) RemoveSheet(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadSheetsLocked()
	i := slices.IndexFunc(list, func(x Sheet) bool { return x.ID == id })
	if i < 0 {
		return errors.New("sheet not found")
	}
	return writeJSON(s.sheetPath(), slices.Delete(list, i, i+1))
}

// changeSheet applies change to one saved sheet without touching when it was
// last edited, so renaming or moving doesn't reorder the list.
func (s *Store) changeSheet(id string, change func(*Sheet, folderSet) error) (Sheet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	list := s.loadSheetsLocked()
	i := slices.IndexFunc(list, func(x Sheet) bool { return x.ID == id })
	if i < 0 {
		return Sheet{}, errors.New("sheet not found")
	}
	if err := change(&list[i], s.loadSheetFoldersLocked()); err != nil {
		return Sheet{}, err
	}
	return list[i], writeJSON(s.sheetPath(), list)
}

// RenameSheet gives a saved sheet a new title.
func (s *Store) RenameSheet(id, title string) (Sheet, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > maxSheetTitle || !utf8.ValidString(title) {
		return Sheet{}, errors.New("give the calculation a name of up to 200 characters")
	}
	return s.changeSheet(id, func(sh *Sheet, _ folderSet) error { sh.Title = title; return nil })
}

// MoveSheet files a sheet in a folder, or in none with "".
func (s *Store) MoveSheet(id, folder string) (Sheet, error) {
	return s.changeSheet(id, func(sh *Sheet, fs folderSet) error {
		if folder != "" && fs.find(folder) == nil {
			return errors.New("that folder no longer exists")
		}
		sh.Folder = folder
		return nil
	})
}

// CopySheet saves a copy of a sheet beside it, named as a copy. The copy
// starts its own conversation when the assistant is asked to change it.
func (s *Store) CopySheet(id string) (Sheet, error) {
	s.mu.Lock()
	list := s.loadSheetsLocked()
	i := slices.IndexFunc(list, func(x Sheet) bool { return x.ID == id })
	s.mu.Unlock()
	if i < 0 {
		return Sheet{}, errors.New("sheet not found")
	}
	src := list[i]
	title := src.Title + " copy"
	if utf8.RuneCountInString(title) > maxSheetTitle {
		title = src.Title
	}
	return s.SaveSheet(Sheet{Title: title, Text: src.Text, Folder: src.Folder})
}

// SheetFolders lists the folders sheets are kept in, by name.
func (s *Store) SheetFolders() []Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadSheetFoldersLocked().sorted()
}

// SaveSheetFolder creates a folder for sheets, or renames or moves one.
func (s *Store) SaveSheetFolder(f Folder) (Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	fs := s.loadSheetFoldersLocked()
	if f.ID == "" && len(fs) >= maxSheets {
		return f, errors.New("too many folders")
	}
	if utf8.RuneCountInString(f.Name) > maxSheetTitle {
		return f, errors.New("folder name is too long")
	}
	f, err := fs.save(f, func() string { return s.newID("sf-") })
	if err != nil {
		return f, err
	}
	return f, writeJSON(s.sheetFolderPath(), fs)
}

// RemoveSheetFolder deletes a folder. The sheets and folders in it move up
// one level; no sheet is deleted.
func (s *Store) RemoveSheetFolder(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	fs := s.loadSheetFoldersLocked()
	parent, ok := fs.remove(id)
	if !ok {
		return nil
	}
	list := s.loadSheetsLocked()
	for i := range list {
		if list[i].Folder == id {
			list[i].Folder = parent
		}
	}
	if err := writeJSON(s.sheetPath(), list); err != nil {
		return err
	}
	return writeJSON(s.sheetFolderPath(), fs)
}
