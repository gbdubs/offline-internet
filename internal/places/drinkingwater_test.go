package places

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func waterFixture(t *testing.T) ([]byte, waterRegion) {
	t.Helper()
	raw, err := os.ReadFile("testdata/drinking-water.json")
	if err != nil {
		t.Fatal(err)
	}
	r, err := readWaterRegion(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	return raw, r
}

func TestDrinkingWaterExtraction(t *testing.T) {
	_, r := waterFixture(t)
	// The same objects appear in neighboring extracts. Object kinds have independent IDs.
	pts, err := collectDrinkingWater(func(int, string) (waterRegion, error) { return r, nil })
	if err != nil || len(pts) != 3 {
		t.Fatalf("points: %+v, %v", pts, err)
	}
	path := filepath.Join(t.TempDir(), DrinkingWaterSet+Ext)
	if err := Write(path, "US drinking water", pts); err != nil {
		t.Fatal(err)
	}
	got := map[float64]Point{}
	if _, err := Read(path, func(p Point) { got[p.Lat] = p }); err != nil {
		t.Fatal(err)
	}
	if p := got[40]; p.Name != DrinkingWater || p.Type != DrinkingWater || p.Water == nil || p.Water.Access != "" || p.Water.Date != "2026-05-07" {
		t.Fatalf("unnamed fountain: %+v", p)
	}
	p := got[40.01]
	want := WaterDetails{Date: "2026-05-07", Access: "public", Bottle: "yes", Seasonal: "yes", Fee: "no", Hours: "08:00-17:00", Wheelchair: "limited"}
	if p.Name != "Park Tap" || p.Type != BottleFiller || p.Water == nil || *p.Water != want {
		t.Fatalf("seasonal bottle filler: %+v (%+v)", p, p.Water)
	}
	if p := got[40.02]; p.Type != DrinkingWater || p.Water == nil || p.Water.Access != "permissive" || p.Water.Bottle != "no" {
		t.Fatalf("explicit water at a restroom: %+v", p)
	}
}

func TestDrinkingWaterIncompleteRefresh(t *testing.T) {
	raw, before := waterFixture(t)
	if _, err := readWaterRegion(bytes.NewReader(bytes.Replace(raw, []byte(`"total": "10"`), []byte(`"total": "11"`), 1))); err == nil {
		t.Fatal("accepted an incomplete response")
	}
	if _, err := readWaterRegion(bytes.NewReader(bytes.Replace(raw, []byte(`"osm3s":`), []byte(`"remark": "timed out", "osm3s":`), 1))); err == nil {
		t.Fatal("accepted a timed-out response")
	}
	after := before
	after.Elements = after.Elements[:2]
	if err := checkWaterCounts(0, before, after); err == nil || !strings.Contains(err.Error(), "suspicious count change") {
		t.Fatalf("count drop: %v", err)
	}
	dir, cache := t.TempDir(), t.TempDir()
	for i := range waterRegions {
		if i == 2 {
			continue
		}
		if err := os.WriteFile(filepath.Join(cache, fmt.Sprintf("osm-drinking-water-%d.json", i)), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, DrinkingWaterSet+Ext)
	if err := Write(file, "Last good set", []Point{{Name: "Tap", Lat: 40, Lon: -105, Type: DrinkingWater}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := Distill(ctx, dir, cache, []string{DrinkingWaterSet}); err == nil {
		t.Fatal("missing region should prevent publishing")
	}
	if title, err := Read(file, func(Point) {}); err != nil || title != "Last good set" {
		t.Fatalf("last good set: %q %v", title, err)
	}
}

func TestDrinkingWaterDetailsAreOptional(t *testing.T) {
	path := filepath.Join(t.TempDir(), "mixed"+Ext)
	want := []Point{
		{Name: "Spring", Lat: 40, Lon: -105, Type: "Spring"},
		{Name: "Tap", Lat: 40, Lon: -105, Type: DrinkingWater, Water: &WaterDetails{Date: "2026-05-07"}},
	}
	if err := Write(path, "Mixed", want); err != nil {
		t.Fatal(err)
	}
	n := 0
	_, err := Read(path, func(p Point) {
		if n >= len(want) || p.Name != want[n].Name || (p.Water == nil) != (want[n].Water == nil) {
			t.Errorf("unexpected point: %+v", p)
		}
		n++
	})
	if err != nil || n != len(want) {
		t.Fatalf("got %d points: %v", n, err)
	}
}
