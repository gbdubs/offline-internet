package routing

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
)

type Maneuver struct {
	Index       int    `json:"index"`
	Type        string `json:"type"`
	Instruction string `json:"instruction"`
	Lanes       string `json:"lanes,omitempty"`
}
type Part struct {
	Name   string  `json:"name"`
	Meters float64 `json:"meters"`
}
type Segment struct {
	Points    []Point    `json:"points"`
	Meters    float64    `json:"meters"`
	Minutes   float64    `json:"minutes"`
	Climb     float64    `json:"climb"`
	Rough     float64    `json:"rough"`
	Parts     []Part     `json:"parts"`
	Guidance  string     `json:"guidance"`
	Maneuvers []Maneuver `json:"maneuvers"`
	Provider  string     `json:"provider"`
	Version   string     `json:"version"`
	Warnings  []string   `json:"warnings"`
	Avoided   int        `json:"avoided,omitempty"`
}
type Result struct {
	Segment
	SnapMeters   []float64 `json:"snapMeters"`
	Segments     []Segment `json:"segments"`
	Alternatives []*Result `json:"alternatives,omitempty"`
	Millis       int64     `json:"millis"`
}
type state struct {
	in      *edge
	next    int
	history string
}
type step struct {
	state
	prev           *step
	cost, estimate float64
}
type queue []*step

func (q queue) Len() int           { return len(q) }
func (q queue) Less(i, j int) bool { return q[i].estimate < q[j].estimate }
func (q queue) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *queue) Push(v any)        { *q = append(*q, v.(*step)) }
func (q *queue) Pop() any          { a := *q; v := a[len(a)-1]; *q = a[:len(a)-1]; return v }

const maxPinDistance = 600 // meters, also used by the street map

var errSnap = errors.New("no accessible road or path within 600 m")

