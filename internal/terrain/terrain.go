// Package terrain holds ground elevation for maps: contour lines, shaded
// relief, the height of a point and the profile of a path. Elevation is kept
// as map tiles of 256 by 256 heights in meters, each compressed on its own so
// any one can be read without the rest.
package terrain

import (
	"cmp"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"slices"
	"sync"

	"github.com/klauspost/compress/zstd"
)

// Ext is the file extension of an elevation file.
const Ext = ".dem"

const (
	magic = "ARKDEM01"
	size  = 256 // pixels across a tile
)

// key names a tile.
type key struct {
	z    uint8
	x, y uint32
}

type tileRef struct {
	key
	off int64
	n   uint32
}

// Grid is one tile's heights, row by row, in meters.
type Grid []int16

// One encoder, with a window as big as a tile: the best level's tables are large.
var enc, _ = zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBestCompression), zstd.WithEncoderConcurrency(1), zstd.WithWindowSize(256<<10))
var dec, _ = zstd.NewReader(nil, zstd.WithDecoderMaxMemory(64<<20))

// encode stores heights as the difference from what their neighbors predict,
// which is small on almost any ground, then compresses them.
func encode(g Grid) []byte {
	out := make([]byte, 0, len(g))
	var tmp [binary.MaxVarintLen64]byte
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			d := int64(g[y*size+x]) - int64(predict(g, x, y))
			out = append(out, tmp[:binary.PutUvarint(tmp[:], uint64(d<<1)^uint64(d>>63))]...)
		}
	}
	return enc.EncodeAll(out, nil)
}

func predict(g Grid, x, y int) int32 {
	switch {
	case x > 0 && y > 0:
		return int32(g[y*size+x-1]) + int32(g[(y-1)*size+x]) - int32(g[(y-1)*size+x-1])
	case x > 0:
		return int32(g[y*size+x-1])
	case y > 0:
		return int32(g[(y-1)*size+x])
	}
	return 0
}

func decode(b []byte) (Grid, error) {
	raw, err := dec.DecodeAll(b, nil)
	if err != nil {
		return nil, err
	}
	g := make(Grid, size*size)
	for i := range g {
		v, n := binary.Uvarint(raw)
		if n <= 0 {
			return nil, errors.New("elevation tile is damaged")
		}
		raw = raw[n:]
		x, y := i%size, i/size
		g[i] = int16(int32(int64(v>>1)^-int64(v&1)) + predict(g, x, y))
	}
	return g, nil
}

// writer builds an elevation file tile by tile.
type writer struct {
	f     *os.File
	off   int64
	index []tileRef
	have  map[key]bool
}

func create(path string) (*writer, error) {
	f, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	if _, err := f.Write(make([]byte, 20)); err != nil { // header, filled in at the end
		f.Close()
		return nil, err
	}
	return &writer{f: f, off: 20, have: map[key]bool{}}, nil
}

func (w *writer) add(k key, g Grid) error {
	if w.have[k] {
		return nil
	}
	b := encode(g)
	if _, err := w.f.Write(b); err != nil {
		return err
	}
	w.index = append(w.index, tileRef{k, w.off, uint32(len(b))})
	w.have[k] = true
	w.off += int64(len(b))
	return nil
}

func (w *writer) close() error {
	slices.SortFunc(w.index, func(a, b tileRef) int { return cmpKey(a.key, b.key) })
	var ix []byte
	for _, t := range w.index {
		ix = append(ix, t.z)
		ix = binary.LittleEndian.AppendUint32(ix, t.x)
		ix = binary.LittleEndian.AppendUint32(ix, t.y)
		ix = binary.LittleEndian.AppendUint64(ix, uint64(t.off))
		ix = binary.LittleEndian.AppendUint32(ix, t.n)
	}
	if _, err := w.f.Write(ix); err != nil {
		w.f.Close()
		return err
	}
	head := []byte(magic)
	head = binary.LittleEndian.AppendUint64(head, uint64(w.off))
	head = binary.LittleEndian.AppendUint32(head, uint32(len(w.index)))
	if _, err := w.f.WriteAt(head, 0); err != nil {
		w.f.Close()
		return err
	}
	if err := w.f.Sync(); err != nil {
		w.f.Close()
		return err
	}
	return w.f.Close()
}

