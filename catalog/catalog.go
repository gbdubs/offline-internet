// Package catalog defines the curated list of offline sources ("items"),
// the presets that bundle them into drive-sized builds, and an embedded
// snapshot of the Kiwix library used for offline size planning.
package catalog

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
)

//go:embed catalog.json
var embeddedCatalog []byte

//go:embed kiwix-snapshot.json
var embeddedSnapshot []byte

// Item kinds.
const (
	KindZIM     = "zim"     // Kiwix ZIM archive (served by kiwix-serve, full-text searchable)
	KindModel   = "model"   // GGUF language model (+ optional vision projector), or a speech model (Item.Speech)
	KindTool    = "tool"    // helper binaries (kiwix-serve, llama-server)
	KindFile    = "file"    // standalone document (PDF, EPUB...)
	KindWeb     = "web"     // offline HTML collection, opened at index.html
	KindParts   = "parts"   // data for the Parts & materials reference
	KindPlaces  = "places"  // named points shown on maps, distilled from public data
	KindTerrain = "terrain" // ground elevation for maps: contours, shaded relief, profiles
)

type Catalog struct {
	Version    int         `json:"version"`
	Categories []*Category `json:"categories"`
	Items      []*Item     `json:"items"`
	Presets    []*Preset   `json:"presets"`

	byID map[string]*Item
}

type Category struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Icon        string `json:"icon"`
	Description string `json:"description"`
}

type Item struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Category    string   `json:"category"`
	Description string   `json:"description"`
	Kind        string   `json:"kind"`
	Sources     []Source `json:"sources"`
	License     string   `json:"license,omitempty"`
	// NoRedistribute marks content whose license does not allow handing
	// copies to other people. Clone warns before copying these.
	NoRedistribute bool `json:"noRedistribute,omitempty"`
	// Group makes items mutually exclusive (e.g. different Wikipedia flavours).
	Group string `json:"group,omitempty"`
	// MajorOf identifies the street map download used for a separate overview.
	MajorOf string `json:"majorOf,omitempty"`
	// Editions share one size picker in Get Content. The item with ID == Group
	// supplies the collection title and completes the grid.
	EditionTitle string `json:"editionTitle,omitempty"`
	Edition      string `json:"edition,omitempty"`
	BookCount    int    `json:"bookCount,omitempty"`
	// Covers lists items whose content is fully included in this one.
	Covers []string `json:"covers,omitempty"`
	// Required items (helper binaries) are always installed and never shown as options.
	Required bool       `json:"required,omitempty"`
	Tags     []string   `json:"tags,omitempty"`
	Model    *ModelInfo `json:"model,omitempty"`
	// Speech marks a model that reads text aloud or turns speech into text.
	Speech *SpeechInfo `json:"speech,omitempty"`

	// Size is the estimated total download size in bytes (computed).
	Size int64 `json:"size"`
	// Updated is the content date when known (computed, YYYY-MM).
	Updated string `json:"updated,omitempty"`
}

// Source is one downloadable file belonging to an item. Exactly one of
// Kiwix, URL, GitHub or DirList is set.
type Source struct {
	Kiwix   string `json:"kiwix,omitempty"`   // Kiwix book name, e.g. wikipedia_en_all
	Flavour string `json:"flavour,omitempty"` // nopic, maxi, mini, or "" for default

	URL string `json:"url,omitempty"` // direct URL

	// Bundled is a file shipped inside Ark.app, under Contents/Resources.
	Bundled string `json:"bundled,omitempty"`

	// Terrain names an area whose elevation is downloaded, tile by tile, and
	// built into one file when the source is added (internal/terrain).
	Terrain string `json:"terrain,omitempty"`

	// Shelf names a set of Project Gutenberg books from LoadShelves that are
	// downloaded one by one and built into one archive (internal/shelf).
	Shelf string `json:"shelf,omitempty"`

	// Moby is the Moby Thesaurus, downloaded from Project Gutenberg and built
	// into one archive of word pages (internal/moby).
	Moby bool `json:"moby,omitempty"`

	GitHub  string `json:"github,omitempty"`  // owner/repo whose latest release holds the asset
	DirList string `json:"dirlist,omitempty"` // HTTP directory listing to search
	Asset   string `json:"asset,omitempty"`   // regexp for asset/file name (GitHub, DirList)

	Platform string `json:"platform,omitempty"` // darwin-arm64, darwin-amd64 (tools only)
	Name     string `json:"name,omitempty"`     // destination file name
	Role     string `json:"role,omitempty"`     // model: "weights" or "mmproj"; passage models: "embed" or "rerank"
	Size     int64  `json:"size,omitempty"`     // expected size (estimate unless SHA256 set)
	SHA256   string `json:"sha256,omitempty"`

	// Unpack names an archive format ("tar.bz2", "tar.gz") whose contents are
	// extracted into the item's folder, without the archive's top folder.
	// Paths in Skip (relative to that folder; a trailing "/" means a folder)
	// are left out.
	Unpack string   `json:"unpack,omitempty"`
	Skip   []string `json:"skip,omitempty"`
}

