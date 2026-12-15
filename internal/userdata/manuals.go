package userdata

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/gbdubs/offline-internet/internal/library"
)

// One atomic index per person keeps moves, references and print settings
// together. Large immutable originals live beside it, outside the web root.
type Manuals struct {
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
	ID     string  `json:"id"`
	Kind   string  `json:"kind"`
	Name   string  `json:"name"`
	Folder string  `json:"folder"`
	Model  string  `json:"model"`
	Spares string  `json:"spares"`
	Blocks []Block `json:"blocks"`
}

type Block struct {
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

func (s *Store) Manuals() (Manuals, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.readManuals()
}

func (s *Store) readManuals() (Manuals, error) {
	path := filepath.Join(s.dir, "manuals.json")
	for _, name := range []string{path, path + ".bak"} {
		b, err := os.ReadFile(name)
		if os.IsNotExist(err) && name == path {
			return Manuals{Folders: []Folder{}, Records: []Record{}}, nil
		}
		var m Manuals
		if err == nil && json.Unmarshal(b, &m) == nil && m.Version > 0 {
			return m, nil
		}
	}
	return Manuals{}, errors.New("cannot read the manuals or their backup")
}

func (s *Store) SaveManuals(m Manuals) (int64, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	cur, err := s.readManuals()
	if err != nil {
		return 0, err
	}
	if m.Version != cur.Version {
		return 0, errors.New("manuals changed in another window")
	}
	if m.Records == nil || m.Folders == nil {
		return 0, errors.New("incomplete manuals index")
	}
	ids := map[string]bool{"": true}
	parents := map[string]string{}
	for _, f := range m.Folders {
		if ids[f.ID] || strings.TrimSpace(f.Name) == "" {
			return 0, errors.New("invalid folder")
		}
		ids[f.ID] = true
		parents[f.ID] = f.Parent
	}
	validFolder := func(id string) bool {
		for depth := 0; id != ""; depth++ {
			p, ok := parents[id]
			if !ok || depth >= 64 {
				return false
			}
			id = p
		}
		return true
	}
	for id := range parents {
		if !validFolder(id) {
			return 0, errors.New("invalid or circular folder path")
		}
	}
	for _, r := range m.Records {
		switch r.Kind {
		case "manual", "note", "equipment", "pdf":
		default:
			return 0, errors.New("invalid record type")
		}
		if ids[r.ID] || strings.TrimSpace(r.Name) == "" || !validFolder(r.Folder) || r.Blocks == nil {
			return 0, errors.New("invalid record")
		}
		ids[r.ID] = true
		for _, b := range r.Blocks {
			switch b.Kind {
			case "text", "excerpt", "break":
			case "grid":
				if len(b.Cells) == 0 || len(b.Cells) > 200 || len(b.Cells[0]) == 0 || len(b.Cells[0]) > 26 {
					return 0, errors.New("invalid grid size")
				}
				for _, row := range b.Cells {
					if len(row) != len(b.Cells[0]) {
						return 0, errors.New("uneven grid")
					}
				}
			case "pdf", "image", "attachment":
				path := s.AssetPath(b.Asset)
				if path == "" || b.Kind == "pdf" && (!strings.HasSuffix(path, ".pdf") || b.Page < 1 || b.Page > b.Pages) || b.Kind == "image" && !(strings.HasSuffix(path, ".jpg") || strings.HasSuffix(path, ".png")) {
					return 0, errors.New("invalid attachment")
				}
				if _, err := os.Stat(path); err != nil {
					return 0, errors.New("missing attachment")
				}
			default:
				return 0, errors.New("unknown manual section")
			}
		}
	}
	m.Version++
	return m.Version, writeJSON(filepath.Join(s.dir, "manuals.json"), m)
}

var assetName = regexp.MustCompile(`^[a-f0-9]{64}\.(pdf|jpg|png|bin)$`)

func (s *Store) AssetPath(name string) string {
	if !assetName.MatchString(name) {
		return ""
	}
	return filepath.Join(s.dir, "assets", name)
}

func (s *Store) SaveAsset(data []byte) (string, error) {
	if len(data) == 0 {
		return "", errors.New("empty attachment")
	}
	ext := map[string]string{"application/pdf": "pdf", "image/png": "png", "image/jpeg": "jpg"}[http.DetectContentType(data)]
	if ext == "" {
		ext = "bin"
	}
	name := fmt.Sprintf("%x.%s", sha256.Sum256(data), ext)
	s.mu.Lock()
	defer s.mu.Unlock()
	path := s.AssetPath(name)
	if _, err := os.Stat(path); err == nil {
		return name, nil
	}
	return name, library.WriteFileAtomic(path, data)
}
