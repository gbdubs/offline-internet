package userdata

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/gbdubs/offline-internet/internal/doctext"
)

type TableFile struct {
	ID       string          `json:"id"`
	Revision string          `json:"revision"`
	Name     string          `json:"name"`
	Folder   string          `json:"folder"`
	Tables   []doctext.Table `json:"tables"`
}

// Open or update one existing file. Always choose the codec from its path
// on disk, and base workbook edits on the same bytes the user opened.
func (s *Store) TableFile(id, rev string, edits []doctext.Table) (TableFile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return TableFile{}, err
	}
	defer d.Close()
	f := d.files[id]
	if f.Kind != "file" || f.Size > 16<<20 {
		return TableFile{}, errors.New("choose a spreadsheet up to 16 MB")
	}
	ext := strings.ToLower(filepath.Ext(f.Path))
	data, err := d.read(f, 16<<20)
	if err != nil {
		return TableFile{}, err
	}
	t := TableFile{ID: id, Revision: revision(f.Path, data), Name: filepath.Base(f.Path), Folder: f.Folder}
	if edits == nil {
		t.Tables, err = doctext.ReadTables(ext, data)
		return t, err
	}
	if t.Revision != rev {
		return t, errors.New("file changed on disk. Save a copy or reopen it")
	}
	data, err = doctext.WriteTables(ext, data, edits)
	if err != nil {
		return t, err
	}
	if len(data) > 16<<20 {
		return t, errors.New("spreadsheet exceeds 16 MB")
	}
	if err = d.put(f.Path, d.index.Tags[f.Path], data, rev); err != nil {
		return t, err
	}
	t.Revision = revision(f.Path, data)
	return t, nil
}