// IsLegacyInstaller identifies installers left in old catalogs and drive inventories.
func (i *Item) IsLegacyInstaller() bool {
	return i != nil && i.Kind == "app"
}

// IsAssistant reports whether the item is a language model people talk to,
// as opposed to a helper model or a speech model.
func (i *Item) IsAssistant() bool {
	return i != nil && i.Kind == KindModel && i.Model != nil && i.Model.Role == ""
}

// IsHelperModel reports whether the item is a model that works for the
// assistant and is never chosen by people, such as the passage models.
func (i *Item) IsHelperModel() bool {
	return i != nil && i.Kind == KindModel && i.Model != nil && i.Model.Role != ""
}

type ModelInfo struct {
	// Role is empty for an assistant, a model people talk to. "passages"
	// marks the small helper models that find passages for it to read.
	Role     string `json:"role,omitempty"`
	MinRAMGB int    `json:"minRamGB"`
	Context  int    `json:"context"`
	Vision   bool   `json:"vision"`
	Params   string `json:"params"`
	Notes    string `json:"notes,omitempty"`
}

// SpeechInfo describes a speech model, run by sherpa-onnx (internal/speech).
type SpeechInfo struct {
	// Task is "tts" (reads text aloud) or "stt" (dictation).
	Task string `json:"task"`
	// Engine is the model family, which decides how it is run: kokoro or
	// kitten (tts), whisper or nemo_transducer (stt).
	Engine string `json:"engine"`
	// Languages it understands or speaks, as BCP 47 tags.
	Languages []string `json:"languages,omitempty"`
	// Voices are the speakers a tts model offers.
	Voices []Voice `json:"voices,omitempty"`
}

// Voice is one speaker of a tts model.
type Voice struct {
	SID  int    `json:"sid"`
	Name string `json:"name"`
	Lang string `json:"lang"` // BCP 47, e.g. en-US
}

type Preset struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Description string   `json:"description"`
	Budget      int64    `json:"budget"`
	Items       []string `json:"items"`
}

// KiwixEntry is one book in the Kiwix library snapshot.
type KiwixEntry struct {
	Name     string `json:"n"`
	Flavour  string `json:"f,omitempty"`
	Title    string `json:"t"`
	Summary  string `json:"s,omitempty"`
	Lang     string `json:"l,omitempty"`
	Category string `json:"c,omitempty"`
	Tags     string `json:"g,omitempty"`
	Size     int64  `json:"z"`
	URL      string `json:"u"`
	Date     string `json:"d,omitempty"`
	Articles int64  `json:"a,omitempty"`
}

func (e *KiwixEntry) Key() string { return KiwixKey(e.Name, e.Flavour) }

var kiwixVersionRE = regexp.MustCompile(`_(\d{4}-\d{2}[a-z]?)\.zim$`)

// Version is the archive's release, e.g. "2026-11a", taken from its file name.
func (e *KiwixEntry) Version() string {
	if m := kiwixVersionRE.FindStringSubmatch(e.FileName()); m != nil {
		return m[1]
	}
	return e.Date
}

// IsNewer reports whether available should replace installed. Dated releases
// compare by date. Pinned files ("sha-…") have no order, so any difference
// means the catalog moved on.
func IsNewer(available, installed string) bool {
	if available == "" || installed == "" {
		return false
	}
	if strings.HasPrefix(available, "sha-") || strings.HasPrefix(installed, "sha-") {
		return available != installed
	}
	return available > installed
}

// DatedNewer is IsNewer for two releases that can actually be ordered.
func DatedNewer(a, b string) bool {
	return a != "" && b != "" && !strings.HasPrefix(a, "sha-") && !strings.HasPrefix(b, "sha-") && a > b
}

func KiwixKey(name, flavour string) string { return name + "|" + flavour }

// FileName is the archive file name, e.g. wikipedia_en_all_nopic_2026-06.zim.
func (e *KiwixEntry) FileName() string {
	i := strings.LastIndex(e.URL, "/")
	return e.URL[i+1:]
}

type Snapshot struct {
	Generated string        `json:"generated"`
	Entries   []*KiwixEntry `json:"entries"`
	byKey     map[string]*KiwixEntry
}

