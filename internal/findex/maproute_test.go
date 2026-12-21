package findex

import (
	"bytes"
	"context"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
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
	g := newRouteGraph(load)
	a, _ := g.snap(routeUnits(ll(100, 200, 1000, 1010)[0], ll(100, 200, 1000, 1010)[1]), routeModes["trail"], maxSnapM)
	b, _ := g.snap(routeUnits(ll(101, 200, 2900, 2050)[0], ll(101, 200, 2900, 2050)[1]), routeModes["trail"], maxSnapM)
	if a == nil || b == nil || a.name != "Ridge Trail" {
		t.Fatalf("snap: %+v %+v", a, b)
	}
	pts, edges, err := g.search(context.Background(), a, b, routeModes["trail"], time.Now().Add(5*time.Second), nil, nil)
	if err != nil || pts == nil {
		t.Fatalf("no route: %v", err)
	}
	px := 0.0
	names := map[string]bool{}
	for _, e := range edges {
		px += float64(e.meters)
		names[g.names[e.name]] = true
	}
	want := (1036 + 3096 + 2900) / ppm(int32(200*routeExtent)) // down the ridge, along the lake, into the next tile
	if math.Abs(px-want) > want*0.02 || !names["Ridge Trail"] || !names["Lake Trail"] {
		t.Fatalf("route %.0f m, want %.0f: %v", px, want, names)
	}
	// Driving can't use footpaths.
	if p, _, _ := g.search(context.Background(), a, b, routeModes["drive"], time.Now().Add(5*time.Second), nil, nil); p != nil {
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
		if p.Type == mappedDrinkingWater {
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
		routeLatLon(routePt{3383*routeExtent + 150, 6184*routeExtent + 150}), routeLatLon(routePt{3383*routeExtent + 2900, 6184*routeExtent + 2900})}, nil)
	if err != nil || len(got.Gaps) != 0 || got.Meters < 100 || got.Parts[0].Name != "Bear Lake Trail" {
		t.Fatalf("route: %+v %v", got, err)
	}
}

// routeManager serves routes from a map archive holding the given tiles.
func routeManager(t *testing.T, tiles map[string]string) *Manager {
	t.Helper()
	var urls, data []string
	for u := range tiles {
		urls = append(urls, u)
	}
	slices.Sort(urls)
	for _, u := range urls {
		data = append(data, tiles[u])
	}
	path := filepath.Join(t.TempDir(), "maps_en_test_2026-01.zim")
	writeTileZim(t, path, urls, data)
	z, err := zim.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { z.Close() })
	return &Manager{indexes: map[string]*archiveIndex{"m": {zim: z}}}
}

