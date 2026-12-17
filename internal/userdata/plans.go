package userdata

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
)

type Plan struct {
	ID       string          `json:"id,omitempty"`
	Name     string          `json:"name"`
	Path     string          `json:"path,omitempty"`
	Folder   string          `json:"folder,omitempty"`
	Revision string          `json:"revision,omitempty"`
	Data     json.RawMessage `json:"data"`
	Import   bool            `json:"import,omitempty"`
}

func (s *Store) Plan(id string) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Plan{}, err
	}
	defer d.Close()
	f := d.files[id]
	if f.Kind != CoverageExt && f.Kind != PlantingExt {
		return Plan{}, errors.New("choose a plan")
	}
	b, err := d.read(f, 8<<20)
	if err != nil || !json.Valid(b) {
		return Plan{}, errors.New("cannot read this plan")
	}
	return Plan{ID: id, Name: filepath.Base(f.Path), Path: f.Path, Folder: f.Folder, Revision: revision(f.Path, b), Data: b}, nil
}

func (s *Store) SavePlan(plan Plan) (Plan, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return plan, err
	}
	defer d.Close()
	kind := documentKind(plan.Name, false)
	var obj map[string]json.RawMessage
	if kind != CoverageExt && kind != PlantingExt || json.Unmarshal(plan.Data, &obj) != nil || obj == nil {
		return plan, errors.New("choose a valid plan")
	}
	b, err := json.MarshalIndent(plan.Data, "", "  ")
	if err != nil || len(b) > 8<<20 {
		return plan, errors.New("plan exceeds 8 MB")
	}
	var path, key string
	var tag fileTag
	if plan.ID != "" {
		f := d.files[plan.ID]
		if f.Kind != kind || plan.Revision == "" {
			return plan, errors.New("reopen this plan or save a new copy")
		}
		path = f.Path
		tag = d.index.Tags[path]
	} else {
		tag.ID = s.newID("d")
		if plan.Import {
			key = fmt.Sprintf("%x", sha256.Sum256(append([]byte(plan.Name+"\x00"), b...)))
			if d.index.PlanImports[key] {
				return plan, nil
			}
			path, err = d.unique("", strings.TrimSuffix(plan.Name, kind), kind, "")
		} else {
			path, err = d.target(plan.Folder, plan.Name)
		}
		if err != nil {
			return plan, err
		}
	}
	if err = d.put(path, tag, b, plan.Revision); err != nil {
		return plan, err
	}
	if key != "" {
		if d.index.PlanImports == nil {
			d.index.PlanImports = map[string]bool{}
		}
		d.index.PlanImports[key] = true
		err = d.persist()
	}
	plan.ID, plan.Revision = tag.ID, revision(path, b)
	plan.Path, plan.Name, plan.Folder = path, filepath.Base(path), d.files[tag.ID].Folder
	return plan, err
}

func (s *Store) AddAttachment(folder, name string, data []byte) (Document, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.documentsLocked()
	if err != nil {
		return Document{}, err
	}
	defer d.Close()
	ext := filepath.Ext(name)
	path, err := d.unique(folder, strings.TrimSuffix(name, ext), ext, "")
	if err != nil {
		return Document{}, err
	}
	tag := fileTag{ID: s.newID("d")}
	err = d.put(path, tag, data, "")
	return d.files[tag.ID], err
}
