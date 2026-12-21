package findex

import (
	"cmp"
	"container/heap"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Routing reads the road and trail shapes already in a map's tiles, so it needs
// nothing extra on the drive. Tiles hold drawing data rather than a road
// network: junctions are worked out from where lines touch and cross, and turn
// restrictions are unknown. Closures are only those the person marked. Results
// are suggestions.
//
// Long routes work the way people plan them: every street near the start and
// the end, and only the main roads in between. Near the stops (and near marked
// closures, so there is a way around them) the graph is built from the detailed
// tiles; elsewhere from the overview tiles, which hold only highways and main
// roads and cover 256 times the area each. The two meet where a road crosses
// the edge between them.

const (
	routeZoom    = 14
	routeExtent  = 4096
	joinPixels   = 5 // lines this close (about 3 m) are treated as touching
	maxRouteTile = 6000
	maxRouteNode = 3_500_000
	routeBudget  = 12 * time.Second
	maxSnapM     = 600

	coarseZoom  = 10 // the overview tiles: motorways, trunk, primary and secondary roads
	coarseShift = routeZoom - coarseZoom
	coarseSize  = routeExtent << coarseShift // one overview tile, in route units
	portBucket  = 1024
	portReach   = 600 // how far apart (about 300 m) the same road may cross the edge of an overview tile
	coarseSlack = 120 // overview lines are simplified, so a closure reaches a little further on them
	insideCost  = 10  // a closed area the route starts or ends in is left (or entered) the shortest way
	mainKM      = 60  // legs longer than this keep to main roads away from their ends,
	localKM     = 12  // taking every road only this near them
)

// Road classes, cheapest to store and compare as small numbers.
const (
	rcMotorway uint8 = iota
	rcTrunk
	rcPrimary
	rcSecondary
	rcTertiary
	rcMinor
	rcService
	rcTrack
	rcPath
	rcCount
)

var roadClasses = map[string]uint8{"motorway": rcMotorway, "trunk": rcTrunk, "primary": rcPrimary, "secondary": rcSecondary, "tertiary": rcTertiary,
	"minor": rcMinor, "service": rcService, "track": rcTrack, "path": rcPath, "pedestrian": rcPath, "busway": rcService}

// routeMode says what each class of road costs, as a speed in km/h. Zero means
// it can't be used. Lower speeds make a road less attractive.
type routeMode struct {
	speed    [rcCount]float64
	travel   float64 // real speed for time estimates, 0 to use speed
	foot     bool
	oneway   bool
	snapTo   [rcCount]bool
	maxFast  float64
	priority string
	// mainRoads lets a long way keep to the main roads away from its ends.
	// Trails don't: they rarely follow main roads.
	mainRoads bool
}

var routeModes = map[string]*routeMode{
	"trail": {speed: [rcCount]float64{0, 0, 1.4, 2, 2.6, 3.2, 3.6, 4.2, 4.5}, travel: 4, foot: true,
		snapTo: [rcCount]bool{rcTrack: true, rcPath: true}, maxFast: 4.5},
	"walk": {speed: [rcCount]float64{0, 1.5, 3, 3.6, 4.2, 5, 4.8, 4.2, 4.6}, travel: 4.8, foot: true,
		snapTo: [rcCount]bool{rcPrimary: true, rcSecondary: true, rcTertiary: true, rcMinor: true, rcService: true, rcTrack: true, rcPath: true}, maxFast: 5, mainRoads: true},
	"drive": {speed: [rcCount]float64{105, 90, 70, 60, 50, 40, 18, 12, 0}, oneway: true,
		snapTo: [rcCount]bool{rcMotorway: true, rcTrunk: true, rcPrimary: true, rcSecondary: true, rcTertiary: true, rcMinor: true, rcService: true, rcTrack: true}, maxFast: 105, mainRoads: true},
}

type routePt struct{ x, y int32 }

type roadLine struct {
	pts      []routePt
	class    uint8
	oneway   int8
	noFoot   bool
	noCar    bool
	overview bool
	raised   bool // a bridge or tunnel doesn't meet what it crosses
	name     string
}

// mvtLines decodes the lines of one tile layer feature.
func mvtLines(g []byte, scale float64, ox, oy int32) [][]routePt {
	var out [][]routePt
	var cur []routePt
	x, y := 0, 0
	next := func() (int, bool) {
		v, n := uvarint(g)
		if n <= 0 {
			return 0, false
		}
		g = g[n:]
		return unzigzag(v), true
	}
	for len(g) > 0 {
		c, n := uvarint(g)
		if n <= 0 {
			break
		}
		g = g[n:]
		id, count := c&7, int(c>>3)
		if id == 7 {
			continue
		}
		for i := 0; i < count; i++ {
			dx, ok1 := next()
			dy, ok2 := next()
			if !ok1 || !ok2 {
				return out
			}
			x, y = x+dx, y+dy
			p := routePt{ox + int32(math.Round(float64(x)*scale)), oy + int32(math.Round(float64(y)*scale))}
			if id == 1 {
				if len(cur) > 1 {
					out = append(out, cur)
				}
				cur = []routePt{p}
			} else {
				cur = append(cur, p)
			}
		}
	}
	if len(cur) > 1 {
		out = append(out, cur)
	}
	return out
}

func uvarint(b []byte) (uint64, int) {
	var v uint64
	for i := 0; i < len(b) && i < 10; i++ {
		v |= uint64(b[i]&0x7f) << (7 * i)
		if b[i] < 0x80 {
			return v, i + 1
		}
	}
	return 0, 0
}

// clipLine keeps the parts of a line inside a tile, ending exactly on its edges
// so they meet the same line in the next tile.
func clipLine(p []routePt, x0, y0 int32) [][]routePt {
	return clipLineBounds(p, x0, y0, routeExtent)
}

func clipLineBounds(p []routePt, x0, y0, size int32) [][]routePt {
	x1, y1 := float64(x0+size), float64(y0+size)
	var out [][]routePt
	var cur []routePt
	flush := func() {
		if len(cur) > 1 {
			out = append(out, cur)
		}
		cur = nil
	}
	for i := 0; i+1 < len(p); i++ {
		ax, ay, bx, by := float64(p[i].x), float64(p[i].y), float64(p[i+1].x), float64(p[i+1].y)
		t0, t1, dx, dy := 0.0, 1.0, bx-ax, by-ay
		ok := true
		for _, e := range [][2]float64{{-dx, ax - float64(x0)}, {dx, x1 - ax}, {-dy, ay - float64(y0)}, {dy, y1 - ay}} {
			if e[0] == 0 {
				ok = ok && e[1] >= 0
				continue
			}
			r := e[1] / e[0]
			if e[0] < 0 {
				t0 = max(t0, r)
			} else {
				t1 = min(t1, r)
			}
		}
		if !ok || t0 > t1 {
			flush()
			continue
		}
		a := routePt{int32(math.Round(ax + t0*dx)), int32(math.Round(ay + t0*dy))}
		b := routePt{int32(math.Round(ax + t1*dx)), int32(math.Round(ay + t1*dy))}
		if len(cur) == 0 || cur[len(cur)-1] != a {
			flush()
			cur = []routePt{a}
		}
		if b != a {
			cur = append(cur, b)
		}
		if t1 < 1 {
			flush()
		}
	}
	flush()
	return out
}

// tileRoads reads the usable lines of a tile and splits them where they meet.
func tileRoads(tile []byte, tx, ty int) []roadLine { return tileRoadsJoin(tile, tx, ty, joinPixels) }

// tileRoadsJoin reads a tile's roads, treating a line that ends within join
// pixels of another as meeting it.
func tileRoadsJoin(tile []byte, tx, ty int, join int32) []roadLine {
	ox, oy := int32(tx*routeExtent), int32(ty*routeExtent)
	var lines []roadLine
	type named struct {
		name  string
		class uint8
		pts   []routePt
	}
	var names []named
	pbFields(gunzipTile(tile), func(f int, _ uint64, layer []byte) {
		if f != 3 {
			return
		}
		var lname string
		var feats, keys [][]byte
		var vals []string
		var nums []int
		extent := routeExtent
		pbFields(layer, func(f int, v uint64, d []byte) {
			switch f {
			case 1:
				lname = string(d)
			case 2:
				feats = append(feats, d)
			case 3:
				keys = append(keys, d)
			case 4:
				s, num := "", 0
				pbFields(d, func(f int, v uint64, x []byte) {
					switch f {
					case 1:
						s = string(x)
					case 4, 5:
						num = int(v)
					case 6:
						num = unzigzag(v)
					}
				})
				vals, nums = append(vals, s), append(nums, num)
			case 5:
				if v > 0 {
					extent = int(v)
				}
			}
		})
		if lname != "transportation" && lname != "transportation_name" {
			return
		}
		scale := float64(routeExtent) / float64(extent)
		for _, ft := range feats {
			var tags, geom []byte
			kind := uint64(0)
			pbFields(ft, func(f int, v uint64, d []byte) {
				switch f {
				case 2:
					tags = d
				case 3:
					kind = v
				case 4:
					geom = d
				}
			})
			if kind != 2 {
				continue
			}
			l := roadLine{}
			class, name, ref, network := "", "", "", ""
			for len(tags) > 0 {
				k, n := uvarint(tags)
				if n == 0 {
					break
				}
				v, m := uvarint(tags[n:])
				if m == 0 {
					break
				}
				tags = tags[n+m:]
				if int(k) >= len(keys) || int(v) >= len(vals) {
					continue
				}
				s := vals[v]
				switch string(keys[k]) {
				case "class":
					class = s
				case "name":
					name = s
				case "ref": // a highway may have only a number
					ref = s
				case "network":
					network = s
				case "brunnel":
					l.raised = s == "bridge" || s == "tunnel"
				case "oneway":
					l.oneway = int8(nums[v])
				case "foot":
					l.noFoot = s == "no" || s == "private"
				case "access":
					l.noCar = s == "no" || s == "private"
					l.noFoot = l.noFoot || s == "no"
				}
			}
			parts := mvtLines(geom, scale, ox, oy)
			if name == "" {
				name = refName(ref, network)
			}
			if lname == "transportation_name" {
				if name != "" {
					c := roadClasses[strings.TrimSuffix(class, "_construction")]
					for _, p := range parts {
						names = append(names, named{name, c, p})
					}
				}
				continue
			}
			c, ok := roadClasses[strings.TrimSuffix(class, "_construction")]
			if !ok || strings.HasSuffix(class, "_construction") {
				continue
			}
			l.class = c
			for _, p := range parts {
				for _, q := range clipLine(p, ox, oy) {
					x := l
					x.pts = q
					lines = append(lines, x)
				}
			}
		}
	})
	splitAtJunctions(lines, join)
	lines = slices.DeleteFunc(lines, func(l roadLine) bool { return len(l.pts) < 2 })
	for i := range lines { // give each line the name lying along it, checked away from junctions
		p := lines[i].pts
		k := 0
		for j := 1; j+1 < len(p); j++ {
			if segLen(p[j], p[j+1]) > segLen(p[k], p[k+1]) {
				k = j
			}
		}
		mid := routePt{(p[k].x + p[k+1].x) / 2, (p[k].y + p[k+1].y) / 2}
		best := int64(144)
		for _, n := range names {
			for j := 0; j+1 < len(n.pts); j++ {
				d, _ := pointSeg(mid, n.pts[j], n.pts[j+1])
				if n.class != lines[i].class {
					d = d*4 + 16 // the same kind of road is the likelier match
				}
				if d < best {
					best, lines[i].name = d, n.name
				}
			}
		}
	}
	return lines
}

// overviewRoads reads an overview tile as if it were a detailed one, then moves
// it into the detailed tiles' units. Overview lines are simplified: a ramp may
// stop several pixels short of the road it joins, and a road a pixel or two
// short of the tile's edge, so both are given more room to meet.
func overviewRoads(tile []byte, tx, ty, zoom int) []roadLine {
	const join, edge = 12, 16 // in the tile's pixels
	shift := routeZoom - zoom
	lines := tileRoadsJoin(tile, 0, 0, join)
	onEdge := func(v int32) int32 {
		if v <= edge {
			return 0
		}
		if v >= routeExtent-edge {
			return routeExtent
		}
		return v
	}
	moved := map[routePt]routePt{}
	for _, l := range lines {
		for _, p := range []routePt{l.pts[0], l.pts[len(l.pts)-1]} {
			if q := (routePt{onEdge(p.x), onEdge(p.y)}); q != p {
				moved[p] = q
			}
		}
	}
	lines = append(lines, bridgeGaps(lines, moved)...)
	size := int32(routeExtent) << shift
	ox, oy := int32(tx)*size, int32(ty)*size
	for i := range lines {
		for j, p := range lines[i].pts {
			if q, ok := moved[p]; ok {
				p = q
			}
			lines[i].pts[j] = routePt{ox + p.x<<shift, oy + p.y<<shift}
		}
	}
	return lines
}

// bridgeGaps joins road ends that face each other across a short gap.
// Overview tiles drop short pieces, such as bridges, so a highway can stop and
// start again a few hundred meters on. A point is an open end when everything
// joined to it lies on one side: the end of a line, or where a line of two
// carriageways merged into one turns back on itself.
func bridgeGaps(lines []roadLine, onEdge map[routePt]routePt) []roadLine {
	const gap = 80 // pixels of the tile: about 600 m at the overview zoom
	next := map[routePt][]routePt{}
	for _, l := range lines {
		for i := 0; i+1 < len(l.pts); i++ {
			next[l.pts[i]] = append(next[l.pts[i]], l.pts[i+1])
			next[l.pts[i+1]] = append(next[l.pts[i+1]], l.pts[i])
		}
	}
	type tip struct {
		p      routePt
		line   int
		dx, dy float64 // the way it is open
	}
	unit := func(a, b routePt) (float64, float64) {
		dx, dy := float64(b.x-a.x), float64(b.y-a.y)
		d := math.Hypot(dx, dy)
		return dx / d, dy / d
	}
	var tips []tip
	seen := map[routePt]bool{}
	for i, l := range lines {
		for _, p := range l.pts {
			if _, edge := onEdge[p]; seen[p] || edge || p.x <= 0 || p.y <= 0 || p.x >= routeExtent || p.y >= routeExtent {
				continue
			}
			seen[p] = true
			var mx, my float64
			for _, q := range next[p] {
				ux, uy := unit(p, q)
				mx, my = mx+ux, my+uy
			}
			m := math.Hypot(mx, my)
			if m == 0 {
				continue
			}
			mx, my = mx/m, my/m
			open := true
			for _, q := range next[p] {
				if ux, uy := unit(p, q); ux*mx+uy*my < 0.5 {
					open = false
				}
			}
			if open {
				tips = append(tips, tip{p, i, -mx, -my})
			}
		}
	}
	faces := func(a, b tip) bool {
		if segLen(a.p, b.p) > gap*gap || lines[a.line].class != lines[b.line].class {
			return false
		}
		ux, uy := unit(a.p, b.p)
		return ux*a.dx+uy*a.dy > 0.5 && -ux*b.dx-uy*b.dy > 0.5
	}
	nearest := func(i int) int {
		best, at := int64(math.MaxInt64), -1
		for j := range tips {
			if j != i && faces(tips[i], tips[j]) {
				if d := segLen(tips[i].p, tips[j].p); d < best {
					best, at = d, j
				}
			}
		}
		return at
	}
	var out []roadLine
	join := func(t tip, to routePt) {
		a := lines[t.line]
		out = append(out, roadLine{pts: []routePt{t.p, to}, class: a.class, name: a.name, noFoot: a.noFoot, noCar: a.noCar})
	}
	for i, t := range tips {
		j := nearest(i)
		if j >= 0 && nearest(j) == i {
			if j > i {
				join(t, tips[j].p)
			}
			continue
		}
		// The rest of the road may be in the next tile: carry it to the edge,
		// where it meets that tile's lines.
		best := float64(gap)
		var hit routePt
		for _, edge := range []float64{0, routeExtent} {
			if t.dx != 0 { // a side edge
				if k := (edge - float64(t.p.x)) / t.dx; k > 0 && k < best {
					best, hit = k, routePt{int32(edge), int32(math.Round(float64(t.p.y) + k*t.dy))}
				}
			}
			if t.dy != 0 { // the top or bottom
				if k := (edge - float64(t.p.y)) / t.dy; k > 0 && k < best {
					best, hit = k, routePt{int32(math.Round(float64(t.p.x) + k*t.dx)), int32(edge)}
				}
			}
		}
		if best < gap && hit.x >= 0 && hit.y >= 0 && hit.x <= routeExtent && hit.y <= routeExtent {
			join(t, hit)
		}
	}
	return out
}

// refName names a highway known only by its number, as signs do: I-70, US 6.
func refName(ref, network string) string {
	if ref == "" || strings.ContainsAny(ref, " -") || ref[0] < '0' || ref[0] > '9' {
		return ref
	}
	switch network {
	case "us-interstate":
		return "I-" + ref
	case "us-highway":
		return "US " + ref
	case "us-state":
		return "Route " + ref
	}
	return ref
}

func segLen(a, b routePt) int64 {
	dx, dy := int64(a.x-b.x), int64(a.y-b.y)
	return dx*dx + dy*dy
}

// pointSeg gives the squared distance from p to a segment, and the nearest point.
func pointSeg(p, a, b routePt) (int64, routePt) {
	ax, ay, bx, by, px, py := float64(a.x), float64(a.y), float64(b.x), float64(b.y), float64(p.x), float64(p.y)
	dx, dy := bx-ax, by-ay
	t := 0.0
	if l := dx*dx + dy*dy; l > 0 {
		t = min(1, max(0, ((px-ax)*dx+(py-ay)*dy)/l))
	}
	qx, qy := ax+t*dx, ay+t*dy
	return int64((px-qx)*(px-qx) + (py-qy)*(py-qy)), routePt{int32(math.Round(qx)), int32(math.Round(qy))}
}

func segCross(a, b, c, d routePt) (routePt, bool) {
	rx, ry := float64(b.x-a.x), float64(b.y-a.y)
	sx, sy := float64(d.x-c.x), float64(d.y-c.y)
	den := rx*sy - ry*sx
	if den == 0 {
		return routePt{}, false
	}
	qx, qy := float64(c.x-a.x), float64(c.y-a.y)
	t, u := (qx*sy-qy*sx)/den, (qx*ry-qy*rx)/den
	if t < 0 || t > 1 || u < 0 || u > 1 {
		return routePt{}, false
	}
	return routePt{int32(math.Round(float64(a.x) + t*rx)), int32(math.Round(float64(a.y) + t*ry))}, true
}

// splitAtJunctions adds a shared point wherever two lines cross, or one ends on another.
func splitAtJunctions(lines []roadLine, join int32) {
	type ref struct{ line, seg int32 }
	const cell = 7 // 128 units
	grid := map[uint64][]ref{}
	for i := range lines {
		p := lines[i].pts
		for k := 0; k+1 < len(p); k++ {
			x0, x1 := min(p[k].x, p[k+1].x)-join, max(p[k].x, p[k+1].x)+join
			y0, y1 := min(p[k].y, p[k+1].y)-join, max(p[k].y, p[k+1].y)+join
			for x := x0 >> cell; x <= x1>>cell; x++ {
				for y := y0 >> cell; y <= y1>>cell; y++ {
					key := uint64(uint32(x))<<32 | uint64(uint32(y))
					grid[key] = append(grid[key], ref{int32(i), int32(k)})
				}
			}
		}
	}
	type cut struct {
		seg int32
		pt  routePt
	}
	cuts := make([][]cut, len(lines))
	add := func(l, s int32, p routePt) { cuts[l] = append(cuts[l], cut{s, p}) }
	seen := map[[2]ref]bool{}
	near := int64(join) * int64(join)
	touch := func(a, b ref) { // does an end of a's segment lie on b's segment?
		la, lb := &lines[a.line], &lines[b.line]
		for _, end := range []int32{a.seg, a.seg + 1} {
			if end != 0 && int(end) != len(la.pts)-1 {
				continue
			}
			p := la.pts[end]
			if d, q := pointSeg(p, lb.pts[b.seg], lb.pts[b.seg+1]); d <= near {
				add(b.line, b.seg, q)
				add(a.line, a.seg, q)
				if end == 0 {
					la.pts[0] = q
				} else {
					la.pts[end] = q
				}
			}
		}
	}
	for _, list := range grid {
		for i := range list {
			for j := i + 1; j < len(list); j++ {
				a, b := list[i], list[j]
				if a.line == b.line {
					continue
				}
				k := [2]ref{a, b}
				if b.line < a.line || (a.line == b.line && b.seg < a.seg) {
					k = [2]ref{b, a}
				}
				if seen[k] {
					continue
				}
				seen[k] = true
				touch(a, b)
				touch(b, a)
				la, lb := &lines[a.line], &lines[b.line]
				if la.raised != lb.raised {
					continue
				}
				if la.raised && lb.raised {
					continue
				}
				if p, ok := segCross(la.pts[a.seg], la.pts[a.seg+1], lb.pts[b.seg], lb.pts[b.seg+1]); ok {
					add(a.line, a.seg, p)
					add(b.line, b.seg, p)
				}
			}
		}
	}
	for i := range lines {
		if len(cuts[i]) == 0 {
			continue
		}
		p := lines[i].pts
		c := cuts[i]
		dist := func(x cut) float64 {
			a := p[x.seg]
			return math.Hypot(float64(x.pt.x-a.x), float64(x.pt.y-a.y))
		}
		slices.SortFunc(c, func(a, b cut) int { return cmp.Or(cmp.Compare(a.seg, b.seg), cmp.Compare(dist(a), dist(b))) })
		out := make([]routePt, 0, len(p)+len(c))
		at := 0
		for s := 0; s < len(p); s++ {
			if len(out) == 0 || out[len(out)-1] != p[s] {
				out = append(out, p[s])
			}
			for at < len(c) && int(c[at].seg) == s {
				if out[len(out)-1] != c[at].pt {
					out = append(out, c[at].pt)
				}
				at++
			}
		}
		lines[i].pts = out
	}
}

// --- the graph, loaded a tile at a time ---

type routeEdge struct {
	to     int32
	meters float32
	class  uint8
	flags  uint8 // 1 no walking, 2 no driving, 4 against one-way, 8 from an overview tile
	name   int32
}

type routeGraph struct {
	load   func(x, y int) []roadLine
	ids    map[uint64]int32
	xs, ys []int32
	adj    [][]routeEdge
	tiles  map[uint32]bool
	names  []string
	byName map[string]int32
	lines  map[uint32][]roadLine

	// Main roads only, away from the stops. coarse is nil when every tile is detailed.
	coarse func(x, y int) []roadLine
	near   map[uint32]bool // overview tiles that use the detailed tiles instead
	used   map[uint32]bool // overview tiles read; false when one held no roads
	ports  map[uint64][]routePort
	mixed  bool // regional detail and major streets can meet at any zoom-14 tile edge
}

// routePort is the end of a line on the edge between a detailed and an
// overview tile, where the two meet.
type routePort struct {
	n      int32
	at     int32 // position along the edge
	class  uint8
	name   int32
	coarse bool
	side   bool // its tile lies after the edge
}

func newRouteGraph(load func(x, y int) []roadLine) *routeGraph {
	return &routeGraph{load: load, ids: map[uint64]int32{}, tiles: map[uint32]bool{}, names: []string{""}, byName: map[string]int32{"": 0}, lines: map[uint32][]roadLine{}}
}

// ppm gives map units per meter at a height on the map. The map stretches
// toward the poles, so a long route north or south needs it worked out along
// the way.
func ppm(y int32) float64 {
	n := float64(int64(1)<<routeZoom) * routeExtent
	return n / 40075016.7 * math.Cosh(math.Pi*(1-2*float64(y)/n))
}

func (g *routeGraph) node(p routePt) int32 {
	cx, cy := p.x>>3, p.y>>3
	for dx := int32(-1); dx <= 1; dx++ {
		for dy := int32(-1); dy <= 1; dy++ {
			if id, ok := g.ids[uint64(uint32(cx+dx))<<32|uint64(uint32(cy+dy))]; ok {
				if abs(int(g.xs[id]-p.x)) <= 4 && abs(int(g.ys[id]-p.y)) <= 4 {
					return id
				}
			}
		}
	}
	id := int32(len(g.xs))
	g.ids[uint64(uint32(cx))<<32|uint64(uint32(cy))] = id
	g.xs, g.ys = append(g.xs, p.x), append(g.ys, p.y)
	g.adj = append(g.adj, nil)
	return id
}

func (g *routeGraph) dist(a, b int32) float64 {
	return math.Hypot(float64(g.xs[a]-g.xs[b]), float64(g.ys[a]-g.ys[b])) / ppm((g.ys[a]+g.ys[b])/2)
}

// withCoarse makes a graph use overview tiles except near the given
// positions, and near closures, where there must be back roads to go around.
func (g *routeGraph) withCoarse(load func(x, y int) []roadLine, near [][2]float64, closed []RouteClosure) *routeGraph {
	g.coarse, g.near, g.used, g.ports = load, map[uint32]bool{}, map[uint32]bool{}, map[uint64][]routePort{}
	mark := func(lat, lon, meters float64) {
		p := routeUnits(lat, lon)
		r := int32((meters + (localKM+3)*1000) * ppm(p.y))
		for cx := (p.x - r) / coarseSize; cx <= (p.x+r)/coarseSize; cx++ {
			for cy := (p.y - r) / coarseSize; cy <= (p.y+r)/coarseSize; cy++ {
				g.near[coarseKey(int(cx), int(cy))] = true
			}
		}
	}
	for _, p := range near {
		mark(p[0], p[1], 0)
	}
	for _, c := range closed {
		mark(c.Lat, c.Lon, c.Meters)
	}
	return g
}

func coarseKey(x, y int) uint32 { return 1<<31 | uint32(x)<<16 | uint32(y) }

// detailed says whether the detailed tiles are used at a position, reading the
// overview tile there when they aren't. An overview tile with no roads at all,
// as in back country with only small roads, is filled in with detail instead.
func (g *routeGraph) detailed(x, y int32) bool {
	if g.coarse == nil || x < 0 || y < 0 {
		return true
	}
	cx, cy := int(x/coarseSize), int(y/coarseSize)
	key := coarseKey(cx, cy)
	if g.near[key] {
		return true
	}
	if used, ok := g.used[key]; ok {
		return !used
	}
	lines := g.coarse(cx, cy)
	g.used[key] = len(lines) > 0
	if len(lines) == 0 {
		return true
	}
	g.tiles[key] = true
	g.addLines(lines, true, int32(cx)*coarseSize, int32(cy)*coarseSize)
	return false
}

// ensureAt reads whichever tile holds a position.
func (g *routeGraph) ensureAt(x, y int32) {
	if g.detailed(x, y) {
		g.ensure(int(x)/routeExtent, int(y)/routeExtent)
	}
}

func (g *routeGraph) ensure(tx, ty int) {
	key := uint32(tx)<<16 | uint32(ty)
	if g.tiles[key] {
		return
	}
	g.tiles[key] = true
	lines := g.load(tx, ty)
	g.lines[key] = lines
	g.addLines(lines, false, int32(tx)*routeExtent, int32(ty)*routeExtent)
}

// addLines joins a tile's lines into the graph. ox and oy are the tile's corner.
func (g *routeGraph) addLines(lines []roadLine, coarse bool, ox, oy int32) {
	for i := range lines {
		l := &lines[i]
		name, ok := g.byName[l.name]
		if !ok {
			name = int32(len(g.names))
			g.names = append(g.names, l.name)
			g.byName[l.name] = name
		}
		flags := uint8(0)
		if l.noFoot {
			flags |= 1
		}
		if l.noCar {
			flags |= 2
		}
		if coarse || l.overview {
			flags |= 8
		}
		first := g.node(l.pts[0])
		prev := first
		for _, p := range l.pts[1:] {
			n := g.node(p)
			if n != prev {
				m := float32(g.dist(prev, n))
				fw, bw := flags, flags
				if l.oneway > 0 {
					bw |= 4
				} else if l.oneway < 0 {
					fw |= 4
				}
				g.adj[prev] = append(g.adj[prev], routeEdge{n, m, l.class, fw, name})
				g.adj[n] = append(g.adj[n], routeEdge{prev, m, l.class, bw, name})
				prev = n
			}
		}
		if g.ports != nil {
			g.port(first, l.pts[0], l.class, name, coarse || l.overview, ox, oy)
			g.port(prev, l.pts[len(l.pts)-1], l.class, name, coarse || l.overview, ox, oy)
		}
	}
}

// port joins a line ending on the edge of an overview tile to the same road
// in the tile across it. Each tile simplifies its lines on its own, so the
// same road can cross the edge some way apart in the two: ends of the same
// class close together along the edge are taken to meet. Detailed tiles meet
// each other exactly and need none of this. p is where the line ends, which
// the node it joins may be a few units from; ox and oy are its tile's corner.
func (g *routeGraph) port(n int32, p routePt, class uint8, name int32, coarse bool, ox, oy int32) {
	for axis, v := range [2]int32{p.x, p.y} {
		if v%routeExtent != 0 {
			continue
		}
		mainEdge := g.coarse != nil && v%coarseSize == 0
		if !g.mixed && !mainEdge {
			continue
		}
		// At a regional seam the smaller overview tiles are less
		// simplified. Keep the tolerance tight to avoid joining parallel roads.
		reach := 48
		if mainEdge {
			reach = portReach
		}
		at, side := p.y, v == [2]int32{ox, oy}[axis] // side: the line's tile is after the edge
		if axis == 1 {
			at = p.x
		}
		key := func(b int32) uint64 { return uint64(axis)<<62 | uint64(uint32(v/routeExtent))<<32 | uint64(uint32(b)) }
		b := at / portBucket
		for d := int32(-1); d <= 1; d++ {
			for _, o := range g.ports[key(b+d)] {
				if o.coarse == coarse && !(mainEdge && coarse) {
					continue
				}
				if o.side == side || o.class != class || o.n == n || abs(int(o.at-at)) > reach {
					continue
				}
				m := float32(g.dist(n, o.n))
				g.adj[n] = append(g.adj[n], routeEdge{o.n, m, class, 0, name})
				g.adj[o.n] = append(g.adj[o.n], routeEdge{n, m, class, 0, o.name})
			}
		}
		g.ports[key(b)] = append(g.ports[key(b)], routePort{n, at, class, name, coarse, side})
	}
}

func (g *routeGraph) ensureAround(n int32) {
	x, y := g.xs[n], g.ys[n]
	g.ensureAt(x, y)
	const e = 6
	if x%routeExtent <= e {
		g.ensureAt(x-e-1, y)
	}
	if x%routeExtent >= routeExtent-e {
		g.ensureAt(x+e+1, y)
	}
	if y%routeExtent <= e {
		g.ensureAt(x, y-e-1)
	}
	if y%routeExtent >= routeExtent-e {
		g.ensureAt(x, y+e+1)
	}
	if g.coarse == nil {
		return
	}
	// On the edge of an overview tile, the same road across it may be drawn a
	// little way along the edge, in the next detailed tile.
	if cx := x % coarseSize; cx <= e || cx >= coarseSize-e {
		for _, dx := range []int32{-e - 1, e + 1} {
			g.ensureAt(x+dx, y-portReach)
			g.ensureAt(x+dx, y+portReach)
		}
	}
	if cy := y % coarseSize; cy <= e || cy >= coarseSize-e {
		for _, dy := range []int32{-e - 1, e + 1} {
			g.ensureAt(x-portReach, y+dy)
			g.ensureAt(x+portReach, y+dy)
		}
	}
}

func (m *routeMode) allows(e *routeEdge) bool {
	if m.speed[e.class] == 0 {
		return false
	}
	if m.foot {
		return e.flags&1 == 0
	}
	return e.flags&2 == 0 && e.flags&4 == 0
}

type routeSnap struct {
	oneway   int8
	overview bool
	p        routePt
	a, b     int32
	meters   float64
	name     string
	class    uint8
}

// snap finds the nearest usable line to a position.
func (g *routeGraph) snap(p routePt, m *routeMode, limit float64) (*routeSnap, bool) {
	return g.snapExcept(p, m, limit, nil)
}

func (g *routeGraph) snapExcept(p routePt, m *routeMode, limit float64, skip *routeSnap) (*routeSnap, bool) {
	tx, ty := int(p.x)/routeExtent, int(p.y)/routeExtent
	best := int64(math.MaxInt64)
	units := ppm(p.y)
	var out routeSnap
	var from, to routePt
	reach := max(1, int(math.Ceil(limit*units/routeExtent)))
	for dx := -reach; dx <= reach; dx++ {
		for dy := -reach; dy <= reach; dy++ {
			g.ensure(tx+dx, ty+dy)
			for _, l := range g.lines[uint32(tx+dx)<<16|uint32(ty+dy)] {
				if !m.snapTo[l.class] || (m.foot && l.noFoot) || (!m.foot && l.noCar) {
					continue
				}
				for k := 0; k+1 < len(l.pts); k++ {
					if d, q := pointSeg(p, l.pts[k], l.pts[k+1]); d < best {
						// Never take a driver to the side of a motorway for a nearby pin.
						if !m.foot && l.class == rcMotorway && float64(d) > 25*units*units {
							continue
						}
						if skip != nil && float64(segLen(q, skip.p)) < 100*units*units {
							continue
						}
						out.oneway, out.overview = l.oneway, l.overview
						best, out.p, out.name, out.class, from, to = d, q, l.name, l.class, l.pts[k], l.pts[k+1]
					}
				}
			}
		}
	}
	if best == math.MaxInt64 {
		return nil, false
	}
	out.meters = math.Sqrt(float64(best)) / ppm(p.y)
	if out.meters > limit {
		return nil, false
	}
	out.a, out.b = g.node(from), g.node(to)
	return &out, true
}

type pqItem struct {
	n int32
	f float64
}
type pq []pqItem

func (q pq) Len() int           { return len(q) }
func (q pq) Less(i, j int) bool { return q[i].f < q[j].f }
func (q pq) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *pq) Push(x any)        { *q = append(*q, x.(pqItem)) }
func (q *pq) Pop() any {
	o := *q
	x := o[len(o)-1]
	*q = o[:len(o)-1]
	return x
}

