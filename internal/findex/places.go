package findex

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/places"
)

// Places sets are indexed like a map's named features, so they are found by the
// same search, and kept in a coarse grid for drawing on maps and for "nearby".

func isPlacesSet(path string) bool { return strings.HasSuffix(path, places.Ext) || isLands(path) }

// isLands is a lands file: its areas are indexed by name, and drawn by the
// lands layer rather than as places.
func isLands(path string) bool { return strings.HasSuffix(path, lands.Ext) }

// readPoints reads a places set's points, or a lands file's areas at their labels.
func readPoints(path string, fn func(places.Point)) (string, error) {
	if !isLands(path) {
		return places.Read(path, fn)
	}
	s, err := lands.Open(path)
	if err != nil {
		return "", err
	}
	for _, a := range s.All() {
		kind := a.Kind
		if featureByLabel(kind) == 0 {
			kind = "Public land"
		}
		fn(places.Point{Name: a.Name, Lat: a.Label[1], Lon: a.Label[0], Type: kind})
	}
	return s.Title, nil
}

// BuildPlaces indexes a places set.
func BuildPlaces(ctx context.Context, path, dir string) (*Manifest, error) {
	start := time.Now()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	sb := &streetBand{ids: map[string]uint32{}, refs: map[uint32][]string{}, placeAt: map[string]bool{}, fine: true}
	other := featureByLabel("Landmark")
	title, err := readPoints(path, func(p places.Point) {
		x, y := unitsOf(p.Lat, p.Lon)
		f := featureByLabel(p.Type)
		if f == 0 {
			f = other
		}
		sb.add(&tileName{name: p.Name, x: x, y: y, feature: f})
	})
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	docs, terms, size, err := sb.write(ctx, filepath.Join(dir, "places00"), func(float64) {})
	if err != nil {
		return nil, err
	}
	mf := &Manifest{Schema: SchemaVersion, Archive: filepath.Base(path), Size: fi.Size(), Title: title, Deep: true, Docs: docs, Terms: terms, Bytes: size,
		Streets: []string{"places00"}, Seconds: time.Since(start).Seconds()}
	b, _ := json.Marshal(mf)
	return mf, writeSynced(filepath.Join(dir, "manifest.json"), b)
}

// placesGrid holds every point of a set, at the set's own precision, for
// drawing, for nearby searches, and to place what the index found by name.
type placesGrid struct {
	names    []string
	kind     []uint8
	rec      []int32 // index into names and kind, per point
	x, y     []uint32
	lat, lon []float32
	cells    map[uint32][]int32 // about 40 km across
	byName   map[string][]int32 // records of each name
	water    map[int32]*places.WaterDetails
}

func (a *archiveIndex) placesGrid() *placesGrid {
	a.gridOnce.Do(func() {
		defer preparing("Arranging " + a.label() + " for maps")()
		g := &placesGrid{cells: map[uint32][]int32{}, byName: map[string][]int32{}}
		recs := map[[2]string]int32{}
		other := featureByLabel("Landmark")
		_, err := readPoints(a.info.Path, func(p places.Point) {
			key := [2]string{p.Name, p.Type}
			ri, ok := recs[key]
			if !ok {
				ri = int32(len(g.names))
				recs[key] = ri
				f := featureByLabel(p.Type)
				if f == 0 {
					f = other
				}
				g.names = append(g.names, p.Name)
				g.kind = append(g.kind, f)
				g.byName[p.Name] = append(g.byName[p.Name], ri)
			}
			x, y := unitsOf(p.Lat, p.Lon)
			i := int32(len(g.x))
			g.rec, g.x, g.y = append(g.rec, ri), append(g.x, x), append(g.y, y)
			g.lat, g.lon = append(g.lat, float32(p.Lat)), append(g.lon, float32(p.Lon))
			if p.Water != nil {
				if g.water == nil {
					g.water = map[int32]*places.WaterDetails{}
				}
				g.water[i] = p.Water
			}
			k := cellKey(x>>8, y>>8)
			g.cells[k] = append(g.cells[k], i)
		})
		if err != nil {
			return
		}
		a.grid = g
	})
	return a.grid
}

// exact finds where a place the index knows only roughly is: the point of
// that name nearest to where the index put it.
func (g *placesGrid) exact(name string, kind uint8, lat, lon float64) int32 {
	recs := g.byName[name]
	if len(recs) == 0 {
		return -1
	}
	x, y := unitsOf(lat, lon)
	best, bestD := int32(-1), int64(1<<62)
	for cx := (x >> 8) - 1; cx <= (x>>8)+1; cx++ {
		for cy := (y >> 8) - 1; cy <= (y>>8)+1; cy++ {
			for _, i := range g.cells[cellKey(cx, cy)] {
				if !slices.Contains(recs, g.rec[i]) || g.kind[g.rec[i]] != kind {
					continue
				}
				dx, dy := int64(g.x[i])-int64(x), int64(g.y[i])-int64(y)
				if d := dx*dx + dy*dy; d < bestD {
					best, bestD = i, d
				}
			}
		}
	}
	if best < 0 || bestD > 16 { // more than a few hundred meters off is something else
		return -1
	}
	return best
}