func cmpKey(a, b key) int {
	return cmp.Or(cmp.Compare(a.z, b.z), cmp.Compare(a.x, b.x), cmp.Compare(a.y, b.y))
}

// DEM is an open elevation file. It is safe for concurrent use.
type DEM struct {
	f       *os.File
	index   []tileRef
	MaxZoom int

	mu    sync.Mutex
	cache map[key]Grid
	order []key
}

// Open reads an elevation file's index.
func Open(path string) (*DEM, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	head := make([]byte, 20)
	if _, err := io.ReadFull(f, head); err != nil || string(head[:8]) != magic {
		f.Close()
		return nil, errors.New("not an elevation file")
	}
	off := int64(binary.LittleEndian.Uint64(head[8:]))
	n := int(binary.LittleEndian.Uint32(head[16:]))
	if n > 10_000_000 {
		f.Close()
		return nil, errors.New("elevation file is damaged")
	}
	ix := make([]byte, n*21)
	if _, err := f.ReadAt(ix, off); err != nil {
		f.Close()
		return nil, fmt.Errorf("elevation file is damaged: %w", err)
	}
	d := &DEM{f: f, cache: map[key]Grid{}}
	for i := 0; i < n; i++ {
		b := ix[i*21:]
		t := tileRef{key{b[0], binary.LittleEndian.Uint32(b[1:]), binary.LittleEndian.Uint32(b[5:])}, int64(binary.LittleEndian.Uint64(b[9:])), binary.LittleEndian.Uint32(b[17:])}
		d.index = append(d.index, t)
		d.MaxZoom = max(d.MaxZoom, int(t.z))
	}
	return d, nil
}

// Close closes the file.
func (d *DEM) Close() error { return d.f.Close() }

// Tile reads one tile, or nil when the file doesn't have it.
func (d *DEM) Tile(z, x, y int) Grid {
	if z < 0 || x < 0 || y < 0 || z > 30 {
		return nil
	}
	k := key{uint8(z), uint32(x), uint32(y)}
	d.mu.Lock()
	if g, ok := d.cache[k]; ok {
		d.mu.Unlock()
		return g
	}
	d.mu.Unlock()
	i, found := slices.BinarySearchFunc(d.index, k, func(t tileRef, k key) int { return cmpKey(t.key, k) })
	var g Grid
	if found {
		t := d.index[i]
		b := make([]byte, t.n)
		if _, err := d.f.ReadAt(b, t.off); err == nil {
			g, _ = decode(b)
		}
	}
	d.mu.Lock()
	if len(d.order) >= 96 { // about 12 MB of tiles
		delete(d.cache, d.order[0])
		d.order = d.order[1:]
	}
	d.cache[k] = g
	d.order = append(d.order, k)
	d.mu.Unlock()
	return g
}

// Has says whether a tile is in the file.
func (d *DEM) Has(z, x, y int) bool {
	_, found := slices.BinarySearchFunc(d.index, key{uint8(z), uint32(x), uint32(y)}, func(t tileRef, k key) int { return cmpKey(t.key, k) })
	return found
}

// pixel is the height at a pixel of the whole world's map at zoom z, or NaN
// where there is no data.
func (d *DEM) pixel(z, gx, gy int) float64 {
	n := size << z
	if gy < 0 || gy >= n {
		return math.NaN()
	}
	gx = ((gx % n) + n) % n
	g := d.Tile(z, gx/size, gy/size)
	if g == nil {
		return math.NaN()
	}
	return float64(g[(gy%size)*size+gx%size])
}

// worldPixel is where a position falls on the whole world's map at zoom z.
func worldPixel(lat, lon float64, z int) (float64, float64) {
	n := float64(int(size) << z)
	r := lat * math.Pi / 180
	return (lon + 180) / 360 * n, (1 - math.Asinh(math.Tan(r))/math.Pi) / 2 * n
}

