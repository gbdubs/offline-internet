package routing

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// Synthetic network. IDs encode connectivity independently of coordinates.
func fixture(o Options, points []Point, links ...[3]int) *graph {
	g := newGraph(o)
	g.provider = "roads"
	for i, p := range points {
		g.node(int64(i+1), p).loaded = true
	}
	for _, l := range links {
		g.link(g.nodes[int64(l[0])], g.nodes[int64(l[1])], int64(l[2]), tags{"highway": "residential", "name": fmt.Sprintf("Street %d", l[2]), "oneway": "yes"}, nil)
	}
	return g
}
func TestApproach(t *testing.T) {
	pts := []Point{{0, 0}, {0, .001}, {-.001, .001}, {0, .002}, {-.001, .002}}
	for _, mode := range []string{"bike", "drive"} {
		o := Options{Mode: mode, Stops: pts[:3]}
		g := fixture(o, pts, [3]int{1, 2, 10}, [3]int{2, 3, 20}, [3]int{2, 4, 30}, [3]int{4, 5, 40}, [3]int{5, 3, 50})
		g.rules[10] = []rule{{At: 2, To: 20, Tags: tags{"restriction": "no_right_turn", "except": "bicycle"}}}
		r, err := g.route(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		want := 5
		if mode == "bike" {
			want = 3
		}
		if len(r.Points) != want || len(r.Segments) != 2 {
			t.Fatalf("%s: %+v", mode, r)
		}
		if mode == "bike" {
			m := r.Segments[1].Maneuvers
			if len(m) != 1 || m[0].Index != 0 || m[0].Type != "right" || m[0].Instruction != "Turn right onto Street 20" {
				t.Fatalf("boundary decision: %+v", m)
			}
		}
		o.Approach = pts[:1]
		o.Stops = pts[1:3]
		r, err = g.route(t.Context(), o)
		if err != nil || len(r.Points) != want-1 || len(r.Segments) != 1 {
			t.Fatalf("replan: %v %+v", err, r)
		}
	}
}
func TestTurnaroundAtStop(t *testing.T) {
	a, b, c := Point{0, 0}, Point{0, .001}, Point{0, .002}
	makeRoad := func(o Options) *graph {
		g := fixture(o, []Point{a, b, c})
		road := tags{"highway": "residential"}
		g.link(g.nodes[1], g.nodes[2], 10, road, nil)
		g.link(g.nodes[2], g.nodes[3], 10, road, nil)
		return g
	}
	for _, stop := range []Point{b, {0, .0005}} {
		o := Options{Mode: "walk", Stops: []Point{a, stop, a}}
		g := makeRoad(o)
		r, err := g.route(t.Context(), o)
		if err != nil || !slices.Equal(r.Points, o.Stops) || len(r.Segments) != 2 {
			t.Fatalf("turnaround at %v: %v %+v", stop, err, r)
		}
		if m := r.Segments[1].Maneuvers; len(m) != 1 || m[0].Index != 0 || m[0].Type != "u-turn" {
			t.Fatalf("return instructions at %v: %+v", stop, m)
		}
		o.Approach, o.Stops = o.Stops[:1], o.Stops[1:]
		r, err = makeRoad(o).route(t.Context(), o)
		if err != nil || !slices.Equal(r.Points, o.Stops) {
			t.Fatalf("replan at %v: %v %+v", stop, err, r)
		}
	}
	o := Options{Mode: "drive", Stops: []Point{a, b, a}}
	g := makeRoad(o)
	g.rules[10] = []rule{{At: 2, To: 10, Tags: tags{"restriction": "no_u_turn"}}}
	r, err := g.route(t.Context(), o)
	if err != nil || !slices.Equal(r.Points, []Point{a, b, c, b, a}) {
		t.Fatalf("restricted turnaround: %v %+v", err, r)
	}
}

func TestViaOnly(t *testing.T) {
	p := []Point{{0, 0}, {0, .001}, {0, .002}, {0, .003}, {0, .004}, {.001, .003}}
	o := Options{Mode: "drive", Stops: []Point{p[0], p[2], p[4]}}
	g := fixture(o, p, [3]int{1, 2, 10}, [3]int{2, 3, 20}, [3]int{3, 4, 20}, [3]int{4, 5, 30}, [3]int{4, 6, 40}, [3]int{6, 5, 50})
	g.rules[10] = []rule{{Via: []int64{20}, To: 40, Tags: tags{"restriction": "only_left_turn"}}}
	g.via[20] = true
	r, err := g.route(t.Context(), o)
	if err != nil || !slices.Contains(r.Points, p[5]) {
		t.Fatalf("left the via way illegally: %+v %v", r, err)
	}
	g.rules[10][0].Tags["restriction"] = "no_left_turn"
	r, err = g.route(t.Context(), o)
	if err != nil || slices.Contains(r.Points, p[5]) {
		t.Fatal("no turn", err)
	}
}
func TestBridgeClosureAndTimeout(t *testing.T) {
	p := []Point{{0, -.002}, {0, .002}, {-.002, 0}, {.002, 0}, {.002, .002}}
	o := Options{Mode: "drive", Stops: []Point{p[0], p[3]}}
	g := fixture(o, p, [3]int{1, 2, 1}, [3]int{3, 4, 2})
	if _, err := g.route(t.Context(), o); !errors.Is(err, errPath) {
		t.Fatal("connected a bridge or disconnected island", err)
	}
	o.Closed = []Closure{{Point{0, 0}, 10}}
	o.Stops[1] = p[1]
	g = fixture(o, p, [3]int{1, 2, 1}, [3]int{1, 5, 2}, [3]int{5, 2, 3})
	r, err := g.route(t.Context(), o)
	if err != nil || !slices.Contains(r.Points, p[4]) || r.Avoided != 1 {
		t.Fatal("closure", err, r)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err = g.route(ctx, o); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
}
func TestDividedFuel(t *testing.T) {
	// Eastbound lanes 1 -> 2 -> 3. Return west to fuel via 4,5,6.
	p := []Point{{0, 0}, {0, .002}, {0, .004}, {.0001, .004}, {.0001, .002}, {.0001, 0}, {0, .006}}
	o := Options{Mode: "drive", Stops: []Point{p[0], p[2], p[6]}}
	g := fixture(o, p, [3]int{1, 2, 10}, [3]int{2, 3, 10}, [3]int{3, 4, 11}, [3]int{4, 5, 12}, [3]int{5, 6, 12}, [3]int{6, 1, 13}, [3]int{3, 7, 10})
	r, err := g.route(t.Context(), o)
	if err != nil {
		t.Fatal(err)
	}
	found := Along(t.Context(), g, r, o, []Place{{Name: "Station", Kind: "fuel", Point: p[4]}, {Name: "West", Kind: "fuel", Point: Point{.005, .002}}}, "fuel")
	if len(found) != 2 || found[0].Added == nil || *found[0].Added < 1.5 || found[0].Insert != 1 || found[1].Added != nil {
		t.Fatalf("detours %+v", found)
	}
}
func TestProfile(t *testing.T) {
	g := newGraph(Options{Mode: "drive", Departure: time.Date(2026, 12, 14, 15, 30, 0, 0, time.UTC)})
	g.zone = time.FixedZone("MST", -7*3600)
	road := tags{"highway": "residential", "access:conditional": "no @ (Mo-Fr 08:00-10:00)"}
	if g.allowed(road, false) {
		t.Fatal("local morning restriction")
	}
	g.opt.Departure = g.opt.Departure.Add(3 * time.Hour)
	if !g.allowed(road, false) || g.access(tags{"barrier": "bollard"}, "") {
		t.Fatal("access")
	}
	road["junction"] = "roundabout"
	if g.allowed(road, true) {
		t.Fatal("reverse roundabout")
	}
	road["oneway"] = "-1"
	if !g.allowed(road, true) || g.allowed(road, false) {
		t.Fatal("reverse one-way")
	}
}
func TestOneWayPrecedence(t *testing.T) {
	for _, tc := range []struct {
		mode              string
		road              tags
		forward, backward bool
	}{
		{"drive", tags{"oneway:motor_vehicle": "yes"}, true, false},
		{"drive", tags{"oneway:vehicle": "yes"}, true, false},
		{"drive", tags{"oneway:motor_vehicle": "-1", "oneway:vehicle": "yes"}, false, true},
		{"drive", tags{"oneway:motorcar": "no", "oneway:motor_vehicle": "yes"}, true, true},
		{"drive", tags{"oneway:motor_vehicle:conditional": "-1 @ (Mo 08:00-10:00)", "oneway": "yes"}, false, true},
		{"drive", tags{"oneway:motor_vehicle:conditional": "no @ (Tu)", "oneway:vehicle": "yes"}, true, false},
		{"bike", tags{"oneway:vehicle": "-1"}, false, true},
		{"bike", tags{"oneway:bicycle": "no", "oneway:vehicle": "yes"}, true, true},
		{"walk", tags{"oneway:vehicle": "yes", "oneway": "yes"}, true, true},
	} {
		g := newGraph(Options{Mode: tc.mode, Departure: time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)})
		tc.road["highway"] = "residential"
		if f, b := g.allowed(tc.road, false), g.allowed(tc.road, true); f != tc.forward || b != tc.backward {
			t.Errorf("%s %v: forward=%t backward=%t", tc.mode, tc.road, f, b)
		}
	}
}

func TestLoadApproachCorridor(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "tiles"), 0755); err != nil {
		t.Fatal(err)
	}
	// The previous samples lie west of the short remaining leg, in a separate tile.
	west := Tile{ID: "roads_0_0", Layer: "roads", Version: "2026-12-01", Bounds: [4]float64{0, 0, .01, .01}}
	east := Tile{ID: "roads_0_1", Layer: "roads", Version: west.Version, Bounds: [4]float64{0, .01, .01, .1}}
	road := tags{"highway": "residential"}
	for tile, path := range map[Tile][]location{
		west: {{1, 0, 0}, {2, 0, 50000}},
		east: {{2, 0, 50000}, {3, 0, 150000}, {4, 0, 500000}, {5, 0, 510000}},
	} {
		f, err := os.Create(tile.file(dir))
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		if err := json.NewEncoder(z).Encode(record{Way: 10, Path: path, Tags: road}); err != nil {
			t.Fatal(err)
		}
		if err := z.Close(); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
	o := Options{Mode: "drive", Approach: []Point{{0, 0}, {0, .005}}, Stops: []Point{{0, .05}, {0, .051}}}
	_, r, err := Load(t.Context(), dir, []Tile{west, east}, o)
	if err != nil || !slices.Equal(r.Points, o.Stops) || len(r.Segments) != 1 || len(r.SnapMeters) != 2 {
		t.Fatalf("replan across tiles: %v %+v", err, r)
	}
	west.Zone, east.Zone = "UTC", "America/Denver"
	if _, _, err := Load(t.Context(), dir, []Tile{west, east}, o); !ExceedsDetail(err) {
		t.Fatalf("expected a time zone limit, got %v", err)
	}
	if !ExceedsDetail(errLarge) || ExceedsDetail(errPath) || ExceedsDetail(context.Canceled) {
		t.Fatal("only detail limits allow estimating the trip on a street map")
	}
}

