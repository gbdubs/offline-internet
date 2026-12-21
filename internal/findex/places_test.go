package findex

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/places"
)

func TestPublicSpringsMap(t *testing.T) {
	ctx, dir := context.Background(), t.TempDir()
	ward := [2]float64{40.06820, -105.50421}
	moab := [2]float64{38.60297, -109.57165}
	const book = "maps_en_test_2026-01"
	mapPath := filepath.Join(dir, book+".zim")
	var paths, tiles []string
	for town, at := range map[string][2]float64{"Ward": ward, "Moab": moab} {
		x, y := unitsOf(at[0], at[1])
		paths = append(paths, fmt.Sprintf("tiles/14/%d/%d.pbf", x/unitsPerTile, y/unitsPerTile))
		tiles = append(tiles, vectorTile([]tileFeature{{"Main Street", "minor", 100, 100}}, []tileFeature{{town, "town", 300, 300}}))
	}
	writeTileZim(t, mapPath, paths, tiles)
	if err := places.Distill(ctx, dir, dir, []string{places.PublicSpringsSet}); err != nil {
		t.Fatal(err)
	}
	gnis := filepath.Join(dir, "places-springs.places")
	if err := places.Write(gnis, "Geographic springs", []places.Point{
		{Name: "Other Spring", Type: "Spring", Lat: ward[0] + .001, Lon: ward[1]},
		{Name: "Matrimony Spring", Type: "Spring", Lat: moab[0], Lon: moab[1]},
	}); err != nil {
		t.Fatal(err)
	}
	archives := []ArchiveInfo{
		{Path: mapPath, Book: book, ItemID: "maps", Item: "Map", Category: "maps"},
		{Path: filepath.Join(dir, places.PublicSpringsSet+places.Ext), Book: places.PublicSpringsSet, ItemID: places.PublicSpringsSet, Item: places.PublicSpringsTitle, Category: "places"},
		{Path: gnis, Book: "places-springs", ItemID: "places-springs", Item: "Geographic springs", Category: "places"},
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo { return archives },
		Deep:     func() bool { return true },
	})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < len(archives); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("not indexed: %+v", m.Status())
		}
	}
	for _, want := range []struct {
		name, kind, access string
		at                 [2]float64
	}{
		{"Ward Spring", places.PublicSpring, "public", ward},
		{"Matrimony Spring", places.HistoricSpring, "historical", moab},
	} {
		got := m.SearchMap(ctx, want.name, MapOptions{Book: book, Near: &want.at, Zoom: 14})
		if len(got.Pins) == 0 {
			t.Fatalf("no result for %q", want.name)
		}
		p := got.Pins[0]
		if p.Title != want.name || p.Type != want.kind || p.Water == nil || p.Water.Access != want.access || p.Water.Note == "" ||
			round5(p.Lat) != want.at[0] || round5(p.Lon) != want.at[1] {
			t.Fatalf("%q: %+v", want.name, p)
		}
		visible := m.PlacesIn(want.at[0]-.02, want.at[1]-.02, want.at[0]+.02, want.at[1]+.02, 14, 100)
		if len(visible) == 0 || visible[0].Name != want.name || visible[0].Water == nil || visible[0].Water.Access != want.access {
			t.Fatalf("map points for %q: %+v", want.name, visible)
		}
	}
	for _, tc := range []struct {
		q    string
		at   [2]float64
		want int
	}{
		{"public springs near me", ward, 1},
		{"public springs near me", moab, 0},
		{"drinking water near me", ward, 0},
	} {
		if got := m.SearchMap(ctx, tc.q, MapOptions{Book: book, Near: &tc.at, Zoom: 14}); len(got.Pins) != tc.want ||
			tc.want > 0 && got.Pins[0].Title != "Ward Spring" {
			t.Errorf("%q near %v: got %d results, want %d", tc.q, tc.at, len(got.Pins), tc.want)
		}
	}
}