func (s *Snapshot) index() {
	s.byKey = make(map[string]*KiwixEntry, len(s.Entries))
	for _, e := range s.Entries {
		if old, ok := s.byKey[e.Key()]; !ok || e.Date > old.Date {
			s.byKey[e.Key()] = e
		}
	}
}

func (s *Snapshot) Lookup(name, flavour string) *KiwixEntry {
	if s == nil {
		return nil
	}
	return s.byKey[KiwixKey(name, flavour)]
}

// LoadSnapshot parses a snapshot. If data is nil the embedded snapshot is used.
func LoadSnapshot(data []byte) (*Snapshot, error) {
	if data == nil {
		data = embeddedSnapshot
	}
	s := &Snapshot{}
	if err := json.Unmarshal(data, s); err != nil {
		return nil, fmt.Errorf("parse kiwix snapshot: %w", err)
	}
	s.index()
	return s, nil
}

// Embedded returns the catalog built into this version of Ark.
func Embedded() []byte { return embeddedCatalog }

// Parse validates catalog JSON.
func Parse(b []byte) (*Catalog, error) {
	if !validCatalog(b) {
		return nil, fmt.Errorf("not a usable catalog")
	}
	c := &Catalog{}
	return c, json.Unmarshal(b, c)
}

// Load parses the catalog (embedded unless overridePath exists) and fills in
// sizes from the snapshot.
func Load(overridePath string, snap *Snapshot) (*Catalog, error) {
	data := embeddedCatalog
	if overridePath != "" {
		// A damaged or incompatible override must never stop Ark from starting.
		if b, err := os.ReadFile(overridePath); err == nil && validCatalog(b) {
			data = b
		}
	}
	c := &Catalog{}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("parse catalog: %w", err)
	}
	// An old drive can still supply its own catalog. Keep the rest of each preset.
	retired := map[string]bool{}
	c.Items = slices.DeleteFunc(c.Items, func(it *Item) bool {
		if !it.IsLegacyInstaller() {
			return false
		}
		retired[it.ID] = true
		return true
	})
	if err := c.addGutenbergEditions(); err != nil {
		return nil, err
	}
	c.byID = map[string]*Item{}
	for _, it := range c.Items {
		if _, dup := c.byID[it.ID]; dup {
			return nil, fmt.Errorf("duplicate catalog item %q", it.ID)
		}
		c.byID[it.ID] = it
		c.Resolve(it, snap)
	}
	// Keep major streets independent of the detailed map, even on drives
	// whose catalog predates the coverage picker.
	for _, it := range c.Items {
		if hasOverview(it) {
			id := it.ID
			major := *it
			major.ID, major.Group, major.MajorOf = "major-"+id, "major-streets", id
			major.Title = "Major streets · " + it.Title
			major.Description = "Highways, connecting roads and towns. Ark trims the full download."
			major.Tags, major.Covers = nil, nil
			c.AddItem(&major)
		}
	}
	for _, p := range c.Presets {
		p.Items = slices.DeleteFunc(p.Items, func(id string) bool { return retired[id] })
		for _, id := range p.Items {
			if c.byID[id] == nil {
				return nil, fmt.Errorf("preset %s references unknown item %q", p.ID, id)
			}
		}
	}
	return c, nil
}

func hasOverview(it *Item) bool {
	return it != nil && (it.ID == "maps-usa" || it.ID == "maps-north-america" || it.ID == "maps-world") &&
		it.Category == "maps" && it.Kind == KindZIM && len(it.Sources) == 1 &&
		strings.HasPrefix(it.Sources[0].Kiwix, "maps_")
}

func validCatalog(b []byte) bool {
	var c Catalog
	if json.Unmarshal(b, &c) != nil || c.Version != 1 || len(c.Items) == 0 {
		return false
	}
	ids := map[string]bool{}
	for _, it := range c.Items {
		ids[it.ID] = true
		if hasOverview(it) {
			ids["major-"+it.ID] = true
		}
	}
	for _, p := range c.Presets {
		for _, id := range p.Items {
			if !ids[id] {
				return false
			}
		}
	}
	return true
}

