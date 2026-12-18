package findex

import (
	"encoding/binary"
	"math"
)

// OverzoomTile cuts one child out of a lower zoom vector tile. Tile positions
// are relative to the tile's own upper-left corner. Returning the whole parent
// for each missing child would repeat the same roads in every neighborhood.
func OverzoomTile(tile []byte, levels, x, y int) []byte {
	if levels < 1 || levels > 3 {
		return nil
	}
	factor := 1 << levels
	ox, oy := -int32(x%factor*routeExtent), -int32(y%factor*routeExtent)
	var out []byte
	pbFields(gunzipTile(tile), func(field int, _ uint64, layer []byte) {
		if field != 3 {
			return
		}
		extent := uint64(routeExtent)
		pbFields(layer, func(f int, v uint64, _ []byte) {
			if f == 5 && v > 0 {
				extent = v
			}
		})
		scale := float64(routeExtent*factor) / float64(extent)
		var data []byte
		features := false
		pbFields(layer, func(f int, v uint64, d []byte) {
			switch f {
			case 1, 3, 4: // name, keys and values (including numeric values)
				data = tileBytes(data, f, d)
			case 15:
				data = binary.AppendUvarint(append(data, 15<<3), v)
			case 2:
				if feature := childFeature(d, scale, ox, oy); len(feature) > 0 {
					data = tileBytes(data, 2, feature)
					features = true
				}
			}
		})
		if features {
			data = binary.AppendUvarint(append(data, 5<<3), routeExtent)
			out = tileBytes(out, 3, data)
		}
	})
	return out
}

func tileBytes(dst []byte, field int, data []byte) []byte {
	dst = binary.AppendUvarint(append(dst, byte(field<<3|2)), uint64(len(data)))
	return append(dst, data...)
}

// Retain a small buffer so strokes and labels reach across the tile edge.
const tileBuffer = 128

func childFeature(feature []byte, scale float64, ox, oy int32) []byte {
	var out, g, geom []byte
	var kind uint64
	pbFields(feature, func(f int, v uint64, d []byte) {
		switch f {
		case 1, 3:
			out = binary.AppendUvarint(append(out, byte(f<<3)), v)
			if f == 3 {
				kind = v
			}
		case 2:
			out = tileBytes(out, f, d)
		case 4:
			g = d
		}
	})
	var prev routePt
	point := func(p routePt) {
		geom = binary.AppendVarint(geom, int64(p.x-prev.x))
		geom = binary.AppendVarint(geom, int64(p.y-prev.y))
		prev = p
	}
	path := func(pts []routePt) {
		geom = append(geom, 9) // MoveTo
		point(pts[0])
		geom = binary.AppendUvarint(geom, uint64(len(pts)-1)<<3|2) // LineTo
		for _, p := range pts[1:] {
			point(p)
		}
	}
	switch kind {
	case 1: // A point feature can contain multiple locations in one MoveTo.
		cmd, n := binary.Uvarint(g)
		if n <= 0 || cmd&7 != 1 {
			return nil
		}
		g = g[n:]
		var x, y int64
		var count uint64
		for range cmd >> 3 {
			dx, n := binary.Varint(g)
			if n <= 0 {
				return nil
			}
			dy, m := binary.Varint(g[n:])
			if m <= 0 {
				return nil
			}
			g, x, y = g[n+m:], x+dx, y+dy
			p := routePt{ox + int32(math.Round(float64(x)*scale)), oy + int32(math.Round(float64(y)*scale))}
			if min(p.x, p.y) >= -tileBuffer && max(p.x, p.y) <= routeExtent+tileBuffer {
				point(p)
				count++
			}
		}
		if count > 0 {
			geom = append(binary.AppendUvarint(nil, count<<3|1), geom...)
		}
	case 2:
		for _, line := range mvtLines(g, scale, ox, oy) {
			for _, part := range clipLineBounds(line, -tileBuffer, -tileBuffer, routeExtent+2*tileBuffer) {
				path(part)
			}
		}
	case 3:
		for _, ring := range mvtLines(g, scale, ox, oy) {
			if pts := clipRing(ring); len(pts) >= 3 {
				path(pts)
				geom = append(geom, 15) // ClosePath
			}
		}
	}
	if len(geom) == 0 {
		return nil
	}
	return tileBytes(out, 4, geom)
}

// Clip a polygon ring against each of the four edges, preserving winding.
func clipRing(ring []routePt) []routePt {
	for edge := range 4 {
		if len(ring) == 0 {
			break
		}
		distance := func(p routePt) float64 {
			switch edge {
			case 0:
				return float64(p.x) + tileBuffer
			case 1:
				return routeExtent + tileBuffer - float64(p.x)
			case 2:
				return float64(p.y) + tileBuffer
			default:
				return routeExtent + tileBuffer - float64(p.y)
			}
		}
		var out []routePt
		a := ring[len(ring)-1]
		for _, b := range ring {
			da, db := distance(a), distance(b)
			if (da < 0) != (db < 0) {
				cross := func(a, b int32) int32 { return int32(math.Round((da*float64(b) - db*float64(a)) / (da - db))) }
				out = append(out, routePt{cross(a.x, b.x), cross(a.y, b.y)})
			}
			if db >= 0 {
				out = append(out, b)
			}
			a = b
		}
		ring = out
	}
	return ring
}
