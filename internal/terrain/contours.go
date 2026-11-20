package terrain

import (
	"bytes"
	"image"
	"image/png"
	"math"
	"sync"
)

// Contour is a line of equal height.
type Contour struct {
	Level int            `json:"level"` // in feet, or meters on a metric map
	Meter float64        `json:"meters"`
	Index bool           `json:"index"` // every fifth line, drawn heavier and labeled
	Lines [][][2]float64 `json:"lines"` // longitude, latitude
}

// Interval is the contour spacing for a map zoom, in feet or meters: wide
// when far out, close when near.
func Interval(zoom float64, metric bool) int {
	feet, meters := []int{1000, 500, 200, 100, 40}, []int{250, 100, 50, 20, 10}
	i := 4
	switch {
	case zoom < 9:
		i = 0
	case zoom < 10.5:
		i = 1
	case zoom < 11.5:
		i = 2
	case zoom < 12.5:
		i = 3
	}
	if metric {
		return meters[i]
	}
	return feet[i]
}

const maxGrid = 900_000 // pixels of elevation read for one view

// Contours draws contour lines for a view (west, south, east, north) at a
// map zoom, from tiles a little coarser than the view, so lines are smooth.
func (d *DEM) Contours(box [4]float64, zoom float64, metric bool) []Contour {
	interval := Interval(zoom, metric)
	unit := 0.3048
	if metric {
		unit = 1
	}
	z := min(d.MaxZoom, max(0, int(math.Floor(zoom))-1))
	var gx0, gy0, gx1, gy1 int
	for ; z >= 0; z-- {
		ax, ay := worldPixel(box[3], box[0], z)
		bx, by := worldPixel(box[1], box[2], z)
		gx0, gy0, gx1, gy1 = int(math.Floor(ax))-1, int(math.Floor(ay))-1, int(math.Ceil(bx))+1, int(math.Ceil(by))+1
		if (gx1-gx0)*(gy1-gy0) <= maxGrid {
			break
		}
	}
	if z < 0 {
		return nil
	}
	w, h := gx1-gx0+1, gy1-gy0+1
	grid := make([]float64, w*h)
	lo, hi := math.Inf(1), math.Inf(-1)
	for j := 0; j < h; j++ {
		for i := 0; i < w; i++ {
			v := d.pixel(z, gx0+i, gy0+j)
			grid[j*w+i] = v
			if !math.IsNaN(v) {
				lo, hi = min(lo, v), max(hi, v)
			}
		}
	}
	if math.IsInf(lo, 1) {
		return nil
	}
	var out []Contour
	first := int(math.Ceil(max(lo, 0.5)/unit/float64(interval))) * interval // above sea level only
	for v := first; float64(v)*unit <= hi; v += interval {
		level := float64(v) * unit
		lines := march(grid, w, h, level)
		c := Contour{Level: v, Meter: math.Round(level*10) / 10, Index: v%(interval*5) == 0}
		for _, l := range lines {
			l = simplifyLine(l, 0.35)
			if len(l) < 2 {
				continue
			}
			pts := make([][2]float64, len(l))
			for k, p := range l {
				lon, lat := lonLat(float64(gx0)+p[0]+0.5, float64(gy0)+p[1]+0.5, z)
				pts[k] = [2]float64{math.Round(lon*1e5) / 1e5, math.Round(lat*1e5) / 1e5}
			}
			c.Lines = append(c.Lines, pts)
		}
		if len(c.Lines) > 0 {
			out = append(out, c)
		}
	}
	return out
}

// march traces where the grid crosses a level (marching squares), joining
// the pieces into lines. Points are in grid cells.
func march(g []float64, w, h int, level float64) [][][2]float64 {
	// Each crossing lies on a cell edge, named by the edge so neighbors agree:
	// horizontal edges are 2*(j*w+i), vertical ones 2*(j*w+i)+1.
	type seg struct{ a, b int }
	var segs []seg
	pos := map[int][2]float64{}
	cross := func(e int, i1, j1, i2, j2 int) int {
		if _, ok := pos[e]; !ok {
			v1, v2 := g[j1*w+i1], g[j2*w+i2]
			t := (level - v1) / (v2 - v1)
			pos[e] = [2]float64{float64(i1) + t*float64(i2-i1), float64(j1) + t*float64(j2-j1)}
		}
		return e
	}
	for j := 0; j+1 < h; j++ {
		for i := 0; i+1 < w; i++ {
			a, b, c, d := g[j*w+i], g[j*w+i+1], g[(j+1)*w+i+1], g[(j+1)*w+i]
			if math.IsNaN(a) || math.IsNaN(b) || math.IsNaN(c) || math.IsNaN(d) {
				continue
			}
			idx := 0
			if a >= level {
				idx |= 8
			}
			if b >= level {
				idx |= 4
			}
			if c >= level {
				idx |= 2
			}
			if d >= level {
				idx |= 1
			}
			if idx == 0 || idx == 15 {
				continue
			}
			top := func() int { return cross(2*(j*w+i), i, j, i+1, j) }
			right := func() int { return cross(2*(j*w+i+1)+1, i+1, j, i+1, j+1) }
			bottom := func() int { return cross(2*((j+1)*w+i), i, j+1, i+1, j+1) }
			left := func() int { return cross(2*(j*w+i)+1, i, j, i, j+1) }
			switch idx {
			case 1, 14:
				segs = append(segs, seg{left(), bottom()})
			case 2, 13:
				segs = append(segs, seg{bottom(), right()})
			case 3, 12:
				segs = append(segs, seg{left(), right()})
			case 4, 11:
				segs = append(segs, seg{top(), right()})
			case 6, 9:
				segs = append(segs, seg{top(), bottom()})
			case 7, 8:
				segs = append(segs, seg{left(), top()})
			case 5, 10: // a saddle: the cell's middle decides which corners join
				if (a+b+c+d)/4 >= level == (idx == 5) {
					segs = append(segs, seg{left(), top()}, seg{bottom(), right()})
				} else {
					segs = append(segs, seg{left(), bottom()}, seg{top(), right()})
				}
			}
		}
	}
	// Join pieces that share an end.
	at := map[int][]int{}
	for k, s := range segs {
		at[s.a] = append(at[s.a], k)
		at[s.b] = append(at[s.b], k)
	}
	used := make([]bool, len(segs))
	var lines [][][2]float64
	extend := func(line []int, end int) []int {
		for {
			next := -1
			for _, k := range at[end] {
				if !used[k] {
					next = k
					break
				}
			}
			if next < 0 {
				return line
			}
			used[next] = true
			if segs[next].a == end {
				end = segs[next].b
			} else {
				end = segs[next].a
			}
			line = append(line, end)
		}
	}
	for k, s := range segs {
		if used[k] {
			continue
		}
		used[k] = true
		fwd := extend([]int{s.a, s.b}, s.b)
		back := extend(nil, s.a)
		for l, r := 0, len(back)-1; l < r; l, r = l+1, r-1 {
			back[l], back[r] = back[r], back[l]
		}
		ids := append(back, fwd...)
		line := make([][2]float64, len(ids))
		for n, e := range ids {
			line[n] = pos[e]
		}
		lines = append(lines, line)
	}
	return lines
}

