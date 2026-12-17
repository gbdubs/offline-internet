package catalog

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"
	"sync"
)

//go:embed shelves.json
var embeddedShelves []byte

//go:embed gutenberg.json
var embeddedGutenberg []byte

//go:embed gutenberg-text.json.gz
var embeddedTexts []byte

// Shelf is a set of Project Gutenberg books that Ark downloads one
// by one and builds into a single archive (internal/shelf). A
// catalog source names one with "shelf".
type Shelf struct {
	Ranked      bool        `json:"-"` // generated selections use illustrated editions where they fit
	FullText    bool        `json:"-"` // include every listed book, without illustrations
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
	ID       int    `json:"id"` // the ebook number
	Title    string `json:"title"`
	Author   string `json:"author"`
	Year     int    `json:"year,omitempty"` // first published
	Section  string `json:"section"`
	TextOnly bool   `json:"textOnly,omitempty"`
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
	series, err := gutenberg()
	if err != nil {
		return nil, err
	}
	for group, g := range series {
		// All four text editions share the same ordering and section breaks
		// as the originals. Keep their illustration flags independent.
		plain := slices.Clone(g.Books)
		for i := range plain {
			plain[i].TextOnly = true
		}
		for n, level := range g.Levels {
			id := editionID(group, n)
			standard := &Shelf{
				Ranked: true, ID: id, Name: "ark_en_" + id,
				Title:       g.Title + " — " + editions[n],
				Description: "A selection of popular books from Project Gutenberg.",
				Intro:       "Popular English-language books from Project Gutenberg, with a mix of authors. Some editions omit illustrations to save space.",
				Sections:    editions[:n+1], Books: g.Books[:level.Count:level.Count],
			}
			out[id] = standard
			out[id+"-nopic"] = &Shelf{
				Ranked: true, FullText: true, ID: id + "-nopic", Name: standard.Name + "-nopic",
				Title: standard.Title + minusIllustrations, Description: standard.Description,
				Intro:    "Popular English-language books from Project Gutenberg, without illustrations.",
				Sections: standard.Sections, Books: plain[:level.Count:level.Count],
			}
		}
	}
	texts, err := textShelves()
	if err != nil {
		return nil, err
	}
	for id, shelf := range texts {
		out[id] = shelf
	}
	return out, nil
}

// scripts/refresh-gutenberg.py selects books from Gutenberg's RDF catalog.
// Each size is a prefix of the same list, including all the smaller sizes.
var editions = []string{"XSmall", "Small", "Medium", "Large"}

const minusIllustrations = " minus illustrations"
const textEdition = "Full" + minusIllustrations

type series struct {
	Title     string
	TextCount int
	TextSize  int64
	Levels    []struct {
		Count    int
		Size     int64
		TextSize int64
	}
	Books []ShelfBook
}

var gutenberg = sync.OnceValues(func() (map[string]series, error) {
	var all map[string]series
	if err := json.Unmarshal(embeddedGutenberg, &all); err != nil {
		return nil, err
	}
	for group, g := range all {
		if len(g.Levels) != len(editions) {
			return nil, fmt.Errorf("wrong number of editions for %s", group)
		}
		start := 0
		for i, l := range g.Levels {
			if l.Count <= start || l.Count > len(g.Books) {
				return nil, fmt.Errorf("invalid book count for %s", group)
			}
			for j := start; j < l.Count; j++ {
				g.Books[j].Section = editions[i]
			}
			start = l.Count
		}
	}
	return all, nil
})

