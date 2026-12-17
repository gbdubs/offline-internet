package findex

import (
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

func TestResolveLinks(t *testing.T) {
	dir := t.TempDir()
	page := func(p, title string) zim.Item {
		return zim.Item{Path: p, Title: title, Mime: "text/html", Front: true, Data: []byte("<html><body><p>" + title + "</p></body></html>")}
	}
	write := func(name string, items ...zim.Item) string {
		p := filepath.Join(dir, name+".zim")
		items = append(items, page("index", "Home"))
		if err := zim.Write(p, zim.Book{Main: "index", Items: items, Metadata: map[string]string{"Title": name, "Name": name, "Language": "eng"}}); err != nil {
			t.Fatal(err)
		}
		return p
	}
	books := []ArchiveInfo{
		{Path: write("wikipedia_en_test_2026-01", page("Photosynthesis", "Photosynthesis"), page("Pride_and_Prejudice", "Pride and Prejudice")), Book: "wikipedia_en_test_2026-01", Item: "Wikipedia", Category: "reference"},
		{Path: write("wiktionary_en-simple_test_2026-01", page("happy", "happy")), Book: "wiktionary_en-simple_test_2026-01", Item: "Simple Wiktionary", Category: "reference"},
		{Path: write("ark_en_gutenberg-pr-small", page("11/pg11-images.html", "Alice")), Book: "ark_en_gutenberg-pr-small", Item: "English Literature", Category: "books"},
		{Path: write("gutenberg_en_test_2026-01", page("Pride and Prejudice_cover.1342.html", "Pride and Prejudice"), page("Pride and Prejudice.1342.html", "Pride and Prejudice")), Book: "gutenberg_en_test_2026-01", Item: "Project Gutenberg", Category: "books"},
		{Path: write("diy.stackexchange.com_en_all_2026-01", page("questions/123/how-to-fix-a-door", "How to fix a door?")), Book: "diy.stackexchange.com_en_all_2026-01", Item: "DIY Stack Exchange", Category: "qa"},
		{Path: write("ready.gov_en_all_2026-01", page("www.ready.gov/plan", "Make a plan")), Book: "ready.gov_en_all_2026-01", Item: "Ready.gov", Category: "survival"},
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{Archives: func() []ArchiveInfo { return books }})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Ready < len(books); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	links := map[string]string{
		"https://en.wikipedia.org/wiki/Photosynthesis#Light_reactions":   "/kiwix/content/wikipedia_en_test_2026-01/Photosynthesis#Light_reactions",
		"https://en.m.wikipedia.org/wiki/photosynthesis":                 "/kiwix/content/wikipedia_en_test_2026-01/Photosynthesis",
		"https://en.wikipedia.org/w/index.php?title=Pride_and_Prejudice": "/kiwix/content/wikipedia_en_test_2026-01/Pride_and_Prejudice",
		"https://www.gutenberg.org/ebooks/11":                            "/kiwix/content/ark_en_gutenberg-pr-small/11/pg11-images.html",
		"https://www.gutenberg.org/ebooks/1342":                          "/kiwix/content/gutenberg_en_test_2026-01/Pride%20and%20Prejudice.1342.html",
		"https://www.gutenberg.org/files/1342/1342-h/1342-h.htm":         "/kiwix/content/gutenberg_en_test_2026-01/Pride%20and%20Prejudice.1342.html",
		"https://diy.stackexchange.com/questions/123/how-to-fix-a-door":  "/kiwix/content/diy.stackexchange.com_en_all_2026-01/questions/123/how-to-fix-a-door",
		"https://diy.stackexchange.com/questions/123":                    "/kiwix/content/diy.stackexchange.com_en_all_2026-01/questions/123/how-to-fix-a-door",
		"https://www.ready.gov/plan":                                     "/kiwix/content/ready.gov_en_all_2026-01/www.ready.gov/plan",
		"https://ready.gov/plan/":                                        "/kiwix/content/ready.gov_en_all_2026-01/www.ready.gov/plan",
		"https://simple.wiktionary.org/wiki/happy":                       "/kiwix/content/wiktionary_en-simple_test_2026-01/happy",
		"https://en.wiktionary.org/wiki/happy":                           "",
		"https://de.wikipedia.org/wiki/Photosynthesis":                   "",
		"https://en.wikipedia.org/wiki/Special:Random":                   "",
		"https://en.wikipedia.org/wiki/Mitochondrion":                    "",
		"https://example.com/plan":                                       "",
		"mailto:someone@example.com":                                     "",
	}
	var addrs []string
	for a := range links {
		addrs = append(addrs, a, "https://www.openstreetmap.org/#map=12/39.7392/-104.9903", "https://geohack.toolforge.org/geohack.php?pagename=Denver&params=39_44_21_N_104_59_3_W_region:US-CO")
	}
	got := m.ResolveLinks(addrs)
	for a, want := range links {
		g := got[a]
		switch {
		case want == "" && g != nil:
			t.Errorf("%s: Ark can't show this, but got %+v", a, g)
		case want != "" && (g == nil || g.Link != want):
			t.Errorf("%s: got %+v, want %s", a, g, want)
		}
	}
	if g := got["https://en.wikipedia.org/wiki/Photosynthesis#Light_reactions"]; g == nil || g.Source != "Wikipedia" || g.Title != "Photosynthesis" {
		t.Errorf("source and title: %+v", g)
	}
	osm := got["https://www.openstreetmap.org/#map=12/39.7392/-104.9903"]
	if osm == nil || osm.Map == nil || osm.Map.Lat != 39.7392 || osm.Map.Zoom != 12 {
		t.Errorf("map link: %+v", osm)
	}
	gh := got["https://geohack.toolforge.org/geohack.php?pagename=Denver&params=39_44_21_N_104_59_3_W_region:US-CO"]
	if gh == nil || gh.Map == nil || math.Abs(gh.Map.Lat-39.7392) > 0.001 || math.Abs(gh.Map.Lon+104.9842) > 0.001 {
		t.Errorf("Wikipedia coordinates: %+v", gh)
	}
	if !strings.HasPrefix(got["https://www.ready.gov/plan"].Source, "Ready") {
		t.Errorf("%+v", got["https://www.ready.gov/plan"])
	}
}