func TestPlacesSetsAreSearchedAndDrawn(t *testing.T) {
	dir := t.TempDir()
	mapPath := filepath.Join(dir, "maps_en_test_2026-01.zim")
	writeTileZim(t, mapPath, []string{"tiles/14/3383/6184.pbf"}, []string{
		vectorTile([]tileFeature{{"Bear Lake Road", "minor", 100, 100}}, []tileFeature{{"Estes Park", "town", 300, 300}}),
	})
	la, lo := streetLatLon(3383*unitsPerTile+8, 6184*unitsPerTile+8)
	setPath := filepath.Join(dir, "places-test"+places.Ext)
	if err := places.Write(setPath, "Test places", []places.Point{
		{Name: "Hallett Peak", Lat: la, Lon: lo, Type: "Peak"},
		{Name: "Shelf Hut", Lat: la + 0.01, Lon: lo + 0.01, Type: "Hut"},
		{Name: "Moraine Spring", Lat: la - 0.01, Lon: lo, Type: "Spring"},
		{Name: "Hallett Peak", Lat: 47, Lon: -120, Type: "Peak"},
	}); err != nil {
		t.Fatal(err)
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: mapPath, Book: "maps_en_test_2026-01", ItemID: "maps", Item: "Map", Category: "maps"},
				{Path: setPath, Book: "places-test", ItemID: "places-test", Item: "Test places", Category: "places"}}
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
	r := find("Hallett Peak", MapOptions{})
	if len(r.Pins) < 2 || r.Pins[0].Type != "Peak" || r.Pins[0].Source != "Test places" {
		t.Fatalf("by name: %+v", r.Pins)
	}
	if r = find("Hallett Peak Estes Park", MapOptions{}); len(r.Pins) == 0 || !strings.Contains(r.Pins[0].Near, "Estes Park") || r.Pins[0].Lat > 45 {
		t.Fatalf("with the map's town: %+v", r.Pins)
	}
	if r = find("hut", MapOptions{Near: &[2]float64{la, lo}, Zoom: 13}); len(r.Pins) == 0 || r.Pins[0].Title != "Shelf Hut" {
		t.Fatalf("nearby: %+v", r.Pins)
	}
	in := m.PlacesIn(la-0.05, lo-0.05, la+0.05, lo+0.05, 13, 100)
	if len(in) != 3 || in[0].Rank < in[len(in)-1].Rank {
		t.Fatalf("in view: %+v", in)
	}
	if far := m.PlacesIn(20, -130, 50, -60, 4, 100); len(far) != 0 {
		t.Fatalf("a whole country is too far out to list: %d", len(far))
	}
	// The main search finds them too.
	res := m.Search(context.Background(), ParseQuery("moraine spring"), Options{Limit: 5})
	if len(res.Results) == 0 || res.Results[0].Kind != "feature" {
		t.Fatalf("main search: %+v", res.Results)
	}
}