// Resolve fills in Size/Updated for an item from the snapshot.
func (c *Catalog) Resolve(it *Item, snap *Snapshot) {
	var total int64
	var updated string
	pins := sha256.New()
	pinned := len(it.Sources) > 0
	for _, s := range it.Sources {
		pinned = pinned && s.SHA256 != ""
		pins.Write([]byte(s.SHA256))
		if s.Kiwix != "" {
			if e := snap.Lookup(s.Kiwix, s.Flavour); e != nil {
				total += e.Size
				if v := e.Version(); v > updated {
					updated = v
				}
				continue
			}
		}
		if it.Kind == KindTool && s.Platform != "" && s.Platform != "darwin-arm64" {
			continue // count one platform; others are small
		}
		total += s.Size
	}
	if pinned {
		updated = "sha-" + hex.EncodeToString(pins.Sum(nil))[:12]
	}
	it.Size = total
	it.Updated = updated
}

func (c *Catalog) Item(id string) *Item { return c.byID[id] }

// AddItem registers an ad-hoc item (e.g. a Kiwix book picked from the full library).
func (c *Catalog) AddItem(it *Item) {
	if c.byID[it.ID] != nil {
		return
	}
	c.Items = append(c.Items, it)
	c.byID[it.ID] = it
}

func (c *Catalog) Preset(id string) *Preset {
	for _, p := range c.Presets {
		if p.ID == id {
			return p
		}
	}
	return nil
}

// PresetForRAM adapts Pocket to the destination Mac without changing the
// shared catalog. Keep a chosen 12B model when resuming a portable drive.
func (c *Catalog) PresetForRAM(p *Preset, ramGB int, chosen []string) *Preset {
	const medium, large = "llm-gemma-12b", "llm-large"
	if p.ID != "pocket" || !slices.Contains(p.Items, medium) || slices.Contains(chosen, medium) {
		return p
	}
	model := c.Item(large)
	if !model.IsAssistant() || ramGB < model.Model.MinRAMGB {
		return p
	}
	// Keep Wikipedia, medical references, repair Q&A and the textbooks.
	// Drop supplemental collections only as needed for the larger weights.
	alt := *p
	alt.Items = slices.Clone(p.Items)
	alt.Items[slices.Index(alt.Items, medium)] = large
	budget := p.Budget
	for _, it := range c.RequiredItems() {
		budget -= it.Size
	}
	for _, id := range []string{"ifixit", "ready-gov", "lowtech-magazine", "appropedia"} {
		if c.PresetSize(alt.Items) <= budget {
			break
		}
		alt.Items = slices.DeleteFunc(alt.Items, func(item string) bool { return item == id })
	}
	if c.PresetSize(alt.Items) > budget {
		return p
	}
	return &alt
}

func (c *Catalog) RequiredItems() []*Item {
	var out []*Item
	for _, it := range c.Items {
		if it.Required {
			out = append(out, it)
		}
	}
	return out
}

// TotalSize sums item sizes for ids, ignoring unknown ids and items covered
// by another selected item.
func (c *Catalog) TotalSize(ids []string) int64 {
	sel := map[string]bool{}
	for _, id := range ids {
		sel[id] = true
	}
	covered := map[string]bool{}
	for id := range sel {
		if it := c.byID[id]; it != nil {
			for _, cv := range it.Covers {
				covered[cv] = true
			}
		}
	}
	var total int64
	for id := range sel {
		if it := c.byID[id]; it != nil && !covered[id] && !(it.MajorOf != "" && sel[it.MajorOf]) {
			total += it.Size
		}
	}
	return total
}

// PresetSize estimates the space retained after trimming overview maps.
// Match retainedBytes in web/geography.js. TotalSize counts source downloads.
func (c *Catalog) PresetSize(ids []string) int64 {
	total := c.TotalSize(ids)
	for _, it := range c.Items {
		if it.MajorOf == "" || !slices.Contains(ids, it.ID) {
			continue
		}
		if !slices.Contains(ids, it.MajorOf) {
			total -= it.Size
		}
		total += min(it.Size, 80e6+(it.Size-80e6+5)/10)
	}
	return total
}

// AdHocKiwixItem builds an item for any book in the Kiwix library.
func AdHocKiwixItem(e *KiwixEntry) *Item {
	title := e.Title
	if e.Flavour != "" {
		title += " (" + e.Flavour + ")"
	}
	return &Item{
		ID:          "kiwix:" + e.Key(),
		Title:       title,
		Category:    "extra",
		Description: e.Summary,
		Kind:        KindZIM,
		Sources:     []Source{{Kiwix: e.Name, Flavour: e.Flavour}},
		License:     "See archive metadata",
		Size:        e.Size,
		Updated:     e.Version(),
	}
}

// SortedEntries returns snapshot entries for a language, newest first per key.
func (s *Snapshot) SortedEntries() []*KiwixEntry {
	out := make([]*KiwixEntry, 0, len(s.byKey))
	for _, e := range s.byKey {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Title < out[j].Title })
	return out
}
