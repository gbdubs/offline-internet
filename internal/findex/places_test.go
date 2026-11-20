package findex

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/places"
)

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
		vectorTile([]tileFeature{{"Elkhorn Avenue", "minor", 100, 100}}, []tileFeature{{"Estes Park", "town", 300, 300}}),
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
	// By chain name: both nearby stores, at their own positions, nearest first.
	pins := find("starbucks")
	if count(pins, "Starbucks") < 2 || pins[0].Title != "Starbucks" || distanceKM(pins[0].Lat, pins[0].Lon, la, lo) > 0.01 {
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