var errRouteFar = errors.New("that route is too long to work out from the map's detail. Try adding points along the way")

type routeStep struct {
	via  int32
	edge routeEdge
}

// RouteClosure is a road or area someone marked closed: routes keep out of
// the circle.
type RouteClosure struct {
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Meters float64 `json:"meters"`
}

// routeClosed is a closure in map units, for one leg.
type routeClosed struct {
	p      routePt
	r      float64
	inside bool // the leg starts or ends in it, so it slows the way rather than blocking it
	hit    bool // the search met it
}

// closedFor readies the closures for a leg between two snapped positions.
func (g *routeGraph) closedFor(list []RouteClosure, ends ...routePt) []routeClosed {
	var out []routeClosed
	for _, c := range list {
		p := routeUnits(c.Lat, c.Lon)
		x := routeClosed{p: p, r: max(c.Meters, 1) * ppm(p.y)}
		for _, e := range ends {
			if math.Hypot(float64(e.x-x.p.x), float64(e.y-x.p.y)) <= x.r {
				x.inside = true
			}
		}
		out = append(out, x)
	}
	return out
}

// closedOn says whether an edge passes through a closure: blocked, or for one
// the leg starts or ends in, how much slower it is.
func (g *routeGraph) closedOn(from int32, e *routeEdge, closed []routeClosed) (blocked bool, cost float64) {
	cost = 1
	a, b := routePt{g.xs[from], g.ys[from]}, routePt{g.xs[e.to], g.ys[e.to]}
	for i := range closed {
		c := &closed[i]
		r := c.r
		if e.flags&8 != 0 {
			r += coarseSlack
		}
		ri := int32(r) + 1
		if min(a.x, b.x) > c.p.x+ri || max(a.x, b.x) < c.p.x-ri || min(a.y, b.y) > c.p.y+ri || max(a.y, b.y) < c.p.y-ri {
			continue
		}
		if d, _ := pointSeg(c.p, a, b); float64(d) > r*r {
			continue
		}
		c.hit = true
		if !c.inside {
			return true, 0
		}
		cost = insideCost
	}
	return false, cost
}