func TestMajorStreetMap(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "maps_en_test.zim")
	tile := roadTile([]tileLine{{class: "primary", name: "High Road", pts: [][2]int{{0, 256}, {4096, 256}}}}, nil)
	if err := zim.Write(path, zim.Book{Main: "index.html", Metadata: map[string]string{"ArkMapZoom": "11"}, Items: []zim.Item{
		{Path: "index.html", Mime: "text/html", Data: []byte("map")},
		{Path: "tiles/11/1000/1000.pbf", Mime: "application/x-protobuf", Data: []byte(tile)},
	}}); err != nil {
		t.Fatal(err)
	}
	z, err := zim.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	names := tileNames([]byte(tile), 1000, 1000, z.MapZoom(), nil)
	if len(names) != 1 || names[0].x != 128000 || names[0].y != 128008 {
		t.Fatalf("street positions: %+v", names)
	}
	if _, docs, _, _, err := BuildStreets(t.Context(), z, dir, BuildOptions{}); err != nil || docs != 1 {
		t.Fatalf("indexed %d streets: %v", docs, err)
	}
	m := &Manager{indexes: map[string]*archiveIndex{"m": {zim: z}}}
	at := func(x int32) [2]float64 { return routeLatLon(routePt{x*routeExtent + 2048, 8000*routeExtent + 2048}) }
	r, err := m.Route(t.Context(), "m", "drive", [][2]float64{at(8001), at(8005)}, nil)
	if err != nil || len(r.Gaps) != 0 || r.Guidance != "overview" || len(r.Parts) != 1 || r.Parts[0].Name != "High Road" {
		t.Fatalf("route: %+v %v", r, err)
	}

	// The detailed tile also contains the highway, drawn a few units
	// further south. The two editions should connect at its edge.
	local := routeManager(t, map[string]string{
		"tiles/14/8001/8000.pbf": roadTile([]tileLine{{class: "primary", name: "Local Road", pts: [][2]int{{0, 2055}, {4096, 2055}}}}, nil),
		"tiles/14/8007/8000.pbf": roadTile(nil, nil),
	})
	m.indexes["m"].info.StreetZoom = zim.MajorStreetZoom
	m.indexes["local"] = local.indexes["m"]
	m.indexes["local"].info.StreetZoom = 14
	for _, tc := range []struct {
		book string
		x    int32
		name string
	}{
		{"m", 8001, "Local Road"}, {"local", 8005, "High Road"}, {"local", 8007, ""},
	} {
		p := at(tc.x)
		s, err := m.SnapToRoad(tc.book, "drive", p[0], p[1])
		if err != nil || s.Name != tc.name {
			t.Errorf("snap from %s at %d: %+v, %v", tc.book, tc.x, s, err)
		}
	}
	r, err = m.Route(t.Context(), "local", "drive", [][2]float64{at(8001), at(8005)}, nil)
	if err != nil || len(r.Gaps) > 0 || r.Guidance != "overview" || len(r.Parts) < 2 || r.Parts[0].Name != "Local Road" || r.Parts[len(r.Parts)-1].Name != "High Road" {
		t.Fatalf("crossing tile boundary: %+v %v", r, err)
	}
	end := routeLatLon(routePt{8001*routeExtent + 3000, 8000*routeExtent + 2055})
	r, err = m.Route(t.Context(), "m", "drive", [][2]float64{at(8001), end}, nil)
	if err != nil || len(r.Gaps) > 0 || r.Guidance != "shape" {
		t.Fatalf("local trip: %+v %v", r, err)
	}
}