func TestStoresAndRestroomsAreFoundNearby(t *testing.T) {
	dir := t.TempDir()
	mapPath := filepath.Join(dir, "maps_en_test_2026-01.zim")
	writeTileZim(t, mapPath, []string{"tiles/14/3383/6184.pbf"}, []string{
		vectorTile([]tileFeature{{"Elkhorn Avenue", "minor", 100, 100}, {"Juniper Coffee Road", "primary", 100, 100}, {"Market Street", "primary", 100, 100}}, []tileFeature{{"Estes Park", "town", 300, 300}, {"Street", "village", 700, 700}}),
	})
	la, lo := streetLatLon(3383*unitsPerTile+8, 6184*unitsPerTile+8)
	setPath := filepath.Join(dir, "places-stores"+places.Ext)
	// Two of one chain a few blocks apart, closer than the index's own grid.
	if err := places.WriteScaled(setPath, "Stores", []places.Point{
		{Name: "Starbucks", Lat: la, Lon: lo, Type: "Coffee"},
		{Name: "Starbucks", Lat: la + 0.003, Lon: lo + 0.002, Type: "Coffee"},
		{Name: "Coffee", Lat: la - 0.004, Lon: lo, Type: "Coffee"},
		{Name: "Shell", Lat: la + 0.01, Lon: lo, Type: "Gas station"},
		{Name: "Starbucks", Lat: 47, Lon: -120, Type: "Coffee"},
		{Name: "Juniper Coffee", Lat: la + 0.08, Lon: lo, Type: "Coffee"},
		{Name: "Village Grocer", Lat: la + 0.03, Lon: lo, Type: "Grocery"},
		{Name: "Restroom", Lat: la, Lon: lo + 0.005, Type: "Toilet"},
	}, 20000); err != nil {
		t.Fatal(err)
	}
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: mapPath, Book: "maps_en_test_2026-01", ItemID: "maps", Item: "Map", Category: "maps"},
				{Path: setPath, Book: "places-stores", ItemID: "places-stores", Item: "Stores", Category: "places"}}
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
	here := &[2]float64{la, lo}
	find := func(q string) []MapPin {
		return m.SearchMap(context.Background(), q, MapOptions{Book: "maps_en_test_2026-01", Near: here, Zoom: 14}).Pins
	}
	count := func(pins []MapPin, title string) int {
		n := 0
		for _, p := range pins {
			if p.Title == title {
				n++
			}
		}
		return n
	}
	// The first live category query includes stores whose name does not
	// mention the category. A distant branch should not survive Show more.
	opt := MapOptions{Book: "maps_en_test_2026-01", Near: here, Zoom: 14, Live: true, Limit: 120}
	coffee := m.SearchMap(t.Context(), "coffee", opt)
	coffee.FilterDistant(opt)
	if count(coffee.Pins, "Starbucks") != 2 || count(coffee.Pins, "Coffee") != 1 {
		t.Fatalf("local coffee: %+v", coffee.Pins)
	}
	for _, live := range []bool{true, false} {
		for q, want := range map[string]string{"juniper coffee": "Juniper Coffee", "juniper coffee road": "Juniper Coffee Road", "market street": "Market Street", "market near Street": "Village Grocer"} {
			res := m.SearchMap(t.Context(), q, MapOptions{Book: "maps_en_test_2026-01", Near: here, Zoom: 14, Live: live})
			if len(res.Pins) == 0 || res.Pins[0].Title != want {
				t.Errorf("%q live=%v: want %s, got %+v", q, live, want, res.Pins)
			}
			if q == "market street" && count(res.Pins, "Village Grocer") != 0 {
				t.Errorf("road read as a category search: %+v", res.Pins)
			}
		}
	}
	// By chain name: both nearby stores, at their own positions, nearest first.
	pins := find("starbucks")
	if count(pins, "Starbucks") != 3 || pins[0].Title != "Starbucks" ||
		distanceKM(pins[0].Lat, pins[0].Lon, la, lo) > 0.01 || distanceKM(pins[1].Lat, pins[1].Lon, la+0.003, lo+0.002) > 0.01 {
		t.Fatalf("by name: %+v", pins)
	}
	// By kind: every coffee shop around, named or not.
	if pins = find("coffee"); count(pins, "Starbucks") < 2 || count(pins, "Coffee") != 1 {
		t.Fatalf("coffee: %+v", pins)
	}
	if pins = find("gas station"); len(pins) == 0 || pins[0].Title != "Shell" {
		t.Fatalf("gas station: %+v", pins)
	}
	for _, q := range []string{"bathroom", "restrooms", "public restroom", "nearest toilet", "bathrooms near me"} {
		if pins = find(q); len(pins) == 0 || pins[0].Type != "Toilet" {
			t.Fatalf("%s: %+v", q, pins)
		}
	}
	in := m.PlacesIn(la-0.02, lo-0.02, la+0.02, lo+0.02, 14, 100)
	if len(in) != 5 {
		t.Fatalf("in view: %+v", in)
	}
	for _, p := range in {
		if p.Name == "Starbucks" && distanceKM(p.Lat, p.Lon, la, lo) > 0.01 && distanceKM(p.Lat, p.Lon, la+0.003, lo+0.002) > 0.01 {
			t.Fatalf("drawn where the set says: %+v", p)
		}
	}
}

