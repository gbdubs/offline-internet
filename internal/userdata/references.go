package userdata

import (
	"bytes"
	"encoding/json"
	"path/filepath"
)

// Rebase relative references when the containing file is moved or copied
// in Documents. Keep unknown fields from other tools and leave unrelated
// files, including malformed JSON, byte-for-byte intact.
func (d *documents) rebase(f Document, to string, data []byte) []byte {
	if filepath.Dir(f.Path) == filepath.Dir(to) {
		return data
	}
	if f.Kind != viewExt && f.Kind != layoutExt && f.Kind != equipmentExt && f.Kind != chatExt {
		return data
	}
	var obj map[string]any
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	if !json.Valid(data) || dec.Decode(&obj) != nil {
		return data
	}
	changed := false
	adjust := func(row map[string]any, key, id string) {
		path, _ := row[key].(string)
		ref := d.resolve(f.Path, path, id)
		if ref.ID == "" {
			return
		}
		rel, err := filepath.Rel(filepath.Dir(to), ref.Path)
		if err == nil && rel != path {
			row[key] = rel
			changed = true
		}
	}
	switch f.Kind {
	case chatExt:
		refs, _ := obj["references"].(map[string]any)
		for id := range refs {
			adjust(refs, id, id)
		}
	default:
		key := "blocks"
		if f.Kind == viewExt {
			key = "show"
		}
		rows, _ := obj[key].([]any)
		for _, v := range rows {
			row, _ := v.(map[string]any)
			for _, field := range []string{"asset", "folder", "map"} {
				if id, _ := row[field].(string); id != "" {
					adjust(row, "path", id)
					break
				}
			}
		}
	}
	if changed {
		if b, err := json.MarshalIndent(obj, "", "  "); err == nil {
			return b
		}
	}
	return data
}

func (s *Store) CopyDocument(id, folder, name string) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Document{}, err
	}
	defer d.Close()
	f := d.files[id]
	path, err := d.target(folder, name)
	if err != nil {
		return Document{}, err
	}
	data, err := d.read(f, 128<<20)
	if err != nil {
		return Document{}, err
	}
	tag := fileTag{ID: s.newID("d")}
	err = d.put(path, tag, d.rebase(f, path, data), "")
	s.mapsLoaded = false
	return d.files[tag.ID], err
}
