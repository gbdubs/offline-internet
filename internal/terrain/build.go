package terrain

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/download"
)

// Elevation comes from the Terrain Tiles on AWS Open Data, which join public
// elevation models — USGS 3DEP and NED in the United States, SRTM and others
// elsewhere — into map tiles. They are read once, when the source is added,
// and kept here in a compact form. Tests point this elsewhere.
var TileURL = "https://s3.amazonaws.com/elevation-tiles-prod/terrarium/%d/%d/%d.png"

// Region is an area to keep, at a zoom that sets its detail: zoom 10 is about
// 150 meters per pixel at the equator and 115 in the middle of the US.
type Region struct {
	Name                     string
	West, South, East, North float64
	Zoom                     int
}

// US is the United States: the lower 48 states, Hawaii and Puerto Rico in
// detail, and Alaska, which is vast, a little coarser.
var US = []Region{
	{"Lower 48 states", -125, 24.4, -66.9, 49.5, 10},
	{"Alaska", -170, 51.2, -129.9, 71.5, 9},
	{"Hawaii", -160.4, 18.8, -154.7, 22.4, 10},
	{"Puerto Rico and the Virgin Islands", -67.4, 17.6, -64.5, 18.6, 10},
}

// minZoom is the coarsest level kept, for seeing a whole state at once.
const minZoom = 5

func tilesOf(r Region) []key {
	x0, y0 := worldPixel(r.North, r.West, r.Zoom)
	x1, y1 := worldPixel(r.South, r.East, r.Zoom)
	var out []key
	for x := int(x0) / size; x <= int(x1)/size; x++ {
		for y := int(y0) / size; y <= int(y1)/size; y++ {
			out = append(out, key{uint8(r.Zoom), uint32(x), uint32(y)})
		}
	}
	return out
}

// Count is how many tiles a set of regions needs downloaded.
func Count(regions []Region) int {
	n := 0
	for _, r := range regions {
		n += len(tilesOf(r))
	}
	return n
}

// Build downloads the regions' elevation and writes an elevation file,
// reporting progress as tiles arrive.
func Build(ctx context.Context, out string, regions []Region, progress func(done, total int)) error {
	return BuildSelected(ctx, out, regions, nil, progress)
}

// BuildSelected filters the source tiles before making any network requests.
func BuildSelected(ctx context.Context, out string, regions []Region, keep func(z, x, y int) bool, progress func(done, total int)) error {
	var want []key
	seen := map[key]bool{}
	for _, r := range regions {
		for _, k := range tilesOf(r) {
			if !seen[k] && (keep == nil || keep(int(k.z), int(k.x), int(k.y))) {
				seen[k] = true
				want = append(want, k)
			}
		}
	}
	if len(want) == 0 {
		return errors.New("no elevation tiles in the selected regions")
	}
	tmp := out + ".part"
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	w, err := create(tmp)
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			w.f.Close()
			os.Remove(tmp)
		}
	}()
	// Work one block of the coarsest level at a time, so only that block's
	// detailed heights are held while the coarser levels are made from them.
	blocks := map[key][]key{}
	var order []key
	for _, k := range want {
		b := key{minZoom, k.x >> (k.z - minZoom), k.y >> (k.z - minZoom)}
		if blocks[b] == nil {
			order = append(order, b)
		}
		blocks[b] = append(blocks[b], k)
	}
	slices.SortFunc(order, cmpKey)
	// Count what moves, so the Download Manager shows this download's speed.
	add := func(k key, g Grid) error {
		before := w.off
		err := w.add(k, g)
		download.CountWritten(w.off - before)
		return err
	}
	client := &http.Client{Timeout: time.Minute}
	done, failed := 0, 0
	for _, b := range order {
		fine := map[key]Grid{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		sem := make(chan struct{}, 12)
		for _, k := range blocks[b] {
			wg.Add(1)
			go func() {
				defer wg.Done()
				select {
				case sem <- struct{}{}:
				case <-ctx.Done():
					return
				}
				g, err := fetch(ctx, client, k)
				<-sem
				mu.Lock()
				defer mu.Unlock()
				done++
				if err != nil {
					failed++
				} else {
					fine[k] = g
				}
				if progress != nil && done%25 == 0 {
					progress(done, len(want))
				}
			}()
		}
		wg.Wait()
		if err := ctx.Err(); err != nil {
			return err
		}
		if failed > len(want)/50 {
			return fmt.Errorf("%d of %d elevation tiles could not be downloaded", failed, len(want))
		}
		keys := make([]key, 0, len(fine))
		for k := range fine {
			keys = append(keys, k)
		}
		slices.SortFunc(keys, cmpKey)
		for _, k := range keys {
			if err := add(k, fine[k]); err != nil {
				return err
			}
		}
		// Coarser levels: each pixel the average of the four beneath it.
		level := fine
		for z := maxKeyZoom(fine) - 1; z >= minZoom; z-- {
			next := map[key]Grid{}
			for k := range level {
				if int(k.z) != z+1 {
					continue
				}
				pk := key{uint8(z), k.x / 2, k.y / 2}
				if _, seen := next[pk]; !seen {
					next[pk] = parentOf(level, pk, keep != nil)
				}
			}
			// Regions at a coarser zoom join here.
			for k, g := range fine {
				if int(k.z) == z && next[k] == nil {
					next[k] = g
				}
			}
			keys := make([]key, 0, len(next))
			for k, g := range next {
				if g == nil {
					delete(next, k)
					continue
				}
				keys = append(keys, k)
			}
			slices.SortFunc(keys, cmpKey)
			for _, k := range keys {
				if err := add(k, next[k]); err != nil {
					return err
				}
			}
			level = next
		}
	}
	if progress != nil {
		progress(len(want), len(want))
	}
	if err := w.close(); err != nil {
		return err
	}
	ok = true
	return os.Rename(tmp, out)
}