// localFor gives the circles a long leg uses every road in: around its ends,
// and around closures, so there are back roads to go around them by.
func (g *routeGraph) localFor(closed []routeClosed, ends ...routePt) []routeClosed {
	var out []routeClosed
	for _, p := range ends {
		out = append(out, routeClosed{p: p, r: localKM * 1000 * ppm(p.y)})
	}
	for _, c := range closed {
		out = append(out, routeClosed{p: c.p, r: localKM*1000*ppm(c.p.y) + c.r})
	}
	return out
}

func within(p routePt, circles []routeClosed) bool {
	for _, c := range circles {
		dx, dy := float64(p.x-c.p.x), float64(p.y-c.p.y)
		if dx*dx+dy*dy <= c.r*c.r {
			return true
		}
	}
	return false
}

// search connects two snapped positions, keeping out of closures. With local
// circles, minor roads are used only inside them, as people drive: streets at
// the ends, main roads between.
func (g *routeGraph) search(ctx context.Context, a, b *routeSnap, m *routeMode, deadline time.Time, closed, local []routeClosed) ([]routePt, []routeEdge, error) {
	start := g.tempNode(a, m)
	goal := g.tempNode(b, m)
	// Two positions on the same stretch need the interior connection too.
	// Going via either end creates a detour or an illegal turnaround.
	if start != goal && a.a == b.a && a.b == b.b && a.class == b.class && a.name == b.name && a.oneway == b.oneway {
		from := routePt{g.xs[a.a], g.ys[a.a]}
		if segLen(from, a.p) < segLen(from, b.p) {
			g.joinSnap(start, goal, a, m)
		} else {
			g.joinSnap(goal, start, a, m)
		}
	}
	best := map[int32]float64{start: 0}
	prev := map[int32]routeStep{}
	done := map[int32]bool{}
	// Suggested routes use a slightly greedy estimate for speed. For
	// explicit priorities, use the same units as the edge weights.
	factor := 1.35 / m.maxFast
	distance := m.priority == "short" || m.priority == "fast" && m.travel > 0
	if distance {
		factor = 1 // estimated walking and trail speeds are constant
	} else if m.priority == "fast" {
		factor = 1 / m.maxFast
	}
	h := func(n int32) float64 { return g.dist(n, goal) * factor }
	q := &pq{{start, h(start)}}
	steps := 0
	for q.Len() > 0 {
		it := heap.Pop(q).(pqItem)
		n := it.n
		if done[n] {
			continue
		}
		done[n] = true
		if n == goal {
			var pts []routePt
			var edges []routeEdge
			for n != start {
				pts = append(pts, routePt{g.xs[n], g.ys[n]})
				s := prev[n]
				edges = append(edges, s.edge)
				n = s.via
			}
			pts = append(pts, routePt{g.xs[start], g.ys[start]})
			slices.Reverse(pts)
			slices.Reverse(edges)
			return pts, edges, nil
		}
		if steps++; steps%4096 == 0 {
			if ctx.Err() != nil || time.Now().After(deadline) || len(g.tiles) > maxRouteTile || len(g.xs) > maxRouteNode {
				return nil, nil, errRouteFar
			}
		}
		g.ensureAround(n)
		mainOnly := local != nil && !within(routePt{g.xs[n], g.ys[n]}, local)
		for i := range g.adj[n] {
			e := &g.adj[n][i]
			if !m.allows(e) || done[e.to] || (mainOnly && e.class > rcTertiary) {
				continue
			}
			slow := 1.0
			if len(closed) > 0 {
				blocked, k := g.closedOn(n, e, closed)
				if blocked {
					continue
				}
				slow = k
			}
			weight := float64(e.meters)
			if !distance {
				weight /= m.speed[e.class]
			}
			c := best[n] + weight*slow
			if old, ok := best[e.to]; !ok || c < old {
				best[e.to] = c
				prev[e.to] = routeStep{n, *e}
				heap.Push(q, pqItem{e.to, c + h(e.to)})
			}
		}
	}
	return nil, nil, nil
}

