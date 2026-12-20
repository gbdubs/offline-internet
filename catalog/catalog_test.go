package catalog

import (
	"path"
	"slices"
	"strings"
	"testing"
)

func load(t *testing.T) (*Catalog, *Snapshot) {
	t.Helper()
	snap, err := LoadSnapshot(nil)
	if err != nil {
		t.Fatal(err)
	}
	cat, err := Load("", snap)
	if err != nil {
		t.Fatal(err)
	}
	return cat, snap
}

func TestKiwixSourcesExist(t *testing.T) {
	cat, snap := load(t)
	for _, it := range cat.Items {
		for _, s := range it.Sources {
			if s.Kiwix != "" && snap.Lookup(s.Kiwix, s.Flavour) == nil {
				t.Errorf("%s: %s (%q) not in Kiwix snapshot", it.ID, s.Kiwix, s.Flavour)
			}
		}
	}
}

func TestKiwixEditions(t *testing.T) {
	cat, snap := load(t)
	for group, want := range map[string]int{
		"wikipedia-maxi": 9, "wikivoyage-maxi": 4, "wikimed-maxi": 3,
		"wikisource-maxi": 2, "wikibooks-maxi": 2, "wikiversity-maxi": 2,
		"osm-wiki-maxi": 2, "energypedia": 2, "wiktionary": 2, "mdwiki-video": 2,
	} {
		full := cat.Item(group)
		if full == nil || full.EditionTitle == "" || full.Group != group {
			t.Fatalf("missing picker for %s", group)
		}
		labels := map[string]bool{}
		for _, it := range cat.Items {
			if it.Group != group {
				continue
			}
			if it.Category != full.Category || it.Edition == "" || labels[it.Edition] || len(it.Sources) != 1 {
				t.Fatalf("invalid edition %s in %s", it.ID, group)
			}
			labels[it.Edition] = true
			src := it.Sources[0]
			e := snap.Lookup(src.Kiwix, src.Flavour)
			if e == nil || e.Size != it.Size || strings.Contains(strings.ToLower(it.Edition), "images") != strings.Contains(e.Tags, "_pictures:yes") {
				t.Errorf("%s: size or image label disagrees with Kiwix", it.ID)
			}
			if it != full && !slices.Contains(full.Covers, it.ID) {
				t.Errorf("%s should include %s", group, it.ID)
			}
			for _, id := range it.Covers {
				other := cat.Item(id).Sources[0]
				if (other.Flavour == "maxi" && src.Flavour == "nopic") || (src.Flavour == "mini" && other.Flavour != "mini") {
					t.Errorf("%s cannot replace %s", it.ID, id)
				}
			}
		}
		if len(labels) != want {
			t.Errorf("%s has %d editions, want %d", group, len(labels), want)
		}
	}
}

