package findex

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestParseMapQuery(t *testing.T) {
	for _, c := range []struct {
		in, words, house, unit, zip, state string
	}{
		{"1600 Pennsylvania Ave NW, Washington, DC 20500", "pennsylvania ave nw washington", "1600", "", "20500", "dc"},
		{"123 Main Street Apt 4B, Bozeman MT", "main street bozeman", "123", "4b", "", "mt"},
		{"Suite 200, 701 Brazos St, Austin TX", "brazo st austin", "701", "200", "", "tx"},
		{"2800 E Colfax Ave #4, Denver CO 80206", "e colfax ave denver", "2800", "4", "80206", "co"},
		{"42 st manhattan", "42 st manhattan", "", "", "", ""},
		{"12 St Charles Ave New Orleans", "st charle ave new orlean", "12", "", "", ""},
		{"5th Ave", "5th ave", "", "", "", ""},
		{"Route 66", "route 66", "", "", "", ""},
		{"Hauptstrasse 12", "hauptstrasse", "12", "", "", ""},
		{"Oak Ct", "oak ct", "", "", "", ""},
		{"Oak Ct, CT", "oak ct", "", "", "", "ct"},
		{"Figueroa St LA", "figueroa st la", "", "", "", ""},
		{"Portland OR", "portland", "", "", "", "or"},
	} {
		q := parseMapQuery(c.in)
		state := ""
		if q.state != nil {
			state = q.state.code
		}
		if got := strings.Join(wordsOf(q.words), " "); got != c.words || q.house != c.house || q.unit != c.unit || q.zip != c.zip || state != c.state {
			t.Errorf("%q: words %q house %q unit %q zip %q state %q", c.in, got, q.house, q.unit, q.zip, state)
		}
	}
	if q := parseMapQuery("Hollywood & Vine"); q.cross != 1 || !q.crossSur {
		t.Errorf("crossing not recognized: %+v", q)
	}
	if lat, lon, ok := parseCoordinates("39.74 N, 104.99 W"); !ok || lat != 39.74 || lon != -104.99 {
		t.Errorf("coordinates: %v %v %v", lat, lon, ok)
	}
	if _, _, ok := parseCoordinates("80 302"); ok {
		t.Error("two whole numbers aren't coordinates")
	}
}

func TestPageGeo(t *testing.T) {
	if g := pageGeo([]byte(`<a href="geo:39.5,-105.25">x</a>`)); g == nil || g[0] != 3950000 || g[1] != -10525000 {
		t.Fatalf("%v", g)
	}
	list := strings.Repeat(`<a href="geo:1.5,2.5">x</a>`, maxPageCoords+1)
	if g := pageGeo([]byte(list)); g != nil {
		t.Fatalf("a list of places isn't one place: %v", g)
	}
	if g := pageGeo([]byte(`<a href="geo:0,0">x</a>`)); g != nil {
		t.Fatalf("empty coordinates: %v", g)
	}
}

