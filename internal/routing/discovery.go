package routing

import (
	"bytes"
	"context"
	"math"
	"slices"
	"strings"
)

type Place struct {
	Name   string   `json:"name"`
	Kind   string   `json:"kind"`
	Point  Point    `json:"point"`
	Source string   `json:"source"`
	Ahead  float64  `json:"ahead"`
	Offset float64  `json:"offset"`
	Added  *float64 `json:"added,omitempty"`
	Insert int      `json:"insert"`
}

var alias = map[string]string{
	"fuel": "gas station", "supermarket": "groceries", "convenience": "groceries",
	"camp_site": "camping", "drinking_water": "water", "charging_station": "charging",
	"cafe": "coffee", "coffee": "cafe", "toilets": "restroom bathroom", "restroom": "toilets bathroom",
}

func matches(q, kind, name string) bool {
	kind = strings.ToLower(kind)
	if strings.HasPrefix(kind, "address") && len(q) > 0 && q[0] >= '0' && q[0] <= '9' {
		// 200 Bannock must not locate 1200 Bannock.
		number, _, _ := strings.Cut(q, " ")
		house, _, _ := strings.Cut(strings.ToLower(name), " ")
		return number == house && strings.HasPrefix(strings.ToLower(name), q)
	}
	return strings.Contains(strings.ToLower(kind+" "+alias[strings.Split(kind, " (")[0]]+" "+name), q) || q == "fuel" && strings.Contains(kind, "gas station")
}

// MatchesKind distinguishes a category hit (including aliases like coffee
// for cafe) from a name that happens to contain the search string.
func (p Place) MatchesKind(q string) bool {
	kind, _, _ := strings.Cut(p.Kind, " (")
	return matches(strings.ToLower(q), kind, "")
}

// Scan only place shards intersecting the requested area. Intersections
// require identical OSM nodes on both named ways, never a line crossing.
func Places(ctx context.Context, dir string, active []Tile, query string, near *Point, route *graph) ([]Place, error) {
	if route != nil {
		// Only search ahead, even when the graph includes earlier approach samples.
		return places(ctx, dir, active, query, near, route.opt.Stops, route.radius, 0)
	}
	return MapPlaces(ctx, dir, active, query, near, 30)
}

// MapPlaces collects enough candidates for the requested map result list.
func MapPlaces(ctx context.Context, dir string, active []Tile, query string, near *Point, limit int) ([]Place, error) {
	return places(ctx, dir, active, query, near, nil, 0, max(30, limit))
}

// PreviewAlong uses the displayed path, without loading a road network or
// computing detours. Only a full search can determine where to insert a stop.
func PreviewAlong(ctx context.Context, dir string, active []Tile, path []Point, extra []Place, query string) ([]Place, error) {
	found, err := places(ctx, dir, active, query, nil, path, 0, 0)
	if err != nil {
		return nil, err
	}
	trip := &Result{Segments: []Segment{{Points: path}}}
	list := Along(ctx, nil, trip, Options{}, append(found, extra...), query)
	return list[:min(7, len(list))], ctx.Err()
}

