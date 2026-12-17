package userdata

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

// Legacy collection, read only during migration.
type legacyManuals struct {
	Version int64         `json:"version"`
	Folders []Folder      `json:"folders"`
	Records []Record      `json:"records"`
	Print   PrintSettings `json:"print"`
}

type PrintSettings struct {
	Font      string `json:"font"`
	Size      int    `json:"size"`
	Margin    int    `json:"margin"`
	Paper     string `json:"paper"`
	Landscape bool   `json:"landscape"`
	Ink       bool   `json:"ink"`
}

type Record struct {
	Revision string        `json:"revision,omitempty"`
	Print    PrintSettings `json:"print"`
	ID       string        `json:"id"`
	Kind     string        `json:"kind"`
	Name     string        `json:"name"`
	Folder   string        `json:"folder"`
	Model    string        `json:"model"`
	Spares   string        `json:"spares"`
	Blocks   []Block       `json:"blocks"`
}

type Block struct {
	Path    string     `json:"path,omitempty"`
	Kind    string     `json:"kind"`
	Text    string     `json:"text,omitempty"`
	Title   string     `json:"title,omitempty"`
	Link    string     `json:"link,omitempty"`
	Section string     `json:"section,omitempty"`
	License string     `json:"license,omitempty"`
	Asset   string     `json:"asset,omitempty"`
	Page    int        `json:"page,omitempty"`
	Pages   int        `json:"pages,omitempty"`
	Cells   [][]string `json:"cells,omitempty"`
	Range   string     `json:"range,omitempty"`
}

func validateRecord(r Record) error {
	switch r.Kind {
	case "document", "note", "equipment", "pdf":
	default:
		return errors.New("invalid record type")
	}
	for _, b := range r.Blocks {
		switch b.Kind {
		case "text", "excerpt", "break":
		case "grid":
			if len(b.Cells) == 0 || len(b.Cells) > 200 || len(b.Cells[0]) == 0 || len(b.Cells[0]) > 26 {
				return errors.New("invalid grid size")
			}
			for _, row := range b.Cells {
				if len(row) != len(b.Cells[0]) {
					return errors.New("uneven grid")
				}
			}
		case "pdf", "image", "attachment":
			if b.Asset == "" || b.Kind == "pdf" && (b.Page < 1 || b.Pages < b.Page) {
				return errors.New("invalid or missing attachment")
			}
		default:
			return errors.New("unknown document section")
		}
	}
	return nil
}

// Relative names let a copied project resolve its own files. IDs are a
// fallback for a file moved or renamed in this profile.
func (d *documents) resolve(from, path, id string) Document {
	if path != "" {
		if t := d.index.Tags[filepath.Join(filepath.Dir(from), path)]; t.ID != "" {
			return d.files[t.ID]
		}
	}
	return d.files[id]
}

func writingFile(f Document) bool {
	if f.Kind != "file" {
		return false
	}
	switch strings.ToLower(filepath.Ext(f.Path)) {
	case ".md", ".markdown", ".txt":
		return true
	}
	return false
}

func (s *Store) Record(id string) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Record{}, err
	}
	defer d.Close()
	f := d.files[id]
	data, err := d.read(f, 16<<20)
	if err != nil {
		return Record{}, err
	}
	var r Record
	switch {
	case writingFile(f):
		if !utf8.Valid(data) || bytes.Contains(data, []byte{0}) {
			return r, errors.New("choose a UTF-8 text file")
		}
		r.Kind = "note"
		r.Blocks = []Block{{Kind: "text", Text: string(data)}}
		r.Print = d.index.Print
	case f.Kind == layoutExt || f.Kind == equipmentExt:
		if json.Unmarshal(data, &r) != nil || r.Blocks == nil {
			return r, errors.New("cannot read this document")
		}
		for i, b := range r.Blocks {
			if b.Asset != "" || b.Path != "" {
				a := d.resolve(f.Path, b.Path, b.Asset)
				if a.ID == "" || a.Kind == "folder" {
					return r, errors.New("missing attachment: " + b.Path)
				}
				r.Blocks[i].Asset = a.ID
			}
		}
		if err := validateRecord(r); err != nil {
			return r, err
		}
	default:
		return r, errors.New("choose a document or Markdown note")
	}
	r.ID, r.Name, r.Folder, r.Revision = f.ID, d.title(f), f.Folder, revision(f.Path, data)
	return r, nil
}

func (s *Store) SaveRecord(r Record) (Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return r, err
	}
	defer d.Close()
	if r.ID != "" && r.Revision == "" {
		return r, errors.New("reopen the file before editing")
	}
	if r.ID != "" && r.Folder != d.files[r.ID].Folder {
		return r, errors.New("the document moved. Reopen it or save a copy")
	}
	if r.ID == "" {
		r.ID = s.newID("d")
	}
	return d.writeRecord(r)
}

