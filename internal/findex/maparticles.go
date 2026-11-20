package findex

import (
	"cmp"
	"context"
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"sync"
	"time"
)

// Articles with coordinates, such as Wikipedia's pages on towns, buildings and
// mountains, are drawn on maps so they can be clicked. Each index keeps them
// in two grids of map tiles, most significant first, so any view finds the
// ones worth showing without reading them all.

// geoGrid holds an index's articles by area. Values are positions in the
// shard's geo section.
type geoGrid struct {
	fine   map[uint32][]int32 // zoom 10 tiles, every article
	coarse map[uint32][]int32 // zoom 6 tiles, the most significant few
}

const (
	gridFine   = 8  // world units to zoom 10 tiles
	gridCoarse = 12 // to zoom 6 tiles
	coarseKeep = 24
)

func (s *shard) geoRank(i int) int {
	id := binary.LittleEndian.Uint32(s.geo[i*12:])
	if int(id) >= len(s.imp) {
		return 0
	}
	return 2*int(s.imp[id]) + int(s.size[id])
}

func (s *shard) geoAt(i int) (id uint32, lat, lon float64) {
	g := s.geo[i*12:]
	return binary.LittleEndian.Uint32(g), float64(int32(binary.LittleEndian.Uint32(g[4:]))) / 1e5, float64(int32(binary.LittleEndian.Uint32(g[8:]))) / 1e5
}

func (s *shard) geoGrid() *geoGrid {
	s.gridOnce.Do(func() {
		defer preparing("Arranging encyclopedia places for maps")()
		g := s.geoData()
		n := len(g) / 12
		if n == 0 {
			return
		}
		order := make([]int32, 0, n)
		for i := 0; i < n; i++ {
			id, _, _ := s.geoAt(i)
			if int(id) < len(s.kind) && s.kind[id] == KindArticle && s.lang[id] == langEnglish {
				order = append(order, int32(i))
			}
		}
		slices.SortStableFunc(order, func(a, b int32) int { return s.geoRank(int(b)) - s.geoRank(int(a)) })
		grid := &geoGrid{fine: map[uint32][]int32{}, coarse: map[uint32][]int32{}}
		for _, i := range order {
			_, lat, lon := s.geoAt(int(i))
			if math.Abs(lat) > 85 {
				continue
			}
			x, y := unitsOf(lat, lon)
			k := cellKey(x>>gridFine, y>>gridFine)
			grid.fine[k] = append(grid.fine[k], i)
			if c := cellKey(x>>gridCoarse, y>>gridCoarse); len(grid.coarse[c]) < coarseKeep {
				grid.coarse[c] = append(grid.coarse[c], i)
			}
		}
		s.grid = grid
	})
	return s.grid
}

