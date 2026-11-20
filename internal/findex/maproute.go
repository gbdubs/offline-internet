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

	"github.com/gbdubs/offline-internet/internal/zim"
)

// Routing reads the road and trail shapes already in a map's detailed tiles, so
// it needs nothing extra on the drive. Tiles hold drawing data rather than a
// road network: junctions are worked out from where lines touch and cross, and
// turn restrictions and closures are unknown. Results are suggestions.

const (
	routeZoom    = 14
	routeExtent  = 4096
	joinPixels   = 5 // lines this close (about 3 m) are treated as touching
	maxRouteTile = 6000
	maxRouteNode = 3_500_000
	routeBudget  = 12 * time.Second
	maxSnapM     = 600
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
	speed   [rcCount]float64
	travel  float64 // real speed for time estimates, 0 to use speed
	foot    bool
	oneway  bool
	snapTo  [rcCount]bool
	maxFast float64
}

var routeModes = map[string]*routeMode{
	"trail": {speed: [rcCount]float64{0, 0, 1.4, 2, 2.6, 3.2, 3.6, 4.2, 4.5}, travel: 4, foot: true,
		snapTo: [rcCount]bool{rcTrack: true, rcPath: true}, maxFast: 4.5},
	"walk": {speed: [rcCount]float64{0, 1.5, 3, 3.6, 4.2, 5, 4.8, 4.2, 4.6}, travel: 4.8, foot: true,
		snapTo: [rcCount]bool{rcPrimary: true, rcSecondary: true, rcTertiary: true, rcMinor: true, rcService: true, rcTrack: true, rcPath: true}, maxFast: 5},
	"drive": {speed: [rcCount]float64{105, 90, 70, 60, 50, 40, 18, 12, 0}, oneway: true,
		snapTo: [rcCount]bool{rcMotorway: true, rcTrunk: true, rcPrimary: true, rcSecondary: true, rcTertiary: true, rcMinor: true, rcService: true, rcTrack: true}, maxFast: 105},
}

type routePt struct{ x, y int32 }

