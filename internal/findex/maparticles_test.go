package findex

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

func writeEncyclopedia(t *testing.T, path string) {
	t.Helper()
	page := func(body string) []byte {
		return []byte("<html><head><title>x</title></head><body>" + body + "</body></html>")
	}
	geo := func(lat, lon string) string {
		return `<span id="coordinates"><a class="external text" href="geo:` + lat + `,` + lon + `">here</a></span>`
	}
	items := []zim.Item{
		{Path: "Santa_Fe,_New_Mexico", Title: "Santa Fe, New Mexico", Mime: "text/html", Front: true,
			Data: page(geo("35.6870", "-105.9378") + "<p><b>Santa Fe</b> is the capital of New Mexico, and one of the oldest cities in the United States.</p>")},
		{Path: "Palace_of_the_Governors", Title: "Palace of the Governors", Mime: "text/html", Front: true,
			Data: page(geo("35.6880", "-105.9380") + `<p>An adobe building in <a href="Santa_Fe,_New_Mexico">Santa Fe</a>.</p>`)},
		{Path: "Taos,_New_Mexico", Title: "Taos, New Mexico", Mime: "text/html", Front: true,
			Data: page(geo("36.4072", "-105.5731") + `<p>A town north of <a href="Santa_Fe,_New_Mexico">Santa Fe</a>.</p>`)},
		{Path: "Starbucks", Title: "Starbucks", Mime: "text/html", Front: true,
			Data: page(`<p>For other uses, see Starbuck (disambiguation).</p><p><b>Starbucks</b> is a chain of coffeehouses.</p>`)},
		{Path: "Shell", Title: "Shell", Mime: "text/html", Front: true, Data: page(`<p><b>Shell</b> may refer to:</p><ul><li>Seashell</li></ul>`)},
		{Path: "Shell_plc", Title: "Shell plc", Mime: "text/html", Front: true, Data: page(`<p><b>Shell plc</b> is an oil company with filling stations.</p>`)},
		{Path: "index", Title: "Encyclopedia", Mime: "text/html", Front: true, Data: page("<p>Main page</p>")},
	}
	for _, n := range []string{"History", "Adobe", "Plaza", "Railroad", "Opera"} { // make the city well linked
		items = append(items, zim.Item{Path: n, Title: n, Mime: "text/html", Front: true, Data: page(`<p>See <a href="Santa_Fe,_New_Mexico">Santa Fe</a>.</p>`)})
	}
	if err := zim.Write(path, zim.Book{Main: "index", Items: items, Metadata: map[string]string{"Title": "Encyclopedia", "Name": "wikipedia_en_test", "Language": "eng"}}); err != nil {
		t.Fatal(err)
	}
}

func TestArticlesOnMaps(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "wikipedia_en_test_2026-01.zim")
	writeEncyclopedia(t, path)
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: path, Book: "wikipedia_en_test_2026-01", ItemID: "wikipedia", Item: "Wikipedia", Category: "reference"}}
		},
		Deep: func() bool { return true },
	})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < 1; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	// Once everything is indexed, no pass is under way.
	for deadline := time.Now().Add(5 * time.Second); m.Status().Pass != "" || m.Status().PassLeft != 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still in a pass: %+v", m.Status())
		}
	}
	if !m.HasMapArticles() {
		t.Fatal("the encyclopedia has places")
	}
	titles := func(list []MapArticle) string {
		var out []string
		for _, a := range list {
			out = append(out, a.Title)
		}
		return strings.Join(out, "|")
	}
	// Close in, the city and the building a block away are both shown.
	close := m.ArticlesIn(35.68, -105.95, 35.70, -105.93, 15, 50)
	if titles(close) != "Santa Fe, New Mexico|Palace of the Governors" || !strings.HasPrefix(close[0].Link, "/kiwix/content/wikipedia_en_test_2026-01/Santa_Fe") {
		t.Fatalf("close: %+v", close)
	}
	// Further out there is room for one of them, and it's the city; Taos is
	// far enough away to have its own place.
	region := m.ArticlesIn(35, -107, 37, -105, 9, 50)
	if titles(region) != "Santa Fe, New Mexico|Taos, New Mexico" {
		t.Fatalf("region: %+v", region)
	}
	if got := m.ArticlesIn(20, -130, 50, -60, 4, 50); titles(got) == "" || got[0].Title != "Santa Fe, New Mexico" {
		t.Fatalf("country: %+v", got)
	}
	if got := m.ArticlesIn(40, -80, 41, -79, 10, 50); len(got) != 0 {
		t.Fatalf("elsewhere: %+v", got)
	}

	ctx := context.Background()
	if a := m.AboutPlace(ctx, "Santa Fe", "", 35.69, -105.94, false); a == nil || a.Title != "Santa Fe, New Mexico" {
		t.Fatalf("a town on the map: %+v", a)
	}
	if a := m.AboutPlace(ctx, "Santa Fe", "", 47, -120, false); a != nil {
		t.Fatalf("a Santa Fe far from the one in the encyclopedia: %+v", a)
	}
	if a := m.AboutPlace(ctx, "Starbucks", "", 35.69, -105.94, true); a == nil || a.Title != "Starbucks" {
		t.Fatalf("a chain: %+v", a)
	}
	if a := m.AboutPlace(ctx, "Shell", "", 35.69, -105.94, true); a == nil || a.Title != "Shell plc" {
		t.Fatalf("a chain whose plain name means many things: %+v", a)
	}
	if a := m.AboutPlace(ctx, "Joe's Beans", "", 35.69, -105.94, true); a != nil {
		t.Fatalf("no article: %+v", a)
	}
}
