package catalog

import "encoding/json"

import _ "embed"

//go:embed guides.json
var embeddedGuides []byte

//go:embed crops.json
var embeddedCrops []byte

//go:embed synonyms.json
var embeddedSynonyms []byte

// SynonymData returns the curated groups of equivalent search terms.
func SynonymData() []byte { return embeddedSynonyms }

// CropData returns the planting data used by the seasonal planner.
func CropData() []byte { return embeddedCrops }

// Guide is a learning path: a sequence of stages that teaches a subject using
// whatever part of the library is installed.
type Guide struct {
	ID         string   `json:"id"`
	Icon       string   `json:"icon"`
	Title      string   `json:"title"`
	Summary    string   `json:"summary"`
	Time       string   `json:"time"`
	Planner    bool     `json:"planner,omitempty"`    // show the seasonal planner
	Scratchpad bool     `json:"scratchpad,omitempty"` // show a code playground
	Safety     []string `json:"safety"`
	Stages     []Stage  `json:"stages"`
}

type Stage struct {
	Title string          `json:"title"`
	Goal  string          `json:"goal"`
	Learn []string        `json:"learn"`
	Read  []GuideResource `json:"read"`
	Do    []string        `json:"do"`
	Ready string          `json:"ready"`
}

// GuideResource points at a built-in screen or library content: any one of Items satisfies it.
type GuideResource struct {
	Title string   `json:"title"`
	Why   string   `json:"why"`
	Items []string `json:"items,omitempty"`
	Link  string   `json:"link,omitempty"` // a built-in Ark screen
	Q     string   `json:"q,omitempty"`    // search within the item
	Doc   string   `json:"doc,omitempty"`  // a document's title
	// Book opens one archive of a multi-archive item, by its Kiwix name.
	Book string `json:"book,omitempty"`
}

// LoadGuides returns the built-in learning paths.
func LoadGuides() ([]Guide, error) {
	var f struct {
		Guides []Guide `json:"guides"`
	}
	err := json.Unmarshal(embeddedGuides, &f)
	return f.Guides, err
}