// simplifyLine drops points closer than tol to the line between their
// neighbors (Douglas–Peucker).
func simplifyLine(l [][2]float64, tol float64) [][2]float64 {
	if len(l) < 3 {
		return l
	}
	keep := make([]bool, len(l))
	keep[0], keep[len(l)-1] = true, true
	type span struct{ a, b int }
	stack := []span{{0, len(l) - 1}}
	for len(stack) > 0 {
		s := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		ax, ay, bx, by := l[s.a][0], l[s.a][1], l[s.b][0], l[s.b][1]
		dx, dy := bx-ax, by-ay
		l2 := dx*dx + dy*dy
		idx, best := -1, tol
		for i := s.a + 1; i < s.b; i++ {
			px, py := l[i][0], l[i][1]
			var dd float64
			if l2 == 0 {
				dd = math.Hypot(px-ax, py-ay)
			} else {
				t := max(0, min(1, ((px-ax)*dx+(py-ay)*dy)/l2))
				dd = math.Hypot(px-(ax+t*dx), py-(ay+t*dy))
			}
			if dd > best {
				idx, best = i, dd
			}
		}
		if idx >= 0 {
			keep[idx] = true
			stack = append(stack, span{s.a, idx}, span{idx, s.b})
		}
	}
	var out [][2]float64
	for i, k := range keep {
		if k {
			out = append(out, l[i])
		}
	}
	return out
}

// TerrariumPNG encodes a tile the way map viewers read elevation for shaded
// relief: red*256 + green + blue/256 - 32768 meters. Where the file has only
// coarser tiles, as in Alaska, it enlarges the part of one that covers this
// tile. It is nil where the file has nothing.
func (d *DEM) TerrariumPNG(z, x, y int) []byte {
	g := d.Tile(z, x, y)
	for up := 1; g == nil && up <= z && up <= 8; up++ {
		p := d.Tile(z-up, x>>up, y>>up)
		if p == nil {
			continue
		}
		g = make(Grid, size*size)
		span := float64(size) / float64(int(1)<<up) // parent pixels across this tile
		ox, oy := float64(x&(1<<up-1))*span, float64(y&(1<<up-1))*span
		at := func(px, py int) float64 {
			return float64(p[min(size-1, max(0, py))*size+min(size-1, max(0, px))])
		}
		for j := 0; j < size; j++ {
			for i := 0; i < size; i++ {
				fx, fy := ox+(float64(i)+0.5)*span/size-0.5, oy+(float64(j)+0.5)*span/size-0.5
				x0, y0 := int(math.Floor(fx)), int(math.Floor(fy))
				tx, ty := fx-float64(x0), fy-float64(y0)
				v := at(x0, y0)*(1-tx)*(1-ty) + at(x0+1, y0)*tx*(1-ty) + at(x0, y0+1)*(1-tx)*ty + at(x0+1, y0+1)*tx*ty
				g[j*size+i] = int16(math.Round(v))
			}
		}
	}
	if g == nil {
		return nil
	}
	return terrariumPNG(g)
}

func terrariumPNG(g Grid) []byte {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for i, h := range g {
		v := int(h) + 32768
		o := i * 4
		img.Pix[o], img.Pix[o+1], img.Pix[o+2], img.Pix[o+3] = uint8(v>>8), uint8(v), 0, 255
	}
	var b bytes.Buffer
	(&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&b, img)
	return b.Bytes()
}

var flat = sync.OnceValue(func() []byte { return terrariumPNG(make(Grid, size*size)) })

// FlatPNG is a tile of level ground, for places without elevation.
func FlatPNG() []byte { return flat() }