// tempNode joins a snapped position into the graph.
func (g *routeGraph) tempNode(s *routeSnap, m *routeMode) int32 {
	n := g.node(s.p)
	if n != s.a && n != s.b {
		g.joinSnap(s.a, n, s, m)
		g.joinSnap(n, s.b, s, m)
	}
	return n
}

func (g *routeGraph) joinSnap(a, b int32, s *routeSnap, m *routeMode) {
	name := g.byName[s.name]
	d := float32(g.dist(a, b))
	if !m.oneway || s.oneway >= 0 {
		g.adj[a] = append(g.adj[a], routeEdge{b, d, s.class, 0, name})
	}
	if !m.oneway || s.oneway <= 0 {
		g.adj[b] = append(g.adj[b], routeEdge{a, d, s.class, 0, name})
	}
}

// --- the public side ---

// RoutePart is a stretch along one named road or trail.
type RoutePart struct {
	Index  int     `json:"index"` // first point on this road
	Name   string  `json:"name"`
	Meters float64 `json:"meters"`
}

// RouteResult is a path through the map.
type RouteResult struct {
	Provider   string         `json:"provider"`
	Guidance   string         `json:"guidance"` // shape (estimated bends), overview (progress only), or none
	Warnings   []string       `json:"warnings"`
	SnapMeters []float64      `json:"snapMeters,omitempty"`
	Segments   []*RouteResult `json:"segments,omitempty"`
	Points     [][2]float64   `json:"points"` // latitude, longitude
	Meters     float64        `json:"meters"`
	Minutes    float64        `json:"minutes"`
	Parts      []RoutePart    `json:"parts,omitempty"`
	Gaps       []int          `json:"gaps,omitempty"`    // legs joined by a straight line
	Blocked    []int          `json:"blocked,omitempty"` // of those, legs where closures left no way
	Avoided    int            `json:"avoided,omitempty"` // closures the way had to go around
	Inside     int            `json:"inside,omitempty"`  // closed areas the route starts or ends in, and so passes through
	Millis     int            `json:"millis"`
}

