package web

import (
	"encoding/json"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/userdata"
)

var symbolRE = regexp.MustCompile(`(?s)<symbol id="i-([a-z-]+)" viewBox="([^"]+)">(.*?)</symbol>`)

func icons(t *testing.T) map[string]bool {
	t.Helper()
	b, err := Files.ReadFile("icons.svg")
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, m := range symbolRE.FindAllStringSubmatch(string(b), -1) {
		if out[m[1]] {
			t.Errorf("%s: duplicate symbol", m[1])
		}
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
	if len(symbolRE.FindAll(b, -1)) != strings.Count(string(b), "<symbol ") {
		t.Error("some symbols did not match the sprite format")
	}
	if len(out) < 30 {
		t.Fatalf("only %d icons parsed", len(out))
	}
	return out
}

func TestEveryIconExists(t *testing.T) {
	have := icons(t)
	check := func(where, name string) {
		if !have[name] {
			t.Errorf("%s uses missing icon %q", where, name)
		}
	}
	checkMatches := func(path string, patterns ...string) {
		b, err := Files.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, pattern := range patterns {
			for _, m := range regexp.MustCompile(pattern).FindAllSubmatch(b, -1) {
				check(path, string(m[1]))
			}
		}
	}
	scripts, err := fs.Glob(Files, "*.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range scripts {
		checkMatches(path, `\bic\(\s*["']([a-z-]+)["']`)
	}
	checkMatches("index.html", `#i-([a-z-]+)"`)
	checkMatches("app.js", `tile\([^,]+, "([a-z-]+)"`)
	checkMatches("calculators.js", `icon: "([a-z-]+)"`)
	checkMatches("calculatorview.js", `icon: "([a-z-]+)"`)
	// Menus and the editor's tools name their icons in lists: ["key", "icon", "Label"].
	for _, f := range []string{"mapfiles.js", "mapedit.js"} {
		checkMatches(f, `\["[a-z-]+", "([a-z-]+)", "[A-Z]`)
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
	for _, p := range []string{"app.js", "annotations.js", "translate.js", "documenteditor.js", "documents.js", "profiles.js", "printing.js", "writing.js", "grid.js", "units.js", "calculators.js", "calculatorview.js", "index.html", "style.css", "../catalog/catalog.json", "../catalog/guides.json", "../catalog/crops.json"} {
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