func TestLongRoutesKeepToMainRoads(t *testing.T) {
	// A highway across four overview tiles. Only the two at the ends have
	// detailed tiles; between them the highway is only in the overview, drawn
	// a few pixels off, with a bridge dropped and an end short of the edge,
	// as overview tiles are.
	const cy, y14 = 511, 511*16 + 8
	tiles := map[string]string{}
	road := func(pts ...[2]int) tileLine {
		return tileLine{class: "motorway", name: "Test Motorway", pts: [][2]int(pts)}
	}
	for _, cx := range []int{600, 603} {
		for i := 0; i < 16; i++ {
			tiles[fmt.Sprintf("tiles/14/%d/%d.pbf", cx*16+i, y14)] = roadTile([]tileLine{road([2]int{0, 2048}, [2]int{4096, 2048})}, nil)
		}
	}
	const y10 = (8*4096+2048)/16 + 5
	tiles[fmt.Sprintf("tiles/10/601/%d.pbf", cy)] = roadTile([]tileLine{road([2]int{0, y10}, [2]int{4096, y10})}, nil)
	tiles[fmt.Sprintf("tiles/10/602/%d.pbf", cy)] = roadTile([]tileLine{road([2]int{0, y10}, [2]int{2000, y10}), road([2]int{2030, y10}, [2]int{4090, y10})}, nil)
	m := routeManager(t, tiles)
	at := func(cx int) [2]float64 {
		return routeLatLon(routePt{int32(cx*coarseSize + coarseSize/2 + 2048), int32(y14*routeExtent + 2048)})
	}
	r, err := m.Route(context.Background(), "m", "drive", [][2]float64{at(600), at(603)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := distanceKM(at(600)[0], at(600)[1], at(603)[0], at(603)[1]) * 1000
	if r.Guidance != "overview" || len(r.Segments) != 1 || r.Segments[0].Guidance != "overview" || len(r.Gaps) != 0 || math.Abs(r.Meters-want) > want*0.02 || r.Parts[0].Name != "Test Motorway" {
		t.Fatalf("a long way follows the highway through the overview tiles: %.0f m, want %.0f: %+v", r.Meters, want, r)
	}
	if r.Millis > 5000 {
		t.Fatalf("took %d ms", r.Millis)
	}
}

func TestManyStops(t *testing.T) {
	m := routeManager(t, map[string]string{"tiles/14/8000/8000.pbf": roadTile([]tileLine{
		{class: "minor", name: "Main Street", pts: [][2]int{{0, 1000}, {4096, 1000}}},
	}, nil)})
	stops := make([][2]float64, 120)
	for i := range stops {
		stops[i] = routeLatLon(routePt{int32(8000*routeExtent + 100 + i*30), 8000*routeExtent + 1000})
	}
	r, err := m.Route(t.Context(), "m", "walk", stops, nil)
	if err != nil || len(r.Gaps) != 0 || len(r.Segments) != len(stops)-1 {
		t.Fatalf("route through %d stops: %v %+v", len(stops), err, r)
	}
}

func TestClosedRoads(t *testing.T) {
	// Two streets joined at both ends: closing one sends the way along the other.
	m := routeManager(t, map[string]string{"tiles/14/8000/8000.pbf": roadTile([]tileLine{
		{class: "minor", name: "North Street", pts: [][2]int{{0, 1000}, {4096, 1000}}},
		{class: "minor", name: "South Street", pts: [][2]int{{0, 3000}, {4096, 3000}}},
		{class: "minor", name: "West Street", pts: [][2]int{{500, 1000}, {500, 3000}}},
		{class: "minor", name: "East Street", pts: [][2]int{{3500, 1000}, {3500, 3000}}},
	}, nil)})
	ll := func(x, y int) [2]float64 {
		return routeLatLon(routePt{int32(8000*routeExtent + x), int32(8000*routeExtent + y)})
	}
	closure := func(x, y int, meters float64) RouteClosure {
		p := ll(x, y)
		return RouteClosure{Lat: p[0], Lon: p[1], Meters: meters}
	}
	stops := [][2]float64{ll(800, 1000), ll(3200, 1000)}
	route := func(closed ...RouteClosure) *RouteResult {
		r, err := m.Route(context.Background(), "m", "drive", stops, closed)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	names := func(r *RouteResult) string {
		var out []string
		for _, p := range r.Parts {
			out = append(out, p.Name)
		}
		return strings.Join(out, ", ")
	}
	if r := route(); r.Guidance != "shape" || names(r) != "North Street" || r.Avoided != 0 || r.Provider != "zim" || len(r.Segments) != 1 || r.Segments[0].Guidance != "shape" {
		t.Fatalf("open: %s %+v", names(r), r)
	}
	r := route(closure(2000, 1000, 30))
	if names(r) != "North Street, West Street, South Street, East Street, North Street" || r.Avoided != 1 || len(r.Gaps) != 0 {
		t.Fatalf("around a closed road: %s %+v", names(r), r)
	}
	for i, point := range [][2]float64{stops[0], ll(500, 1000), ll(500, 3000), ll(3500, 3000), ll(3500, 1000)} {
		if seg := r.Segments[0]; seg.Points[seg.Parts[i].Index] != point {
			t.Fatalf("segment part %d should begin at %v", i, point)
		}
		if got := r.Points[r.Parts[i].Index]; got != point {
			t.Fatalf("part %d begins at %v, want %v", i, got, point)
		}
	}
	// Starting inside a closed area, the way leaves it rather than being blocked.
	if r := route(closure(1000, 1000, 400)); len(r.Gaps) != 0 || r.Guidance != "none" || r.Segments[0].Guidance != "none" || r.Inside != 1 || r.Avoided != 0 {
		t.Fatalf("from inside a closed area: %+v", r)
	}
	if r := route(closure(2000, 1000, 30), closure(2000, 3000, 30)); r.Guidance != "none" || len(r.Blocked) != 1 || len(r.Gaps) != 1 || r.Segments[0].Guidance != "none" {
		t.Fatalf("no way left: %+v", r)
	}
}

func TestHighwayNumbers(t *testing.T) {
	for _, c := range [][3]string{{"70", "us-interstate", "I-70"}, {"6", "us-highway", "US 6"}, {"99", "us-state", "Route 99"}, {"M6", "gb-motorway", "M6"}, {"US 36 EXPR", "", "US 36 EXPR"}, {"", "us-interstate", ""}} {
		if got := refName(c[0], c[1]); got != c[2] {
			t.Errorf("refName(%q, %q) = %q, want %q", c[0], c[1], got, c[2])
		}
	}
}

func TestStreetMapOffRoadStops(t *testing.T) {
	m := routeManager(t, map[string]string{"tiles/14/8000/8000.pbf": roadTile([]tileLine{
		{class: "minor", name: "Main", pts: [][2]int{{0, 1000}, {4096, 1000}}},
		{class: "service", name: "Isolated", pts: [][2]int{{2200, 1150}, {3200, 1150}}},
		{class: "motorway", name: "Freeway", pts: [][2]int{{0, 1230}, {4096, 1230}}},
	}, nil)})
	at := func(x, y int32) [2]float64 {
		return routeLatLon(routePt{8000*routeExtent + x, 8000*routeExtent + y})
	}
	// Direct distance along one segment, even with a nearby freeway and an
	// isolated driveway. The off-road distance is not part of driving distance.
	for _, y := range []int32{1000, 1200} {
		stops := [][2]float64{at(1600, 1000), at(2600, y)}
		r, err := m.Route(t.Context(), "m", "drive", stops, nil)
		if err != nil || len(r.Gaps) != 0 || len(r.Points) != 2 || r.Points[1][0] != at(2600, 1000)[0] || r.Parts[0].Name != "Main" ||
			r.Meters < 590 || r.Meters > 600 || len(r.SnapMeters) != 2 || (y == 1200 && r.SnapMeters[1] < 100) {
			t.Fatalf("y=%d: %v %+v", y, err, r)
		}
	}
	r, err := m.Route(t.Context(), "m", "drive", [][2]float64{at(1600, 1000), at(2600, 1150)}, nil)
	if err != nil || len(r.Gaps) != 1 || r.Guidance != "none" {
		t.Fatalf("relocated a pin placed on a disconnected road: %v %+v", err, r)
	}
}

func TestInteriorSnapOneWay(t *testing.T) {
	line := roadLine{pts: []routePt{{100, 1000}, {4000, 1000}}, class: rcMinor, oneway: 1}
	g := newRouteGraph(func(x, y int) []roadLine {
		if x == 0 && y == 0 {
			return []roadLine{line}
		}
		return nil
	})
	mode := routeModes["drive"]
	a, _ := g.snap(routePt{1000, 1000}, mode, maxSnapM)
	b, _ := g.snap(routePt{2000, 1000}, mode, maxSnapM)
	until := time.Now().Add(time.Second)
	if p, _, err := g.search(t.Context(), a, b, mode, until, nil, nil); err != nil || len(p) != 2 {
		t.Fatalf("missing direct connection %v: %v", p, err)
	}
	if p, _, err := g.search(t.Context(), b, a, mode, until, nil, nil); err != nil || p != nil {
		t.Fatalf("drove against a one-way arrow %v: %v", p, err)
	}
}

func TestHikeFromTown(t *testing.T) {
	m := routeManager(t, map[string]string{"tiles/14/8000/8000.pbf": roadTile([]tileLine{
		{class: "minor", name: "Town", pts: [][2]int{{0, 1000}, {2000, 1000}}},
		{class: "path", name: "Trail", pts: [][2]int{{2000, 1000}, {4000, 1000}}},
		{class: "service", name: "Private", extra: map[string]string{"foot": "no"}, pts: [][2]int{{0, 1050}, {2000, 1050}}},
	}, nil)})
	at := func(x, y int32) [2]float64 {
		return routeLatLon(routePt{8000*routeExtent + x, 8000*routeExtent + y})
	}
	r, err := m.Route(t.Context(), "m", "trail", [][2]float64{at(200, 1050), at(3800, 1000)}, nil)
	if err != nil || len(r.Gaps) != 0 || len(r.Parts) != 2 || r.Parts[0].Name != "Town" || r.Parts[1].Name != "Trail" ||
		r.SnapMeters[0] < 25 || !strings.Contains(strings.Join(r.Warnings, " "), "pedestrian access") {
		t.Fatalf("trail access: %v %+v", err, r)
	}
}
