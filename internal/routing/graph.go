// Package routing plans trips over one compatible offline network at a time.
package routing

import (
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

type Point = [2]float64
type Closure struct {
	Center Point
	Radius float64
}
type Options struct {
	Mode, Provider, Priority string
	Stops, Approach          []Point
	TownCenters              map[Point]bool // label positions, which can be well off the road
	Closed                   []Closure
	Avoid                    map[string]bool
	Departure                time.Time
	Alternatives             bool
}
type tags map[string]string
type node struct {
	id       int64
	p        Point
	z        float64
	loaded   bool
	tags     tags
	turns    []turn
	filtered []int64 // ways at this junction removed by closures or profile rules
	out      []*edge
}
type turn struct {
	from, to int64
	only     bool
}
type rule struct {
	Via           []int64
	At, To, Start int64
	Tags          tags
}
type edge struct {
	a, b                  *node
	way                   int64
	tags                  tags
	shape                 []Point
	reverse               bool
	meters, seconds, cost float64
	rough                 bool
	// Original adjacent nodes survive splits at shaping points.
	from, to int64
}
type graph struct {
	opt               Options
	nodes             map[int64]*node
	rules             map[int64][]rule
	via               map[int64]bool
	corridor          []Point
	radius            float64
	zone              *time.Location
	provider, version string
	uncertain         bool
	hit               map[int]bool
}

var errLarge = errors.New("trip exceeds the offline detail limit, try a shorter stretch")
var ErrMissing = errors.New("no continuous routing coverage for this trip and mode")
var errPath = errors.New("no connected path found with these stops, access rules and closures")

func newGraph(o Options) *graph {
	if o.Departure.IsZero() {
		o.Departure = time.Now()
	}
	g := &graph{opt: o, nodes: map[int64]*node{}, rules: map[int64][]rule{}, via: map[int64]bool{}, hit: map[int]bool{}, radius: 3000, zone: time.UTC}
	g.corridor = slices.Concat(o.Approach, o.Stops)
	for i := 1; i < len(g.corridor); i++ {
		g.radius = max(g.radius, min(10000, dist(g.corridor[i-1], g.corridor[i])*.48))
	}
	return g
}
func (g *graph) node(id int64, p Point) *node {
	n := g.nodes[id]
	if n == nil {
		n = &node{id: id, p: p, z: -8192}
		g.nodes[id] = n
	}
	return n
}
func delta(a, b Point) (float64, float64) {
	return (b[1] - a[1]) * 111320 * math.Cos(a[0]*math.Pi/180), (b[0] - a[0]) * 111320
}
func dist(a, b Point) float64 { x, y := delta(a, b); return math.Hypot(x, y) }
func project(p, a, b Point) (Point, float64) {
	x, y := delta(a, b)
	u, v := delta(a, p)
	f := 0.
	if x*x+y*y > 0 {
		f = min(1, max(0, (x*u+y*v)/(x*x+y*y)))
	}
	q := Point{a[0] + f*(b[0]-a[0]), a[1] + f*(b[1]-a[1])}
	return q, dist(p, q)
}
func (g *graph) near(p Point, pad float64) bool {
	return nearPath(p, g.corridor, g.radius+pad)
}
func nearPath(p Point, path []Point, radius float64) bool {
	for i := 1; i < len(path); i++ {
		if _, d := project(p, path[i-1], path[i]); d <= radius {
			return true
		}
	}
	return false
}

var schedule = regexp.MustCompile(`^([a-z_0-9-]+)\s*@\s*\((?:(Mo|Tu|We|Th|Fr|Sa|Su)(?:-(Mo|Tu|We|Th|Fr|Sa|Su))?\s*)?(?:(\d\d:\d\d)-(\d\d:\d\d))?\)$`)

// Evaluate the common single weekly window. Unknown conditions fail closed.
func (g *graph) value(t tags, key string) string {
	c := t[key+":conditional"]
	if c == "" {
		return t[key]
	}
	m := schedule.FindStringSubmatch(c)
	if m == nil || m[2] == "" && m[4] == "" {
		g.uncertain = true
		return "unknown"
	}
	now := g.opt.Departure.In(g.zone)
	if m[4] != "" {
		for _, clock := range m[4:6] {
			if _, err := time.Parse("15:04", clock); err != nil && clock != "24:00" {
				g.uncertain = true
				return "unknown"
			}
		}
		clock := now.Format("15:04")
		if m[4] < m[5] {
			if clock < m[4] || clock >= m[5] {
				return t[key]
			}
		} else if clock < m[5] {
			now = now.AddDate(0, 0, -1)
		} else if clock < m[4] {
			return t[key]
		}
	}
	if m[2] != "" {
		day := func(s string) int { return strings.Index("SuMoTuWeThFrSa", s) / 2 }
		start, end := day(m[2]), day(m[2])
		if m[3] != "" {
			end = day(m[3])
		}
		if (int(now.Weekday())-start+7)%7 > (end-start+7)%7 {
			return t[key]
		}
	}
	return m[1]
}
func (g *graph) keys() []string {
	switch g.opt.Mode {
	case "drive":
		return []string{"motorcar", "motor_vehicle", "vehicle"}
	case "bike":
		return []string{"bicycle", "vehicle"}
	}
	return []string{"foot"}
}
func (g *graph) access(t tags, dir string) bool {
	mode := g.opt.Mode
	if t["locked"] == "yes" || t["entrance"] == "no" {
		return false
	}
	for _, k := range append(g.keys(), "access") {
		v := ""
		if dir != "" {
			v = g.value(t, k+":"+dir)
		}
		if v == "" {
			v = g.value(t, k)
		}
		if v != "" {
			switch v {
			case "yes", "permissive", "designated", "official", "public", "allowed":
				return true
			default:
				return false
			}
		}
	}
	switch t["barrier"] {
	case "", "no", "entrance", "cattle_grid", "toll_booth", "border_control":
	case "bollard", "kerb", "cycle_barrier":
		return mode != "drive"
	case "stile", "turnstile", "kissing_gate":
		return mode == "walk" || mode == "trail"
	default:
		return false
	}
	return true
}
func (g *graph) allowed(t tags, rev bool) bool {
	h, m := t["highway"], g.opt.Mode
	dir := "forward"
	if rev {
		dir = "backward"
	}
	if !g.access(t, dir) {
		return false
	}
	switch h {
	case "motorway", "motorway_link", "trunk", "trunk_link":
		if m != "drive" && t[g.keys()[0]] == "" {
			return false
		}
	case "footway", "steps", "pedestrian", "path", "bridleway", "cycleway":
		if m == "drive" && t["motorcar"] == "" && t["motor_vehicle"] == "" {
			return false
		}
		if m == "bike" && (h == "footway" || h == "steps" || h == "pedestrian" || h == "bridleway") && t["bicycle"] == "" {
			return false
		}
		if m != "drive" && m != "bike" && h == "cycleway" && t["foot"] == "" {
			return false
		}
	case "primary", "secondary", "tertiary", "primary_link", "secondary_link", "tertiary_link", "residential", "service", "living_street", "unclassified", "track", "road":
	default:
		return false
	}
	var oneway string
	for _, key := range g.keys() {
		if oneway = g.value(t, "oneway:"+key); oneway != "" {
			break
		}
	}
	if oneway == "" && (m == "drive" || m == "bike") {
		oneway = g.value(t, "oneway")
		if oneway == "" && (t["junction"] == "roundabout" || h == "motorway") {
			oneway = "yes"
		}
	}
	switch oneway {
	case "yes", "1", "true":
		return !rev
	case "-1":
		return rev
	case "", "no", "0", "false":
		return true
	}
	return false
}
func (g *graph) link(a, b *node, id int64, t tags, shape []Point) {
	if a == b {
		return
	}
	// Keep junction membership even when the only permitted exit is
	// closed. Its absence must never make a different turn legal.
	filtered := func() {
		if id != 0 {
			a.filtered = append(a.filtered, id)
			b.filtered = append(b.filtered, id)
		}
	}
	rev, fwd := g.allowed(t, true), g.allowed(t, false)
	if !rev && !fwd {
		filtered()
		return
	}
	d := 0.
	p := a.p
	for i := 0; i <= len(shape); i++ {
		q := b.p
		if i < len(shape) {
			q = shape[i]
		}
		for j, c := range g.opt.Closed {
			if _, m := project(c.Center, p, q); m <= c.Radius {
				g.hit[j] = true
				filtered()
				return
			}
		}
		d += dist(p, q)
		p = q
	}
	if d < .01 {
		return
	}
	h := t["highway"]
	rough := strings.Contains(" unpaved gravel ground dirt grass sand mud earth rock cobblestone ", " "+t["surface"]+" ") || h == "track" && t["surface"] == ""
	if g.opt.Avoid["rough"] && rough || g.opt.Avoid["tolls"] && t["toll"] == "yes" || g.opt.Avoid["motorways"] && strings.HasPrefix(h, "motorway") {
		filtered()
		return
	}
	if !rev && id != 0 {
		b.filtered = append(b.filtered, id)
	}
	if !fwd && id != 0 {
		a.filtered = append(a.filtered, id)
	}
	for _, r := range []bool{false, true} {
		if r && !rev || !r && !fwd {
			continue
		}
		s, e := a, b
		if r {
			s, e = b, a
		}
		s.out = append(s.out, &edge{a: s, b: e, way: id, tags: t, shape: shape, reverse: r, meters: d, rough: rough, from: s.id, to: e.id})
	}
}
func (e *edge) geometry() []Point {
	out := make([]Point, 0, len(e.shape)+2)
	out = append(out, e.a.p)
	if e.reverse {
		for i := len(e.shape) - 1; i >= 0; i-- {
			out = append(out, e.shape[i])
		}
	} else {
		out = append(out, e.shape...)
	}
	return append(out, e.b.p)
}
func (e *edge) climb() float64 {
	if e.a.z <= -8192 || e.b.z <= -8192 {
		return 0
	}
	return max(0, e.b.z-e.a.z)
}
func (e *edge) price(mode string) {
	h := e.tags["highway"]
	speed, weight := 4.8, 1.
	switch mode {
	case "drive":
		speed = 35
		switch h {
		case "motorway":
			speed = 105
		case "trunk":
			speed = 85
		case "primary":
			speed = 65
		case "secondary", "tertiary":
			speed = 50
		case "service", "track":
			speed = 15
		}
		if v, err := strconv.Atoi(strings.TrimSuffix(e.tags["maxspeed"], " mph")); err == nil && v > 0 {
			cap := float64(v)
			if strings.HasSuffix(e.tags["maxspeed"], " mph") {
				cap *= 1.609
			}
			speed = min(speed, cap)
		}
	case "bike":
		speed = 18
		if h == "primary" || h == "secondary" {
			weight = 1.7
		} else if h == "cycleway" {
			weight = .85
		}
	case "trail":
		if h != "track" && h != "path" && h != "footway" {
			weight = 1.5
		}
	}
	if e.rough {
		speed *= .75
	}
	e.seconds = e.meters * 3.6 / speed
	if mode != "drive" {
		e.seconds += e.climb() * 5
	}
	e.cost = e.seconds * weight
}

// Preserve the suffix of distinct way IDs that can still match a via way.
// The incoming edge also distinguishes two approaches on the same way.
func (g *graph) restriction(r rule) string {
	for _, k := range g.keys() {
		for _, ex := range strings.Split(r.Tags["except"], ";") {
			if strings.TrimSpace(ex) == k {
				return ""
			}
		}
		if v := g.value(r.Tags, "restriction:"+k); v != "" {
			return v
		}
	}
	if g.opt.Mode == "trail" || g.opt.Mode == "walk" {
		return ""
	}
	return g.value(r.Tags, "restriction")
}
func (g *graph) legal(in, out *edge, history string) bool {
	if in == nil {
		return true
	}
	only, match := false, false
	for _, r := range out.a.turns {
		if r.from != in.from {
			continue
		}
		if r.only {
			only = true
			match = match || r.to == out.to
		} else if r.to == out.to {
			return false
		}
	}
	if only && !match {
		return false
	}
	if len(g.rules) == 0 || history == "" && len(g.rules[in.way]) == 0 {
		return true
	}
	seq := history + wayKey(in.way)
	// A via-way rule starts at the junction to its first via way.
	for _, from := range strings.Split(strings.Trim(seq, "/"), "/") {
		id, _ := strconv.ParseInt(from, 10, 64)
		only, match = false, false
		for _, r := range g.rules[id] {
			if r.At != 0 && out.a.id != r.At {
				continue
			}
			v := g.restriction(r)
			if v == "" {
				continue
			}
			prefix := wayKey(id)
			target := r.To
			final := true
			for _, via := range r.Via {
				if strings.HasSuffix(seq, prefix) {
					target = via
					final = false
					break
				}
				prefix += wayKey(via)
			}
			if !strings.HasSuffix(seq, prefix) {
				continue
			}
			if len(r.Via) > 0 && prefix == wayKey(id) && (r.Start != 0 && out.a.id != r.Start || r.Start == 0 && !out.a.hasWay(target)) {
				continue
			}
			if len(r.Via) > 0 && out.way == in.way && out.to != in.from && !out.a.hasWay(target) {
				continue
			}
			hit := out.way == target
			if target == in.way && strings.HasSuffix(v, "u_turn") {
				hit = hit && out.to == in.from
			}
			if v == "unknown" {
				return false
			}
			if strings.HasPrefix(v, "only_") {
				only = true
				match = match || hit
			} else if final && hit {
				return false
			}
		}
		if only && !match {
			return false
		}
	}
	return true
}
func (n *node) hasWay(id int64) bool {
	for _, way := range n.filtered {
		if way == id {
			return true
		}
	}
	for _, e := range n.out {
		if e.way == id {
			return true
		}
	}
	return false
}
func wayKey(id int64) string { return "/" + strconv.FormatInt(id, 10) }
