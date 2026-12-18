package zim

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gbdubs/offline-internet/internal/regions"
)

var placeSpotRE = regexp.MustCompile(`#lat=(-?[0-9.]+)&(?:amp;)?lon=(-?[0-9.]+)&(?:amp;)?zoom=([0-9.]+)`)

// MapSpot reads the position from a map archive's page for a place.
func MapSpot(page []byte) (lat, lon float64, zoom int, ok bool) {
	m := placeSpotRE.FindSubmatch(page)
	if m == nil {
		return 0, 0, 0, false
	}
	lat, e1 := strconv.ParseFloat(string(m[1]), 64)
	lon, e2 := strconv.ParseFloat(string(m[2]), 64)
	z, e3 := strconv.ParseFloat(string(m[3]), 64)
	return lat, lon, int(z), e1 == nil && e2 == nil && e3 == nil
}

// OpenFreeMap includes connecting roads at zoom 11. Neighborhood streets
// start at the next level. Keep the native overview tiles and let the viewer
// enlarge them beyond that point.
const MajorStreetZoom = 11

// MapZoom returns the highest native tile zoom in an Ark street map.
func (a *Archive) MapZoom() int {
	if a.Metadata("ArkMapZoom") == strconv.Itoa(MajorStreetZoom) {
		return MajorStreetZoom
	}
	return 14
}

// TrimMap rebuilds a Kiwix Maps archive. Ark creates its own search indexes
// from the retained search pages and vector tiles. The original ZIM indexes
// refer to old entry numbers and must not be copied.
func TrimMap(ctx context.Context, src, dest string, area *regions.Filter, major bool, progress func(int, int)) error {
	a, err := Open(src)
	if err != nil {
		return err
	}
	defer a.Close()
	meta := map[string]string{}
	for _, key := range []string{"Name", "Title", "Language", "Creator", "Publisher", "Date", "Description", "Tags", "License", "Source"} {
		if v := a.Metadata(key); v != "" {
			meta[key] = v
		}
	}
	zoom := 14
	if major {
		zoom = MajorStreetZoom
		meta["ArkMapZoom"] = strconv.Itoa(zoom)
		meta["Title"] += " (major streets)"
	}
	if area != nil {
		meta["Title"] += " (regional)"
	}
	book := Book{Main: "index.html", Metadata: meta}
	return WriteStream(dest, book, func(add func(Item) error) error {
		var failure error
		var config Item
		detail, planet := false, false
		visit := func(e *Entry) error {
			if e.Namespace != 'C' {
				return nil
			}
			tile := strings.HasPrefix(e.URL, "tiles/")
			search := strings.HasPrefix(e.URL, "search/")
			if tile {
				z, x, y, ok := MapTile(e.URL)
				if !ok {
					return fmt.Errorf("unsupported street tile path %q", e.URL)
				}
				if (major && z > zoom) || (area != nil && !area.Tile(z, x, y)) {
					return nil
				}
				if z == zoom {
					detail = true
				}
			}
			target, err := a.Resolve(e)
			if err != nil {
				return err
			}
			data, err := a.Content(target)
			if err != nil {
				return err
			}
			if search && area != nil {
				lat, lon, _, ok := MapSpot(data)
				if !ok || !area.Contains(lat, lon) {
					return nil
				}
			}
			// A small retained blob must not pin an entire source cluster in the writer.
			item := Item{Path: e.URL, Title: e.Title, Mime: target.Mime, Data: bytes.Clone(data), Front: search || e.URL == "index.html"}
			if major && e.URL == "planet" {
				var spec map[string]any
				if err := json.Unmarshal(data, &spec); err != nil {
					return errors.New("invalid street map tile metadata")
				}
				if maxZoom, ok := spec["maxzoom"].(float64); !ok || maxZoom < float64(zoom) {
					return errors.New("unsupported street map zoom levels")
				}
				spec["maxzoom"] = zoom
				item.Data, err = json.Marshal(spec)
				if err != nil {
					return err
				}
				planet = true
			}
			if e.URL == "content/config.json" {
				config = item
				return nil
			}
			return add(item)
		}
		if err := a.Scan(func(e *Entry) bool {
			if e.Index%16384 == 0 && progress != nil {
				progress(int(e.Index), int(a.Count))
			}
			if failure = ctx.Err(); failure == nil {
				failure = visit(e)
			}
			return failure == nil
		}); err != nil {
			return err
		}
		if failure != nil {
			return failure
		}
		if major && !planet {
			return errors.New("missing street map tile metadata")
		}
		if !detail {
			return errors.New("no street tiles at the selected detail level for this area")
		}
		var cfg map[string]any
		if err := json.Unmarshal(config.Data, &cfg); err != nil || cfg == nil {
			return errors.New("missing or invalid street map configuration")
		}
		if area == nil {
			return add(config)
		}
		b := area.Bounds
		cfg["boundingBox"] = [][]float64{{max(-180, b[0]), max(-85, b[1])}, {min(180, b[2]), min(85, b[3])}}
		config.Data, err = json.Marshal(cfg)
		if err != nil {
			return err
		}
		return add(config)
	})
}

// MapTile parses a Kiwix Maps vector tile path.
func MapTile(path string) (int, int, int, bool) {
	if !strings.HasPrefix(path, "tiles/") || !strings.HasSuffix(path, ".pbf") {
		return 0, 0, 0, false
	}
	zs, rest, _ := strings.Cut(strings.TrimPrefix(path, "tiles/"), "/")
	xs, ys, _ := strings.Cut(rest, "/")
	z, ez := strconv.Atoi(zs)
	x, ex := strconv.Atoi(xs)
	y, ey := strconv.Atoi(strings.TrimSuffix(ys, ".pbf"))
	return z, x, y, ez == nil && ex == nil && ey == nil && z >= 0 && z <= 24 && x >= 0 && x < 1<<z && y >= 0 && y < 1<<z
}
