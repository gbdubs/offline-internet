package userdata

import (
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
)

func (d *documents) views() MapViews {
	out := MapViews{Active: d.index.ActiveView, Revisions: map[string]string{}}
	for _, f := range d.files {
		if f.Kind != viewExt {
			continue
		}
		data, err := d.read(f, 2<<20)
		var v MapView
		if err != nil || json.Unmarshal(data, &v) != nil || len(v.Show) > maxViewLayers || len(v.Layers) > maxViewLayersB {
			continue
		}
		v.ID, v.Name = f.ID, d.title(f)
		show := []ViewLayer{}
		for _, l := range v.Show {
			ref := d.resolve(f.Path, l.Path, l.Map+l.Folder)
			if ref.isMap() {
				l.Map, l.Folder = ref.ID, ""
			} else if ref.Kind == "folder" {
				l.Folder, l.Map = ref.ID, ""
			} else {
				continue
			}
			l.normalize()
			show = append(show, l)
		}
		v.Show = show
		out.Views = append(out.Views, v)
		out.Revisions[f.ID] = revision(f.Path, data)
	}
	slices.SortFunc(out.Views, func(a, b MapView) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func (d *documents) writeView(v MapView, rev string) error {
	old := d.files[v.ID]
	if v.ID == "" || old.ID != "" && old.Kind != viewExt {
		return errors.New("invalid view id")
	}
	path, err := d.unique(old.Folder, v.Name, viewExt, old.Path)
	if err != nil {
		return err
	}
	if old.ID != "" && v.Name == d.title(old) {
		path = old.Path
	}
	v.Show = slices.Clone(v.Show)
	for i, l := range v.Show {
		if ref := d.files[l.Map+l.Folder]; ref.ID != "" {
			v.Show[i].Path, _ = filepath.Rel(filepath.Dir(path), ref.Path)
		}
	}
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if len(data) > 2<<20 {
		return errors.New("map view exceeds 2 MB")
	}
	if rev != "" && revision(path, data) == rev {
		return nil
	}
	tag := d.index.Tags[old.Path]
	tag.ID = v.ID
	return d.put(path, tag, data, rev)
}

func (s *Store) saveViewsLocked() (err error) {
	defer func() {
		if err != nil {
			s.mapsLoaded = false
		}
	}()
	d, err := s.documentsLocked()
	if err != nil {
		return err
	}
	defer d.Close()
	disk := d.views()
	if !maps.Equal(s.mapViews.Revisions, disk.Revisions) {
		return errors.New("map views changed on disk. Reopen Maps")
	}
	for i, v := range s.mapViews.Views {
		if f := d.files[v.ID]; f.ID != "" && disk.Revisions[v.ID] == "" {
			return errors.New("cannot replace an unreadable map view")
		}
		// Switching the active view should leave untouched files byte-for-byte intact.
		if j := slices.IndexFunc(disk.Views, func(old MapView) bool { return old.ID == v.ID }); j >= 0 {
			old := disk.Views[j]
			if old.Name == v.Name && slices.Equal(old.Show, v.Show) && string(old.Layers) == string(v.Layers) {
				delete(disk.Revisions, v.ID)
				continue
			}
		}
		if err := d.writeView(v, disk.Revisions[v.ID]); err != nil {
			return err
		}
		s.mapViews.Views[i].Name = d.title(d.files[v.ID])
		delete(disk.Revisions, v.ID)
	}
	for id, rev := range disk.Revisions {
		if err := d.check(d.files[id], rev); err != nil {
			return err
		}
		if err := d.remove(id, viewExt); err != nil {
			return err
		}
	}
	s.mapViews.Revisions = d.views().Revisions
	d.index.ActiveView = s.mapViews.Active
	return d.persist()
}