func places(ctx context.Context, dir string, active []Tile, query string, near *Point, path []Point, radius float64, limit int) ([]Place, error) {
	q := strings.ToLower(strings.TrimSpace(query))
	if len(q) < 2 {
		return nil, nil
	}
	a, b, junction := strings.Cut(strings.ReplaceAll(q, " and ", " & "), " & ")
	out := []Place{}
	if near != nil {
		slices.SortStableFunc(active, func(a, b Tile) int { return compare(dist(a.center(), *near), dist(b.center(), *near)) })
	}
	// Compressed shards are small enough to scan. Avoid decoding every
	// coordinate array when looking up a pair of road names.
	skip := func(line []byte) bool {
		if !junction || bytes.ContainsRune(line, '\\') {
			return false
		}
		text := strings.ToLower(string(line))
		return !strings.Contains(text, a) && !strings.Contains(text, b)
	}
	seen := map[int64]string{}
	version := ""
	for _, t := range active {
		if (junction && t.Layer != "roads") || (!junction && t.Layer != "places") {
			continue
		}
		if err := ctx.Err(); err != nil {
			return out, err
		}
		if path != nil && !nearPath(t.center(), path, radius+dist(t.center(), Point{t.Bounds[0], t.Bounds[1]})+2000) {
			continue
		}
		if version != t.Version {
			clear(seen)
			version = t.Version
		}
		err := scan(ctx, t.file(dir), skip, func(r record) error {
			source := "OSM • " + t.Version
			if junction {
				name := strings.ToLower(r.Tags["name"])
				if name == "" || !strings.Contains(name, a) && !strings.Contains(name, b) {
					return nil
				}
				for _, p := range r.Path {
					if n := seen[p[0]]; n != "" && n != name && ((strings.Contains(n, a) && strings.Contains(name, b)) || (strings.Contains(n, b) && strings.Contains(name, a))) {
						out = append(out, Place{Name: query, Kind: "shared road node", Point: p.point(), Source: source})
					} else {
						seen[p[0]] = name
					}
				}
			} else if matches(q, r.Kind, r.Name) {
				kind := r.Kind
				if r.Node[0] < 0 {
					kind += " (approximate building point)"
				}
				out = append(out, Place{Name: r.Name, Kind: kind, Point: r.Node.point(), Source: source})
			}
			return nil
		})
		if err != nil {
			return out, err
		}
		if limit > 0 && len(out) >= limit || len(out) > 5000 {
			break
		}
	}
	if near != nil {
		slices.SortStableFunc(out, func(a, b Place) int {
			// Prefer recorded points over perimeter estimates for an
			// exact address within the same neighborhood.
			rank := func(p Place) float64 {
				d := dist(p.Point, *near)
				if strings.EqualFold(p.Name, query) && strings.HasPrefix(p.Kind, "address (approximate") {
					d += 100
				}
				return d
			}
			return compare(rank(a), rank(b))
		})
	}
	return out, nil
}
func compare(a, b float64) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

// Along projects candidates onto the selected path, then recomputes the
// entire remaining trip with each shortlisted stop inserted. An unreachable
// place never receives a travel-time estimate.
func Along(ctx context.Context, g *graph, r *Result, o Options, places []Place, query string) []Place {
	var list []Place
	seen := map[Point]bool{}
	for _, p := range places {
		if ctx.Err() != nil {
			break
		}
		if !matches(strings.ToLower(query), p.Kind, p.Name) || seen[p.Point] {
			continue
		}
		seen[p.Point] = true
		p.Offset = math.Inf(1)
		ahead := 0.
		for i, s := range r.Segments {
			for j, b := range s.Points[1:] {
				a := s.Points[j]
				q, d := project(p.Point, a, b)
				if d < p.Offset {
					p.Ahead, p.Offset, p.Insert = ahead+dist(a, q), d, i+1
				}
				ahead += dist(a, b)
			}
		}
		if p.Offset < 2000 && p.Ahead > 0 {
			list = append(list, p)
		}
	}
	slices.SortStableFunc(list, func(a, b Place) int { return compare(a.Offset, b.Offset) })
	list = list[:min(12, len(list))]
	if g != nil {
		for i, p := range list {
			if ctx.Err() != nil {
				break
			}
			trial := o
			trial.Alternatives = false
			trial.Stops = slices.Insert(slices.Clone(o.Stops), p.Insert, p.Point)
			if tr, err := g.route(ctx, trial); err == nil && tr.SnapMeters[p.Insert] <= 25 {
				added := max(0, tr.Minutes-r.Minutes)
				list[i].Added = &added
			}
		}
	}
	slices.SortStableFunc(list, func(a, b Place) int {
		if a.Added == nil && b.Added == nil {
			return compare(a.Offset, b.Offset)
		}
		if a.Added == nil {
			return 1
		}
		if b.Added == nil {
			return -1
		}
		return compare(*a.Added, *b.Added)
	})
	return list
}
