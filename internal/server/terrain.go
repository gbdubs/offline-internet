package server

import (
	"errors"
	"math"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/terrain"
)

// Ground elevation, from the terrain source: contour lines and shaded relief
// for maps, the height of a point, and the profile of a path.

type terrainCache struct {
	mu   sync.Mutex
	dems map[string]terrainEntry
}

type terrainEntry struct {
	mod time.Time
	dem *terrain.DEM
}

// dems opens the installed elevation files, once each until they change.
func (s *Server) dems() []*terrain.DEM {
	c := &s.terrain
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dems == nil {
		c.dems = map[string]terrainEntry{}
	}
	var out []*terrain.DEM
	for _, p := range s.Lib.FilesOfKind(catalog.KindTerrain) {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		e := c.dems[p]
		if e.dem == nil || !e.mod.Equal(fi.ModTime()) {
			if e.dem != nil {
				e.dem.Close()
			}
			d, err := terrain.Open(p)
			if err != nil {
				continue
			}
			e = terrainEntry{fi.ModTime(), d}
			c.dems[p] = e
		}
		out = append(out, e.dem)
	}
	return out
}

// elevation is the ground's height from whichever file covers a point.
func elevation(dems []*terrain.DEM, lat, lon float64) (float64, bool) {
	for _, d := range dems {
		if h, ok := d.At(lat, lon); ok {
			return h, true
		}
	}
	return 0, false
}

func (s *Server) apiTerrain(w http.ResponseWriter, r *http.Request) (any, error) {
	ds := s.dems()
	z := 0
	for _, d := range ds {
		z = max(z, d.MaxZoom)
	}
	return map[string]any{"available": len(ds) > 0, "maxZoom": z}, nil
}

// serveTerrainTile serves elevation as map tiles for shaded relief.
func (s *Server) serveTerrainTile(w http.ResponseWriter, r *http.Request) {
	z, e1 := strconv.Atoi(r.PathValue("z"))
	x, e2 := strconv.Atoi(r.PathValue("x"))
	y, e3 := strconv.Atoi(r.PathValue("y"))
	if e1 != nil || e2 != nil || e3 != nil {
		http.NotFound(w, r)
		return
	}
	var b []byte
	for _, d := range s.dems() {
		if b = d.TerrariumPNG(z, x, y); b != nil {
			break
		}
	}
	if b == nil {
		b = terrain.FlatPNG()
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "max-age=3600")
	w.Write(b)
}

const contourMaxPoints = 200_000

// apiTerrainContours returns the contour lines in a map's view as GeoJSON.
func (s *Server) apiTerrainContours(w http.ResponseWriter, r *http.Request) (any, error) {
	b, zoom, err := mapView(r)
	if err != nil {
		return nil, err
	}
	ds := s.dems()
	box := [4]float64{b[1], b[0], b[3], b[2]} // west, south, east, north
	features := []map[string]any{}
	metric := r.URL.Query().Get("units") == "m"
	interval := 0
	for _, d := range ds {
		// Too many lines for one view: space them wider.
		for z := zoom; z >= zoom-3; z-- {
			cs := d.Contours(box, z, metric)
			n := 0
			for _, c := range cs {
				for _, l := range c.Lines {
					n += len(l)
				}
			}
			if n > contourMaxPoints && z > zoom-3 {
				continue
			}
			interval = terrain.Interval(z, metric)
			for _, c := range cs {
				for _, l := range c.Lines {
					features = append(features, map[string]any{"type": "Feature",
						"properties": map[string]any{"level": c.Level, "index": c.Index},
						"geometry":   map[string]any{"type": "LineString", "coordinates": l}})
				}
			}
			break
		}
		if len(features) > 0 {
			break
		}
	}
	return map[string]any{"available": len(ds) > 0, "interval": interval, "type": "FeatureCollection", "features": features}, nil
}

// apiTerrainAt is the ground's height at a point.
func (s *Server) apiTerrainAt(w http.ResponseWriter, r *http.Request) (any, error) {
	v := r.URL.Query()
	lat, e1 := strconv.ParseFloat(v.Get("lat"), 64)
	lon, e2 := strconv.ParseFloat(v.Get("lon"), 64)
	if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 {
		return nil, errors.New("lat and lon are needed")
	}
	ds := s.dems()
	h, ok := elevation(ds, lat, lon)
	if !ok {
		return map[string]any{"available": len(ds) > 0, "known": false}, nil
	}
	return map[string]any{"available": true, "known": true, "meters": math.Round(h), "feet": math.Round(h / 0.3048)}, nil
}

// apiTerrainProfile is the ground's height along a path of [lat, lon] points.
func (s *Server) apiTerrainProfile(w http.ResponseWriter, r *http.Request) (any, error) {
	var req struct {
		Path [][2]float64 `json:"path"`
	}
	if err := decode(r, &req); err != nil {
		return nil, err
	}
	if len(req.Path) < 2 || len(req.Path) > 50_000 {
		return nil, errors.New("a path of at least two points is needed")
	}
	ds := s.dems()
	var best terrain.Profile
	for _, d := range ds {
		p := d.ProfileOf(req.Path)
		if len(p.Points) > len(best.Points) {
			best = p
		}
		if p.Covered {
			break
		}
	}
	return map[string]any{"available": len(ds) > 0, "profile": best}, nil
}
