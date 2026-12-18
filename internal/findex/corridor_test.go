package findex

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/places"
)

func TestPlacesAlong(t *testing.T) {
	// A long trip, a turn, a sparse final leg, and more stops than the
	// interactive detour shortlist. The diagonal shortcut must not match.
	var path [][2]float64
	var pts []places.Point
	for i := 0; i <= 200; i++ {
		path = append(path, [2]float64{40, -105 + float64(i)/10})
		if i%10 == 0 {
			pts = append(pts, places.Point{Name: fmt.Sprintf("Stop %d", i), Type: "Toilet", Lat: 40.01, Lon: path[i][1]})
		}
	}
	path = append(path, [2]float64{30, -85})
	pts = append(pts, places.Point{Name: "Last", Type: "Toilet", Lat: 30.15, Lon: -85.01},
		places.Point{Name: "Duplicate", Type: "Toilet", Lat: 30.15, Lon: -85.01},
		places.Point{Name: "Wrong kind", Type: "Gas station", Lat: 40, Lon: -103},
		places.Point{Name: "Shortcut", Type: "Toilet", Lat: 35, Lon: -95},
		places.Point{Name: "Too far", Type: "Toilet", Lat: 40.02, Lon: -104})
	file := filepath.Join(t.TempDir(), "points.places")
	if err := places.Write(file, "Test", pts); err != nil {
		t.Fatal(err)
	}
	m := &Manager{indexes: map[string]*archiveIndex{}}
	if _, err := m.PlacesAlong(t.Context(), path, "restrooms"); err == nil || !strings.Contains(err.Error(), "Public restrooms") {
		t.Fatal(err)
	}
	m.indexes["test"] = &archiveIndex{info: ArchiveInfo{Path: file, ItemID: "places-restrooms", Item: "Restrooms"}}
	for _, q := range []string{"public bathrooms", "restrooms", "toilets"} {
		got, err := m.PlacesAlong(t.Context(), path, q)
		if err != nil || len(got) != 22 {
			t.Fatalf("%s: %v %+v", q, err, got)
		}
		for i, p := range got {
			if i > 0 && p.Ahead <= got[i-1].Ahead || p.Offset < .8 || p.Offset > 1.2 || p.Source != "Restrooms" {
				t.Fatal(p)
			}
		}
		if got[21].Ahead < 2700 {
			t.Fatal(got[21])
		}
	}
	water := filepath.Join(t.TempDir(), "water.places")
	if err := places.Write(water, "Water", []places.Point{
		{Name: "Fountain", Type: places.DrinkingWater, Lat: 40, Lon: -100},
		{Name: "Refill", Type: places.BottleFiller, Lat: 40, Lon: -99},
	}); err != nil {
		t.Fatal(err)
	}
	m.indexes["water"] = &archiveIndex{info: ArchiveInfo{Path: water, ItemID: places.DrinkingWaterSet}}
	for q, n := range map[string]int{"drinking water": 2, "bottle refill": 1} {
		if got, err := m.PlacesAlong(t.Context(), path, q); err != nil || len(got) != n {
			t.Fatal(q, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.PlacesAlong(ctx, path, "restrooms"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
