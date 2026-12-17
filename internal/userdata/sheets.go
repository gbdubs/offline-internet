package userdata

import (
	"bytes"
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
	Revision string    `json:"revision,omitempty"`
	ID       string    `json:"id"`
	Title    string    `json:"title"`
	Text     string    `json:"text"`
	Chat     string    `json:"chat,omitempty"`   // the conversation that drafts and revises it
	Folder   string    `json:"folder,omitempty"` // the folder it is kept in, or "" for none
	Updated  time.Time `json:"updated"`
}

const (
	maxSheets     = 1000
	maxSheetText  = 200_000
	maxSheetTitle = 200
)

func (d *documents) sheet(f Document) (Sheet, error) {
	if f.Kind != sheetExt {
		return Sheet{}, errors.New("calculation no longer exists")
	}
	data, err := d.read(f, maxSheetText)
	if err != nil {
		return Sheet{}, err
	}
	if !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return Sheet{}, errors.New("calculation must be UTF-8 text")
	}
	return Sheet{ID: f.ID, Title: d.title(f), Text: strings.TrimPrefix(string(data), "\ufeff"), Chat: d.index.Tags[f.Path].Chat, Updated: f.Modified, Folder: f.Folder, Revision: revision(f.Path, data)}, nil
}

func (s *Store) Sheets() []Sheet {
	list, _, _ := s.Calculations()
	return list
}

func (s *Store) Calculations() ([]Sheet, []Folder, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return nil, nil, err
	}
	defer d.Close()
	list := []Sheet{}
	for _, f := range d.files {
		if f.Kind == sheetExt {
			if sh, err := d.sheet(f); err == nil {
				list = append(list, sh)
			}
		}
	}
	slices.SortStableFunc(list, func(a, b Sheet) int { return b.Updated.Compare(a.Updated) })
	return list, d.folders(), nil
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
	if !utf8.ValidString(sh.Title) || !utf8.ValidString(sh.Text) || strings.ContainsRune(sh.Text, 0) {
		return Sheet{}, errors.New("sheet is not valid text")
	}
	if sh.Title == "" {
		sh.Title = "Untitled calculation"
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	d, err := s.documentsLocked()
	if err != nil {
		return sh, err
	}
	defer d.Close()
	return s.saveSheetLocked(d, sh)
}

func (s *Store) saveSheetLocked(d *documents, sh Sheet) (Sheet, error) {
	var err error
	old := d.files[sh.ID]
	tag := d.index.Tags[old.Path]
	if sh.ID == "" {
		count := 0
		for _, f := range d.files {
			if f.Kind == sheetExt {
				count++
			}
		}
		if count >= maxSheets {
			return sh, errors.New("too many saved calculations")
		}
		tag.ID = s.newID("sheet-")
	} else {
		if old.Kind != sheetExt {
			return sh, errors.New("calculation no longer exists")
		}
		sh.Folder = old.Folder
	}
	path := old.Path
	if path == "" || sh.Title != d.title(old) {
		path, err = d.unique(sh.Folder, sh.Title, sheetExt, path)
		if err != nil {
			return sh, err
		}
		tag.Title = ""
		if fileStem(sh.Title) != sh.Title {
			tag.Title = sh.Title
		}
	}
	tag.Chat = sh.Chat
	if err = d.put(path, tag, []byte(sh.Text), sh.Revision); err != nil {
		return sh, err
	}
	return d.sheet(d.files[tag.ID])
}

func (s *Store) RemoveSheet(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return err
	}
	defer d.Close()
	return d.remove(id, sheetExt)
}

func (s *Store) changeSheet(id string, title, folder *string) (Sheet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Sheet{}, err
	}
	defer d.Close()
	f := d.files[id]
	if f.Kind != sheetExt {
		return Sheet{}, errors.New("calculation not found")
	}
	name, to := filepath.Base(f.Path), f.Folder
	if title != nil {
		name = fileStem(*title) + sheetExt
	}
	if folder != nil {
		to = *folder
	}
	p, err := d.target(to, name)
	if err != nil {
		return Sheet{}, err
	}
	if err = d.move(f, p); err != nil {
		return Sheet{}, err
	}
	return d.sheet(d.files[id])
}

func (s *Store) RenameSheet(id, title string) (Sheet, error) {
	title = strings.TrimSpace(title)
	if title == "" || utf8.RuneCountInString(title) > maxSheetTitle || !utf8.ValidString(title) {
		return Sheet{}, errors.New("give the calculation a name of up to 200 characters")
	}
	return s.changeSheet(id, &title, nil)
}

func (s *Store) MoveSheet(id, folder string) (Sheet, error) { return s.changeSheet(id, nil, &folder) }

// CalculationFromText makes a separate calculation alongside plain text
// without treating every text document as a calculation.
func (s *Store) CalculationFromText(id string) (Sheet, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Sheet{}, err
	}
	defer d.Close()
	f := d.files[id]
	if f.Kind != "file" || !strings.EqualFold(filepath.Ext(f.Path), ".txt") {
		return Sheet{}, errors.New("choose a plain text file")
	}
	data, err := d.read(f, maxSheetText)
	if err != nil || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return Sheet{}, errors.New("choose UTF-8 text up to 200,000 bytes")
	}
	title := strings.TrimSuffix(filepath.Base(f.Path), filepath.Ext(f.Path))
	return s.saveSheetLocked(d, Sheet{
		Title: cut(title, maxSheetTitle), Folder: f.Folder,
		Text: strings.TrimPrefix(string(data), "\ufeff"),
	})
}

func (s *Store) CopySheet(id string) (Sheet, error) {
	list, _, err := s.Calculations()
	if err != nil {
		return Sheet{}, err
	}
	for _, sh := range list {
		if sh.ID == id {
			return s.SaveSheet(Sheet{Title: cut(sh.Title, 190) + " copy", Text: sh.Text, Folder: sh.Folder})
		}
	}
	return Sheet{}, errors.New("calculation not found")
}

func (s *Store) SheetFolders() []Folder { return s.Folders() }

func (s *Store) SaveSheetFolder(f Folder) (Folder, error) { return s.SaveFolder(f) }

func (s *Store) RemoveSheetFolder(id string) error { return s.RemoveFolder(id) }
