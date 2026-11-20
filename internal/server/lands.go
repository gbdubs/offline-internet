package server

import (
	"errors"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/lands"
)

// Public land outlines, drawn on maps and asked "what land is this?".

type landsCache struct {
	mu   sync.Mutex
	sets map[string]landsEntry
}

type landsEntry struct {
	mod time.Time
	set *lands.Set
}

// landSets opens the installed lands files, once each until they change.
func (s *Server) landSets() []*lands.Set {
	c := &s.lands
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sets == nil {
		c.sets = map[string]landsEntry{}
	}
	var out []*lands.Set
	for _, p := range s.Lib.FilesOfKind(catalog.KindPlaces) {
		if filepath.Ext(p) != lands.Ext {
			continue
		}
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		e := c.sets[p]
		if e.set == nil || !e.mod.Equal(fi.ModTime()) {
			set, err := lands.Open(p)
			if err != nil {
				continue
			}
			e = landsEntry{fi.ModTime(), set}
			c.sets[p] = e
		}
		out = append(out, e.set)
	}
	return out
}

// Limits on what one view returns, so a whole state of BLM land stays quick.
const (
	landsMaxAreas  = 1500
	landsMaxPoints = 250000
)

// apiLandsView returns the outlines in a map's view as GeoJSON, simpler the
// further out the map is.
func (s *Server) apiLandsView(w http.ResponseWriter, r *http.Request) (any, error) {
	b, zoom, err := mapView(r)
	if err != nil {
		return nil, err
	}
	sets := s.landSets()
	box := [4]float64{b[1], b[0], b[3], b[2]} // west, south, east, north
	level := lands.Detail
	switch {
	case zoom < 7:
		level = lands.Overview
	case zoom < 10.5:
		level = lands.Medium
	}
	// Leave out what would be smaller than a few pixels.
	pxPerDeg := 256 * math.Exp2(zoom) / 360
	features := []map[string]any{}
	areas, points := 0, 0
	for _, set := range sets {
		for _, a := range set.In(box) {
			if areas >= landsMaxAreas || points >= landsMaxPoints {
				break
			}
			if math.Sqrt(a.Acres*0.004047)/111*pxPerDeg < 4 { // the side of a square that size, in pixels
				continue
			}
			rings := set.Outline(a.ID, level, &box)
			if len(rings) == 0 {
				continue
			}
			for _, ring := range rings {
				points += len(ring)
			}
			props := map[string]any{"id": a.ID, "name": a.Name, "kind": a.Kind, "open": a.Open}
			features = append(features,
				map[string]any{"type": "Feature", "properties": props, "geometry": map[string]any{"type": "MultiPolygon", "coordinates": lands.Polygons(rings)}},
				map[string]any{"type": "Feature", "properties": map[string]any{"name": a.Name, "kind": a.Kind, "acres": a.Acres, "label": true},
					"geometry": map[string]any{"type": "Point", "coordinates": a.Label}})
			areas++
		}
	}
	return map[string]any{"available": len(sets) > 0, "type": "FeatureCollection", "features": features, "truncated": areas >= landsMaxAreas || points >= landsMaxPoints}, nil
}

// apiLandsAt lists the public lands at a point, innermost first.
func (s *Server) apiLandsAt(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	lat, e1 := strconv.ParseFloat(v.Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(v.Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil, errors.New("lat and lon are needed")
	}
	out := []lands.Info{}
	for _, set := range s.landSets() {
		out = append(out, set.At(lon, lat)...)
	}
	return map[string]any{"areas": out}, nil
}