func TestMapSearch(t *testing.T) {
	dir := t.TempDir()
	mapPath := filepath.Join(dir, "maps_en_test_2026-01.zim")
	bookPath := filepath.Join(dir, "demo_en_all_2026-01.zim")
	writeZim(t, bookPath)
	writeTileZim(t, mapPath, []string{"tiles/14/3413/6203.pbf", "tiles/14/4960/6049.pbf", "tiles/14/4356/6738.pbf", "tiles/14/4961/6049.pbf"}, []string{
		vectorTile([]tileFeature{{"Main Street", "minor", 100, 100}, {"Sycamore Lane", "minor", 300, 300}, {"East Colfax Avenue", "primary", 50, 50}, {"Broadway", "primary", 60, 60}}, []tileFeature{{"Denver", "city", 300, 300}}),
		vectorTile([]tileFeature{{"Main Street", "tertiary", 100, 100}, {"Broadway", "minor", 200, 200}}, []tileFeature{{"Boston", "city", 300, 300}}),
		vectorTile([]tileFeature{{"Martin Luther King Jr Boulevard", "secondary", 100, 100}, {"Main Street", "minor", 200, 100}}, []tileFeature{{"Tallahassee", "city", 300, 300}}),
		vectorTile([]tileFeature{{"Elm Road", "minor", 10, 10}}, []tileFeature{}),
	})
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: mapPath, Book: "maps_en_test_2026-01", ItemID: "maps", Item: "Map", Category: "maps"},
				{Path: bookPath, Book: "demo_en_all_2026-01", ItemID: "demo", Item: "Demo", Category: "reference"}}
		},
		Deep: func() bool { return true },
	})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < 2; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	find := func(q string, opt MapOptions) *MapResponse {
		opt.Book = "maps_en_test_2026-01"
		return m.SearchMap(context.Background(), q, opt)
	}
	top := func(r *MapResponse) string {
		if len(r.Pins) == 0 {
			return "(nothing)"
		}
		near, _, _ := strings.Cut(r.Pins[0].Near, ",") // without the state
		return fmt.Sprintf("%s|%s", r.Pins[0].Title, near)
	}
	for q, want := range map[string]string{
		"MLK JR Tallahassee":            "Martin Luther King Jr Boulevard|Tallahassee",
		"main st boston":                "Main Street|Boston",
		"Boston Main Street":            "Main Street|Boston",
		"1234 Main St, Tallahassee, FL": "Main Street|Tallahassee",
		"Sycamore Ln Denver":            "Sycamore Lane|Denver",
		"sycamore lane":                 "Sycamore Lane|Denver",
		"2800 E Colfax Ave, Denver, CO": "East Colfax Avenue|Denver",
		"Broadway Bostn":                "Broadway|Boston",
		"Colfax Rd Denver":              "East Colfax Avenue|Denver",
	} {
		if got := top(find(q, MapOptions{})); got != want {
			t.Errorf("%q: got %s, want %s", q, got, want)
		}
	}
	r := find("1234 Main St, Tallahassee, FL 32301", MapOptions{})
	if u := r.Understood; u.House != "1234" || u.Zip != "32301" || u.State != "FL" || u.Place != "Tallahassee" {
		t.Errorf("understood: %+v", u)
	}
	// Articles with coordinates are found, and link back to the article.
	r = find("Bowline", MapOptions{})
	if len(r.Pins) != 1 || r.Pins[0].Kind != "landmark" || !strings.Contains(r.Pins[0].Article, "Bowline") || r.Pins[0].Near == "" {
		t.Fatalf("landmark: %+v %+v", r.Pins, r.Outside)
	}
	// A street that isn't in the named town is still offered, and says so.
	if r = find("Sycamore Lane Boston", MapOptions{}); r.Relaxed != "place" || top(r) != "Sycamore Lane|Denver" {
		t.Errorf("relaxed: %q %s", r.Relaxed, top(r))
	}
	if r = find("zzqqxx", MapOptions{}); len(r.Pins) != 0 {
		t.Errorf("found something for nonsense: %+v", r.Pins)
	}
	// The map's position decides between equal matches.
	la, lo := streetLatLon(3413*unitsPerTile, 6203*unitsPerTile)
	if got := top(find("main street", MapOptions{Near: &[2]float64{la, lo}, Zoom: 12})); got != "Main Street|Denver" {
		t.Errorf("near the view: %s", got)
	}
	if got := top(find("sycamore la", MapOptions{Live: true})); !strings.HasPrefix(got, "Sycamore Lane") {
		t.Errorf("while typing: %s", got)
	}
	if r = find("39.5, -105.25", MapOptions{}); len(r.Pins) != 1 || r.Pins[0].Kind != "coordinates" {
		t.Errorf("coordinates: %+v", r.Pins)
	}
}

func TestCombinedStreetSearch(t *testing.T) {
	dir := t.TempDir()
	var archives []ArchiveInfo
	for i, name := range []string{"Aspen Lane", "Valley Road", "Independent Street"} {
		book := fmt.Sprintf("maps_en_test%d", i)
		path := filepath.Join(dir, book+".zim")
		writeTileZim(t, path, []string{"tiles/14/3413/6203.pbf"}, []string{vectorTile([]tileFeature{{name, "primary", 100, 100}}, []tileFeature{{"Denver", "city", 300, 300}})})
		archives = append(archives, ArchiveInfo{Path: path, Book: book, ItemID: book, Item: book, Category: "maps", StreetZoom: []int{14, 11, 0}[i]})
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{Archives: func() []ArchiveInfo { return archives }, Deep: func() bool { return true }})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < len(archives); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	for _, tc := range []struct {
		index int
		query string
		want  bool
	}{
		{0, "Valley Road", true}, {1, "Aspen Lane", true}, {0, "Independent Street", false}, {2, "Aspen Lane", false},
	} {
		r := m.SearchMap(t.Context(), tc.query, MapOptions{Book: archives[tc.index].Book})
		if (len(r.Pins) > 0 && r.Pins[0].Title == tc.query) != tc.want {
			t.Errorf("from %d for %s: %+v", tc.index, tc.query, r.Pins)
		}
	}
}

func TestExactMapPins(t *testing.T) {
	pins := []MapPin{
		{Title: "Denver Street", Near: "Boulder, CO", Lat: 40, Lon: -105},
		{Title: "Louisville Police Department", Lat: 40, Lon: -105},
		{Title: "Boulder Junction", Lat: 40, Lon: -105},
		{Title: "Boulder", Lat: 40, Lon: -105},
		{Title: "Boulder", Lat: 46, Lon: -112},
	}
	for q, want := range map[string]int{
		"Denver, Colorado": 0, "Louisville, CO": 0, "Boulder": 2,
		"Boulder CO": 1, "Boulder, Colorado, USA": 1, "Boulder, FL": 0,
		"Denver Street, Boulder, CO": 1, "Denver Street, Denver, CO": 0,
	} {
		if got := ExactMapPins(q, pins); len(got) != want {
			t.Errorf("%q: got %v, want %d pins", q, got, want)
		}
	}
}