// SnapResult is the nearest road or trail to a position.
type SnapResult struct {
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Meters float64 `json:"meters"`
	Name   string  `json:"name,omitempty"`
	Found  bool    `json:"found"`
}

func routeUnits(lat, lon float64) routePt {
	n := float64(int64(1)<<routeZoom) * routeExtent
	r := lat * math.Pi / 180
	return routePt{int32((lon + 180) / 360 * n), int32((1 - math.Asinh(math.Tan(r))/math.Pi) / 2 * n)}
}

func routeLatLon(p routePt) [2]float64 {
	n := float64(int64(1)<<routeZoom) * routeExtent
	lat := math.Atan(math.Sinh(math.Pi*(1-2*float64(p.y)/n))) * 180 / math.Pi
	return [2]float64{math.Round(lat*1e6) / 1e6, math.Round((float64(p.x)/n*360-180)*1e6) / 1e6}
}

type tileCache struct {
	mu    sync.Mutex
	items map[string][]roadLine
	order []string
}

func (c *tileCache) get(k string) ([]roadLine, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	l, ok := c.items[k]
	return l, ok
}

func (c *tileCache) put(k string, l []roadLine) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.items == nil {
		c.items = map[string][]roadLine{}
	}
	if _, ok := c.items[k]; !ok {
		c.order = append(c.order, k)
		if len(c.order) > 600 {
			delete(c.items, c.order[0])
			c.order = c.order[1:]
		}
	}
	c.items[k] = l
}

type routeArchive struct {
	book string
	z    *zim.Archive
	zoom int
}

// Prioritize the same tiles as the map viewer, including when a saved
// link refers to the major streets edition.
func (m *Manager) routeArchives(book string) []routeArchive {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a := m.indexes[book]
	if a == nil {
		return nil
	}
	var maps []routeArchive
	for key, other := range m.indexes {
		if other.zim != nil && (key == book || a.info.StreetZoom > 0 && other.info.StreetZoom > 0) {
			maps = append(maps, routeArchive{key, other.zim, other.info.StreetZoom})
		}
	}
	slices.SortFunc(maps, func(a, b routeArchive) int {
		if a.zoom != b.zoom {
			return b.zoom - a.zoom
		}
		return cmp.Compare(a.book, b.book)
	})
	return maps
}

func (m *Manager) routeLoader(maps []routeArchive, zoom int) func(x, y int) []roadLine {
	var loads []func(x, y int) []roadLine
	for _, a := range maps {
		loads = append(loads, m.tileLoader(a.book, a.z, zoom))
	}
	return func(x, y int) []roadLine {
		for _, load := range loads {
			if lines := load(x, y); lines != nil {
				return lines
			}
		}
		return nil
	}
}

