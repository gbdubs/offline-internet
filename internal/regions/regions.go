// Package regions selects geographic features for offline collections.
package regions

import (
	"errors"
	"math"
)

// Zone uses the coverage planner's [latitude, longitude] and kilometer units.
type Zone struct {
	Type    string       `json:"type"`
	Points  [][2]float64 `json:"points"`
	KM      float64      `json:"km,omitempty"`
	Exclude bool         `json:"exclude,omitempty"`
}

// Rings and boxes below use map order (longitude, latitude).
type point = [2]float64

type shape struct {
	ring    []point
	box     [4]float64
	exclude bool
}

type Filter struct {
	shapes []shape
	Bounds [4]float64 // west, south, east, north of the included regions
}

func extend(b *[4]float64, p point) {
	b[0], b[1], b[2], b[3] = min(b[0], p[0]), min(b[1], p[1]), max(b[2], p[0]), max(b[3], p[1])
}

func New(zones []Zone) (*Filter, error) {
	empty := [4]float64{180, 90, -180, -90}
	f := &Filter{Bounds: empty}
	for _, z := range zones {
		for _, p := range z.Points {
			if !(math.Abs(p[0]) <= 85 && math.Abs(p[1]) <= 180) {
				return nil, errors.New("invalid region coordinates")
			}
		}
		s := shape{box: empty, exclude: z.Exclude}
		switch {
		case z.Type == "circle" && len(z.Points) == 1 && z.KM > 0 && z.KM <= 3000:
			// Match circleOf in the planner.
			lat, lon := z.Points[0][0], z.Points[0][1]
			dy := z.KM / 111.32
			dx := dy / math.Cos(lat*math.Pi/180)
			for i := range 48 {
				a := float64(i) * math.Pi / 24
				s.ring = append(s.ring, point{lon + dx*math.Sin(a), lat + dy*math.Cos(a)})
			}
		case z.Type == "polygon" && len(z.Points) >= 3:
			for _, p := range z.Points {
				s.ring = append(s.ring, point{p[1], p[0]})
			}
			// A line or a repeated point is not a region.
			var twiceArea float64
			for i := 2; i < len(s.ring); i++ {
				twiceArea += side(s.ring[0], s.ring[i-1], s.ring[i])
			}
			if twiceArea == 0 {
				return nil, errors.New("draw a polygon with a nonempty area")
			}
		default:
			return nil, errors.New("draw a circle or polygon for regional collections")
		}
		for _, p := range s.ring {
			extend(&s.box, p)
			if !s.exclude {
				extend(&f.Bounds, p)
			}
		}
		f.shapes = append(f.shapes, s)
	}
	if f.Bounds[0] >= f.Bounds[2] || f.Bounds[1] >= f.Bounds[3] {
		return nil, errors.New("choose a region with a nonempty area")
	}
	return f, nil
}

func side(a, b, p point) float64 { return (b[0]-a[0])*(p[1]-a[1]) - (b[1]-a[1])*(p[0]-a[0]) }

func between(a, b, p point) bool {
	return p[0] >= min(a[0], b[0]) && p[0] <= max(a[0], b[0]) && p[1] >= min(a[1], b[1]) && p[1] <= max(a[1], b[1])
}

func inside(r []point, p point) bool {
	if len(r) == 0 {
		return false
	}
	in := false
	a := r[len(r)-1]
	for _, b := range r {
		d := side(a, b, p)
		if d == 0 && between(a, b, p) {
			return true
		}
		if (a[1] > p[1]) != (b[1] > p[1]) && (d > 0) == (b[1] > a[1]) {
			in = !in
		}
		a = b
	}
	return in
}

func overlaps(a, b [4]float64) bool {
	return a[0] <= b[2] && a[1] <= b[3] && a[2] >= b[0] && a[3] >= b[1]
}

func (f *Filter) Contains(lat, lon float64) bool {
	keep := false
	for _, s := range f.shapes {
		if overlaps(s.box, [4]float64{lon, lat, lon, lat}) && inside(s.ring, point{lon, lat}) {
			if s.exclude {
				return false
			}
			keep = true
		}
	}
	return keep
}

func segmentBox(a, b point) [4]float64 {
	return [4]float64{min(a[0], b[0]), min(a[1], b[1]), max(a[0], b[0]), max(a[1], b[1])}
}

func (s shape) crosses(r []point) bool {
	a := r[len(r)-1]
	for _, b := range r {
		box := segmentBox(a, b)
		if overlaps(s.box, box) {
			c := s.ring[len(s.ring)-1]
			for _, d := range s.ring {
				if overlaps(box, segmentBox(c, d)) && side(a, b, c)*side(a, b, d) <= 0 && side(c, d, a)*side(c, d, b) <= 0 {
					return true
				}
				c = d
			}
		}
		a = b
	}
	return false
}

// Intersects keeps whole features touching the selection. Features entirely
// inside an exclusion are omitted. Rings use the even-odd rule for holes.
func (f *Filter) Intersects(box [4]float64, rings [][]point) bool {
	keep := false
	for _, s := range f.shapes {
		if !overlaps(s.box, box) || (keep && !s.exclude) {
			continue
		}
		// Without a crossing, a single vertex tells whether a ring is
		// entirely inside the region. Test the opposite direction too
		// for a small region surrounded by a large feature.
		hit := false
		for _, r := range rings {
			if len(r) == 0 {
				continue
			}
			if inside(s.ring, r[0]) != s.exclude || s.crosses(r) {
				// An inclusion needs one point inside. An exclusion
				// must contain every ring without crossing its edges.
				hit = true
				break
			}
			if !s.exclude && inside(r, s.ring[0]) {
				hit = !hit
			}
		}
		if s.exclude && !hit {
			return false
		}
		if !s.exclude && hit {
			keep = true
		}
	}
	return keep
}

// Tile selects XYZ tiles at each zoom, including the overview levels.
func (f *Filter) Tile(z, x, y int) bool {
	n := math.Ldexp(1, z)
	w, e := float64(x)*360/n-180, float64(x+1)*360/n-180
	if w > f.Bounds[2] || e < f.Bounds[0] {
		return false
	}
	lat := func(v int) float64 { return math.Atan(math.Sinh(math.Pi*(1-2*float64(v)/n))) * 180 / math.Pi }
	s, t := lat(y+1), lat(y)
	return f.Intersects([4]float64{w, s, e, t}, [][]point{{{w, s}, {w, t}, {e, t}, {e, s}}})
}
