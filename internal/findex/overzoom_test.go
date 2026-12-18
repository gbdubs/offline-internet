package findex

import (
	"bytes"
	"compress/gzip"
	"slices"
	"testing"
)

func TestOverzoomTile(t *testing.T) {
	raw := roadTile([]tileLine{{class: "primary", name: "High Road", pts: [][2]int{{0, 768}, {4096, 768}}}},
		[]tileFeature{{"Spring", "drinking_water", 700, 800}, {"Camp", "camp_site", 1800, 800}})
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	w.Write([]byte(raw))
	w.Close()
	for _, tile := range [][]byte{[]byte(raw), buf.Bytes()} {
		child := OverzoomTile(tile, 3, 8001, 8001)
		roads := tileRoads(child, 0, 0)
		if len(roads) != 1 || roads[0].name != "High Road" || !slices.Equal(roads[0].pts, []routePt{{0, 2048}, {4096, 2048}}) {
			t.Errorf("roads: %+v", roads)
		}
		pois := tilePOIs(child, 0, 0)
		if len(pois) != 1 || pois[0].name != "Spring" || pois[0].p != (routePt{1504, 2304}) {
			t.Errorf("points: %+v", pois)
		}
		if len(OverzoomTile(tile, 3, 8001, 8002)) != 0 {
			t.Error("features repeated in another child")
		}
	}
}

func TestClipRing(t *testing.T) {
	ring := []routePt{{-500, -500}, {5000, -500}, {5000, 5000}, {-500, 5000}}
	points := clipRing(ring)
	const lo, hi = -tileBuffer, routeExtent + tileBuffer
	want := []routePt{{lo, lo}, {hi, lo}, {hi, hi}, {lo, hi}}
	if len(points) != 4 || !slices.Contains(points, want[0]) {
		t.Fatalf("ring: %v", points)
	}
	start := slices.Index(points, want[0])
	for i, p := range want {
		if points[(start+i)%4] != p {
			t.Fatalf("wrong winding or coordinates: %v", points)
		}
	}
}