// Only expand the complete, alphabetized book lists when building shelves.
// Browsing the catalog uses just the precomputed counts and download sizes.
var textShelves = sync.OnceValues(func() (map[string]*Shelf, error) {
	all, err := gutenberg()
	if err != nil {
		return nil, err
	}
	out := make(map[string]*Shelf)
	for group, g := range all {
		id := group + "-nopic"
		out[id] = &Shelf{
			FullText: true, ID: id, Name: "ark_en_" + id, Title: g.Title + " — " + textEdition,
			Description: "Project Gutenberg books without illustrations.",
			Intro:       "English-language public-domain books from Project Gutenberg, listed by title.",
			Books:       make([]ShelfBook, 0, g.TextCount),
		}
	}
	r, err := gzip.NewReader(bytes.NewReader(embeddedTexts))
	if err != nil {
		return nil, err
	}
	defer r.Close()
	dec := json.NewDecoder(r)
	for {
		var record struct {
			ShelfBook
			Groups []string
		}
		if err := dec.Decode(&record); err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
		b := record.ShelfBook
		b.TextOnly, b.Section = true, "Other"
		if len(b.Title) > 0 {
			if c := b.Title[0]; (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') {
				b.Section = strings.ToUpper(b.Title[:1])
			}
		}
		for _, group := range record.Groups {
			s := out[group+"-nopic"]
			if s == nil {
				return nil, fmt.Errorf("unknown Gutenberg group %q", group)
			}
			if !slices.Contains(s.Sections, b.Section) {
				s.Sections = append(s.Sections, b.Section)
			}
			s.Books = append(s.Books, b)
		}
	}
	for group, g := range all {
		if n := len(out[group+"-nopic"].Books); n == 0 || n != g.TextCount {
			return nil, fmt.Errorf("unexpected book count for %s: %d", group, n)
		}
	}
	return out, nil
})

func editionID(group string, n int) string {
	return group + "-" + strings.ToLower(editions[n])
}

// Keep the original IDs and sources for Full, including in existing plans,
// presets and downloaded catalogs. Each full English edition covers the
// corresponding subject editions. Text alone cannot replace illustrations.
func (c *Catalog) addGutenbergEditions() error {
	all, err := gutenberg()
	if err != nil {
		return err
	}
	var library, texts *Item
	var subjects, textSubjects []string
	for _, full := range c.Items {
		g, ok := all[full.ID]
		if !ok || len(full.Sources) != 1 || !strings.HasPrefix(full.Sources[0].Kiwix, "gutenberg_en_") {
			continue
		}
		full.Group, full.Edition = full.ID, "Full"
		if full.ID == "gutenberg-all" {
			library = full
		}
		add := func(id, label, desc string, count int, size int64, covers []string) *Item {
			it := &Item{
				ID: id, Title: g.Title + " — " + label, Category: full.Category, Kind: KindZIM,
				Group: full.ID, Edition: label, BookCount: count, License: full.License,
				Description: desc,
				Sources:     []Source{{Shelf: id, Name: "ark_en_" + id + ".zim", Size: size}},
				Covers:      slices.Clone(covers),
			}
			c.Items = append(c.Items, it)
			return it
		}
		var smaller, noPictures []string
		for n, l := range g.Levels {
			id := editionID(full.ID, n)
			books := g.Books[:l.Count]
			desc := previewBooks(books)
			// The standard edition includes the matching texts. The reverse
			// only holds for earlier selections that already had no pictures.
			plain := add(id+"-nopic", editions[n]+minusIllustrations, desc, l.Count, l.TextSize, noPictures)
			smaller = append(smaller, plain.ID)
			noPictures = append(noPictures, plain.ID)
			add(id, editions[n], desc, l.Count, l.Size, smaller)
			smaller = append(smaller, id)
			if !slices.ContainsFunc(books, func(b ShelfBook) bool { return !b.TextOnly }) {
				noPictures = append(noPictures, id)
			}
		}
		id := full.ID + "-nopic"
		text := add(id, textEdition, "Ark downloads every public-domain English HTML edition listed for this collection and leaves out the pictures.", g.TextCount, g.TextSize, noPictures)
		smaller = append(smaller, id)
		full.Covers = append(full.Covers, smaller...)
		if full == library {
			texts = text
			// These hand-picked shelves already consist entirely of texts.
			for _, shelf := range []string{"classic-poetry", "classic-novels", "word-books"} {
				if slices.Contains(full.Covers, shelf) {
					text.Covers = append(text.Covers, shelf)
				}
			}
		} else {
			subjects = append(subjects, smaller...)
			textSubjects = append(textSubjects, id)
			textSubjects = append(textSubjects, noPictures...)
		}
	}
	if library != nil {
		library.Covers = append(library.Covers, subjects...)
		texts.Covers = append(texts.Covers, textSubjects...)
	}
	return nil
}

// Show the first few titles so even a one-book selection is clear.
func previewBooks(books []ShelfBook) string {
	var titles []string
	for _, b := range books[:min(len(books), 3)] {
		title := []rune(b.Title)
		if len(title) > 60 {
			title = append(title[:59], '…')
		}
		titles = append(titles, string(title))
	}
	if len(books) > len(titles) {
		titles = append(titles, "and more")
	}
	return strings.Join(titles, " · ")
}
