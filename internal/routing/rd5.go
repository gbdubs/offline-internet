// Native reader for segments4. Adapted from BRouter's PhysicalFile,
// MicroCache2 and StatCoderContext (MIT, see BRouter-LICENSE).
package routing

import (
	"context"
	_ "embed"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"os"
	"strconv"
	"strings"
)

//go:embed lookups.txt
var lookupText string
var lookup = func() map[string]map[int][]string {
	m := map[string]map[int][]string{"way": {}, "node": {}}
	for line := range strings.Lines(lookupText) {
		f := strings.Fields(line)
		i, _ := strconv.Atoi(f[1])
		m[f[0]][i] = f[2:]
	}
	return m
}()

var badRD = errors.New("damaged or unsupported BRouter segment")

func crc(data []byte) uint32 { return ^crc32.ChecksumIEEE(data) }

// Read just the indexes and requested cells. During installation visit every
// checksum, including those of empty-looking degree indexes.
func rd5(ctx context.Context, path string, t Tile, g *graph) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	stat, err := f.Stat()
	if err != nil {
		return err
	}
	var head [200]byte
	var tail [113]byte
	be := binary.BigEndian
	if _, err = f.ReadAt(head[:], 0); err != nil || be.Uint16(head[:]) != 11 || be.Uint16(head[8:]) > 3 {
		return badRD
	}
	if _, err = f.ReadAt(tail[:], stat.Size()-113); err != nil || be.Uint32(tail[8:]) != crc(head[:])^2 {
		return badRD
	}
	start := int64(200)
	for i := 0; i < 25; i++ {
		end := int64(be.Uint64(head[i*8:]) & 0xffffffffffff)
		if end == start {
			continue
		}
		if end < start+4096 || end > stat.Size()-113 {
			return badRD
		}
		var index [4096]byte
		if _, err = f.ReadAt(index[:], start); err != nil || crc(index[:]) != be.Uint32(tail[12+i*4:]) {
			return badRD
		}
		pos := start + 4096
		for j := 0; j < 1024; j++ {
			next := start + int64(be.Uint32(index[j*4:]))
			if pos == next {
				continue
			}
			if next < pos+4 || next > end || next-pos > 16<<20 {
				return badRD
			}
			y := (int(t.Bounds[0])+i%5)*32 + j/32
			x := (int(t.Bounds[1])+i/5)*32 + j%32
			if g == nil || g.near(Point{(float64(y) + .5) / 32, (float64(x) + .5) / 32}, 2600) {
				if err := ctx.Err(); err != nil {
					return err
				}
				data := make([]byte, next-pos)
				if _, err = f.ReadAt(data, pos); err != nil {
					return err
				}
				n := len(data) - 4
				if crc(data[:n])^2 != be.Uint32(data[n:]) {
					return badRD
				}
				if err := decodeCell(data[:n], x*31250, y*31250, g); err != nil {
					return err
				}
				if g != nil && len(g.nodes) > 600000 {
					return errLarge
				}
			}
			pos = next
		}
		if pos != end {
			return badRD
		}
		start = end
	}
	if start != stat.Size()-113 {
		return badRD
	}
	return nil
}

type bits struct {
	data       []byte
	at, leaves int
}

func (b *bits) read(n int) int {
	if n > 30 || b.at+n > 8*len(b.data) {
		panic(badRD)
	}
	v := 0
	for i := 0; i < n; i++ {
		v |= int((b.data[b.at>>3]>>(b.at&7))&1) << i
		b.at++
	}
	return v
}
func (b *bits) variable() int {
	n := 0
	for b.read(1) == 0 {
		n++
		if n > 30 {
			panic(badRD)
		}
	}
	return (1 << n) - 1 + b.read(n)
}
func (b *bits) number(n int) int { lo := b.read(n); return lo + b.variable()<<n }
func (b *bits) diff(n int) int {
	lo := b.read(n) - (1<<n)/2
	v := b.variable() << n
	if v != 0 && b.read(1) != 0 {
		v = -v
	}
	return lo + v
}
func (b *bits) predicted(p int) int {
	n := 0
	for a := p; a > 2 || a < -2; a /= 2 {
		n++
	}
	return p + b.diff(n)
}
func (b *bits) bounded(max int) int {
	v := 0
	for m := 1; v|m <= max; m <<= 1 {
		if b.read(1) != 0 {
			v |= m
		}
	}
	return v
}
func (b *bits) sorted(ids []int, k, v int) {
	if len(ids) == 0 {
		return
	}
	if len(ids) == 1 {
		for ; k >= 0; k-- {
			v |= b.read(1) << k
		}
		ids[0] = v
		return
	}
	if k < 0 {
		panic(badRD)
	}
	n := b.bounded(len(ids))
	b.sorted(ids[:n], k-1, v)
	b.sorted(ids[n:], k-1, v|1<<k)
}