func (d *documents) writeRecord(r Record) (Record, error) {
	if r.Blocks == nil || strings.TrimSpace(r.Name) == "" {
		return r, errors.New("give the document a name")
	}
	if err := validateRecord(r); err != nil {
		return r, err
	}
	old := d.files[r.ID]
	if old.ID == "" && r.Revision != "" {
		return r, errors.New("the file moved or was removed. Save a copy")
	}
	ext := layoutExt
	if r.Kind == "equipment" {
		ext = equipmentExt
	}
	plain := r.Kind == "note" && len(r.Blocks) == 1 && r.Blocks[0].Kind == "text" && r.Model == "" && r.Spares == ""
	if plain && old.Kind != layoutExt {
		ext = ".md"
		if writingFile(old) {
			ext = filepath.Ext(old.Path)
		}
	}
	if old.ID != "" && old.Kind != ext && !(plain && writingFile(old)) {
		return r, errors.New("save as a new document to change formats")
	}
	name := r.Name
	if plain && strings.EqualFold(filepath.Ext(name), ext) {
		name = name[:len(name)-len(ext)]
	}
	path, err := d.unique(r.Folder, name, ext, old.Path)
	if err != nil {
		return r, err
	}
	if old.ID != "" && r.Name == d.title(old) && r.Folder == old.Folder {
		path = old.Path
	}
	if plain && ext != layoutExt && documentKind(path, false) != "file" {
		return r, errors.New("choose a plain text filename")
	}
	var data []byte
	if plain && ext != layoutExt {
		data = []byte(r.Blocks[0].Text)
		d.index.Print = r.Print
	} else {
		stored := r
		stored.ID, stored.Folder, stored.Revision = "", "", ""
		stored.Blocks = append([]Block{}, r.Blocks...)
		for i, b := range r.Blocks {
			if b.Asset == "" {
				continue
			}
			a := d.files[b.Asset]
			if a.ID == "" || a.Kind == "folder" {
				return r, errors.New("missing attachment")
			}
			stored.Blocks[i].Path, _ = filepath.Rel(filepath.Dir(path), a.Path)
		}
		data, err = json.MarshalIndent(stored, "", "  ")
		if err != nil {
			return r, err
		}
	}
	if len(data) > 16<<20 {
		return r, errors.New("document exceeds 16 MB")
	}
	tag := d.index.Tags[old.Path]
	tag.ID, tag.Title = r.ID, ""
	if err = d.put(path, tag, data, r.Revision); err != nil {
		return r, err
	}
	r.Name = d.title(d.files[r.ID])
	r.Revision = revision(path, data)
	return r, nil
}

// Import named originals from the old private asset store. Shared pages
// within a folder reuse the same copy. Never modify the old collections.
func (d *documents) upgradeProjects() error {
	s := d.store
	var m legacyManuals
	if err := readCollection(filepath.Join(s.dir, "manuals.json"), &m); err != nil {
		return err
	}
	d.index.Print = m.Print
	if err := d.importFolders(m.Folders); err != nil {
		return err
	}
	for _, r := range m.Records {
		if r.ID == "" || d.files[r.ID].ID != "" {
			continue
		}
		if r.Kind == "manual" {
			r.Kind = "document"
		}
		r.Print = m.Print
		simplePDF := r.Kind == "pdf" && len(r.Blocks) == 1 && r.Blocks[0].Kind == "attachment" && r.Blocks[0].Text == "" && strings.HasSuffix(r.Blocks[0].Asset, ".pdf")
		for i, b := range r.Blocks {
			if b.Asset == "" {
				continue
			}
			if !legacyAsset.MatchString(b.Asset) {
				return errors.New("invalid legacy attachment")
			}
			id := "asset-" + r.Folder + "-" + b.Asset
			if simplePDF {
				id = r.ID
			}
			if d.files[id].ID == "" {
				data, err := os.ReadFile(filepath.Join(s.dir, "assets", b.Asset))
				if err != nil {
					return err
				}
				name := b.Title
				if name == "" || simplePDF {
					name = r.Name
				}
				ext := filepath.Ext(b.Asset)
				if ext == ".bin" {
					ext = filepath.Ext(name)
				}
				if strings.EqualFold(filepath.Ext(name), ext) {
					name = strings.TrimSuffix(name, filepath.Ext(name))
				}
				path, err := d.unique(r.Folder, name, ext, "")
				if err != nil {
					return err
				}
				if err = d.put(path, fileTag{ID: id}, data, ""); err != nil {
					return err
				}
			}
			r.Blocks[i].Asset = id
		}
		if !simplePDF {
			if _, err := d.writeRecord(r); err != nil {
				return err
			}
		}
	}
	var folders folderSet
	if err := readCollection(filepath.Join(s.conversationDir(), "folders.json"), &folders); err != nil {
		return err
	}
	if err := d.importFolders(folders); err != nil {
		return err
	}
	entries, err := os.ReadDir(s.conversationDir())
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(strings.TrimSuffix(e.Name(), ".bak"), ".json")
		if !ok || !conversationID.MatchString(id) || id == "folders" || !e.Type().IsRegular() || d.files[id].ID != "" {
			continue
		}
		var c Conversation
		if err := readCollection(filepath.Join(s.conversationDir(), id+".json"), &c); err != nil {
			return err
		}
		if c.ID != id {
			continue
		}
		if d.files[c.Folder].Kind != "folder" {
			c.Folder = ""
		}
		if _, err := d.writeConversation(c); err != nil {
			return err
		}
	}
	var views MapViews
	if err := readCollection(filepath.Join(s.mapDir(), "views.json"), &views); err != nil {
		return err
	}
	for _, v := range views.Views {
		if d.files[v.ID].ID != "" {
			continue
		}
		if err := d.writeView(v, ""); err != nil {
			return err
		}
	}
	d.index.ActiveView = views.Active
	d.index.Portable = true
	return d.persist()
}

var legacyAsset = regexp.MustCompile(`^[a-f0-9]{64}\.(pdf|jpg|png|bin)$`)
