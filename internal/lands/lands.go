// Package lands holds the outlines of public lands — national forests and
// parks, BLM land, wildlife refuges, wilderness, state and local parks — in a
// compact file: each area's name, kind, manager and public access, and its
// outline at three levels of detail, as small steps between points.
package lands

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Ext is the file extension of a lands file.
const Ext = ".lands"

const magic = "#ark-lands 1"

// Detail levels: for a whole region, for a county or so, and close in.
const (
	Overview = iota
	Medium
	Detail
	levels
)

// Access says whether the public may enter, as PAD-US records it.
const (
	AccessUnknown = iota
	AccessOpen
	AccessRestricted
	AccessClosed
)

// AccessText describes an access code for people.
func AccessText(a uint8) string {
	switch a {
	case AccessOpen:
		return "Open to the public"
	case AccessRestricted:
		return "Restricted access: permits, seasons or hours may apply"
	case AccessClosed:
		return "Closed to the public"
	}
	return "Public access unknown"
}

// Ring is a closed outline as longitude, latitude pairs. Holes are rings too:
// a point is inside an area when it is inside an odd number of its rings.
type Ring [][2]float64

// Area is one public land unit.
type Area struct {
	Name    string
	Kind    string // "National Forest", "BLM land", "Wilderness"…
	Manager string // who manages it
	Access  uint8
	Acres   float64
	Label   [2]float64 // where to put its name: longitude, latitude
	Rings   [levels][]Ring
}

// Write stores areas at about ten meters' precision.
func Write(path, title string, areas []Area) error {
	const perDegree = 1e5 / 10
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\t%s\t%d\n", magic, clean(title), int(perDegree))
	var tmp [binary.MaxVarintLen64]byte
	put := func(v uint64) { b.Write(tmp[:binary.PutUvarint(tmp[:], v)]) }
	putInt := func(v int64) { put(uint64(v<<1) ^ uint64(v>>63)) }
	text := func(s string) { s = clean(s); put(uint64(len(s))); b.WriteString(s) }
	q := func(v float64) int64 { return int64(math.Round(v * perDegree)) }
	put(uint64(len(areas)))
	for _, a := range areas {
		text(a.Name)
		text(a.Kind)
		text(a.Manager)
		b.WriteByte(a.Access)
		put(uint64(math.Round(a.Acres)))
		putInt(q(a.Label[0]))
		putInt(q(a.Label[1]))
		for _, rings := range a.Rings {
			put(uint64(len(rings)))
			var px, py int64
			for _, r := range rings {
				put(uint64(len(r)))
				for _, p := range r {
					x, y := q(p[0]), q(p[1])
					putInt(x - px)
					putInt(y - py)
					px, py = x, y
				}
			}
		}
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		return err
	}
	z := enc.EncodeAll(b.Bytes(), nil)
	enc.Close()
	tmpPath := path + ".tmp"
	defer os.Remove(tmpPath)
	if err := os.WriteFile(tmpPath, z, 0o644); err != nil {
		return err
	}
	return os.Rename(tmpPath, path)
}