// Split both directions of the same physical link. No other line crossing
// this point becomes connected, even at a bridge or a tunnel.
func (g *graph) snap(p Point, limit float64, accept func(*node) bool) (*node, float64) {
	var best *edge
	var point Point
	var index int
	for _, n := range g.nodes {
		if !n.loaded || accept != nil && !accept(n) {
			continue
		}
		for _, e := range n.out {
			if !e.b.loaded || dist(p, n.p) > e.meters+limit {
				continue
			}
			path := e.geometry()
			for i := 1; i < len(path); i++ {
				q, d := project(p, path[i-1], path[i])
				// Never snap an off-road POI to the nearby freeway or an exit ramp.
				if g.opt.Mode == "drive" && d > 5 && strings.HasPrefix(e.tags["highway"], "motorway") {
					continue
				}
				if d < limit || d == limit && (best == nil || e.a.id < best.a.id || e.a.id == best.a.id && e.way < best.way) {
					limit, best, point, index = d, e, q, i
				}
			}
		}
	}
	if best == nil {
		return nil, limit
	}
	for _, n := range []*node{best.a, best.b} {
		if dist(n.p, point) < .5 {
			return n, dist(p, n.p)
		}
	}
	n := g.node(-int64(len(g.nodes)+1), point)
	n.loaded = true
	path := best.geometry()
	first := 0.
	for i := 1; i < index; i++ {
		first += dist(path[i-1], path[i])
	}
	first += dist(path[index-1], point)
	if best.a.z > -8192 && best.b.z > -8192 {
		n.z = best.a.z + (best.b.z-best.a.z)*first/best.meters
	}
	for _, a := range []*node{best.a, best.b} {
		for i, e := range a.out {
			if e != best && (e.a != best.b || e.b != best.a || e.way != best.way || e.reverse == best.reverse || !slices.Equal(e.shape, best.shape)) {
				continue
			}
			u, v := *e, *e
			u.b, v.a = n, n
			u.meters, v.meters = first, e.meters-first
			left, right := path[1:index], path[index:len(path)-1]
			if a != best.a {
				u.meters, v.meters = v.meters, u.meters
				left, right = right, left
			}
			if best.reverse {
				slices.Reverse(left)
				slices.Reverse(right)
			}
			u.shape, v.shape = slices.Clone(left), slices.Clone(right)
			if best.reverse {
				slices.Reverse(left)
				slices.Reverse(right)
			}
			u.price(g.opt.Mode)
			v.price(g.opt.Mode)
			a.out[i] = &u
			n.out = append(n.out, &v)
			break
		}
	}
	return n, dist(p, n.p)
}
func (g *graph) advance(s state, e *edge) state {
	if s.in != nil && e.way != s.in.way {
		if g.via[e.way] && (len(g.rules[s.in.way]) > 0 || s.history != "") && len(s.history) < 512 {
			s.history += wayKey(s.in.way)
		} else {
			s.history = ""
		}
	}
	s.in = e
	return s
}
func (g *graph) search(ctx context.Context, stops []*node, penalty map[*edge]bool, initial state) ([]*step, error) {
	// Remaining straight-line distance is an admissible lower bound across all stops.
	left := make([]float64, len(stops)+1)
	speed := map[string]float64{"drive": 32, "bike": 6, "walk": 1.4, "trail": 1.4}[g.opt.Mode]
	if g.opt.Priority == "short" {
		speed = 1 // both the edge costs and lower bound are in meters
	}
	for i := len(stops) - 2; i >= 0; i-- {
		left[i] = left[i+1] + dist(stops[i].p, stops[i+1].p)/speed
	}
	initial.next = 1
	q := queue{{state: initial}}
	seen := map[state]float64{}
	for len(q) > 0 {
		cur := heap.Pop(&q).(*step)
		if cur.cost > seen[cur.state] {
			continue
		}
		if cur.next == len(stops) {
			var path []*step
			for ; cur.prev != nil; cur = cur.prev {
				path = append(path, cur)
			}
			slices.Reverse(path)
			return path, nil
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if len(seen) > 1200000 {
			return nil, errLarge
		}
		a := stops[0]
		if cur.in != nil {
			a = cur.in.b
		}
		// A replan can start at a stop with an incoming edge from the approach.
		atStop := cur.prev == nil || cur.next != cur.prev.next
		for _, e := range a.out {
			if !atStop && cur.in != nil && cur.in.a == e.b && len(a.out) > 1 {
				continue
			}
			if !e.b.loaded || !g.legal(cur.in, e, cur.history) {
				continue
			}
			if e.cost == 0 {
				e.price(g.opt.Mode)
			}
			weight := e.cost
			switch g.opt.Priority {
			case "short":
				weight = e.meters
			case "fast":
				weight = e.seconds
			}
			cost := cur.cost + weight
			if penalty[e] {
				cost += weight * 1.3
			}
			if g.opt.Priority == "" && cur.in != nil && cur.in.way != e.way && g.opt.Mode == "drive" {
				cost += 4
			}
			s := g.advance(cur.state, e)
			if e.b == stops[s.next] {
				s.next++
			}
			if old, ok := seen[s]; ok && old <= cost {
				continue
			}
			seen[s] = cost
			estimate := cost
			if s.next < len(stops) {
				estimate += left[s.next] + dist(e.b.p, stops[s.next].p)/speed
			}
			heap.Push(&q, &step{s, cur, cost, estimate})
		}
	}
	return nil, errPath
}
func (e *edge) name() string {
	if v := e.tags["name"]; v != "" {
		return v
	}
	return e.tags["ref"]
}
func decision(in, out *edge, index int) *Maneuver {
	if in == nil || in.way == out.way && out.a.id < 0 && in.a != out.b {
		return nil
	}
	a, b := in.geometry(), out.geometry()
	x, y := delta(a[len(a)-2], out.a.p)
	u, v := delta(out.a.p, b[1])
	angle := math.Atan2(y*u-x*v, x*u+y*v) * 180 / math.Pi
	kind, action := "straight", "Continue"
	switch {
	case out.tags["junction"] == "roundabout":
		if in.tags["junction"] == "roundabout" {
			return nil
		}
		kind, action = "roundabout", "Enter the roundabout"
	case in.tags["junction"] == "roundabout":
		kind, action = "exit", "Leave the roundabout"
	case strings.HasSuffix(out.tags["highway"], "_link") && !strings.HasSuffix(in.tags["highway"], "_link"):
		kind, action = "exit", "Take the ramp"
		if ref := out.a.tags["ref"]; ref != "" {
			action = "Take exit " + ref
		}
	case math.Abs(angle) > 155:
		kind, action = "u-turn", "Make a U-turn"
	case len(out.a.out) <= 2 && in.name() == out.name():
		return nil
	case angle > 45:
		kind, action = "right", "Turn right"
	case angle < -45:
		kind, action = "left", "Turn left"
	case angle > 19:
		kind, action = "slight-right", "Bear right"
	case angle < -19:
		kind, action = "slight-left", "Bear left"
	case len(out.a.out) <= 2 || in.name() == out.name():
		return nil
	}
	if out.name() != "" {
		action += " onto " + out.name()
	}
	if sign := strings.TrimSpace(out.tags["destination:ref"] + " " + out.tags["destination"]); sign != "" {
		action += " toward " + sign
	}
	lanes := in.tags["turn:lanes"]
	dir := "forward"
	if in.reverse {
		dir = "backward"
	}
	if v := in.tags["turn:lanes:"+dir]; v != "" {
		lanes = v
	}
	return &Maneuver{index, kind, action, lanes}
}
func (s *Segment) add(e *edge, in *edge) {
	if len(s.Points) == 0 {
		s.Points = append(s.Points, e.a.p)
	}
	if s.Guidance == "turns" {
		if m := decision(in, e, len(s.Points)-1); m != nil {
			s.Maneuvers = append(s.Maneuvers, *m)
		}
	}
	s.Points = append(s.Points, e.geometry()[1:]...)
	s.Meters += e.meters
	s.Minutes += e.seconds / 60
	s.Climb += e.climb()
	if e.rough {
		s.Rough += e.meters
	}
	if n := len(s.Parts); n > 0 && s.Parts[n-1].Name == e.name() {
		s.Parts[n-1].Meters += e.meters
	} else {
		s.Parts = append(s.Parts, Part{e.name(), e.meters})
	}
}
func (g *graph) result(path []*step, warnings []string) *Result {
	newSegment := func() Segment {
		guidance := "turns"
		if g.provider == "rd5" {
			guidance = "shape"
		}
		return Segment{Provider: g.provider, Version: g.version, Warnings: warnings, Guidance: guidance, Maneuvers: []Maneuver{}, Avoided: len(g.hit)}
	}
	r := &Result{Segment: newSegment()}
	s := newSegment()
	for _, p := range path {
		s.add(p.in, p.prev.in)
		r.add(p.in, p.prev.in)
		if p.next != p.prev.next {
			r.Segments = append(r.Segments, s)
			s = newSegment()
		}
	}
	return r
}

// A pin beside a disconnected driveway can be closer to it than to the
// street. On failure, try the network of the most precisely placed stop.
// Weak connectivity only selects candidates. Search still enforces turns,
// direction and access, and a pin on a road stays on that road.
func (g *graph) reconnect(ctx context.Context, pins []Point, stops []*node, snaps []float64) bool {
	anchor := slices.Index(snaps, slices.Min(snaps))
	if !slices.ContainsFunc(snaps, func(d float64) bool { return d > 5 }) {
		return false
	}
	parent := make(map[*node]*node)
	root := func(n *node) *node {
		for parent[n] != nil {
			if next := parent[parent[n]]; next != nil {
				parent[n] = next
			}
			n = parent[n]
		}
		return n
	}
	for _, n := range g.nodes {
		if ctx.Err() != nil {
			return false
		}
		if n.loaded {
			for _, e := range n.out {
				if e.b.loaded {
					if a, b := root(n), root(e.b); a != b {
						parent[b] = a
					}
				}
			}
		}
	}
	target := root(stops[anchor])
	connected := func(n *node) bool { return root(n) == target }
	changed := false
	for i, n := range stops {
		if connected(n) {
			continue
		}
		if snaps[i] <= 5 || ctx.Err() != nil {
			return false
		}
		next, d := g.snap(pins[i], min(maxPinDistance, snaps[i]+150), connected)
		if next == nil || i > 0 && next == stops[i-1] || i+1 < len(stops) && next == stops[i+1] {
			return false
		}
		if next != target {
			parent[next] = target
		}
		stops[i], snaps[i], changed = next, d, true
	}
	return changed
}

func (g *graph) route(ctx context.Context, o Options) (*Result, error) {
	start := time.Now()
	var warnings []string
	if g.provider == "rd5" {
		warnings = append(warnings, "BRouter • Ark profile. Limited access and turn data, no road names or via-way rules.")
	} else {
		warnings = append(warnings, "OSM snapshot. Check signs, entrances and access. Conditions use local departure time. Elevation unavailable.")
	}
	var stops []*node
	var snaps []float64
	for i, p := range slices.Concat(o.Approach, o.Stops) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		slot := i - len(o.Approach)
		limit := float64(maxPinDistance)
		if len(o.Approach) > 0 && slot <= 0 {
			// GPS history must describe the actual approach to the junction.
			limit = 80
			if o.Mode == "drive" {
				limit = 45
			}
		}
		for _, c := range o.Closed {
			if dist(p, c.Center) <= c.Radius {
				return nil, errors.New("a route point is inside a marked closure")
			}
		}
		n, d := g.snap(p, limit, nil)
		if n == nil {
			if slot < 0 || slot == 0 && len(o.Approach) > 0 {
				return nil, errors.New("could not match the GPS approach to a road")
			}
			return nil, fmt.Errorf("pin %d: %w", slot+1, errSnap)
		}
		if len(stops) > 0 && stops[len(stops)-1] == n {
			if slot > 0 {
				return nil, fmt.Errorf("pins %d and %d reach the same point. Move or remove one", slot, slot+1)
			}
			// Successive GPS samples can project to the same junction.
			snaps[len(snaps)-1] = d
			continue
		}
		stops = append(stops, n)
		snaps = append(snaps, d)
	}
	// Fix the observed approach before searching ahead. Alternatives must
	// start from the same incoming way and via-way history.
	var initial state
	if k := len(stops) - len(o.Stops); k > 0 {
		previous, err := g.search(ctx, stops[:k+1], nil, state{})
		if err != nil {
			return nil, err
		}
		initial = previous[len(previous)-1].state
		stops, snaps = stops[k:], snaps[k:]
	}
	path, err := g.search(ctx, stops, nil, initial)
	if errors.Is(err, errPath) && len(o.Approach) == 0 && len(g.hit) == 0 && g.reconnect(ctx, o.Stops, stops, snaps) {
		path, err = g.search(ctx, stops, nil, initial)
		warnings = append(warnings, "The closest road was disconnected. Using a nearby connected road.")
	}
	if slices.Max(snaps) > 12 {
		warnings = append(warnings, "Check the connection from the road to your pin.")
	}
	if err != nil {
		return nil, err
	}
	if g.uncertain {
		warnings = append(warnings, "Roads or turns with unknown conditions were excluded.")
	}
	r := g.result(path, warnings)
	r.SnapMeters = snaps
	if o.Alternatives {
		used := map[*edge]bool{}
		for _, p := range path {
			used[p.in] = true
		}
		other, err := g.search(ctx, stops, used, initial)
		if err == nil {
			shared := 0.
			for _, p := range other {
				if used[p.in] {
					shared += p.in.meters
				}
			}
			alt := g.result(other, warnings)
			alt.SnapMeters = r.SnapMeters
			if shared < r.Meters*.85 && alt.Minutes < r.Minutes*2 {
				r.Alternatives = append(r.Alternatives, alt)
			}
		}
	}
	r.Millis = time.Since(start).Milliseconds()
	return r, nil
}