type roadLine struct {
	pts    []routePt
	class  uint8
	oneway int8
	noFoot bool
	noCar  bool
	raised bool // a bridge or tunnel doesn't meet what it crosses
	name   string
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
	x1, y1 := float64(x0+routeExtent), float64(y0+routeExtent)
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
func tileRoads(tile []byte, tx, ty int) []roadLine {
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
			class, name := "", ""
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
	splitAtJunctions(lines)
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
func splitAtJunctions(lines []roadLine) {
	type ref struct{ line, seg int32 }
	const cell = 7 // 128 units
	grid := map[uint64][]ref{}
	for i := range lines {
		p := lines[i].pts
		for k := 0; k+1 < len(p); k++ {
			x0, x1 := min(p[k].x, p[k+1].x)-joinPixels, max(p[k].x, p[k+1].x)+joinPixels
			y0, y1 := min(p[k].y, p[k+1].y)-joinPixels, max(p[k].y, p[k+1].y)+joinPixels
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
	near := int64(joinPixels * joinPixels)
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
	flags  uint8 // 1 no walking, 2 no driving, 4 against one-way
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
	ppm    float64 // map units per meter here
}

func newRouteGraph(load func(x, y int) []roadLine, lat float64) *routeGraph {
	return &routeGraph{load: load, ids: map[uint64]int32{}, tiles: map[uint32]bool{}, names: []string{""}, byName: map[string]int32{"": 0}, lines: map[uint32][]roadLine{},
		ppm: float64(int64(1)<<routeZoom) * routeExtent / (40075016.7 * math.Cos(lat*math.Pi/180))}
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
	return math.Hypot(float64(g.xs[a]-g.xs[b]), float64(g.ys[a]-g.ys[b])) / g.ppm
}

func (g *routeGraph) ensure(tx, ty int) {
	key := uint32(tx)<<16 | uint32(ty)
	if g.tiles[key] {
		return
	}
	g.tiles[key] = true
	lines := g.load(tx, ty)
	g.lines[key] = lines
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
		prev := g.node(l.pts[0])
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
	}
}

func (g *routeGraph) ensureAround(n int32) {
	x, y := int(g.xs[n]), int(g.ys[n])
	tx, ty := x/routeExtent, y/routeExtent
	g.ensure(tx, ty)
	if x%routeExtent <= 6 {
		g.ensure(tx-1, ty)
	}
	if x%routeExtent >= routeExtent-6 {
		g.ensure(tx+1, ty)
	}
	if y%routeExtent <= 6 {
		g.ensure(tx, ty-1)
	}
	if y%routeExtent >= routeExtent-6 {
		g.ensure(tx, ty+1)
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
	p      routePt
	a, b   int32
	meters float64
	name   string
	class  uint8
}

// snap finds the nearest usable line to a position.
func (g *routeGraph) snap(p routePt, m *routeMode, limit float64) (*routeSnap, bool) {
	tx, ty := int(p.x)/routeExtent, int(p.y)/routeExtent
	best := int64(math.MaxInt64)
	var out routeSnap
	var from, to routePt
	reach := 1
	for dx := -reach; dx <= reach; dx++ {
		for dy := -reach; dy <= reach; dy++ {
			g.ensure(tx+dx, ty+dy)
			for _, l := range g.lines[uint32(tx+dx)<<16|uint32(ty+dy)] {
				if !m.snapTo[l.class] || (m.foot && l.noFoot) || (!m.foot && l.noCar) {
					continue
				}
				for k := 0; k+1 < len(l.pts); k++ {
					if d, q := pointSeg(p, l.pts[k], l.pts[k+1]); d < best {
						best, out.p, out.name, out.class, from, to = d, q, l.name, l.class, l.pts[k], l.pts[k+1]
					}
				}
			}
		}
	}
	if best == math.MaxInt64 {
		return nil, false
	}
	out.meters = math.Sqrt(float64(best)) / g.ppm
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

// search connects two snapped positions.
func (g *routeGraph) search(ctx context.Context, a, b *routeSnap, m *routeMode, deadline time.Time) ([]routePt, []routeEdge, error) {
	start := g.tempNode(a, m)
	goal := g.tempNode(b, m)
	best := map[int32]float64{start: 0}
	prev := map[int32]routeStep{}
	done := map[int32]bool{}
	h := func(n int32) float64 { return g.dist(n, goal) / m.maxFast * 1.35 } // slightly greedy, for speed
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
		for i := range g.adj[n] {
			e := &g.adj[n][i]
			if !m.allows(e) || done[e.to] {
				continue
			}
			c := best[n] + float64(e.meters)/m.speed[e.class]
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
	name, ok := g.byName[s.name]
	if !ok {
		name = int32(len(g.names))
		g.names = append(g.names, s.name)
		g.byName[s.name] = name
	}
	for _, o := range []int32{s.a, s.b} {
		if o != n {
			d := float32(g.dist(n, o))
			g.adj[n] = append(g.adj[n], routeEdge{o, d, s.class, 0, name})
			g.adj[o] = append(g.adj[o], routeEdge{n, d, s.class, 0, name})
		}
	}
	return n
}

// --- the public side ---

// RoutePart is a stretch along one named road or trail.
type RoutePart struct {
	Name   string  `json:"name"`
	Meters float64 `json:"meters"`
}

// RouteResult is a path through the map.
type RouteResult struct {
	Points  [][2]float64 `json:"points"` // latitude, longitude
	Meters  float64      `json:"meters"`
	Minutes float64      `json:"minutes"`
	Parts   []RoutePart  `json:"parts,omitempty"`
	Gaps    []int        `json:"gaps,omitempty"` // legs joined by a straight line
	Millis  int          `json:"millis"`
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

func (m *Manager) routeArchive(book string) *zim.Archive {
	m.mu.RLock()
	defer m.mu.RUnlock()
	if a := m.indexes[book]; a != nil {
		return a.zim
	}
	return nil
}

func (m *Manager) tileLoader(book string, z *zim.Archive) func(x, y int) []roadLine {
	return func(x, y int) []roadLine {
		if x < 0 || y < 0 || x >= 1<<routeZoom || y >= 1<<routeZoom {
			return nil
		}
		key := fmt.Sprint(book, "/", x, "/", y)
		if l, ok := m.roads.get(key); ok {
			return slices.Clone(l)
		}
		var lines []roadLine
		if e, err := z.Find('C', fmt.Sprintf("tiles/%d/%d/%d.pbf", routeZoom, x, y)); err == nil && e != nil {
			if r, err := z.Resolve(e); err == nil {
				if b, err := z.Content(r); err == nil {
					func() {
						defer func() { // a malformed tile is skipped, not fatal
							if recover() != nil {
								lines = nil
							}
						}()
						lines = tileRoads(b, x, y)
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
	z := m.routeArchive(book)
	if md == nil || z == nil {
		return nil, errors.New("this map can't be used for routes yet")
	}
	g := newRouteGraph(m.tileLoader(book, z), lat)
	s, ok := g.snap(routeUnits(lat, lon), md, maxSnapM)
	if !ok {
		return &SnapResult{Lat: lat, Lon: lon}, nil
	}
	p := routeLatLon(s.p)
	return &SnapResult{p[0], p[1], math.Round(s.meters), s.name, true}, nil
}

// Route finds a way through a list of positions. A leg that can't be connected
// is drawn straight and reported, so a path is never silently wrong.
func (m *Manager) Route(ctx context.Context, book, mode string, stops [][2]float64) (*RouteResult, error) {
	start := time.Now()
	md := routeModes[mode]
	if md == nil {
		return nil, errors.New("unknown way of traveling")
	}
	if len(stops) < 2 || len(stops) > 100 {
		return nil, errors.New("a route needs between 2 and 100 points")
	}
	z := m.routeArchive(book)
	if z == nil {
		return nil, errors.New("this map can't be used for routes yet")
	}
	g := newRouteGraph(m.tileLoader(book, z), stops[0][0])
	deadline := start.Add(routeBudget)
	out := &RouteResult{}
	add := func(p [2]float64) {
		if n := len(out.Points); n == 0 || out.Points[n-1] != p {
			out.Points = append(out.Points, p)
		}
	}
	part := func(name string, meters float64) {
		if n := len(out.Parts); n > 0 && out.Parts[n-1].Name == name {
			out.Parts[n-1].Meters += meters
		} else {
			out.Parts = append(out.Parts, RoutePart{name, meters})
		}
	}
	minutes := 0.0
	straight := func(leg int) {
		d := distanceKM(stops[leg][0], stops[leg][1], stops[leg+1][0], stops[leg+1][1]) * 1000
		add(stops[leg])
		add(stops[leg+1])
		out.Meters += d
		out.Gaps = append(out.Gaps, leg)
		part("", d)
		speed := md.travel
		if speed == 0 {
			speed = 40
		}
		minutes += d / 1000 / speed * 60
	}
	snaps := make([]*routeSnap, len(stops))
	for i, s := range stops {
		if x, ok := g.snap(routeUnits(s[0], s[1]), md, maxSnapM); ok {
			snaps[i] = x
		}
	}
	for leg := 0; leg+1 < len(stops); leg++ {
		a, b := snaps[leg], snaps[leg+1]
		if a == nil || b == nil {
			straight(leg)
			continue
		}
		pts, edges, err := g.search(ctx, a, b, md, deadline)
		if err != nil {
			return nil, err
		}
		if pts == nil {
			straight(leg)
			continue
		}
		for _, p := range pts {
			add(routeLatLon(p))
		}
		for i := range edges {
			e := &edges[i]
			out.Meters += float64(e.meters)
			part(g.names[e.name], float64(e.meters))
			speed := md.travel
			if speed == 0 {
				speed = md.speed[e.class]
			}
			minutes += float64(e.meters) / 1000 / speed * 60
		}
	}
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
	for label, words := range map[string]string{"Campsite": "campsite campground camping camp", "Shelter": "shelter hut", "Water": "water drinking spring",
		"Viewpoint": "viewpoint overlook vista", "Trailhead": "trailhead", "Peak": "peak summit mountain",
		"Toilet": "toilet restroom bathroom washroom lavatory wc loo outhouse privy", "Parking": "parking",
		"Hospital": "hospital emergency er medical", "Emergency room": "hospital emergency er room medical",
		"Urgent care": "urgent care clinic walk doctor medical", "Community health center": "clinic health center community doctor medical",
		"Farmers market": "farmers farm market produce food", "Specialty food": "butcher bakery seafood produce food",
		"Butcher": "butcher meat food", "Bakery": "bakery bread", "Seafood market": "seafood fish market food", "Produce market": "produce fruit vegetables market food",
		"Food store": "food grocery groceries store", "Pharmacy": "pharmacy drugstore drug store", "Fire station": "fire station", "Police": "police station", "Waterfall": "waterfall", "Hot spring": "hot spring",
		"Spring": "spring water", "Campground": "campsite campground camping camp", "Camping area": "campsite camping camp", "Dispersed camping": "camping camp dispersed",
		"Hut": "hut shelter cabin", "Cabin": "cabin", "Fire lookout": "lookout", "Climbing area": "climbing crag bouldering", "Mountain bike trail": "biking mtb bike mountain",
		"Mountain bike area": "biking mtb bike mountain", "Off-road route": "offroad ohv atv jeep", "Off-road area": "offroad ohv atv jeep", "Pass": "pass",
		"Canyon": "canyon", "Valley": "valley", "Lake": "lake", "Reservoir": "reservoir", "Trail": "trail hike hiking", "Arch": "arch", "Glacier": "glacier",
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
	if f := featureOf(layer, class, sub, "x"); f > 0 && (name == "" || !strings.Contains(strings.ToLower(name), "trailhead")) {
		return f
	}
	if name != "" {
		if f := featureOf(layer, class, sub, name); f > 0 {
			return f
		}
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
				switch string(keys[k]) {
				case "class":
					class = vals[v]
				case "subclass":
					sub = vals[v]
				case "name":
					name = vals[v]
				}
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

// nearby answers "water" or "campsites near Estes Park" from the map's detail,
// including things that have no name and so can't be found by searching names.
func (ms *mapSearch) nearby(m *Manager, streets []*mapShard) []mapCand {
	words := slices.DeleteFunc(wordsOf(ms.q.words), func(w string) bool { return fillerWords[w] })
	if len(words) == 0 || len(streets) == 0 {
		return nil
	}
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
	if k == 0 {
		return nil
	}
	base := 190.0
	if k == len(words) { // nothing but kinds of thing: these are the answer, not names containing those words
		base = 235
	}
	c := streets[0]
	var center [2]float64
	switch {
	case k < len(words):
		pt := ms.placeTerms(c, words[k:], false)
		if pt == nil {
			return nil
		}
		a := ms.anchors(c, pt)
		if len(a) == 0 {
			return nil
		}
		center = [2]float64{}
		center[0], center[1] = streetLatLon(c.pl.x[a[0].place], c.pl.y[a[0].place])
	case ms.opt.Near != nil && ms.opt.Zoom >= 8:
		center = *ms.opt.Near
	default:
		return nil
	}
	z := c.sh.owner.zim
	if z == nil {
		return nil
	}
	here := routeUnits(center[0], center[1])
	tx, ty := int(here.x)/routeExtent, int(here.y)/routeExtent
	var found []mapCand
	book := c.sh.owner.info.Book
	for ring := 0; ring <= 9 && ms.ctx.Err() == nil; ring++ {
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
		if len(found) >= 20 {
			break
		}
	}
	// Places sets add what the map doesn't name: springs, huts, climbing areas.
	for _, h := range m.placesNear(center[0], center[1], 40, wanted) {
		ft := featureTypes[min(int(h.kind), len(featureTypes)-1)]
		bonus := kindBonus(ft, words[:k])
		x, y := unitsOf(h.lat, h.lon)
		near, town := c.pl.nearest(x, y)
		found = append(found, mapCand{MapPin: MapPin{Title: h.name, Kind: "feature", Type: ft.label, Lat: h.lat, Lon: h.lon, Zoom: ft.zoom, Near: c.pl.label(near, town, h.name),
			Link: mapLink(book, h.lat, h.lon, 14), Source: h.source}, score: base - 2 - 3*h.km + bonus, town: -1, core: nearbyCore(h.name, [2]float64{h.lat, h.lon})})
	}
	return found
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
