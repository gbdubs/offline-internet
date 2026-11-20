package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestLandsRoutes(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := lib.ContentDir(catalog.KindPlaces)
	os.MkdirAll(dir, 0o755)
	sq := func(w, s, e, n float64) lands.Ring { return lands.Ring{{w, s}, {w, n}, {e, n}, {e, s}, {w, s}} }
	forest := lands.Area{Name: "Pike National Forest", Kind: "National Forest", Manager: "U.S. Forest Service", Access: lands.AccessOpen, Acres: 1e6, Label: [2]float64{-105.2, 39.2}}
	tiny := lands.Area{Name: "Pocket Park", Kind: "Local Park", Access: lands.AccessOpen, Acres: 40, Label: [2]float64{-105.0, 39.0}}
	for lv := range forest.Rings {
		forest.Rings[lv] = []lands.Ring{sq(-105.5, 39, -104.9, 39.5)}
	}
	tiny.Rings[lands.Detail] = []lands.Ring{sq(-105.001, 38.999, -104.999, 39.001)}
	if err := lands.Write(filepath.Join(dir, "places-lands.lands"), "Public lands", []lands.Area{forest, tiny}); err != nil {
		t.Fatal(err)
	}
	lib.Put(&library.Installed{ID: "places-lands", Item: &catalog.Item{ID: "places-lands", Kind: catalog.KindPlaces, Title: "Public lands"},
		Files: []library.File{{Path: "content/places/places-lands.lands"}}})
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	get := func(path string, v any) {
		t.Helper()
		req := httptest.NewRequest("GET", path, nil)
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = "127.0.0.1:7878"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		json.Unmarshal(w.Body.Bytes(), v)
	}
	var view struct {
		Available bool
		Features  []struct {
			Properties map[string]any
			Geometry   struct{ Type string }
		}
	}
	get("/api/lands/view?bbox=38.5,-106,39.8,-104.5&zoom=12", &view)
	if !view.Available || len(view.Features) != 4 || view.Features[0].Geometry.Type != "MultiPolygon" || view.Features[1].Geometry.Type != "Point" {
		t.Fatalf("close in, both areas with their labels: %+v", view)
	}
	get("/api/lands/view?bbox=30,-115,45,-95&zoom=5", &view)
	if len(view.Features) != 2 || view.Features[0].Properties["name"] != "Pike National Forest" {
		t.Fatalf("far out, the park is too small to show: %+v", view)
	}
	var at struct{ Areas []lands.Info }
	get("/api/lands/at?lat=39.2&lon=-105.2", &at)
	if len(at.Areas) != 1 || at.Areas[0].Name != "Pike National Forest" || !at.Areas[0].Open {
		t.Fatalf("at: %+v", at)
	}
	get("/api/lands/at?lat=40&lon=-100", &at)
	if len(at.Areas) != 0 {
		t.Fatalf("nowhere: %+v", at)
	}
}