// PlacePoint is a place from a places set, for drawing on a map.
type PlacePoint struct {
	Name   string               `json:"name"`
	Type   string               `json:"type"`
	Lat    float64              `json:"lat"`
	Lon    float64              `json:"lon"`
	Source string               `json:"source"`
	Rank   int                  `json:"rank"`
	Water  *places.WaterDetails `json:"water,omitempty"`
}

// PlacesIn lists places in view, the most significant first. Smaller things
// appear only closer in, by their type's zoom.
func (m *Manager) PlacesIn(south, west, north, east, zoom float64, limit int) []PlacePoint {
	x0, y0 := unitsOf(north, west)
	x1, y1 := unitsOf(south, east)
	if x1 < x0 || (x1-x0)>>8 > 40 || (y1-y0)>>8 > 40 {
		return []PlacePoint{} // too far out to show individual places
	}
	var out []PlacePoint
	for _, a := range m.placesSets() {
		if isLands(a.info.Path) {
			continue // drawn as outlines
		}
		g := a.placesGrid()
		if g == nil {
			continue
		}
		for cx := x0 >> 8; cx <= x1>>8; cx++ {
			for cy := y0 >> 8; cy <= y1>>8; cy++ {
				for _, i := range g.cells[cellKey(cx, cy)] {
					if g.x[i] < x0 || g.x[i] > x1 || g.y[i] < y0 || g.y[i] > y1 {
						continue
					}
					ft := featureTypes[min(int(g.kind[g.rec[i]]), len(featureTypes)-1)]
					if float64(ft.zoom) > zoom+3 {
						continue
					}
					out = append(out, PlacePoint{g.names[g.rec[i]], ft.label, round5(float64(g.lat[i])), round5(float64(g.lon[i])), a.label(), ft.rank, g.water[i]})
				}
			}
		}
	}
	slices.SortStableFunc(out, func(a, b PlacePoint) int { return b.Rank - a.Rank })
	if len(out) > limit {
		out = out[:limit]
	}
	if out == nil {
		out = []PlacePoint{}
	}
	return out
}

func round5(v float64) float64 { return math.Round(v*1e5) / 1e5 }

func (m *Manager) placesSets() []*archiveIndex {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*archiveIndex
	for _, a := range m.indexes {
		if isPlacesSet(a.info.Path) {
			out = append(out, a)
		}
	}
	slices.SortFunc(out, func(a, b *archiveIndex) int { return strings.Compare(a.info.Book, b.info.Book) })
	return out
}

// DrinkingWaterAvailable reports whether the set has finished indexing.
func (m *Manager) DrinkingWaterAvailable() bool { return m.drinkingWaterSet() != nil }

func (m *Manager) drinkingWaterSet() *archiveIndex {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, a := range m.indexes {
		if a.info.ItemID == places.DrinkingWaterSet && isPlacesSet(a.info.Path) {
			return a
		}
	}
	return nil
}

// placesNear finds places of the wanted types around a position.
func placesNear(sets []*archiveIndex, lat, lon, km float64, wanted map[uint8]bool) []placeHit {
	x, y := unitsOf(lat, lon)
	reach := int(math.Ceil(km / (40075 * math.Cos(lat*math.Pi/180) / worldUnits * 256)))
	const cells = worldUnits >> 8
	var out []placeHit
	for _, a := range sets {
		g := a.placesGrid()
		if g == nil {
			continue
		}
		for cx := int(x>>8) - reach; cx <= int(x>>8)+reach; cx++ {
			for cy := max(0, int(y>>8)-reach); cy <= min(cells-1, int(y>>8)+reach); cy++ {
				for _, i := range g.cells[cellKey(uint32((cx+cells)%cells), uint32(cy))] {
					if !wanted[g.kind[g.rec[i]]] {
						continue
					}
					la, lo := float64(g.lat[i]), float64(g.lon[i])
					if d := distanceKM(lat, lon, la, lo); d <= km {
						out = append(out, placeHit{g.names[g.rec[i]], g.kind[g.rec[i]], la, lo, d, a.label(), g.water[i]})
					}
				}
			}
		}
	}
	return out
}

type placeHit struct {
	name     string
	kind     uint8
	lat, lon float64
	km       float64
	source   string
	water    *places.WaterDetails
}
