package catalog

import (
	_ "embed"
	"encoding/json"
)

//go:embed shelves.json
var embeddedShelves []byte

// Shelf is a hand-picked set of Project Gutenberg books that Ark downloads one
// by one and builds into a single text-only archive (internal/shelf). A
// catalog source names one with "shelf".
type Shelf struct {
	ID          string      `json:"id"`
	Name        string      `json:"name"` // the archive's name, such as "ark_en_classic-poetry"
	Title       string      `json:"title"`
	Description string      `json:"description"` // under 80 characters
	Intro       string      `json:"intro"`       // a paragraph at the top of the main page
	Sections    []string    `json:"sections"`    // in the order the main page lists them
	Books       []ShelfBook `json:"books"`
}

// ShelfBook is one Project Gutenberg ebook.
type ShelfBook struct {
	ID      int    `json:"id"` // the ebook number
	Title   string `json:"title"`
	Author  string `json:"author"`
	Year    int    `json:"year,omitempty"` // first published
	Section string `json:"section"`
}

// LoadShelves returns the built-in shelves by ID.
func LoadShelves() (map[string]*Shelf, error) {
	var f struct {
		Shelves []*Shelf `json:"shelves"`
	}
	if err := json.Unmarshal(embeddedShelves, &f); err != nil {
		return nil, err
	}
	out := map[string]*Shelf{}
	for _, s := range f.Shelves {
		out[s.ID] = s
	}
	return out, nil
}