func TestItemsWellFormed(t *testing.T) {
	cat, _ := load(t)
	shelves, err := LoadShelves()
	if err != nil {
		t.Fatal(err)
	}
	cats := map[string]bool{}
	for _, c := range cat.Categories {
		cats[c.ID] = true
	}
	for _, it := range cat.Items {
		if !cats[it.Category] {
			t.Errorf("%s: unknown category %q", it.ID, it.Category)
		}
		if len(it.Sources) == 0 {
			t.Errorf("%s: no sources", it.ID)
		}
		if it.Size <= 0 {
			t.Errorf("%s: unknown size", it.ID)
		}
		for _, s := range it.Sources {
			if (it.Kind == KindModel || it.Kind == KindFile || it.Kind == KindWeb || it.Kind == KindParts) && (s.SHA256 == "" || s.Size == 0 || s.Name == "") {
				t.Errorf("%s: %s sources need name, size and sha256", it.ID, it.Kind)
			}
			if it.Kind == KindWeb && (len(it.Sources) != 1 || s.Unpack != "tar.gz") {
				t.Errorf("%s: web collections need one tar.gz source", it.ID)
			}
			if ext := path.Ext(s.Name); it.Kind == KindPlaces && ((ext != ".places" && ext != ".lands") || s.Bundled != "places/"+it.ID+ext || s.Name != it.ID+ext || s.Size == 0) {
				t.Errorf("%s: places sets ship inside Ark as places/%s.places (or .lands), with a size", it.ID, it.ID)
			}
			if it.Kind == KindTerrain && (s.Terrain == "" || s.Name != it.ID+".dem" || s.Size == 0) {
				t.Errorf("%s: elevation sources name an area, a file %s.dem and its expected size", it.ID, it.ID)
			}
			if s.Moby && (it.Kind != KindZIM || s.Name != "ark_en_moby-thesaurus.zim" || s.Size == 0) {
				t.Errorf("%s: the Moby Thesaurus source is a file ark_en_moby-thesaurus.zim and its expected size", it.ID)
			}
			if s.Shelf != "" && (it.Kind != KindZIM || shelves[s.Shelf] == nil || s.Name != shelves[s.Shelf].Name+".zim" || s.Size == 0) {
				t.Errorf("%s: shelf sources name a shelf in shelves.json, a file <shelf name>.zim and its expected size", it.ID)
			}
		}
		for _, c := range it.Covers {
			if cat.Item(c) == nil {
				t.Errorf("%s covers unknown item %s", it.ID, c)
			}
		}
	}
}

func TestPresetsFitBudgets(t *testing.T) {
	cat, _ := load(t)
	var tools int64
	for _, it := range cat.RequiredItems() {
		tools += it.Size
	}
	for _, p := range cat.Presets {
		total := cat.PresetSize(p.Items) + tools
		if total > p.Budget {
			t.Errorf("preset %s is %.1f GB, over its %.1f GB budget", p.ID, float64(total)/1e9, float64(p.Budget)/1e9)
		}
		groups := map[string]string{}
		for _, id := range p.Items {
			it := cat.Item(id)
			if it.Group == "" {
				continue
			}
			if other, dup := groups[it.Group]; dup {
				t.Errorf("preset %s has both %s and %s from group %s", p.ID, other, id, it.Group)
			}
			groups[it.Group] = id
		}
	}
}

func TestTotalSizeSkipsCovered(t *testing.T) {
	cat, _ := load(t)
	all := cat.Item("gutenberg-all").Size
	got := cat.TotalSize([]string{"gutenberg-all", "gutenberg-s", "gutenberg-t"})
	if got != all {
		t.Errorf("covered shelves should not add size: got %d want %d", got, all)
	}
}

func TestGuidesPointAtRealContent(t *testing.T) {
	cat, _ := load(t)
	guides, err := LoadGuides()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"cybersecurity": true, "power": true, "water": true, "foraging": true, "agriculture": true, "programming": true, "wildlife": true,
		"animal-husbandry": true, "laying-hens": true, "rabbit-care": true,
		"first-aid": true, "navigation": true, "radio": true, "shelter": true, "change-ark": true, "local-coding": true}
	pocket := cat.Preset("pocket")
	large := cat.PresetForRAM(pocket, 32, nil)
	for _, g := range guides {
		delete(want, g.ID)
		if len(g.Stages) < 3 || len(g.Safety) == 0 {
			t.Errorf("%s: too thin", g.ID)
		}
		for _, st := range g.Stages {
			if len(st.Learn) == 0 || len(st.Do) == 0 || st.Ready == "" || len(st.Read) == 0 {
				t.Errorf("%s / %s: incomplete stage", g.ID, st.Title)
			}
			inPocket, inLarge := false, false
			for _, r := range st.Read {
				for _, id := range r.Items {
					it := cat.Item(id)
					if it == nil {
						t.Errorf("%s: unknown item %s", r.Title, id)
						continue
					}
					inPocket = inPocket || slices.Contains(pocket.Items, id)
					inLarge = inLarge || slices.Contains(large.Items, id)
					if r.Doc != "" {
						found := false
						for _, s := range it.Sources {
							found = found || s.Name == r.Doc+".pdf"
						}
						if !found {
							t.Errorf("%s: %s has no document %q", r.Title, id, r.Doc)
						}
					}
				}
			}
			if !inPocket || !inLarge {
				t.Errorf("%s / %s: nothing usable on a Pocket drive", g.ID, st.Title)
			}
		}
	}
	if len(want) != 0 {
		t.Errorf("missing guides: %v", want)
	}
}