// tileLoader reads the roads of a map's tiles at a zoom: the detailed ones, or
// the overview ones, which come back in the detailed tiles' units.
func (m *Manager) tileLoader(book string, z *zim.Archive, zoom int) func(x, y int) []roadLine {
	// The graph works in zoom-14 tiles. Clip enlarged overview roads to
	// those same edges so neighboring graph tiles share endpoints.
	if native := z.MapZoom(); zoom > native {
		parent := m.tileLoader(book, z, native)
		shift := zoom - native
		return func(x, y int) []roadLine {
			var lines []roadLine
			for _, line := range parent(x>>shift, y>>shift) {
				for _, pts := range clipLine(line.pts, int32(x*routeExtent), int32(y*routeExtent)) {
					line.pts, line.overview = pts, true
					lines = append(lines, line)
				}
			}
			return lines
		}
	}
	return func(x, y int) []roadLine {
		if x < 0 || y < 0 || x >= 1<<zoom || y >= 1<<zoom {
			return nil
		}
		key := fmt.Sprint(book, "/", zoom, "/", x, "/", y)
		if l, ok := m.roads.get(key); ok {
			return slices.Clone(l)
		}
		var lines []roadLine
		if e, err := z.Find('C', fmt.Sprintf("tiles/%d/%d/%d.pbf", zoom, x, y)); err == nil && e != nil {
			if r, err := z.Resolve(e); err == nil {
				if b, err := z.Content(r); err == nil {
					func() {
						defer func() { // a malformed tile is skipped, not fatal
							if recover() != nil {
								lines = nil
							}
						}()
						if zoom == routeZoom {
							lines = tileRoads(b, x, y)
						} else {
							lines = overviewRoads(b, x, y, zoom)
						}
						// An existing tile without roads still takes precedence.
						if lines == nil {
							lines = []roadLine{}
						}
					}()
				}
			}
		}
		m.roads.put(key, lines)
		return slices.Clone(lines)
	}
}

// SnapToRoad finds the closest road or trail usable in a mode.
func (m *Manager) SnapToRoad(book, mode string, lat, lon float64) (*SnapResult, error) {
	md := routeModes[mode]
	maps := m.routeArchives(book)
	if md == nil || len(maps) == 0 {
		return nil, errors.New("this map can't be used for routes yet")
	}
	g := newRouteGraph(m.routeLoader(maps, routeZoom))
	s, ok := g.snap(routeUnits(lat, lon), md, maxSnapM)
	if !ok {
		return &SnapResult{Lat: lat, Lon: lon}, nil
	}
	p := routeLatLon(s.p)
	return &SnapResult{p[0], p[1], math.Round(s.meters), s.name, true}, nil
}

// Route finds a way through a list of positions, keeping out of closures. A leg
// that can't be connected is drawn straight and reported, so a path is never
// silently wrong.
func (m *Manager) Route(ctx context.Context, book, mode string, stops [][2]float64, closed []RouteClosure) (*RouteResult, error) {
	return m.RouteWithPriority(ctx, book, mode, stops, closed, "")
}

// RouteWithPriority changes path selection without changing access, snapping
// or the actual speed used to estimate travel time.
func (m *Manager) RouteWithPriority(ctx context.Context, book, mode string, stops [][2]float64, closed []RouteClosure, priority string) (*RouteResult, error) {
	start := time.Now()
	md := routeModes[mode]
	if md == nil {
		return nil, errors.New("unknown way of traveling")
	}
	if priority != "" {
		local := *md
		local.priority = priority
		md = &local
	}
	if len(stops) < 2 {
		return nil, errors.New("a route needs at least 2 points")
	}
	maps := m.routeArchives(book)
	if len(maps) == 0 {
		return nil, errors.New("this map can't be used for routes yet")
	}
	load := m.routeLoader(maps, routeZoom)
	detail := newRouteGraph(load)
	detail.mixed = maps[0].zoom != maps[len(maps)-1].zoom
	if detail.mixed {
		detail.ports = map[uint64][]routePort{}
	}
	var main *routeGraph // built when a leg is long enough to need it
	deadline := start.Add(routeBudget)
	out := &RouteResult{Provider: "zim", Guidance: "shape", Warnings: []string{"Drawing tiles infer crossings and access. No turn rules. Check against signs."}}
	var seg *RouteResult
	add := func(p [2]float64) {
		if n := len(seg.Points); n == 0 || seg.Points[n-1] != p {
			seg.Points = append(seg.Points, p)
		}
		if n := len(out.Points); n == 0 || out.Points[n-1] != p {
			out.Points = append(out.Points, p)
		}
	}
	part := func(name string, meters float64) {
		seg.Meters += meters
		if n := len(seg.Parts); n > 0 && seg.Parts[n-1].Name == name {
			seg.Parts[n-1].Meters += meters
		} else {
			seg.Parts = append(seg.Parts, RoutePart{len(seg.Points) - 1, name, meters})
		}
		if n := len(out.Parts); n > 0 && out.Parts[n-1].Name == name {
			out.Parts[n-1].Meters += meters
		} else {
			out.Parts = append(out.Parts, RoutePart{len(out.Points) - 1, name, meters})
		}
	}
	minutes := 0.0
	straight := func(leg int) {
		d := distanceKM(stops[leg][0], stops[leg][1], stops[leg+1][0], stops[leg+1][1]) * 1000
		add(stops[leg])
		out.Meters += d
		out.Gaps = append(out.Gaps, leg)
		part("", d)
		add(stops[leg+1])
		speed := md.travel
		if speed == 0 {
			speed = 40
		}
		seg.Minutes = d / 1000 / speed * 60
		minutes += seg.Minutes
		seg.Gaps = []int{0}
		seg.Guidance = "none"
	}
	snaps := make([]*routeSnap, len(stops))
	// A hike can begin in town. Prefer nearby trails, then consider streets
	// open to pedestrians. Keep the trail costs throughout the search.
	access := md
	if mode == "trail" {
		access = routeModes["walk"]
	}
	for i, s := range stops {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if time.Now().After(deadline) || len(detail.tiles) > maxRouteTile || len(detail.xs) > maxRouteNode {
			return nil, errors.New("trip exceeds the offline detail limit, try a shorter stretch")
		}
		p := routeUnits(s[0], s[1])
		snaps[i], _ = detail.snap(p, md, maxSnapM)
		if access != md && (snaps[i] == nil || snaps[i].meters > 80) {
			snaps[i], _ = detail.snap(p, access, maxSnapM)
		}
	}
	out.SnapMeters = make([]float64, len(stops))
	reconnected := false
	avoided, inside := map[int]bool{}, map[int]bool{}
	for leg := 0; leg+1 < len(stops); leg++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		seg = &RouteResult{Provider: "zim", Guidance: "shape", Warnings: out.Warnings}
		out.Segments = append(out.Segments, seg)
		a, b := snaps[leg], snaps[leg+1]
		if a == nil || b == nil {
			straight(leg)
			continue
		}
		ends := []routePt{a.p, b.p, routeUnits(stops[leg][0], stops[leg][1]), routeUnits(stops[leg+1][0], stops[leg+1][1])}
		var pts []routePt
		var edges []routeEdge
		var cl []routeClosed
		var err error
		from := detail
		km := distanceKM(stops[leg][0], stops[leg][1], stops[leg+1][0], stops[leg+1][1])
		if km > mainKM && md.mainRoads {
			if main == nil {
				main = newRouteGraph(load).withCoarse(m.routeLoader(maps, coarseZoom), stops, closed)
				main.mixed = detail.mixed
			}
			ma, ok1 := main.snap(a.p, md, maxSnapM)
			mb, ok2 := main.snap(b.p, md, maxSnapM)
			if ok1 && ok2 {
				// Keep some time for every road, in case the only way
				// out is a long back road.
				until := deadline
				if km < 400 {
					until = time.Now().Add(time.Until(deadline) * 2 / 3)
				}
				cl = main.closedFor(closed, ends...)
				pts, edges, err = main.search(ctx, ma, mb, md, until, cl, main.localFor(cl, a.p, b.p))
				from = main
			}
		}
		if from == main && pts == nil && ctx.Err() == nil && time.Now().Before(deadline) {
			pts, edges, err, from = nil, nil, nil, detail
		}
		if from == detail {
			cl = detail.closedFor(closed, ends...)
			pts, edges, err = detail.search(ctx, a, b, md, deadline, cl, nil)
			// An isolated service road or trail can be closest to a building.
			// Retry the destination, then the start, never moving a previous leg.
			if pts == nil && err == nil && len(cl) == 0 {
				for _, i := range []int{leg + 1, leg} {
					old := snaps[i]
					if i == leg && leg > 0 || old.meters <= 5 || ctx.Err() != nil || time.Now().After(deadline) {
						continue
					}
					p := stops[i]
					next, ok := detail.snapExcept(routeUnits(p[0], p[1]), access, min(maxSnapM, old.meters+150), old)
					if !ok {
						continue
					}
					snaps[i] = next
					pts, edges, err = detail.search(ctx, snaps[leg], snaps[leg+1], md, deadline, nil, nil)
					if err != nil || len(pts) > 1 {
						a, b = snaps[leg], snaps[leg+1]
						reconnected = true
						break
					}
					pts, snaps[i] = nil, old
				}
			}
		}
		if err != nil {
			return nil, err
		}
		blocked := false
		for i, c := range cl {
			if c.hit && c.inside {
				inside[i] = true
				seg.Inside++
			} else if c.hit {
				avoided[i], blocked = true, true
				seg.Avoided++
			}
		}
		if pts == nil {
			straight(leg)
			if blocked {
				out.Blocked = append(out.Blocked, leg)
				seg.Blocked = []int{0}
			}
			continue
		}
		if from == main || a.overview || b.overview || slices.ContainsFunc(edges, func(e routeEdge) bool { return e.flags&8 != 0 }) {
			seg.Guidance = "overview"
			out.Guidance = "overview"
		}
		if seg.Inside > 0 {
			seg.Guidance = "none"
		}
		if len(pts) < 2 {
			return nil, fmt.Errorf("pins %d and %d reach the same point. Move or remove one", leg+1, leg+2)
		}
		out.SnapMeters[leg], out.SnapMeters[leg+1] = a.meters, b.meters
		add(routeLatLon(pts[0]))
		for i := range edges {
			e := &edges[i]
			out.Meters += float64(e.meters)
			part(from.names[e.name], float64(e.meters))
			add(routeLatLon(pts[i+1]))
			speed := md.travel
			if speed == 0 {
				speed = md.speed[e.class]
			}
			seg.Minutes += float64(e.meters) / 1000 / speed * 60
			minutes += float64(e.meters) / 1000 / speed * 60
		}
	}
	if mode == "trail" && slices.ContainsFunc(snaps, func(s *routeSnap) bool { return s != nil && !md.snapTo[s.class] }) {
		out.Warnings = append(out.Warnings, "A trail stop uses a street. Check pedestrian access.")
	}
	if reconnected {
		out.Warnings = append(out.Warnings, "The closest road was disconnected. Using a nearby connected road.")
	}
	if slices.Max(out.SnapMeters) > 12 {
		out.Warnings = append(out.Warnings, "Check the connection from the road to your pin.")
	}
	for _, segment := range out.Segments {
		segment.Warnings = out.Warnings
	}
	if len(out.Gaps) > 0 || len(inside) > 0 {
		out.Guidance = "none"
	}
	out.Avoided, out.Inside = len(avoided), len(inside)
	out.Meters, out.Minutes = math.Round(out.Meters), math.Round(minutes)
	for i := range out.Parts {
		out.Parts[i].Meters = math.Round(out.Parts[i].Meters)
	}
	out.Millis = int(time.Since(start).Milliseconds())
	return out, nil
}

