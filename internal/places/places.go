// Package places holds named points that maps don't label: peaks, valleys,
// springs, trailheads, huts, climbing areas and the like. Each set is distilled
// from public data when Ark is built and kept as a small file of
// name, position and type, which Ark indexes for search and shows on maps.
package places

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/klauspost/compress/zstd"
)

// Ext is the file extension of a places set.
const Ext = ".places"

const (
	magic  = "#ark-places 1" // one line per point: name, latitude, longitude, type
	magic2 = "#ark-places 2" // grouped by name, positions as varint steps
	magic3 = "#ark-places 3" // grouped by name, type and optional water details
)

// Point is one named place.
type Point struct {
	Name  string
	Lat   float64
	Lon   float64
	Type  string // a label such as "Peak" or "Trailhead"
	Water *WaterDetails
}

// Write stores a set at about a meter's precision.
func Write(path, title string, pts []Point) error { return WriteScaled(path, title, pts, 100000) }

// WriteScaled stores a set compactly: each name and type once, followed by
// every position that has them, as small steps from one to the next. perDegree
// sets the precision: 100000 is about a meter, 10000 about ten.
func WriteScaled(path, title string, pts []Point, perDegree int) error {
	type group struct {
		name, typ, details string
		at                 [][2]int32
	}
	byKey := map[[3]string]*group{}
	var groups []*group
	version := magic2
	for _, p := range pts {
		k := [3]string{clean(p.Name), clean(p.Type), ""}
		if k[0] == "" {
			continue
		}
		if p.Water != nil {
			b, err := json.Marshal(p.Water)
			if err != nil {
				return err
			}
			k[2] = string(b)
			version = magic3
		}
		g := byKey[k]
		if g == nil {
			g = &group{name: k[0], typ: k[1], details: k[2]}
			byKey[k] = g
			groups = append(groups, g)
		}
		g.at = append(g.at, [2]int32{int32(math.Round(p.Lat * float64(perDegree))), int32(math.Round(p.Lon * float64(perDegree)))})
	}
	slices.SortFunc(groups, func(a, b *group) int {
		return cmp.Or(strings.Compare(a.name, b.name), strings.Compare(a.typ, b.typ), strings.Compare(a.details, b.details))
	})
	var b bytes.Buffer
	fmt.Fprintf(&b, "%s\t%s\t%d\n", version, clean(title), perDegree)
	var tmp [binary.MaxVarintLen64]byte
	put := func(v uint64) { b.Write(tmp[:binary.PutUvarint(tmp[:], v)]) }
	for _, g := range groups {
		// Neighbors in space are neighbors in the list, so the steps stay short.
		slices.SortFunc(g.at, func(x, y [2]int32) int { return cmp.Compare(interleave(x), interleave(y)) })
		g.at = slices.Compact(g.at)
		put(uint64(len(g.name)))
		b.WriteString(g.name)
		put(uint64(len(g.typ)))
		b.WriteString(g.typ)
		if version == magic3 {
			put(uint64(len(g.details)))
			b.WriteString(g.details)
		}
		put(uint64(len(g.at)))
		var prev [2]int32
		for _, a := range g.at {
			for i := range a {
				d := int64(a[i]) - int64(prev[i])
				put(uint64(d<<1) ^ uint64(d>>63))
			}
			prev = a
		}
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression))
	if err != nil {
		return err
	}
	z := enc.EncodeAll(b.Bytes(), nil)
	enc.Close()
	return writeAtomic(path, z)
}

func writeAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".places-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err := errors.Join(err, f.Chmod(0o644), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// interleave orders positions along a Z-shaped curve.
func interleave(a [2]int32) uint64 {
	spread := func(v uint32) uint64 {
		x := uint64(v)
		x = (x | x<<16) & 0x0000FFFF0000FFFF
		x = (x | x<<8) & 0x00FF00FF00FF00FF
		x = (x | x<<4) & 0x0F0F0F0F0F0F0F0F
		x = (x | x<<2) & 0x3333333333333333
		x = (x | x<<1) & 0x5555555555555555
		return x
	}
	return spread(uint32(a[0])^1<<31)<<1 | spread(uint32(a[1])^1<<31)
}

func cmpFloat(a, b float64) int {
	if a < b {
		return -1
	}
	return 1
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

// Read calls fn with each point in a set, and returns the set's title.
func Read(path string, fn func(Point)) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	raw, err := io.ReadAll(io.LimitReader(f, 512<<20))
	if err != nil {
		return "", err
	}
	b, err := dec.DecodeAll(raw, nil)
	if err != nil {
		return "", fmt.Errorf("places file is damaged: %w", err)
	}
	if bytes.HasPrefix(b, []byte(magic2+"\t")) || bytes.HasPrefix(b, []byte(magic3+"\t")) {
		return readGrouped(b, fn)
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64<<10), 1<<20)
	if !sc.Scan() || !strings.HasPrefix(sc.Text(), magic) {
		return "", errors.New("not a places file")
	}
	_, title, _ := strings.Cut(sc.Text(), "\t")
	for sc.Scan() {
		f := strings.Split(sc.Text(), "\t")
		if len(f) < 4 {
			continue
		}
		lat, e1 := strconv.ParseFloat(f[1], 64)
		lon, e2 := strconv.ParseFloat(f[2], 64)
		if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 || f[0] == "" {
			continue
		}
		fn(Point{Name: f[0], Lat: lat, Lon: lon, Type: f[3]})
	}
	return title, sc.Err()
}

func readGrouped(b []byte, fn func(Point)) (string, error) {
	line, rest, ok := bytes.Cut(b, []byte("\n"))
	if !ok {
		return "", errors.New("places file is damaged")
	}
	f := strings.Split(string(line), "\t")
	if len(f) < 3 {
		return "", errors.New("places file is damaged")
	}
	scale, err := strconv.Atoi(f[2])
	if err != nil || scale < 1 {
		return "", errors.New("places file is damaged")
	}
	damaged := errors.New("places file is damaged")
	next := func() (uint64, bool) {
		v, n := binary.Uvarint(rest)
		if n <= 0 {
			return 0, false
		}
		rest = rest[n:]
		return v, true
	}
	text := func() (string, bool) {
		n, ok := next()
		if !ok || n > uint64(len(rest)) {
			return "", false
		}
		s := string(rest[:n])
		rest = rest[n:]
		return s, true
	}
	for len(rest) > 0 {
		name, ok1 := text()
		typ, ok2 := text()
		var water *WaterDetails
		if f[0] == magic3 {
			details, ok := text()
			if !ok || details != "" && json.Unmarshal([]byte(details), &water) != nil {
				return f[1], damaged
			}
		}
		n, ok3 := next()
		if !ok1 || !ok2 || !ok3 || n > uint64(len(rest)) {
			return f[1], damaged
		}
		var at [2]int64
		for ; n > 0; n-- {
			for i := range at {
				u, ok := next()
				if !ok {
					return f[1], damaged
				}
				at[i] += int64(u>>1) ^ -int64(u&1)
			}
			lat, lon := float64(at[0])/float64(scale), float64(at[1])/float64(scale)
			if name != "" && math.Abs(lat) <= 90 && math.Abs(lon) <= 180 {
				fn(Point{Name: name, Lat: lat, Lon: lon, Type: typ, Water: water})
			}
		}
	}
	return f[1], nil
}