// A guide link that searches an archive with no search index opens an empty
// results page, so those links must open the archive instead.
func TestGuideSearchesUseSearchableArchives(t *testing.T) {
	cat, snap := load(t)
	guides, err := LoadGuides()
	if err != nil {
		t.Fatal(err)
	}
	// Advertises an index, but searches of it return nothing.
	unsearchable := map[string]bool{"military-medicine": true}
	searchable := func(it *Item) bool {
		if it.Kind != KindZIM { // documents have Ark's own search
			return true
		}
		if unsearchable[it.ID] {
			return false
		}
		for _, s := range it.Sources {
			if e := snap.Lookup(s.Kiwix, s.Flavour); e != nil && !strings.Contains(e.Tags, "_ftindex:no") {
				return true
			}
		}
		return false
	}
	for _, g := range guides {
		for _, st := range g.Stages {
			for _, r := range st.Read {
				for _, id := range r.Items {
					it := cat.Item(id)
					if it == nil {
						continue
					}
					if r.Book != "" {
						found := false
						for _, src := range it.Sources {
							found = found || src.Kiwix == r.Book
						}
						if !found {
							t.Errorf("%s: %q opens %s, which isn't part of %s", g.ID, r.Title, r.Book, id)
						}
					}
					if r.Q != "" && !searchable(it) {
						t.Errorf("%s / %s: %q searches %s, which can't be searched", g.ID, st.Title, r.Title, id)
					}
				}
			}
		}
	}
}

func TestCoverageIsConsistent(t *testing.T) {
	cat, _ := load(t)
	for _, it := range cat.Items {
		for _, id := range it.Covers {
			c := cat.Item(id)
			if c.Size > it.Size {
				t.Errorf("%s (%d) covers larger %s (%d)", it.ID, it.Size, id, c.Size)
			}
			for _, back := range c.Covers {
				if back == it.ID {
					t.Errorf("%s and %s cover each other", it.ID, id)
				}
			}
		}
	}
	for _, p := range cat.Presets {
		have := map[string]bool{}
		for _, id := range p.Items {
			have[id] = true
		}
		for _, id := range p.Items {
			for _, c := range cat.Item(id).Covers {
				if have[c] {
					t.Errorf("preset %s has %s and the %s it includes", p.ID, id, c)
				}
			}
		}
	}
}

func TestVersionComparison(t *testing.T) {
	cases := []struct {
		a, b string
		want bool
	}{{"2026-11", "2026-10", true}, {"2026-11a", "2026-11", true}, {"2026-10", "2026-11", false}, {"sha-a", "sha-b", true}, {"sha-a", "sha-a", false}, {"2026-11", "", false}}
	for _, c := range cases {
		if got := IsNewer(c.a, c.b); got != c.want {
			t.Errorf("IsNewer(%q,%q)=%v", c.a, c.b, got)
		}
	}
	e := &KiwixEntry{URL: "https://x/gutenberg_en_lcc-s_2026-11a.zim", Date: "2026-12"}
	if e.Version() != "2026-11a" {
		t.Errorf("version %q", e.Version())
	}
}

func TestHandbookPagesAreComplete(t *testing.T) {
	pages, err := LoadHandbook()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, p := range pages {
		if seen[p.ID] || p.Title == "" || p.Summary == "" || p.Keywords == "" || len(p.Text) == 0 || !strings.HasPrefix(p.Link, "#/") || p.LinkLabel == "" {
			t.Errorf("incomplete or repeated page: %+v", p.ID)
		}
		seen[p.ID] = true
	}
}

