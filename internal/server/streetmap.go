package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Only combine the compatible OpenFreeMap editions in Offline map coverage.
// Independently imported maps can have different viewers and tile schemas.
func streetZoom(it *catalog.Item) int {
	if !install.StreetMap(it) {
		return 0
	}
	if it.MajorOf != "" {
		return zim.MajorStreetZoom
	}
	if it.Group == "maps" {
		return 14
	}
	return 0
}

type streetBook struct {
	kiwix.Book
	zoom int
}

func (s *Server) streetBooks(books []kiwix.Book) []streetBook {
	cat := s.catalog()
	var maps []streetBook
	for _, b := range books {
		if zoom := streetZoom(cat.Item(b.ItemID)); zoom > 0 {
			maps = append(maps, streetBook{b, zoom})
		}
	}
	slices.SortStableFunc(maps, func(a, b streetBook) int { return b.zoom - a.zoom })
	return maps
}

// Keep the original book links for bookmarks. Only the Maps iframe uses
// this view, with the detailed viewer's style, fonts and native zoom limit.
func (s *Server) streetViewer(proxy http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		books := s.streetBooks(s.Kiwix.Books())
		if len(books) == 0 {
			http.NotFound(w, r)
			return
		}
		path := strings.TrimPrefix(r.URL.Path, "/kiwix/streets/")
		fetch := func(b streetBook, path string) ([]byte, error) {
			data, _, err := s.Kiwix.Fetch(r.Context(), b.Link+"/"+path)
			return data, err
		}
		w.Header().Set("Cache-Control", "no-cache")
		switch {
		case path == "content/config.json":
			cfg := streetConfig(books, fetch)
			if cfg == nil {
				http.NotFound(w, r)
				return
			}
			writeJSON(w, http.StatusOK, cfg)
		case strings.HasPrefix(path, "tiles/"):
			data, ok := streetTile(books, path, fetch)
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/vnd.mapbox-vector-tile")
			if bytes.HasPrefix(data, []byte{0x1f, 0x8b}) {
				w.Header().Set("Content-Encoding", "gzip")
			}
			w.Write(data)
		default:
			r.URL.Path, r.URL.RawPath = books[0].Link+"/"+path, ""
			proxy.ServeHTTP(w, r)
		}
	})
}

type streetFetch func(streetBook, string) ([]byte, error)

func streetConfig(books []streetBook, fetch streetFetch) map[string]json.RawMessage {
	var cfg map[string]json.RawMessage
	var bounds [2][2]float64
	for i, b := range books {
		data, err := fetch(b, "content/config.json")
		var c map[string]json.RawMessage
		if err != nil || json.Unmarshal(data, &c) != nil || c == nil {
			return nil
		}
		if i == 0 {
			cfg = c
		}
		var box [2][2]float64
		if json.Unmarshal(c["boundingBox"], &box) != nil || box[0][0] >= box[1][0] || box[0][1] >= box[1][1] {
			// The world map has no bounding box.
			delete(cfg, "boundingBox")
			return cfg
		}
		if i == 0 {
			bounds = box
		}
		for k := range 2 {
			bounds[0][k] = min(bounds[0][k], box[0][k])
			bounds[1][k] = max(bounds[1][k], box[1][k])
		}
	}
	if cfg != nil {
		cfg["boundingBox"], _ = json.Marshal(bounds)
	}
	return cfg
}

func streetTile(books []streetBook, path string, fetch streetFetch) ([]byte, bool) {
	z, x, y, ok := zim.MapTile(path)
	if !ok || z > 14 {
		return nil, false
	}
	// Test the actual tile, not a bounding rectangle. Disjoint regions,
	// polygons and exclusions all leave gaps inside their bounding boxes.
	for _, b := range books {
		shift := max(0, z-b.zoom)
		tile := fmt.Sprintf("tiles/%d/%d/%d.pbf", z-shift, x>>shift, y>>shift)
		data, err := fetch(b, tile)
		if err != nil {
			continue
		}
		if shift > 0 {
			data = findex.OverzoomTile(data, shift, x, y)
		}
		return data, true
	}
	return nil, false
}
