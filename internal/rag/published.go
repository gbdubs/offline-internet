package rag

import (
	"encoding/json"
	"errors"
	"path"
	"sort"
)

// PublishedName is the file listing the passage indexes that can be
// downloaded ready-made. A signature is beside it, in PublishedName+".sig".
const PublishedName = "passages.json"

// Published lists ready-made passage indexes: one Parquet file for each
// version of each archive, all made with one embedding model.
type Published struct {
	Schema    int    `json:"schema"` // of this list
	Generated string `json:"generated"`
	// The model every index was made with. A question must be embedded by
	// exactly the same file, or its vector means something else.
	Model       string       `json:"model"`
	ModelSHA256 string       `json:"modelSha256"`
	Bits        int          `json:"bits"`
	Split       SplitOptions `json:"split"`
	Store       int          `json:"store"` // StoreSchema the indexes were built with
	Sidecars    []Sidecar    `json:"sidecars"`
}

// Sidecar is one archive's published index.
type Sidecar struct {
	Archive     string `json:"archive"` // the archive's file name
	ArchiveSize int64  `json:"archiveSize"`
	File        string `json:"file"` // path beside the list
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Passages    int    `json:"passages"`
	Reused      int    `json:"reused"` // passages unchanged since the version before
	Built       string `json:"built"`
}

// ParsePublished reads a list and checks it is one this Ark understands.
func ParsePublished(data []byte) (*Published, error) {
	var p Published
	if err := json.Unmarshal(data, &p); err != nil {
		return nil, err
	}
	if p.Schema != 1 {
		return nil, errors.New("the list of passage indexes is in a newer format")
	}
	for _, s := range p.Sidecars {
		if s.File == "" || path.IsAbs(s.File) || path.Clean(s.File) != s.File || s.File[0] == '.' || s.SHA256 == "" {
			return nil, errors.New("the list of passage indexes names a bad file")
		}
	}
	return &p, nil
}

// Find returns the index for exactly this archive, made as meta describes,
// or nil.
func (p *Published) Find(meta Meta) *Sidecar {
	if p == nil || p.Store != StoreSchema || p.Model != meta.Model || p.Bits != meta.Bits || p.Split != meta.Split {
		return nil
	}
	for i := range p.Sidecars {
		if s := &p.Sidecars[i]; s.Archive == meta.Archive && s.ArchiveSize == meta.ArchiveSize {
			return s
		}
	}
	return nil
}

// Stem is an archive file's name without its release date and extension,
// the same for every version of the archive.
func Stem(archive string) string {
	return stem(trimExt(archive))
}

func trimExt(name string) string {
	if ext := path.Ext(name); ext == ".zim" || ext == ".parquet" {
		return name[:len(name)-len(ext)]
	}
	return name
}

// Prune keeps, for each archive, its newest keep versions, and returns the
// files of those it dropped. Versions sort by name, which ends in the date.
func (p *Published) Prune(keep int) (dropped []string) {
	by := map[string][]Sidecar{}
	for _, s := range p.Sidecars {
		by[Stem(s.Archive)] = append(by[Stem(s.Archive)], s)
	}
	p.Sidecars = p.Sidecars[:0]
	for _, list := range by {
		sort.Slice(list, func(i, j int) bool { return list[i].Archive > list[j].Archive })
		for i, s := range list {
			if i < keep {
				p.Sidecars = append(p.Sidecars, s)
			} else {
				dropped = append(dropped, s.File)
			}
		}
	}
	sort.Slice(p.Sidecars, func(i, j int) bool { return p.Sidecars[i].Archive < p.Sidecars[j].Archive })
	sort.Strings(dropped)
	return dropped
}
