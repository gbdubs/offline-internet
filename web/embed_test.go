package web

import (
	"regexp"
	"testing"
)

func TestPageScripts(t *testing.T) {
	html, err := Files.ReadFile("index.html")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Files.ReadFile("us-zips.json"); err != nil {
		t.Fatal(err)
	}
	order := map[string]int{}
	for i, m := range regexp.MustCompile(`<script src="/([^"]+)"`).FindAllSubmatch(html, -1) {
		name := string(m[1])
		if _, err := Files.ReadFile(name); err != nil {
			t.Error(err)
		}
		order[name] = i + 1
	}
	previous := 0
	for _, name := range []string{"profiles.js", "ideas.js", "grid.js", "coverage.js", "presets.js", "discovery.js", "inspect.js", "annotations.js", "units.js", "calculators.js", "calculatorview.js", "hometiles.js", "app.js"} {
		if order[name] <= previous {
			t.Fatalf("%s missing or loaded before its dependencies", name)
		}
		previous = order[name]
	}
}

func TestHomeArtworkIsEmbedded(t *testing.T) {
	for _, name := range []string{"coast.webp", "campsite.webp", "sailboat.webp", "books.webp", "poetry.webp", "jazz.webp", "maps.webp", "newsreader-regular.woff2", "newsreader-OFL.txt"} {
		if _, err := Files.ReadFile("home/" + name); err != nil {
			t.Error(err)
		}
	}
}