func lonLat(gx, gy float64, z int) (lon, lat float64) {
	n := float64(int(size) << z)
	return gx/n*360 - 180, math.Atan(math.Sinh(math.Pi*(1-2*gy/n))) * 180 / math.Pi
}

// At is the ground's height in meters at a position, from the most detailed
// tiles that cover it, blending between neighboring pixels.
func (d *DEM) At(lat, lon float64) (float64, bool) {
	for z := d.MaxZoom; z >= 0; z-- {
		fx, fy := worldPixel(lat, lon, z)
		fx, fy = fx-0.5, fy-0.5
		x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
		tx, ty := fx-float64(x0), fy-float64(y0)
		a, b, c, e := d.pixel(z, x0, y0), d.pixel(z, x0+1, y0), d.pixel(z, x0, y0+1), d.pixel(z, x0+1, y0+1)
		if math.IsNaN(a) || math.IsNaN(b) || math.IsNaN(c) || math.IsNaN(e) {
			if !math.IsNaN(a) {
				return a, true
			}
			continue
		}
		return a*(1-tx)*(1-ty) + b*tx*(1-ty) + c*(1-tx)*ty + e*tx*ty, true
	}
	return 0, false
}

// Profile is the ground's height along a path.
type Profile struct {
	Points  [][2]float64 `json:"points"` // meters along the path, meters of height
	Length  float64      `json:"length"`
	Gain    float64      `json:"gain"` // meters climbed
	Loss    float64      `json:"loss"` // meters descended
	Low     float64      `json:"low"`
	High    float64      `json:"high"`
	Covered bool         `json:"covered"` // elevation was known along the whole path
}

// ProfileOf samples the ground along a path of latitude, longitude points,
// about every hundredth of its length.
func (d *DEM) ProfileOf(path [][2]float64) Profile {
	var p Profile
	if len(path) == 0 {
		return p
	}
	var total float64
	for i := 1; i < len(path); i++ {
		total += meters(path[i-1], path[i])
	}
	step := max(total/400, 15)
	p.Covered = true
	add := func(at float64, ll [2]float64) {
		h, ok := d.At(ll[0], ll[1])
		if !ok {
			p.Covered = false
			return
		}
		p.Points = append(p.Points, [2]float64{math.Round(at), math.Round(h*10) / 10})
	}
	add(0, path[0])
	along, next := 0.0, step
	for i := 1; i < len(path); i++ {
		seg := meters(path[i-1], path[i])
		for next <= along+seg && seg > 0 {
			f := (next - along) / seg
			add(next, [2]float64{path[i-1][0] + (path[i][0]-path[i-1][0])*f, path[i-1][1] + (path[i][1]-path[i-1][1])*f})
			next += step
		}
		along += seg
	}
	if len(path) > 1 {
		add(along, path[len(path)-1])
	}
	p.Length = math.Round(along)
	if len(p.Points) == 0 {
		return p
	}
	// Climbing counts only changes past a few meters, so the data's small
	// ripples don't add up to hills that aren't there.
	p.Low, p.High = p.Points[0][1], p.Points[0][1]
	ref := p.Points[0][1]
	for _, pt := range p.Points {
		h := pt[1]
		p.Low, p.High = min(p.Low, h), max(p.High, h)
		switch {
		case h-ref >= 4:
			p.Gain += h - ref
			ref = h
		case ref-h >= 4:
			p.Loss += ref - h
			ref = h
		}
	}
	p.Gain, p.Loss = math.Round(p.Gain), math.Round(p.Loss)
	return p
}

func meters(a, b [2]float64) float64 {
	const r = 6371000
	la1, la2 := a[0]*math.Pi/180, b[0]*math.Pi/180
	dla, dlo := la2-la1, (b[1]-a[1])*math.Pi/180
	h := math.Sin(dla/2)*math.Sin(dla/2) + math.Cos(la1)*math.Cos(la2)*math.Sin(dlo/2)*math.Sin(dlo/2)
	return 2 * r * math.Asin(math.Min(1, math.Sqrt(h)))
}