func TestActivation(t *testing.T) {
	dir := t.TempDir()
	inbox := filepath.Join(dir, "inbox")
	os.MkdirAll(inbox, 0755)
	path := filepath.Join(inbox, "roads_0_0.gz")
	f, _ := os.Create(path)
	z := gzip.NewWriter(f)
	if err := json.NewEncoder(z).Encode(record{Way: 1, Tags: tags{"highway": "residential"}, Path: []location{{1, 0, 0}, {2, 0, 10000}}}); err != nil {
		t.Fatal(err)
	}
	z.Close()
	f.Close()
	b, _ := os.ReadFile(path)
	tile := Tile{ID: "roads_0_0", Zone: "UTC", Version: "2026-12-01", Bounds: [4]float64{0, 0, .1, .1}, Layer: "roads", SHA: fmt.Sprintf("%x", sha256.Sum256(b)), Size: int64(len(b))}
	p, err := Quote(dir, nil, []Tile{tile}, []string{tile.ID, tile.ID})
	if err != nil || p.Download != tile.Size || p.Fits(1, 1e9) || p.Fits(1e9, 1) {
		t.Fatal(p, err)
	}
	if err := p.Install(t.Context(), dir, nil); err != nil {
		t.Fatal(err)
	}
	active, err := Installed(dir)
	if err != nil || len(active) != 1 {
		t.Fatal(err)
	}
	update := tile
	update.Version = "2026-12-02"
	p, _ = Quote(dir, active, []Tile{update}, []string{tile.ID})
	if p.Peak != 2*tile.Size || p.After != tile.Size {
		t.Fatal(p)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err = p.Install(canceled, dir, active); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	os.WriteFile(path, []byte("bad"), 0644)
	if err = p.Install(t.Context(), dir, active); err == nil {
		t.Fatal("accepted corrupt file")
	}
	got, _ := Installed(dir)
	if !slices.Equal(got, active) {
		t.Fatal("working version replaced")
	}
	o := Options{Mode: "drive", Stops: []Point{{0, 0}, {0, .001}}}
	if _, r, err := Load(t.Context(), dir, got, o); err != nil || r.Guidance != "turns" || len(r.Maneuvers) != 0 {
		t.Fatal(r, err)
	}
	if _, _, err := Load(t.Context(), dir, nil, o); !errors.Is(err, ErrMissing) {
		t.Fatal(err)
	}
	// A newer snapshot whose file is unavailable must not prevent trying
	// another complete snapshot. An explicit provider still stays fixed.
	if _, r, err := Load(t.Context(), dir, []Tile{update, tile}, o); err != nil || r.Version != tile.Version {
		t.Fatalf("working snapshot skipped: %+v %v", r, err)
	}
	o.Provider = "rd5"
	if _, _, err := Load(t.Context(), dir, got, o); !errors.Is(err, ErrMissing) {
		t.Fatal("switched an explicit provider", err)
	}
	o.Provider = ""
	o.Mode = "walk"
	o.Stops = slices.Repeat(o.Stops, 51)
	if _, r, err := Load(t.Context(), dir, got, o); err != nil || len(r.Segments) != len(o.Stops)-1 {
		t.Fatalf("route through %d stops: %v %+v", len(o.Stops), err, r)
	}
	if err := rd5(t.Context(), path, tile, nil); err == nil {
		t.Fatal("corrupt RD5")
	}
}

func TestOnlyTurnWithClosedVia(t *testing.T) {
	p := []Point{{0, 0}, {0, .001}, {0, .002}, {.001, .001}}
	o := Options{Mode: "drive", Stops: []Point{p[0], p[3]}, Closed: []Closure{{Point{0, .0015}, 10}}}
	g := fixture(o, p, [3]int{1, 2, 10}, [3]int{2, 3, 20}, [3]int{2, 4, 30})
	g.rules[10] = []rule{{Via: []int64{20}, To: 40, Tags: tags{"restriction": "only_straight_on"}}}
	if _, err := g.route(t.Context(), o); !errors.Is(err, errPath) {
		t.Fatalf("closed via allowed an illegal exit: %v", err)
	}
}

func TestInvalidLocalUpdate(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "places.gz")
	for _, tc := range []struct {
		zone string
		p    location
	}{
		{"Invalid/Timezone", location{1, 0, 0}},
		{"UTC", location{1, 10000000, 0}},
	} {
		f, err := os.Create(path)
		if err != nil {
			t.Fatal(err)
		}
		z := gzip.NewWriter(f)
		if err := json.NewEncoder(z).Encode(record{Node: tc.p, Name: "Market", Kind: "shop"}); err != nil {
			t.Fatal(err)
		}
		z.Close()
		f.Close()
		st, _ := os.Stat(path)
		if err := verify(t.Context(), path, Tile{Layer: "places", Size: st.Size(), Zone: tc.zone, Bounds: [4]float64{0, 0, .1, .1}}); err == nil {
			t.Fatal("invalid pack accepted")
		}
	}
}