func maxKeyZoom(m map[key]Grid) int {
	z := 0
	for k := range m {
		z = max(z, int(k.z))
	}
	return z
}

// parentOf averages a tile's four children; a missing child is sea level.
func parentOf(level map[key]Grid, pk key, requireAll bool) Grid {
	g := make(Grid, size*size)
	for q := 0; q < 4; q++ {
		cx, cy := pk.x*2+uint32(q%2), pk.y*2+uint32(q/2)
		child := level[key{pk.z + 1, cx, cy}]
		if child == nil {
			// A trimmed-out tile has unknown height. Never report it as sea level.
			if requireAll {
				return nil
			}
			continue
		}
		ox, oy := (q%2)*size/2, (q/2)*size/2
		for y := 0; y < size/2; y++ {
			for x := 0; x < size/2; x++ {
				s := int32(child[(2*y)*size+2*x]) + int32(child[(2*y)*size+2*x+1]) + int32(child[(2*y+1)*size+2*x]) + int32(child[(2*y+1)*size+2*x+1])
				g[(oy+y)*size+ox+x] = int16(s / 4)
			}
		}
	}
	return g
}

func fetch(ctx context.Context, c *http.Client, k key) (Grid, error) {
	u := fmt.Sprintf(TileURL, k.z, k.x, k.y)
	const limit = 2 << 20
	var grid Grid
	b, err := download.CachedBody(ctx, u, limit, func() ([]byte, error) {
		data, decoded, err := fetchPNG(ctx, c, u, limit)
		grid = decoded
		return data, err
	})
	if err != nil || grid != nil {
		return grid, err
	}
	return decodeTerrarium(bytes.NewReader(b))
}

func fetchPNG(ctx context.Context, c *http.Client, u string, limit int64) ([]byte, Grid, error) {
	var last error
	for try := 0; try < 4; try++ {
		req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
		if err != nil {
			return nil, nil, err
		}
		req.Header.Set("User-Agent", "Ark-offline-library (+https://github.com/gbdubs/offline-internet)")
		resp, err := c.Do(req)
		if err == nil && resp.StatusCode == 200 {
			b, err := io.ReadAll(io.LimitReader(download.CountNet(resp.Body), limit+1))
			resp.Body.Close()
			if err == nil && int64(len(b)) > limit {
				err = errors.New("oversized terrain tile")
			}
			if err == nil {
				var grid Grid
				if grid, err = decodeTerrarium(bytes.NewReader(b)); err == nil {
					return b, grid, nil
				}
			}
			last = err
		} else if err == nil {
			resp.Body.Close()
			last = fmt.Errorf("%s: %s", u, resp.Status)
			if resp.StatusCode == 404 {
				return nil, nil, last
			}
		} else {
			last = err
		}
		select {
		case <-ctx.Done():
			return nil, nil, ctx.Err()
		case <-time.After(time.Duration(try+1) * 2 * time.Second):
		}
	}
	return nil, nil, last
}

func decodeTerrarium(r io.Reader) (Grid, error) {
	img, err := png.Decode(r)
	if err != nil {
		return nil, err
	}
	b := img.Bounds()
	if b.Dx() != size || b.Dy() != size {
		return nil, errors.New("unexpected tile size")
	}
	g := make(Grid, size*size)
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			R, G, B, _ := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			v := float64(R>>8)*256 + float64(G>>8) + float64(B>>8)/256 - 32768
			g[y*size+x] = int16(math.Round(max(-12000, min(9000, v))))
		}
	}
	return g, nil
}

// Sets are the areas a catalog source can name.
var Sets = map[string][]Region{"us": US}

// WriteFunc writes an elevation file for a region from a function of
// latitude and longitude, without downloading anything. It is for tests.
func WriteFunc(out string, r Region, height func(lat, lon float64) float64) error {
	w, err := create(out)
	if err != nil {
		return err
	}
	for _, k := range tilesOf(r) {
		g := make(Grid, size*size)
		for i := range g {
			lon, lat := lonLat(float64(int(k.x)*size+i%size)+0.5, float64(int(k.y)*size+i/size)+0.5, int(k.z))
			g[i] = int16(math.Round(height(lat, lon)))
		}
		if err := w.add(k, g); err != nil {
			return err
		}
	}
	return w.close()
}
