package findex

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/gbdubs/offline-internet/internal/places"
)

// RoutePlace measures progress and proximity in km along the drawn route.
// Neither distance estimates the detour to reach the place by road.
type RoutePlace struct {
	PlacePoint
	Ahead, Offset float64
}

// PlacesAlong searches the full path, including the interiors of long segments.
// Unlike interactive detour suggestions, a saved map needs every matching pin.
func (m *Manager) PlacesAlong(ctx context.Context, path [][2]float64, category string) ([]RoutePlace, error) {
	q := parseMapQuery(category)
	words := slices.DeleteFunc(wordsOf(q.words), func(w string) bool { return fillerWords[w] })
	wanted, n := categoryKinds(words)
	var dataset string
	if location, bottlesOnly, ok := drinkingWaterQuery(q); ok && len(location) == 0 {
		dataset = places.DrinkingWaterSet
		wanted = map[uint8]bool{featureByLabel(places.DrinkingWater): !bottlesOnly, featureByLabel(places.BottleFiller): true}
	} else if n == 0 || n != len(words) {
		return nil, fmt.Errorf("unknown place category %q. Use a category like restrooms or gas stations", category)
	} else if publicSpringQuery(q) {
		dataset = places.PublicSpringsSet
		wanted = map[uint8]bool{featureByLabel(places.PublicSpring): true}
	} else if wanted[featureByLabel("Toilet")] {
		dataset = "places-restrooms"
	}
	if len(path) < 2 || len(path) > 200000 {
		return nil, errors.New("choose a shorter connected route with at least two points")
	}
	// Index each segment in the places grid cells touched by its padded
	// bounding box. The grid uses the same Mercator projection as routePt.
	segments := map[uint32][]int{}
	points := make([]routePt, len(path))
	km := make([]float64, len(path))
	for i, p := range path {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		points[i] = routeUnits(p[0], p[1])
		if i == 0 {
			continue
		}
		prev := path[i-1]
		km[i] = km[i-1] + distanceKM(prev[0], prev[1], p[0], p[1])
		lat := max(math.Abs(prev[0]), math.Abs(p[0]))
		if lat > 85 || math.Abs(p[1]-prev[1]) > 180 || km[i] > 30000 {
			return nil, errors.New("route outside supported search area")
		}
		// Allow for changing scale, rounding and a 2 km radius.
		pad := int32(math.Ceil(2.1 * (1 << routeZoom) * routeExtent / (40075 * math.Cos(lat*math.Pi/180))))
		a, b := points[i-1], points[i]
		for x := max(0, min(a.x, b.x)-pad) / coarseSize; x <= (max(a.x, b.x)+pad)/coarseSize; x++ {
			for y := max(0, min(a.y, b.y)-pad) / coarseSize; y <= (max(a.y, b.y)+pad)/coarseSize; y++ {
				key := cellKey(uint32(x), uint32(y))
				segments[key] = append(segments[key], i)
			}
		}
	}
	var out []RoutePlace
	seen := map[[2]float64]bool{}
	available := false
	for _, set := range m.placesSets() {
		if isLands(set.info.Path) || dataset != "" && set.info.ItemID != dataset {
			continue
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		g := set.placesGrid()
		if g == nil {
			return nil, fmt.Errorf("could not read %s", set.label())
		}
		if !slices.ContainsFunc(g.kind, func(f uint8) bool { return wanted[f] }) {
			continue
		}
		available = true
		for key, ids := range segments {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			for _, i := range g.cells[key] {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
				rec := g.rec[i]
				if !wanted[g.kind[rec]] {
					continue
				}
				lat, lon := round5(float64(g.lat[i])), round5(float64(g.lon[i]))
				pos := [2]float64{lat, lon}
				if seen[pos] {
					continue
				}
				p := routeUnits(lat, lon)
				best := int64(math.MaxInt64)
				var nearest routePt
				var segment int
				for _, j := range ids {
					d, q := pointSeg(p, points[j-1], points[j])
					if d < best {
						best, nearest, segment = d, q, j
					}
				}
				ll := routeLatLon(nearest)
				offset := distanceKM(lat, lon, ll[0], ll[1])
				if offset <= 2 {
					start := path[segment-1]
					ahead := km[segment-1] + distanceKM(start[0], start[1], ll[0], ll[1])
					seen[pos] = true
					out = append(out, RoutePlace{PlacePoint: PlacePoint{Name: g.names[rec], Type: featureTypes[g.kind[rec]].label, Lat: lat, Lon: lon, Source: set.label()}, Ahead: ahead, Offset: offset})
					if len(out) > 4999 {
						return nil, errors.New("over 4,999 matching places. Request a shorter stretch to fit one map")
					}
				}
			}
		}
	}
	if !available {
		if wanted[featureByLabel("Toilet")] {
			return nil, errors.New("install Public restrooms in Get Content and let it finish indexing")
		}
		return nil, fmt.Errorf("no indexed Places dataset for %q. Check Get Content and indexing", category)
	}
	slices.SortFunc(out, func(a, b RoutePlace) int {
		return cmp.Or(cmp.Compare(a.Ahead, b.Ahead), cmp.Compare(a.Offset, b.Offset), cmp.Compare(a.Lat, b.Lat), cmp.Compare(a.Lon, b.Lon))
	})
	return out, ctx.Err()
}