func TestAddressNumbers(t *testing.T) {
	if matches("200 bannock", "address", "1200 Bannock Street") || !matches("1200 bannock", "address", "1200 Bannock Street") {
		t.Fatal("wrong building number")
	}
}

func TestOffRoadSnap(t *testing.T) {
	road := []Point{{0, 0}, {0, .01}}
	o := Options{Mode: "drive", Stops: []Point{road[0], {.002, .01}}}
	run := func() (*Result, error) {
		return fixture(o, road, [3]int{1, 2, 1}).route(t.Context(), o)
	}
	if r, err := run(); err != nil || r.SnapMeters[1] < 200 || !slices.Contains(r.Warnings, "Check the connection from the road to your pin.") {
		t.Fatal(r, err)
	}
	o.Stops[1] = Point{.006, .01}
	if _, err := run(); err == nil {
		t.Fatal("exceeded pin snap radius")
	}
}

func TestRoutePriority(t *testing.T) {
	pts := []Point{{0, 0}, {.0007, .001}, {0, .002}}
	for _, mode := range []string{"drive", "bike"} {
		route := func(priority string) *Result {
			o := Options{Mode: mode, Stops: []Point{pts[0], pts[2]}, Priority: priority}
			g := fixture(o, pts)
			direct, detour := "service", "primary"
			if mode == "bike" {
				direct, detour = "primary", "cycleway"
			}
			g.link(g.nodes[1], g.nodes[3], 1, tags{"highway": direct}, nil)
			g.link(g.nodes[1], g.nodes[2], 2, tags{"highway": detour}, nil)
			g.link(g.nodes[2], g.nodes[3], 2, tags{"highway": detour}, nil)
			r, err := g.route(t.Context(), o)
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		short, fast, suggested := route("short"), route("fast"), route("")
		if short.Meters >= suggested.Meters || fast.Minutes > short.Minutes || (mode == "drive" && fast.Minutes >= short.Minutes) {
			t.Fatalf("%s: short %+v, fast %+v, suggested %+v", mode, short, fast, suggested)
		}
	}
}

func TestAlongCategoryNames(t *testing.T) {
	path := []Point{{0, 0}, {0, .01}}
	trip := &Result{Segments: []Segment{{Points: path}}}
	places := []Place{
		{Name: "A", Kind: "cafe (approximate building point)", Point: Point{0, .002}},
		{Name: "B", Kind: "toilets", Point: Point{0, .003}},
		{Name: "C", Kind: "fuel", Point: Point{0, .004}},
	}
	for query, want := range map[string]string{"Coffee": "A", "Restroom": "B", "Gas": "C"} {
		found := Along(t.Context(), nil, trip, Options{}, places, query)
		if len(found) != 1 || found[0].Name != want || found[0].Added != nil {
			t.Fatalf("%s: %+v", query, found)
		}
	}
}

func TestReconnectOffRoadPin(t *testing.T) {
	pts := []Point{{0, 0}, {0, .01}, {.001, .008}, {.001, .01}}
	o := Options{Mode: "drive", Stops: []Point{pts[0], {.0009, .009}}}
	run := func() (*Result, error) {
		g := fixture(o, pts, [3]int{1, 2, 1}, [3]int{3, 4, 2})
		return g.route(t.Context(), o)
	}
	r, err := run()
	if err != nil || r.SnapMeters[1] < 90 || r.Points[len(r.Points)-1][0] != 0 {
		t.Fatal(r, err)
	}
	o.Stops[1] = pts[3]
	if _, err := run(); !errors.Is(err, errPath) {
		t.Fatal("moved an on-road pin", err)
	}
	o.Stops[1] = Point{.0009, .009}
	o.Closed = []Closure{{o.Stops[1], 20}}
	if _, err := run(); err == nil {
		t.Fatal("moved a pin out of a closure")
	}
}

func TestSnapApproach(t *testing.T) {
	pts := []Point{{0, 0}, {0, .001}, {0, .002}}
	o := Options{Mode: "drive", Approach: []Point{pts[0], pts[0], pts[1]}, Stops: []Point{pts[1], {.002, .002}}}
	run := func() (*Result, error) {
		return fixture(o, pts, [3]int{1, 2, 1}, [3]int{2, 3, 2}).route(t.Context(), o)
	}
	if r, err := run(); err != nil || !slices.Equal(r.Points, pts[1:]) || len(r.SnapMeters) != 2 {
		t.Fatal(r, err)
	}
	o.Approach[1] = Point{.002, 0}
	if _, err := run(); err == nil {
		t.Fatal("matched a distant GPS sample")
	}
}