func TestFindHandbook(t *testing.T) {
	ids := func(msgs ...string) []string {
		out := []string{}
		for _, p := range FindHandbook(msgs) {
			out = append(out, p.ID)
		}
		return out
	}
	has := func(got []string, want string) bool {
		for _, g := range got {
			if g == want {
				return true
			}
		}
		return false
	}
	for _, c := range []struct {
		msgs []string
		want string
	}{
		{[]string{"How does Arc work - is it easy/possible to edit it?"}, "change-ark"},
		{[]string{"How does Arc work - is it easy/possible to edit it?"}, "how-it-works"},
		{[]string{"How does Arc work - is it easy/possible to edit it?", "Sorry I meant Ark - the app we’re runningg in"}, "change-ark"},
		{[]string{"What is Ark?"}, "overview"},
		{[]string{"Can I change this app?"}, "change-ark"},
		{[]string{"How do I copy Ark to a friend's USB drive?"}, "copy"},
		{[]string{"What license is Ark under?"}, "license"},
		{[]string{"Tell me about Ark", "can I edit it?"}, "change-ark"},
		{[]string{"Can I listen to music in Ark?"}, "music"},
		{[]string{"Can I read poems in Ark?"}, "classics"},
		{[]string{"Does Ark have any novels by Jane Austen?"}, "classics"},
	} {
		if got := ids(c.msgs...); !has(got, c.want) {
			t.Errorf("%q: got %v, want %s", c.msgs, got, c.want)
		}
	}
	for _, m := range [][]string{
		{"How long was Noah's ark?"}, {"How does arc welding work?"}, {"Is the source code of the Arc web browser open?"}, {"How does an electric arc work?"},
		{"How do I treat a burn?"}, {"How big was the ark?"}, {"Does Ark have anything about snake bites?"},
		{"What is Ark?", "How do I purify water from a stream in the mountains after a flood has contaminated the wells nearby?"},
	} {
		if got := ids(m...); len(got) != 0 {
			t.Errorf("%q should go to the library, got %v", m, got)
		}
	}
}

func TestSpeechModelsWellFormed(t *testing.T) {
	cat, _ := load(t)
	engines := map[string]string{"kokoro": "tts", "kitten": "tts", "whisper": "stt", "nemo_transducer": "stt"}
	n := map[string]int{}
	for _, it := range cat.Items {
		sp := it.Speech
		if sp == nil {
			continue
		}
		n[sp.Task]++
		if it.Kind != KindModel || it.Model != nil || it.Category != "speech" {
			t.Errorf("%s: speech models are kind model, in the speech category, without language-model details", it.ID)
		}
		if engines[sp.Engine] != sp.Task {
			t.Errorf("%s: engine %q can't do %q", it.ID, sp.Engine, sp.Task)
		}
		if sp.Task == "tts" && len(sp.Voices) == 0 {
			t.Errorf("%s: a voice model needs voices", it.ID)
		}
		seen := map[int]bool{}
		for _, v := range sp.Voices {
			if v.Name == "" || v.Lang == "" || seen[v.SID] {
				t.Errorf("%s: voice %d needs a unique sid, a name and a language", it.ID, v.SID)
			}
			seen[v.SID] = true
		}
		for _, s := range it.Sources {
			if s.Unpack != "tar.bz2" && s.Unpack != "tar.gz" {
				t.Errorf("%s: speech models are archives to unpack", it.ID)
			}
		}
	}
	if n["tts"] == 0 || n["stt"] == 0 {
		t.Errorf("want at least one voice and one dictation model, have %v", n)
	}
}

