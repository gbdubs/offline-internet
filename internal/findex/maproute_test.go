package findex

import (
	"bytes"
	"context"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type tileLine struct {
	class, name string
	pts         [][2]int
	extra       map[string]string
}

func lineLayer(name string, lines []tileLine, points []tileFeature) []byte {
	var l bytes.Buffer
	pbBytes(&l, 1, []byte(name))
	pbVarint(&l, 5<<3)
	pbVarint(&l, 4096)
	var keys, vals []string
	idx := func(list *[]string, s string) uint64 {
		for i, v := range *list {
			if v == s {
				return uint64(i)
			}
		}
		*list = append(*list, s)
		return uint64(len(*list) - 1)
	}
	zz := func(v int) uint64 { return uint64((v << 1) ^ (v >> 63)) }
	feature := func(tags map[string]string, kind uint64, geom []uint64) {
		var t, g, f bytes.Buffer
		for k, v := range tags {
			pbVarint(&t, idx(&keys, k))
			pbVarint(&t, idx(&vals, v))
		}
		for _, x := range geom {
			pbVarint(&g, x)
		}
		pbBytes(&f, 2, t.Bytes())
		pbVarint(&f, 3<<3)
		pbVarint(&f, kind)
		pbBytes(&f, 4, g.Bytes())
		pbBytes(&l, 2, f.Bytes())
	}
	for _, ln := range lines {
		tags := map[string]string{"class": ln.class}
		if ln.name != "" {
			tags["name"] = ln.name
		}
		for k, v := range ln.extra {
			tags[k] = v
		}
		geom := []uint64{1<<3 | 1, zz(ln.pts[0][0]), zz(ln.pts[0][1]), uint64(len(ln.pts)-1)<<3 | 2}
		for i := 1; i < len(ln.pts); i++ {
			geom = append(geom, zz(ln.pts[i][0]-ln.pts[i-1][0]), zz(ln.pts[i][1]-ln.pts[i-1][1]))
		}
		feature(tags, 2, geom)
	}
	for _, p := range points {
		feature(map[string]string{"class": p.class, "subclass": p.class, "name": p.name}, 1, []uint64{1<<3 | 1, zz(p.px), zz(p.py)})
	}
	for _, k := range keys {
		pbBytes(&l, 3, []byte(k))
	}
	for _, v := range vals {
		var x bytes.Buffer
		pbBytes(&x, 1, []byte(v))
		pbBytes(&l, 4, x.Bytes())
	}
	return l.Bytes()
}

func roadTile(lines []tileLine, pois []tileFeature) string {
	var t bytes.Buffer
	pbBytes(&t, 3, lineLayer("transportation", lines, nil))
	var named []tileLine
	for _, l := range lines {
		if l.name != "" {
			named = append(named, l)
		}
	}
	pbBytes(&t, 3, lineLayer("transportation_name", named, nil))
	pbBytes(&t, 3, lineLayer("poi", nil, pois))
	return t.String()
}

func TestJunctionsAndRoutes(t *testing.T) {
	lines := tileRoads([]byte(roadTile([]tileLine{
		{class: "path", name: "Lake Trail", pts: [][2]int{{0, 2048}, {4096, 2048}}},
		{class: "minor", name: "Pine Road", pts: [][2]int{{2048, 0}, {2048, 4096}}},
		{class: "path", name: "Ridge Trail", pts: [][2]int{{1000, 1000}, {1000, 2046}}}, // ends on the Lake Trail
		{class: "minor", name: "High Bridge", pts: [][2]int{{3000, 0}, {3000, 4096}}, extra: map[string]string{"brunnel": "bridge"}},
	}, nil)), 100, 200)
	shared := func(a, b string) bool {
		pts := map[routePt]bool{}
		for _, l := range lines {
			if l.name == a {
				for _, p := range l.pts {
					pts[p] = true
				}
			}
		}
		for _, l := range lines {
			if l.name == b {
				for _, p := range l.pts {
					if pts[p] {
						return true
					}
				}
			}
		}
		return false
	}
	if !shared("Lake Trail", "Pine Road") || !shared("Lake Trail", "Ridge Trail") {
		t.Fatalf("crossing lines must meet: %+v", lines)
	}
	if shared("Lake Trail", "High Bridge") {
		t.Fatal("a bridge doesn't meet the path beneath it")
	}

	// Two tiles side by side: the trail continues across the edge.
	tiles := map[[2]int][]roadLine{
		{100, 200}: lines,
		{101, 200}: tileRoads([]byte(roadTile([]tileLine{{class: "path", name: "Lake Trail", pts: [][2]int{{0, 2048}, {3000, 2048}}}}, nil)), 101, 200),
	}
	load := func(x, y int) []roadLine { return tiles[[2]int{x, y}] }
	ll := func(tx, ty, px, py int) [2]float64 {
		return routeLatLon(routePt{int32(tx*routeExtent + px), int32(ty*routeExtent + py)})
	}
	g := newRouteGraph(load, ll(100, 200, 0, 0)[0])
	a, _ := g.snap(routeUnits(ll(100, 200, 1000, 1010)[0], ll(100, 200, 1000, 1010)[1]), routeModes["trail"], maxSnapM)
	b, _ := g.snap(routeUnits(ll(101, 200, 2900, 2050)[0], ll(101, 200, 2900, 2050)[1]), routeModes["trail"], maxSnapM)
	if a == nil || b == nil || a.name != "Ridge Trail" {
		t.Fatalf("snap: %+v %+v", a, b)
	}
	pts, edges, err := g.search(context.Background(), a, b, routeModes["trail"], time.Now().Add(5*time.Second))
	if err != nil || pts == nil {
		t.Fatalf("no route: %v", err)
	}
	px := 0.0
	names := map[string]bool{}
	for _, e := range edges {
		px += float64(e.meters)
		names[g.names[e.name]] = true
	}
	want := (1036 + 3096 + 2900) / g.ppm // down the ridge, along the lake, into the next tile
	if math.Abs(px-want) > want*0.02 || !names["Ridge Trail"] || !names["Lake Trail"] {
		t.Fatalf("route %.0f m, want %.0f: %v", px, want, names)
	}
	// Driving can't use footpaths.
	if p, _, _ := g.search(context.Background(), a, b, routeModes["drive"], time.Now().Add(5*time.Second)); p != nil {
		t.Fatal("drove along a footpath")
	}
}

func TestTrailsFeaturesAndNearby(t *testing.T) {
	dir := t.TempDir()
	mapPath := filepath.Join(dir, "maps_en_test_2026-01.zim")
	var tile bytes.Buffer
	tile.WriteString(roadTile([]tileLine{
		{class: "path", name: "Bear Lake Trail", pts: [][2]int{{100, 100}, {3000, 3000}}},
		{class: "minor", name: "Bear Lake Trail", pts: [][2]int{{200, 3900}, {900, 3900}}}, // a street sharing the name
	}, []tileFeature{{"Hidden Spring", "drinking_water", 500, 500}, {"", "drinking_water", 600, 600}, {"Moraine Camp", "camp_site", 700, 700}}))
	pbBytes(&tile, 3, vectorLayer("place", []tileFeature{{"Estes Park", "town", 300, 300}}))
	pbBytes(&tile, 3, lineLayer("transportation_name", []tileLine{{class: "path", name: "Continental Trail", pts: [][2]int{{0, 0}, {50, 50}}}}, nil))
	writeTileZim(t, mapPath, []string{"tiles/14/3383/6184.pbf"}, []string{tile.String()})
	m := NewManager(filepath.Join(dir, "index"), Hooks{
		Archives: func() []ArchiveInfo {
			return []ArchiveInfo{{Path: mapPath, Book: "maps_en_test_2026-01", ItemID: "maps", Item: "Map", Category: "maps"}}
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
	find := func(q string, opt MapOptions) *MapResponse {
		opt.Book = "maps_en_test_2026-01"
		return m.SearchMap(context.Background(), q, opt)
	}
	r := find("Bear Lake Trail", MapOptions{})
	if len(r.Pins) < 2 || r.Pins[0].Kind != "trail" {
		t.Fatalf("the footpath comes first when asked for a trail: %+v", r.Pins)
	}
	if r = find("Moraine Camp", MapOptions{}); len(r.Pins) == 0 || r.Pins[0].Type != "Campsite" {
		t.Fatalf("campsite: %+v", r.Pins)
	}
	la, lo := streetLatLon(3383*unitsPerTile+4, 6184*unitsPerTile+4)
	r = find("water", MapOptions{Near: &[2]float64{la, lo}, Zoom: 14})
	n := 0
	for _, p := range r.Pins {
		if p.Type == "Water" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("both water sources, named or not, are nearby: %+v", r.Pins)
	}
	if r = find("campsite Estes Park", MapOptions{}); len(r.Pins) == 0 || !strings.Contains(r.Pins[0].Title, "Moraine") {
		t.Fatalf("near a named town: %+v", r.Pins)
	}
	// Routes read the map's own tiles.
	got, err := m.Route(context.Background(), "maps_en_test_2026-01", "trail", [][2]float64{
		routeLatLon(routePt{3383*routeExtent + 150, 6184*routeExtent + 150}), routeLatLon(routePt{3383*routeExtent + 2900, 6184*routeExtent + 2900})})
	if err != nil || len(got.Gaps) != 0 || got.Meters < 100 || got.Parts[0].Name != "Bear Lake Trail" {
		t.Fatalf("route: %+v %v", got, err)
	}
}
