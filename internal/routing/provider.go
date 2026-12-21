package routing

import (
	"bufio"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"time"
)

type location [3]int64

func (l location) point() Point { return Point{float64(l[1]) / 1e7, float64(l[2]) / 1e7} }

type record struct {
	Node       location
	Path       []location
	Way        int64
	Tags       tags
	Rules      []rule
	Name, Kind string
}

func records(ctx context.Context, path string, visit func(record) error) error {
	return scan(ctx, path, nil, visit)
}

func scan(ctx context.Context, path string, skip func([]byte) bool, visit func(record) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer z.Close()
	sc := bufio.NewScanner(z)
	sc.Buffer(nil, 4<<20)
	for sc.Scan() {
		if err := ctx.Err(); err != nil {
			return err
		}
		if skip != nil && skip(sc.Bytes()) {
			continue
		}
		var r record
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			return err
		}
		if r.Node[0] == 0 && len(r.Path) < 2 {
			return errors.New("invalid routing record")
		}
		if err := visit(r); err != nil {
			return err
		}
	}
	return sc.Err()
}

type Provider struct {
	ID       string   `json:"id"`
	Modes    []string `json:"modes"`
	Guidance string   `json:"guidance"`
	load     func(context.Context, string, Tile, *graph) error
}

var Providers = []Provider{
	{"roads", []string{"drive", "bike", "walk", "trail"}, "turns", compact},
	{"rd5", []string{"bike", "walk", "trail"}, "shape", rd5},
}

func compact(ctx context.Context, path string, t Tile, g *graph) error {
	return records(ctx, path, func(r record) error {
		if len(g.nodes) > 600000 {
			return errLarge
		}
		if r.Node[0] != 0 {
			if g.near(r.Node.point(), 0) {
				g.node(r.Node[0], r.Node.point()).tags = r.Tags
			}
			return nil
		}
		if len(r.Rules) > 0 {
			g.rules[r.Way] = r.Rules
			for _, rule := range r.Rules {
				for _, id := range rule.Via {
					g.via[id] = true
				}
			}
		}
		if !g.allowed(r.Tags, false) && !g.allowed(r.Tags, true) {
			return nil
		}
		var a *node
		for _, p := range r.Path {
			if !g.near(p.point(), 0) {
				a = nil
				continue
			}
			b := g.node(p[0], p.point())
			if t.Contains(b.p) {
				b.loaded = true
			}
			if a != nil {
				g.link(a, b, r.Way, r.Tags, nil)
			}
			a = b
		}
		return nil
	})
}

var errZones = errors.New("trip crosses routing time zones")

// ExceedsDetail distinguishes network size and timezone limits from failures
// to find a legal path through the requested stops.
func ExceedsDetail(err error) bool {
	return errors.Is(err, errLarge) || errors.Is(err, errZones)
}

// Unconnected means a detailed search could not establish access. A
// drawing-based estimate in this case is for inspection only.
func Unconnected(err error) bool {
	return errors.Is(err, errPath) || errors.Is(err, errSnap)
}

// Never splice revisions, providers or local time zones. A complete path is
// required even when all pins lie inside covered rectangles.
func Load(ctx context.Context, dir string, active []Tile, o Options) (*graph, *Result, error) {
	start := time.Now()
	if len(o.Stops) < 2 || len(o.Stops) > 100 || len(o.Approach) > 32 {
		return nil, nil, errors.New("invalid number of route points")
	}
	var last error = ErrMissing
	remember := func(err error) {
		// A subsequent size limit must not mask a failed access check.
		if !Unconnected(last) {
			last = err
		}
	}
	for _, provider := range Providers {
		if o.Provider != "" && o.Provider != provider.ID || !slices.Contains(provider.Modes, o.Mode) {
			continue
		}
		versions := map[string][]Tile{}
		for _, t := range active {
			if t.Layer == provider.ID {
				versions[t.Version] = append(versions[t.Version], t)
			}
		}
		var dates []string
		for date := range versions {
			dates = append(dates, date)
		}
		slices.Sort(dates)
		slices.Reverse(dates)
	versionsLoop:
		for _, date := range dates {
			if err := ctx.Err(); err != nil {
				if Unconnected(last) {
					return nil, nil, last
				}
				return nil, nil, err
			}
			tiles := versions[date]
			covers := func(p Point) bool { return slices.ContainsFunc(tiles, func(t Tile) bool { return t.Contains(p) }) }
			if slices.ContainsFunc(o.Stops, func(p Point) bool { return !covers(p) }) || slices.ContainsFunc(o.Approach, func(p Point) bool { return !covers(p) }) {
				continue
			}
			g := newGraph(o)
			g.provider, g.version = provider.ID, date
			zone := ""
			for _, t := range tiles {
				if !g.near(t.center(), dist(t.center(), Point{t.Bounds[0], t.Bounds[1]})*1.1) {
					continue
				}
				if t.Zone != "" && zone != t.Zone {
					if zone != "" {
						remember(errZones)
						continue versionsLoop
					}
					z, err := time.LoadLocation(t.Zone)
					if err != nil {
						remember(err)
						continue versionsLoop
					}
					g.zone = z
					zone = t.Zone
				}
				if err := provider.load(ctx, t.file(dir), t, g); err != nil {
					remember(err)
					continue versionsLoop
				}
			}
			for _, n := range g.nodes {
				if provider.ID == "roads" && !n.loaded {
					n.loaded = covers(n.p)
				}
				if n.tags != nil && !g.access(n.tags, "") {
					n.loaded = false
				}
			}
			r, err := g.route(ctx, o)
			if err == nil {
				r.Millis = time.Since(start).Milliseconds()
				return g, r, nil
			}
			remember(err)
		}
	}
	return nil, nil, last
}