// --- things near a place ---

// categoryWords are searches for a kind of thing rather than a name.
var categoryWords = func() map[string][]string {
	m := map[string][]string{}
	for label, words := range map[string]string{"Campsite": "campsite campground camping camp", "Shelter": "shelter hut",
		"Water point": "water", mappedDrinkingWater: "water", places.DrinkingWater: "water", places.BottleFiller: "water",
		"Viewpoint": "viewpoint overlook vista", "Trailhead": "trailhead", "Peak": "peak summit mountain",
		"Toilet": "toilet restroom bathroom washroom lavatory wc loo outhouse privy", "Parking": "parking",
		"Hospital": "hospital emergency er medical", "Emergency room": "hospital emergency er room medical",
		"Urgent care": "urgent care clinic walk doctor medical", "Community health center": "clinic health center community doctor medical",
		"Farmers market": "farmers farm market produce food", "Specialty food": "butcher bakery seafood produce food",
		"Butcher": "butcher meat food", "Bakery": "bakery bread", "Seafood market": "seafood fish market food", "Produce market": "produce fruit vegetables market food",
		"Food store": "food grocery groceries store", "Pharmacy": "pharmacy drugstore drug store", "Fire station": "fire station", "Police": "police station", "Waterfall": "waterfall", "Hot spring": "hot spring",
		"Spring": "spring water", places.PublicSpring: "spring water", "Campground": "campsite campground camping camp", "Camping area": "campsite camping camp", "Dispersed camping": "camping camp dispersed",
		"Hut": "hut shelter cabin", "Cabin": "cabin", "Fire lookout": "lookout", "Climbing area": "climbing crag bouldering", "Mountain bike trail": "biking mtb bike mountain",
		"Mountain bike area": "biking mtb bike mountain", "Off-road route": "offroad ohv atv jeep", "Off-road area": "offroad ohv atv jeep", "Pass": "pass",
		"Canyon": "canyon", "Valley": "valley", "Lake": "lake water", "Reservoir": "reservoir water", "Stream": "stream water", "Rapids": "rapids water", "Trail": "trail hike hiking", "Arch": "arch", "Glacier": "glacier",
		// Stores and services.
		"Gas station": "gas fuel petrol diesel station", "Grocery": "grocery groceries supermarket market food store",
		"Convenience store": "convenience store shop", "Coffee": "coffee cafe espresso shop", "Hardware": "hardware lumber tools store shop",
		"Electronics": "electronics electronic computer store shop", "Phone store": "phone cell mobile wireless store shop",
		"General store": "general department dollar discount variety store shop", "Outdoor store": "outdoor sporting sports gear bike store shop",
		"Auto parts": "auto car parts store shop", "Car repair": "auto car repair mechanic tire tires garage shop", "Farm supply": "farm feed supply store",
		"Clinic": "clinic urgent care doctor medical", "Bank": "bank", "Post office": "post office mail shipping", "Lodging": "hotel motel lodging",
		"Fast food": "fast food burger burgers", "Restaurant": "restaurant restaurants food eat diner", "Library": "library", "Propane": "propane gas",
		"Water store": "water store", "Pet store": "pet store shop", "Veterinarian": "vet veterinarian veterinary", "EV charging": "ev electric charging charger station",
		"Clothing": "clothing clothes shoes apparel store shop", "Liquor store": "liquor alcohol wine beer store shop", "Bus station": "bus station",
		"Laundry": "laundry laundromat",
		// Public lands.
		"National Forest": "national forest forests", "National Grassland": "national grassland", "National Park": "national park parks",
		"National Monument": "national monument", "National Recreation Area": "recreation area", "National Wildlife Refuge": "wildlife refuge",
		"National Conservation Area": "conservation area", "Wilderness": "wilderness", "BLM land": "blm public land",
		"State Park": "state park parks", "State Forest": "state forest", "State Wildlife Area": "state wildlife area",
		"State Recreation Area": "state recreation area", "State Trust Land": "state trust land"} {
		for _, w := range strings.Fields(words) {
			m[Stem(w)] = append(m[Stem(w)], label)
		}
	}
	return m
}()

// fillerWords add nothing to a search for a kind of thing: "public restrooms",
// "nearest gas station".
var fillerWords = map[string]bool{"public": true, "nearest": true, "closest": true, "nearby": true, "local": true, "open": true, "find": true, "a": true, "the": true}

// poiType classifies a labeled map object, named or not.
func poiType(layer, class, sub, name string) uint8 {
	if f := featureOf(layer, class, sub, cmp.Or(name, "x")); f > 0 {
		return f
	}
	if layer == "poi" {
		switch sub {
		case "toilets":
			return featureByLabel("Toilet")
		case "parking":
			return featureByLabel("Parking")
		}
		if label := tileStores[sub]; label != "" {
			return featureByLabel(label)
		}
	}
	return 0
}

// tileStores sorts the map's own shops by their OpenStreetMap kind, so "coffee"
// finds the corner cafe even without a stores set.
var tileStores = map[string]string{"fuel": "Gas station", "supermarket": "Grocery", "greengrocer": "Grocery", "convenience": "Convenience store",
	"cafe": "Coffee", "coffee": "Coffee", "doityourself": "Hardware", "hardware": "Hardware", "electronics": "Electronics", "computer": "Electronics",
	"mobile_phone": "Phone store", "department_store": "General store", "variety_store": "General store", "general": "General store",
	"sports": "Outdoor store", "outdoor": "Outdoor store", "bicycle": "Outdoor store", "car_parts": "Auto parts", "car_repair": "Car repair", "tyres": "Car repair",
	"agrarian": "Farm supply", "clinic": "Clinic", "doctors": "Clinic", "bank": "Bank", "post_office": "Post office", "hotel": "Lodging", "motel": "Lodging",
	"fast_food": "Fast food", "restaurant": "Restaurant", "library": "Library", "pet": "Pet store", "veterinary": "Veterinarian",
	"charging_station": "EV charging", "clothes": "Clothing", "shoes": "Clothing", "alcohol": "Liquor store", "bus_station": "Bus station",
	"laundry": "Laundry", "dry_cleaning": "Laundry"}

type tilePOI struct {
	name string
	kind uint8
	p    routePt
}