// MapArticle is an article about a place, for drawing on a map.
type MapArticle struct {
	Title  string  `json:"title"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Link   string  `json:"link"`
	Source string  `json:"source"`
	Rank   int     `json:"rank"`
}

// articleShards are the indexes of archives other than maps and places sets
// that have articles with coordinates, the largest first.
func (m *Manager) articleShards() []*openShard {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var out []*openShard
	for _, a := range m.indexes {
		if a.info.Category == "maps" || a.info.Category == "places" || a.zim == nil {
			continue
		}
		for _, sh := range a.shards {
			if sh.streets == nil && sh.s.geoCount() > 0 {
				out = append(out, sh)
			}
		}
	}
	slices.SortFunc(out, func(a, b *openShard) int { return cmp.Compare(b.s.geoCount(), a.s.geoCount()) })
	return out
}

// HasMapArticles says whether any installed archive has articles with coordinates.
func (m *Manager) HasMapArticles() bool { return len(m.articleShards()) > 0 }

// ArticlesIn lists articles about places in view, spread across it: the most
// significant in each part of the screen, so a city shows its landmarks and a
// country shows its cities.
func (m *Manager) ArticlesIn(south, west, north, east, zoom float64, limit int) []MapArticle {
	out := []MapArticle{}
	x0, y0 := unitsOf(north, west)
	x1, y1 := unitsOf(south, east)
	if x1 < x0 || y1 < y0 || limit <= 0 {
		return out
	}
	shift, cells := uint(gridFine), true
	if zoom < 8 {
		shift, cells = gridCoarse, false
	}
	nx, ny := int(x1>>shift-x0>>shift)+1, int(y1>>shift-y0>>shift)+1
	if nx*ny > 9000 {
		return out // too far out
	}
	// Room for one article in each patch of about 50 pixels.
	scale := 256 * math.Exp2(zoom) / 48
	patch := func(lat, lon float64) [2]int {
		r := lat * math.Pi / 180
		return [2]int{int((lon + 180) / 360 * scale), int((1 - math.Asinh(math.Tan(r))/math.Pi) / 2 * scale)}
	}
	type cand struct {
		sh   *openShard
		i    int
		rank int
	}
	var all []cand
	per := max(6, limit*4/(nx*ny))
	for _, sh := range m.articleShards() {
		g := sh.s.geoGrid()
		if g == nil {
			continue
		}
		grid := g.coarse
		if cells {
			grid = g.fine
		}
		for cx := x0 >> shift; cx <= x1>>shift; cx++ {
			for cy := y0 >> shift; cy <= y1>>shift; cy++ {
				taken := 0
				for _, i := range grid[cellKey(cx, cy)] {
					_, lat, lon := sh.s.geoAt(int(i))
					if lat < south || lat > north || lon < west || lon > east {
						continue
					}
					all = append(all, cand{sh, int(i), sh.s.geoRank(int(i))})
					if taken++; taken >= per {
						break
					}
				}
			}
		}
	}
	slices.SortStableFunc(all, func(a, b cand) int { return b.rank - a.rank })
	used := map[[2]int]bool{}
	seen := map[string]bool{}
	for _, c := range all {
		if len(out) >= limit {
			break
		}
		id, lat, lon := c.sh.s.geoAt(c.i)
		k := patch(lat, lon)
		if used[k] {
			continue
		}
		a := c.sh.owner
		ref, err := c.sh.s.ref(id)
		if err != nil {
			continue
		}
		e, err := a.zim.Entry(ref)
		if err != nil {
			continue
		}
		title := stripSuffix(e.Name(), a.man.Suffixes)
		if seen[Fold(title)] { // the same place in a second archive
			continue
		}
		seen[Fold(title)] = true
		used[k] = true
		out = append(out, MapArticle{title, lat, lon, "/kiwix/content/" + a.info.Book + "/" + escapeZimURL(e.URL), a.label(), c.rank})
	}
	return out
}

// chainTitles are how encyclopedias name companies that share a name with
// something else.
var chainTitles = []string{"", " (company)", " (retailer)", " (restaurant chain)", " (store)", " (supermarket)", " (restaurant)", " plc", " Inc."}

// AboutPlace finds the article about something seen on a map (book): a town or
// landmark near where it is, or for a chain of stores, the chain itself.
func (m *Manager) AboutPlace(ctx context.Context, name, book string, lat, lon float64, chain bool) *MapArticle {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil
	}
	if chain {
		for _, sh := range m.articleShards() {
			a := sh.owner
			for _, suffix := range chainTitles {
				e, err := findEntry(a.zim, strings.ReplaceAll(name+suffix, " ", "_"))
				if err != nil || e.Namespace == 'M' || e.Mime != "text/html" {
					continue
				}
				if b, err := a.zim.Content(e); err != nil || disambiguation(b) {
					continue
				}
				return &MapArticle{Title: stripSuffix(e.Name(), a.man.Suffixes), Link: "/kiwix/content/" + a.info.Book + "/" + escapeZimURL(e.URL), Source: a.label()}
			}
		}
		return nil
	}
	r := m.SearchMap(ctx, name, MapOptions{Book: book, Near: &[2]float64{lat, lon}, Zoom: 12})
	// An article the map's towns can't place is listed apart, but is just as good here.
	for _, p := range append(r.Pins, r.Outside...) {
		if p.Article == "" || !titlesAgree(Fold(p.Title), Fold(name)) {
			continue
		}
		if distanceKM(lat, lon, p.Lat, p.Lon) <= 40 {
			return &MapArticle{Title: p.Title, Lat: p.Lat, Lon: p.Lon, Link: p.Article, Source: p.Source}
		}
	}
	return nil
}

// disambiguation recognizes a page listing things that share a name.
func disambiguation(page []byte) bool {
	n := min(len(page), 6000)
	head := strings.ToLower(string(page[:n]))
	return strings.Contains(head, "may refer to:") // not "see X (disambiguation)", which ordinary pages carry
}

// Work that a map waits for the first time it needs it, such as arranging an
// encyclopedia's places, is listed so it can be shown while it runs.
var (
	prepMu sync.Mutex
	prep   = map[string]time.Time{}
)

func preparing(what string) (done func()) {
	prepMu.Lock()
	prep[what] = time.Now()
	prepMu.Unlock()
	return func() {
		prepMu.Lock()
		delete(prep, what)
		prepMu.Unlock()
	}
}

// Preparing lists work under way for maps, and when each began.
func Preparing() map[string]time.Time {
	prepMu.Lock()
	defer prepMu.Unlock()
	out := make(map[string]time.Time, len(prep))
	for k, v := range prep {
		out[k] = v
	}
	return out
}