func TestDrinkingWaterSearchAndRoute(t *testing.T) {
	dir := t.TempDir()
	const book = "maps_en_test_2026-01"
	mapPath := filepath.Join(dir, book+".zim")
	var tile bytes.Buffer
	tile.WriteString(roadTile([]tileLine{{class: "path", name: "Park Trail", pts: [][2]int{{100, 100}, {3000, 3000}}}},
		[]tileFeature{
			{"Old Fountain", "drinking_water", 600, 600},
			{"Ditch Spring", "spring", 300, 300},
			{"Wash Station", "water_point", 700, 700},
		}))
	pbBytes(&tile, 3, vectorLayer("place", []tileFeature{{"Estes Park", "town", 100, 100}}))
	writeTileZim(t, mapPath, []string{"tiles/14/3383/6184.pbf"}, []string{tile.String()})
	at := func(u int32) [2]float64 {
		return routeLatLon(routePt{3383*routeExtent + u, 6184*routeExtent + u})
	}
	here, fountain, filler := at(130), at(600), at(1800)
	path := filepath.Join(dir, places.DrinkingWaterSet+places.Ext)
	if err := places.Write(path, "US drinking water", []places.Point{
		{Name: "Unnamed fountain", Lat: fountain[0], Lon: fountain[1], Type: places.DrinkingWater, Water: &places.WaterDetails{Date: "2026-05-07"}},
		{Name: "Library Tap", Lat: filler[0], Lon: filler[1], Type: places.BottleFiller, Water: &places.WaterDetails{Date: "2026-05-07", Bottle: "yes", Access: "public", Seasonal: "yes"}},
	}); err != nil {
		t.Fatal(err)
	}
	for _, installed := range []bool{false, true} {
		archives := []ArchiveInfo{{Path: mapPath, Book: book, ItemID: "maps", Item: "Map", Category: "maps"}}
		if installed {
			archives = append(archives, ArchiveInfo{Path: path, Book: places.DrinkingWaterSet, ItemID: places.DrinkingWaterSet, Item: "US drinking water", Category: "places"})
		}
		m := NewManager(filepath.Join(t.TempDir(), "index"), Hooks{
			Archives: func() []ArchiveInfo { return archives },
			Deep:     func() bool { return true },
		})
		m.Start()
		t.Cleanup(m.Close)
		for deadline := time.Now().Add(10 * time.Second); m.Status().Deep < len(archives); time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("not indexed: %+v", m.Status())
			}
		}
		find := func(q string, near *[2]float64) *MapResponse {
			return m.SearchMap(context.Background(), q, MapOptions{Book: book, Near: near, Zoom: 14})
		}
		for _, q := range []string{"drinking water", "water fountain", "water refill", "refill water near me", "drinking water near Estes Park", "water fountains in Estes Park, CO"} {
			r := find(q, &here)
			if !installed {
				if len(r.Pins) != 0 || r.DrinkingWater != "install" {
					t.Fatalf("%s without set: %+v", q, r)
				}
				continue
			}
			if r.DrinkingWater != "results" || len(r.Pins) != 2 || r.Pins[0].Type != places.DrinkingWater || r.Pins[1].Type != places.BottleFiller {
				t.Fatalf("%s: %+v", q, r)
			}
		}
		broad := find("water", &here)
		kinds := map[string]int{}
		for _, p := range broad.Pins {
			kinds[p.Type]++
		}
		if kinds["Spring"] != 1 || kinds["Water point"] != 1 || (kinds[mappedDrinkingWater] == 1) == installed {
			t.Fatalf("water with installed=%t: %+v", installed, broad.Pins)
		}
		if !installed {
			continue
		}
		if r := find("drinking water near A Town That Does Not Exist", &here); r.DrinkingWater != "location" || len(r.Pins) != 0 {
			t.Fatalf("unknown town: %+v", r)
		}
		if r := find("water refill", &[2]float64{63, -153}); r.DrinkingWater != "empty" || len(r.Pins) != 0 {
			t.Fatalf("outside mapped area: %+v", r)
		}
		r := find("bottle fillers near Estes Park", nil)
		if len(r.Pins) != 1 || r.Pins[0].Water == nil || r.Pins[0].Water.Seasonal != "yes" || r.Pins[0].Water.Access != "public" {
			t.Fatalf("bottle fillers: %+v", r)
		}
		p := r.Pins[0]
		if byName := find("Library Tap", &here); len(byName.Pins) == 0 || byName.Pins[0].Water == nil {
			t.Fatalf("find by name: %+v", byName)
		}
		if list := m.PlacesIn(here[0]-0.03, here[1]-0.03, here[0]+0.03, here[1]+0.03, 14, 100); len(list) != 2 || list[0].Water == nil {
			t.Fatalf("water layer: %+v", list)
		}
		route, err := m.Route(context.Background(), book, "trail", [][2]float64{here, {p.Lat, p.Lon}}, nil)
		if err != nil || len(route.Gaps) != 0 || route.Meters < 100 {
			t.Fatalf("route to refill: %+v %v", route, err)
		}
	}
}