func clean(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\r' {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

var dec, _ = zstd.NewReader(nil, zstd.WithDecoderMaxMemory(1<<30))

// Set is a lands file in memory. Outlines stay encoded until asked for.
type Set struct {
	Title string
	scale float64
	data  []byte
	areas []entry
	cells map[[2]int32][]int32 // one-degree cells to areas
}

type entry struct {
	name, kind, manager string
	access              uint8
	acres               float64
	label               [2]float64
	bbox                [4]float64  // west, south, east, north
	geo                 [levels]int // where each level's rings start in data
}

// Open reads a lands file.
func Open(path string) (*Set, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 512<<20))
	if err != nil {
		return nil, err
	}
	b, err := dec.DecodeAll(raw, nil)
	if err != nil {
		return nil, fmt.Errorf("lands file is damaged: %w", err)
	}
	line, rest, ok := bytes.Cut(b, []byte("\n"))
	head := strings.Split(string(line), "\t")
	if !ok || len(head) < 3 || head[0] != magic {
		return nil, errors.New("not a lands file")
	}
	scale, err := strconv.ParseFloat(head[2], 64)
	if err != nil || scale <= 0 {
		return nil, errors.New("lands file is damaged")
	}
	s := &Set{Title: head[1], scale: scale, data: rest, cells: map[[2]int32][]int32{}}
	r := reader{b: rest}
	n := r.uint()
	if n > 10_000_000 {
		return nil, errors.New("lands file is damaged")
	}
	for i := 0; i < int(n) && r.err == nil; i++ {
		e := entry{name: r.text(), kind: r.text(), manager: r.text()}
		e.access = r.byte()
		e.acres = float64(r.uint())
		e.label = [2]float64{float64(r.int()) / scale, float64(r.int()) / scale}
		e.bbox = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
		for lv := 0; lv < levels; lv++ {
			e.geo[lv] = r.at
			r.rings(func(x, y int64) {
				lon, lat := float64(x)/scale, float64(y)/scale
				e.bbox = [4]float64{min(e.bbox[0], lon), min(e.bbox[1], lat), max(e.bbox[2], lon), max(e.bbox[3], lat)}
			}, nil)
		}
		if r.err != nil {
			break
		}
		id := int32(len(s.areas))
		s.areas = append(s.areas, e)
		for cx := int32(math.Floor(e.bbox[0])); cx <= int32(math.Floor(e.bbox[2])); cx++ {
			for cy := int32(math.Floor(e.bbox[1])); cy <= int32(math.Floor(e.bbox[3])); cy++ {
				s.cells[[2]int32{cx, cy}] = append(s.cells[[2]int32{cx, cy}], id)
			}
		}
	}
	if r.err != nil {
		return nil, fmt.Errorf("lands file is damaged: %w", r.err)
	}
	return s, nil
}

type reader struct {
	b   []byte
	at  int
	err error
}

func (r *reader) uint() uint64 {
	if r.err != nil {
		return 0
	}
	v, n := binary.Uvarint(r.b[r.at:])
	if n <= 0 {
		r.err = errors.New("truncated")
		return 0
	}
	r.at += n
	return v
}

func (r *reader) int() int64 { u := r.uint(); return int64(u>>1) ^ -int64(u&1) }

func (r *reader) byte() uint8 {
	if r.err != nil || r.at >= len(r.b) {
		r.err = errors.New("truncated")
		return 0
	}
	r.at++
	return r.b[r.at-1]
}

func (r *reader) text() string {
	n := r.uint()
	if r.err != nil || n > uint64(len(r.b)-r.at) {
		r.err = errors.New("truncated")
		return ""
	}
	s := string(r.b[r.at : r.at+int(n)])
	r.at += int(n)
	return s
}

// rings walks one level's rings, calling point for each point and end after
// each ring.
func (r *reader) rings(point func(x, y int64), end func()) {
	nr := r.uint()
	var x, y int64
	for i := uint64(0); i < nr && r.err == nil; i++ {
		np := r.uint()
		if np > uint64(len(r.b)) {
			r.err = errors.New("damaged ring")
			return
		}
		for k := uint64(0); k < np && r.err == nil; k++ {
			x += r.int()
			y += r.int()
			point(x, y)
		}
		if end != nil {
			end()
		}
	}
}

// Len is how many areas the set holds.
func (s *Set) Len() int { return len(s.areas) }

// Info is an area without its outline.
type Info struct {
	ID      int        `json:"id"`
	Name    string     `json:"name"`
	Kind    string     `json:"kind"`
	Manager string     `json:"manager,omitempty"`
	Access  string     `json:"access"`
	Open    bool       `json:"open"`
	Acres   float64    `json:"acres"`
	Label   [2]float64 `json:"label"` // longitude, latitude
}

func (s *Set) info(i int32) Info {
	e := &s.areas[i]
	return Info{int(i), e.name, e.kind, e.manager, AccessText(e.access), e.access == AccessOpen, e.acres, e.label}
}

// All lists every area, for indexing names.
func (s *Set) All() []Info {
	out := make([]Info, len(s.areas))
	for i := range s.areas {
		out[i] = s.info(int32(i))
	}
	return out
}

// Outline decodes an area's rings at a level, keeping those that reach into
// the box (west, south, east, north), or all with a nil box.
func (s *Set) Outline(id int, level int, box *[4]float64) []Ring {
	if id < 0 || id >= len(s.areas) || level < 0 || level >= levels {
		return nil
	}
	r := reader{b: s.data, at: s.areas[id].geo[level]}
	var out []Ring
	var cur Ring
	bb := [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	r.rings(func(x, y int64) {
		p := [2]float64{float64(x) / s.scale, float64(y) / s.scale}
		cur = append(cur, p)
		bb = [4]float64{min(bb[0], p[0]), min(bb[1], p[1]), max(bb[2], p[0]), max(bb[3], p[1])}
	}, func() {
		if box == nil || (bb[0] <= box[2] && bb[2] >= box[0] && bb[1] <= box[3] && bb[3] >= box[1]) {
			out = append(out, cur)
		}
		cur = nil
		bb = [4]float64{math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)}
	})
	return out
}