func TestGutenbergEditions(t *testing.T) {
	cat, _ := load(t)
	shelves, err := LoadShelves()
	if err != nil {
		t.Fatal(err)
	}
	library := cat.Item("gutenberg-all")
	for _, full := range cat.Items {
		if len(full.Sources) != 1 || !strings.HasPrefix(full.Sources[0].Kiwix, "gutenberg_en_") {
			continue
		}
		if full.Edition != "Full" || full.Group != full.ID {
			t.Fatalf("missing Full for %s", full.ID)
		}
		var previous []ShelfBook
		var ids []string
		larger := full
		for _, label := range []string{"Large", "Medium", "Small", "XSmall"} {
			id := full.ID + "-" + strings.ToLower(label)
			it := cat.Item(id)
			if it == nil || it.Group != full.ID || it.Edition != label {
				t.Fatalf("missing edition %s", id)
			}
			if it.Size*7 > larger.Size || it.Size*15 < larger.Size {
				t.Errorf("%s: %d bytes vs %d for %s", id, it.Size, larger.Size, larger.ID)
			}
			s := shelves[it.Sources[0].Shelf]
			if s == nil || !s.Ranked || it.BookCount != len(s.Books) || it.BookCount == 0 {
				t.Fatalf("invalid shelf for %s", id)
			}
			if previous != nil && (it.BookCount >= len(previous) || !slices.Equal(previous[:it.BookCount], s.Books)) {
				t.Errorf("%s is not a subset of %s", id, larger.ID)
			}
			if !slices.Contains(library.Covers, id) || !slices.Contains(larger.Covers, id) {
				t.Errorf("missing coverage for %s", id)
			}
			previous, larger = s.Books, it
			ids = append(ids, id)
		}
		if cat.TotalSize(ids) != cat.Item(ids[0]).Size || cat.TotalSize(append(ids, full.ID)) != full.Size {
			t.Errorf("double counting %s", full.ID)
		}
	}
	if slices.Contains(cat.Item("gutenberg-all-large").Covers, "gutenberg-pr-xsmall") {
		t.Error("a sample of the whole library cannot cover an entire subject selection")
	}
}

func TestGutenbergFullText(t *testing.T) {
	cat, _ := load(t)
	shelves, err := LoadShelves()
	if err != nil {
		t.Fatal(err)
	}
	all := cat.Item("gutenberg-all-nopic")
	if all == nil || all.BookCount < 60000 {
		t.Fatal("missing complete English text catalog")
	}
	numbers := func(s *Shelf) map[int]bool {
		got := make(map[int]bool, len(s.Books))
		for _, b := range s.Books {
			if !b.TextOnly || got[b.ID] {
				t.Fatalf("%s: unexpected illustrated or duplicate book %d", s.ID, b.ID)
			}
			got[b.ID] = true
		}
		return got
	}
	english := numbers(shelves[all.ID])
	for _, full := range cat.Items {
		if full.Edition != "Full" {
			continue
		}
		id := full.ID + "-nopic"
		it, s := cat.Item(id), shelves[id]
		if it == nil || it.Edition != "Full minus illustrations" || it.Group != full.ID || it.Sources[0].Shelf != id ||
			s == nil || !s.FullText || s.Ranked || it.BookCount != len(s.Books) || it.Size >= full.Size {
			t.Fatalf("invalid text edition %s", id)
		}
		if !slices.Contains(full.Covers, id) || !slices.Contains(cat.Item("gutenberg-all").Covers, id) ||
			cat.TotalSize([]string{all.ID, id}) != all.Size || slices.Contains(all.Covers, full.ID) {
			t.Errorf("incorrect full text coverage for %s", id)
		}
		subject := numbers(s)
		for n := range subject {
			if !english[n] {
				t.Fatalf("%s: missing book %d in English library", id, n)
			}
		}
		large := shelves[full.ID+"-large"]
		if len(subject) <= len(large.Books) || slices.Contains(it.Covers, large.ID) {
			t.Fatalf("%s should have more titles than Large and leave it available for illustrations", id)
		}
		for _, b := range large.Books {
			if !subject[b.ID] {
				t.Fatalf("%s: missing book %d from Large", id, b.ID)
			}
		}
	}
}