type tree struct {
	child [2]*tree
	tags  tags
}

func (b *bits) dictionary(keys map[int][]string, depth int) *tree {
	if depth > 48 || b.leaves > 65536 {
		panic(badRD)
	}
	t := new(tree)
	if b.read(1) == 1 {
		t.child[0] = b.dictionary(keys, depth+1)
		t.child[1] = b.dictionary(keys, depth+1)
		return t
	}
	b.leaves++
	i := 0
	for d := b.variable(); d != 0; d = b.variable() {
		i += d
		value := b.variable()
		if key := keys[i]; key != nil {
			if t.tags == nil {
				t.tags = tags{}
			}
			if value > 7 {
				value--
			} else if value == 7 {
				value = -1
			}
			s := "unknown"
			if value >= 0 && value+1 < len(key) {
				s = key[value+1]
			}
			t.tags[key[0]] = s
		}
	}
	return t
}
func (b *bits) tags(t *tree) tags {
	for t.child[0] != nil {
		t = t.child[b.read(1)]
	}
	return t.tags
}

type coord struct{ x, y int }

func (c coord) id() int64    { return int64(c.x+180000000)<<32 | int64(c.y+90000000) }
func (c coord) point() Point { return Point{float64(c.y) / 1e6, float64(c.x) / 1e6} }

func decodeCell(data []byte, x, y int, g *graph) (err error) {
	// Bit readers abort on malformed variable lengths or truncated streams.
	defer func() {
		if r := recover(); r != nil {
			if r != badRD {
				panic(r)
			}
			err = badRD
		}
	}()
	b := bits{data: data}
	ways, nodes := b.dictionary(lookup["way"], 0), b.dictionary(lookup["node"], 0)
	idx, ele, lon, lat, transfer := b.variable(), b.variable(), b.variable(), b.variable(), b.variable()
	count := b.number(5)
	if count > 100000 {
		return badRD
	}
	ids := make([]int, count)
	b.sorted(ids, 29, 0)
	coords := make([]coord, count)
	for i, v := range ids {
		dx, dy := 0, 0
		for m := 1; m < 32768; m *= 2 {
			dx |= (v & 1) * m
			dy |= ((v >> 1) & 1) * m
			v >>= 2
		}
		if dx >= 31250 || dy >= 31250 {
			return badRD
		}
		coords[i] = coord{x + dx, y + dy}
	}
	b.number(10)
	height := 0
	for i, c := range coords {
		// Verification decodes every cell without retaining the network.
		var n *node
		if g != nil {
			n = g.node(c.id(), c.point())
		}
		except := 0
		for feature := b.variable(); feature != 0; feature = b.variable() {
			size := b.number(5)
			switch feature {
			case 2:
				except = b.bounded(1023)
			case 1:
				only := b.read(1) == 1
				neighbor := func() int64 { return coord{c.x + b.diff(10), c.y + b.diff(10)}.id() }
				from, to := neighbor(), neighbor()
				if g != nil && except&1 == 0 && g.opt.Mode == "bike" {
					n.turns = append(n.turns, turn{from, to, only})
				}
				except = 0
			default:
				return badRD
			}
			_ = size
		}
		height += b.diff(ele)
		nodeTags := b.tags(nodes)
		if n != nil {
			n.z = float64(int16(height)) / 4
			n.tags = nodeTags
			n.loaded = true
		}
		for links := b.number(1); links > 0; links-- {
			j := i + b.diff(idx)
			if j < 0 || j >= count {
				return badRD
			}
			dest := coords[j]
			reverse := false
			if j == i {
				reverse = b.read(1) == 1
				dest = coord{c.x + b.diff(lon), c.y + b.diff(lat)}
			}
			t := b.tags(ways)
			if reverse {
				continue
			}
			p := c
			var shape []Point
			for m := b.variable() + 1; m > 1; m-- {
				p.x += b.predicted((dest.x - p.x) / m)
				p.y += b.predicted((dest.y - p.y) / m)
				b.diff(transfer)
				if g != nil {
					shape = append(shape, p.point())
				}
			}
			if g != nil {
				g.link(n, g.node(dest.id(), dest.point()), 0, t, shape)
			}
		}
	}
	return nil
}