// In lists areas whose outlines reach into a box, largest first.
func (s *Set) In(box [4]float64) []Info {
	seen := map[int32]bool{}
	var out []Info
	for cx := int32(math.Floor(box[0])); cx <= int32(math.Floor(box[2])); cx++ {
		for cy := int32(math.Floor(box[1])); cy <= int32(math.Floor(box[3])); cy++ {
			for _, i := range s.cells[[2]int32{cx, cy}] {
				e := &s.areas[i]
				if seen[i] || e.bbox[0] > box[2] || e.bbox[2] < box[0] || e.bbox[1] > box[3] || e.bbox[3] < box[1] {
					continue
				}
				seen[i] = true
				out = append(out, s.info(i))
			}
		}
	}
	sortLargest(out)
	return out
}

// At lists the areas a point is in, smallest first: a wilderness inside a
// national forest comes before the forest.
func (s *Set) At(lon, lat float64) []Info {
	var out []Info
	for _, i := range s.cells[[2]int32{int32(math.Floor(lon)), int32(math.Floor(lat))}] {
		e := &s.areas[i]
		if lon < e.bbox[0] || lon > e.bbox[2] || lat < e.bbox[1] || lat > e.bbox[3] {
			continue
		}
		if inside(s.Outline(int(i), Detail, &[4]float64{lon, lat, lon, lat}), lon, lat) {
			out = append(out, s.info(i))
		}
	}
	sortLargest(out)
	for l, r := 0, len(out)-1; l < r; l, r = l+1, r-1 {
		out[l], out[r] = out[r], out[l]
	}
	return out
}

func sortLargest(list []Info) {
	for i := 1; i < len(list); i++ { // insertion sort: lists are short
		for k := i; k > 0 && list[k].Acres > list[k-1].Acres; k-- {
			list[k], list[k-1] = list[k-1], list[k]
		}
	}
}

// inside is the even-odd rule over all rings, so holes count as outside.
func inside(rings []Ring, x, y float64) bool {
	in := false
	for _, r := range rings {
		for i, j := 0, len(r)-1; i < len(r); j, i = i, i+1 {
			if (r[i][1] > y) != (r[j][1] > y) && x < (r[j][0]-r[i][0])*(y-r[i][1])/(r[j][1]-r[i][1])+r[i][0] {
				in = !in
			}
		}
	}
	return in
}

// Polygons groups rings into outer boundaries, each followed by its holes, as
// GeoJSON's MultiPolygon wants. Outer boundaries are wound clockwise, as the
// sources wind them, and holes the other way.
func Polygons(rings []Ring) [][]Ring {
	var out [][]Ring
	for _, r := range rings {
		var s float64
		for i := range r {
			j := (i + 1) % len(r)
			s += r[i][0]*r[j][1] - r[j][0]*r[i][1]
		}
		switch {
		case s <= 0:
			out = append(out, []Ring{r})
		case len(out) > 0:
			out[len(out)-1] = append(out[len(out)-1], r)
		}
	}
	return out
}

// WriteSubset keeps whole intersecting units, including holes and each
// level of detail. Cutting an outline could suggest a false land boundary.
func (s *Set) WriteSubset(path string, bounds [4]float64, keep func([4]float64, [][][2]float64) bool) error {
	var out []Area
	for i, e := range s.areas {
		if e.bbox[0] > bounds[2] || e.bbox[2] < bounds[0] || e.bbox[1] > bounds[3] || e.bbox[3] < bounds[1] {
			continue
		}
		detail := s.Outline(i, Detail, nil)
		rings := make([][][2]float64, len(detail))
		for j, r := range detail {
			rings[j] = r
		}
		if !keep(e.bbox, rings) {
			continue
		}
		a := Area{Name: e.name, Kind: e.kind, Manager: e.manager, Access: e.access, Acres: e.acres, Label: e.label}
		a.Rings[Detail] = detail
		for j := range Detail {
			a.Rings[j] = s.Outline(i, j, nil)
		}
		out = append(out, a)
	}
	return Write(path, s.Title, out)
}