func TestGutenbergSelectionsWithoutIllustrations(t *testing.T) {
	cat, _ := load(t)
	shelves, err := LoadShelves()
	if err != nil {
		t.Fatal(err)
	}
	for _, full := range cat.Items {
		if full.Edition != "Full" {
			continue
		}
		larger := cat.Item(full.ID + "-nopic")
		for _, label := range []string{"Large", "Medium", "Small", "XSmall"} {
			id := full.ID + "-" + strings.ToLower(label)
			standard, plain := cat.Item(id), cat.Item(id+"-nopic")
			if plain == nil || plain.Group != full.ID || plain.Edition != label+" minus illustrations" ||
				plain.BookCount != standard.BookCount || plain.Size <= 0 || plain.Size > standard.Size || plain.Size >= larger.Size {
				t.Fatalf("invalid text alternative for %s", id)
			}
			s := shelves[plain.Sources[0].Shelf]
			if s == nil || !s.FullText || !s.Ranked || len(s.Books) != plain.BookCount || s.Title != plain.Title {
				t.Fatalf("invalid text shelf for %s", id)
			}
			for i, book := range shelves[id].Books {
				book.TextOnly = true
				if s.Books[i] != book {
					t.Fatalf("%s: unexpected book or illustration at position %d", plain.ID, i)
				}
			}
			for _, parent := range []*Item{standard, larger, full, cat.Item("gutenberg-all-nopic"), cat.Item("gutenberg-all")} {
				if !slices.Contains(parent.Covers, plain.ID) || cat.TotalSize([]string{parent.ID, plain.ID}) != parent.Size {
					t.Errorf("%s should include %s", parent.ID, plain.ID)
				}
			}
			if slices.Contains(plain.Covers, id) {
				t.Errorf("%s cannot replace the standard edition", plain.ID)
			}
			larger = plain
		}
	}
	if cat.Item("gutenberg-pr-large-nopic").Size >= cat.Item("gutenberg-pr-large").Size {
		t.Error("English Literature should save space without illustrations")
	}
}

func TestPresetStreetAndModelDefaults(t *testing.T) {
	cat, _ := load(t)
	if _, err := Parse(Embedded()); err != nil {
		t.Fatal(err)
	}
	const overview = "major-maps-north-america"
	for _, p := range cat.Presets {
		if !slices.Contains(p.Items, overview) || slices.ContainsFunc(p.Items, func(id string) bool { return cat.Item(id).Group == "maps" }) {
			t.Errorf("%s should have only a North American overview", p.ID)
		}
	}
	pocket := cat.Preset("pocket").Items
	for _, id := range []string{"llm-gemma-12b", "passage-models", "wikipedia-top1m", "qa-repair", "docs-openstax", "ifixit"} {
		if !slices.Contains(pocket, id) {
			t.Errorf("missing %s", id)
		}
	}
	full := cat.Item(overview).MajorOf
	kept := cat.PresetSize([]string{overview})
	if kept <= 0 || kept >= cat.Item(full).Size || cat.PresetSize([]string{overview, full, overview}) != kept+cat.Item(full).Size {
		t.Fatal("wrong sizes after trimming")
	}
}

func TestPocketModelForRAM(t *testing.T) {
	cat, _ := load(t)
	p := cat.Preset("pocket")
	before := slices.Clone(p.Items)
	for _, ram := range []int{0, 16, 24, 25, 32, 64} {
		items := cat.PresetForRAM(p, ram, nil).Items
		if slices.Contains(items, "llm-large") != (ram > 24) || slices.Contains(items, "llm-gemma-12b") != (ram <= 24) {
			t.Errorf("wrong Pocket model at %d GB", ram)
		}
		size := cat.PresetSize(items)
		for _, it := range cat.RequiredItems() {
			size += it.Size
		}
		if size > p.Budget {
			t.Errorf("Pocket exceeds its budget at %d GB", ram)
		}
		for _, id := range []string{"wikipedia-top1m", "major-maps-north-america", "passage-models", "docs-openstax", "qa-repair"} {
			if !slices.Contains(items, id) {
				t.Errorf("missing %s at %d GB", id, ram)
			}
		}
	}
	if !slices.Equal(p.Items, before) || cat.PresetForRAM(p, 32, []string{"llm-gemma-12b"}) != p {
		t.Fatal("changed the original or resumed 12B preset")
	}
	cat.Item("llm-large").Size = p.Budget
	if cat.PresetForRAM(p, 32, nil) != p {
		t.Fatal("did not fall back when the larger model no longer fit")
	}
}
