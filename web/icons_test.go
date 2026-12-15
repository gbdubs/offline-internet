package web

import (
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/userdata"
)

var symbolRE = regexp.MustCompile(`<symbol id="i-([a-z-]+)" viewBox="([^"]+)">(.*?)</symbol>`)

func icons(t *testing.T) map[string]bool {
	t.Helper()
	b, err := Files.ReadFile("icons.svg")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range symbolRE.FindAllStringSubmatch(string(b), -1) {
		out[m[1]] = true
		if m[2] != "0 0 24 24" {
			t.Errorf("%s: viewBox %s breaks the 24-unit grid", m[1], m[2])
		}
		if regexp.MustCompile(`\b(fill|stroke|stroke-width|style|class)=`).MatchString(m[3]) {
			t.Errorf("%s: sets its own styling", m[1])
		}
		if regexp.MustCompile(`<(image|text|use|linearGradient)`).MatchString(m[3]) {
			t.Errorf("%s: only simple shapes are allowed", m[1])
		}
	}
	if len(out) < 30 {
		t.Fatalf("only %d icons parsed", len(out))
	}
	return out
}

func TestEveryIconExists(t *testing.T) {
	have := icons(t)
	js, _ := Files.ReadFile("app.js")
	for _, f := range []string{"manuals.js", "profiles.js", "printing.js", "grid.js", "navigation.js", "maptools.js", "maplayers.js", "mapfiles.js", "mapedit.js", "find.js", "links.js", "translate.js", "calculatorview.js"} {
		more, _ := Files.ReadFile(f)
		js = append(js, more...)
	}
	html, _ := Files.ReadFile("index.html")
	check := func(where, name string) {
		if !have[name] {
			t.Errorf("%s uses missing icon %q", where, name)
		}
	}
	for _, m := range regexp.MustCompile(`\bic\("([a-z-]+)"`).FindAllSubmatch(js, -1) {
		check("app.js", string(m[1]))
	}
	for _, m := range regexp.MustCompile(`#i-([a-z-]+)"`).FindAllSubmatch(html, -1) {
		check("index.html", string(m[1]))
	}
	for _, m := range regexp.MustCompile(`tile\([^,]+, "([a-z-]+)"`).FindAllSubmatch(js, -1) {
		check("tile", string(m[1]))
	}
	for _, f := range []string{"calculators.js", "calculatorview.js"} {
		b, _ := Files.ReadFile(f)
		for _, m := range regexp.MustCompile(`icon: "([a-z-]+)"`).FindAllSubmatch(b, -1) {
			check(f, string(m[1]))
		}
	}
	// Menus and the editor's tools name their icons in lists: ["key", "icon", "Label"].
	for _, f := range []string{"mapfiles.js", "mapedit.js"} {
		b, _ := Files.ReadFile(f)
		for _, m := range regexp.MustCompile(`\["[a-z]+", "([a-z-]+)", "[A-Z]`).FindAllSubmatch(b, -1) {
			check(f, string(m[1]))
		}
	}
	for _, name := range userdata.PointIcons {
		check("a map point", name)
	}
	var cat struct {
		Categories []struct{ ID, Icon string }
	}
	var guides struct {
		Guides []struct{ ID, Icon string }
	}
	read := func(p string, v any) {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
	}
	read("../catalog/catalog.json", &cat)
	read("../catalog/guides.json", &guides)
	for _, c := range cat.Categories {
		check("category "+c.ID, c.Icon)
	}
	for _, g := range guides.Guides {
		check("guide "+g.ID, g.Icon)
	}
}

// Symbols must come from the icon set, never from a system emoji font.
func TestNoEmojiOrSymbolGlyphs(t *testing.T) {
	bad := regexp.MustCompile("[\U0001F000-\U0001FAFF←↑↓-⇿⌀-⏿①-➿⤀-⯿️]")
	for _, p := range []string{"app.js", "translate.js", "manuals.js", "profiles.js", "printing.js", "grid.js", "units.js", "calculators.js", "calculatorview.js", "index.html", "style.css", "../catalog/catalog.json", "../catalog/guides.json", "../catalog/crops.json"} {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		for i, line := range strings.Split(string(b), "\n") {
			if m := bad.FindString(line); m != "" {
				t.Errorf("%s:%d contains %q", p, i+1, m)
			}
		}
	}
}