func tilePOIs(tile []byte, tx, ty int) []tilePOI {
	var out []tilePOI
	ox, oy := int32(tx*routeExtent), int32(ty*routeExtent)
	pbFields(gunzipTile(tile), func(f int, _ uint64, layer []byte) {
		if f != 3 {
			return
		}
		var lname string
		var feats, keys [][]byte
		var vals []string
		extent := routeExtent
		pbFields(layer, func(f int, v uint64, d []byte) {
			switch f {
			case 1:
				lname = string(d)
			case 2:
				feats = append(feats, d)
			case 3:
				keys = append(keys, d)
			case 4:
				s := ""
				pbFields(d, func(f int, _ uint64, x []byte) {
					if f == 1 {
						s = string(x)
					}
				})
				vals = append(vals, s)
			case 5:
				if v > 0 {
					extent = int(v)
				}
			}
		})
		if lname != "poi" && lname != "mountain_peak" {
			return
		}
		scale := float64(routeExtent) / float64(extent)
		for _, ft := range feats {
			var tags, geom []byte
			pbFields(ft, func(f int, _ uint64, d []byte) {
				switch f {
				case 2:
					tags = d
				case 4:
					geom = d
				}
			})
			class, sub, name := "", "", ""
			for fields := tags; len(fields) > 0; {
				k, n := uvarint(fields)
				if n == 0 {
					break
				}
				v, m := uvarint(fields[n:])
				if m == 0 {
					break
				}
				fields = fields[n+m:]
				if int(k) >= len(keys) || int(v) >= len(vals) {
					continue
				}
				switch string(keys[k]) {
				case "class":
					class = vals[v]
				case "subclass":
					sub = vals[v]
				case "name":
					name = vals[v]
				}
			}
			if sub == "drinking_water" && !tileWaterAllowed(tags, keys, func(i int) string { return vals[i] }, len(vals)) {
				continue
			}
			kind := poiType(lname, class, sub, name)
			if len(geom) == 0 {
				continue
			}
			dx, dy, ok := firstPoint(geom)
			if kind == 0 || !ok || dx < 0 || dy < 0 || dx >= extent || dy >= extent {
				continue
			}
			out = append(out, tilePOI{name, kind, routePt{ox + int32(float64(dx)*scale), oy + int32(float64(dy)*scale)}})
		}
	})
	return out
}

func publicSpringQuery(q *mapQuery) bool {
	if q.house != "" || q.cross >= 0 {
		return false
	}
	for i, w := range q.words {
		if w.text == "public" && i+1 < len(q.words) && q.words[i+1].text == "spring" {
			end := i + 2
			return end == len(q.words) || q.words[end].seg != q.words[end-1].seg
		}
		if !fillerWords[w.text] {
			break
		}
	}
	return false
}

func categoryKinds(words []string) (map[uint8]bool, int) {
	// Several kind words narrow each other: "hot springs" means hot springs, not
	// every spring and every hot thing.
	k := 0
	var wanted map[uint8]bool
	for k < len(words) {
		labels := categoryWords[words[k]]
		if labels == nil {
			break
		}
		these := map[uint8]bool{}
		for _, l := range labels {
			these[featureByLabel(l)] = true
		}
		if wanted == nil {
			wanted = these
		} else {
			both := map[uint8]bool{}
			for f := range these {
				if wanted[f] {
					both[f] = true
				}
			}
			if len(both) > 0 {
				wanted = both
			}
		}
		k++
	}
	return wanted, k
}

const nearbyCategoryScore = 235.0

// nearby answers "water" or "campsites near Estes Park" from the map's detail,
// including things that have no name and so can't be found by searching names.
func (ms *mapSearch) nearby(m *Manager, streets []*mapShard, publicSprings bool) []mapCand {
	var words []string
	boundary := -1
	for _, w := range ms.q.words {
		if fillerWords[w.text] {
			continue
		}
		if boundary < 0 && w.seg != ms.q.words[0].seg {
			boundary = len(words)
		}
		words = append(words, w.text)
	}
	if len(words) == 0 || len(streets) == 0 {
		return nil
	}
	wanted, k := categoryKinds(words)
	if k == 0 {
		return nil
	}
	// "Market Street" is a road, even if a town named Street exists.
	// An explicit separator ("market near Street") changes the reading.
	separate := boundary == k
	if !separate && k < len(words) && roadSuffix(words[k]) {
		return nil
	}
	if publicSprings {
		wanted = map[uint8]bool{featureByLabel(places.PublicSpring): true}
	}
	if ms.hasDrinkingWater {
		delete(wanted, featureByLabel(mappedDrinkingWater))
	}
	base := 190.0
	if k == len(words) || separate { // a category alone or with an explicit location
		base = nearbyCategoryScore
	}
	c := streets[0]
	center, ok := ms.nearbyCenter(streets, words[k:], 7)
	if !ok {
		return nil
	}
	z := c.sh.owner.zim
	sets := m.placesSets()
	if publicSprings {
		z = nil
		sets = slices.DeleteFunc(sets, func(a *archiveIndex) bool { return a.info.ItemID != places.PublicSpringsSet })
	}
	here := routeUnits(center[0], center[1])
	tx, ty := int(here.x)/routeExtent, int(here.y)/routeExtent
	var found []mapCand
	book := c.sh.owner.info.Book
	for ring := 0; z != nil && ring <= 9 && ms.ctx.Err() == nil; ring++ {
		for dx := -ring; dx <= ring; dx++ {
			for dy := -ring; dy <= ring; dy++ {
				if max(abs(dx), abs(dy)) != ring {
					continue
				}
				e, err := z.Find('C', fmt.Sprintf("tiles/%d/%d/%d.pbf", routeZoom, tx+dx, ty+dy))
				if err != nil || e == nil {
					continue
				}
				r, err := z.Resolve(e)
				if err != nil {
					continue
				}
				b, err := z.Content(r)
				if err != nil {
					continue
				}
				for _, p := range tilePOIs(b, tx+dx, ty+dy) {
					if !wanted[p.kind] {
						continue
					}
					ll := routeLatLon(p.p)
					d := distanceKM(center[0], center[1], ll[0], ll[1])
					title := p.name
					ft := featureTypes[p.kind]
					if title == "" {
						title = ft.label
					}
					x, y := unitsOf(ll[0], ll[1])
					near, town := c.pl.nearest(x, y)
					found = append(found, mapCand{MapPin: MapPin{Title: title, Kind: "feature", Type: ft.label, Lat: ll[0], Lon: ll[1], Zoom: 15, Near: c.pl.label(near, town, ""),
						Link: mapLink(book, ll[0], ll[1], 14), Source: c.sh.owner.label()}, score: base - 3*d + kindBonus(ft, words[:k]), town: -1, core: nearbyCore(p.name, ll)})
				}
			}
		}
		if len(found) >= max(20, ms.opt.Limit) {
			break
		}
	}
	// Places sets add what the map doesn't name: springs, huts, climbing areas.
	for _, h := range placesNear(sets, center[0], center[1], 40, wanted) {
		ft := featureTypes[min(int(h.kind), len(featureTypes)-1)]
		bonus := kindBonus(ft, words[:k])
		x, y := unitsOf(h.lat, h.lon)
		near, town := c.pl.nearest(x, y)
		found = append(found, mapCand{MapPin: MapPin{Title: h.name, Kind: "feature", Type: ft.label, Lat: h.lat, Lon: h.lon, Zoom: ft.zoom, Near: c.pl.label(near, town, h.name),
			Link: mapLink(book, h.lat, h.lon, 14), Source: h.source, Water: h.water}, score: base - 2 - 3*h.km + bonus, town: -1, core: nearbyCore(h.name, [2]float64{h.lat, h.lon})})
	}
	if k == len(words) {
		// Favor visible places on wide or tall screens. A named town
		// supplies its own center, independent of the viewport.
		for i := range found {
			found[i].score += ms.proximity(found[i].Lat, found[i].Lon, 0.2)
		}
	}
	return found
}

func (ms *mapSearch) nearbyCenter(streets []*mapShard, location []string, minZoom float64) ([2]float64, bool) {
	if len(location) == 0 {
		if p := ms.opt.Near; p != nil && ms.opt.Zoom >= minZoom && math.Abs(p[0]) <= 85 && math.Abs(p[1]) <= 180 {
			return *p, true
		}
		return [2]float64{}, false
	}
	for _, c := range streets {
		if c.points {
			continue
		}
		if pt := ms.placeTerms(c, location, false); pt != nil {
			for _, a := range ms.anchors(c, pt) {
				lat, lon := streetLatLon(c.pl.x[a.place], c.pl.y[a.place])
				if ms.q.state == nil || ms.q.state.has(lat, lon) {
					return [2]float64{lat, lon}, true
				}
			}
		}
	}
	return [2]float64{}, false
}

// kindBonus favors places whose own kind is what was asked for — urgent care
// for "urgent care", not every clinic — and, a little, the kinds that matter
// more: a grocer over a dollar store.
func kindBonus(ft featureType, asked []string) float64 {
	own := map[string]bool{}
	for _, t := range Tokenize(ft.label) {
		own[t.Text] = true
	}
	if ft.label == "Emergency room" {
		own[Stem("hospital")] = true
	}
	bonus := float64(ft.rank) / 12
	for _, w := range asked {
		if !own[w] {
			return bonus
		}
	}
	return bonus + 20
}

// nearbyCore lets a named thing found nearby merge with the same thing found by
// name, while unnamed ones stay separate.
func nearbyCore(name string, at [2]float64) string {
	if name == "" {
		return fmt.Sprint(at)
	}
	var words []string
	for _, t := range Tokenize(name) {
		if !t.Extra && !IsStop(t.Text) {
			words = append(words, t.Text)
		}
	}
	return strings.Join(words, " ")
}
