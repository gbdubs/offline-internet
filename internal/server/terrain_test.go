package server

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/terrain"
)

func TestTerrainRoutes(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir := lib.ContentDir(catalog.KindTerrain)
	os.MkdirAll(dir, 0o755)
	// A ramp rising 100 m for each tenth of a degree east of -105.5.
	ramp := func(lat, lon float64) float64 { return 1500 + math.Max(0, lon+105.5)*1000 }
	if err := terrain.WriteFunc(filepath.Join(dir, "terrain-us.dem"), terrain.Region{West: -105.5, South: 39.9, East: -105.2, North: 40.1, Zoom: 10}, ramp); err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	call := func(method, path string, body any, v any) *httptest.ResponseRecorder {
		t.Helper()
		var b []byte
		if body != nil {
			b, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(b))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = "127.0.0.1:7878"
		req.Header.Set("X-Ark", "1")
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		if v != nil {
			json.Unmarshal(w.Body.Bytes(), v)
		}
		return w
	}
	var info struct{ Available bool }
	call("GET", "/api/terrain", nil, &info)
	if info.Available {
		t.Fatal("not installed yet")
	}
	lib.Put(&library.Installed{ID: "terrain-us", Item: &catalog.Item{ID: "terrain-us", Kind: catalog.KindTerrain, Title: "Elevation"},
		Files: []library.File{{Path: "content/terrain/terrain-us.dem"}}})
	call("GET", "/api/terrain", nil, &info)
	if !info.Available {
		t.Fatal("installed")
	}
	var at struct {
		Known  bool
		Meters float64
		Feet   float64
	}
	call("GET", "/api/terrain/at?lat=40&lon=-105.3", nil, &at)
	if !at.Known || math.Abs(at.Meters-1700) > 3 || math.Abs(at.Feet-1700/0.3048) > 10 {
		t.Fatalf("at: %+v", at)
	}
	call("GET", "/api/terrain/at?lat=10&lon=10", nil, &at)
	if at.Known {
		t.Fatal("nothing known far away")
	}
	var lines struct {
		Interval int
		Features []struct {
			Properties struct {
				Level int
				Index bool
			}
			Geometry struct {
				Type        string
				Coordinates [][2]float64
			}
		}
	}
	call("GET", "/api/terrain/contours?bbox=39.95,-105.45,40.05,-105.25&zoom=13", nil, &lines)
	// From 1,550 m to 1,750 m: 5,120 ft to 5,720 ft, every 40 feet.
	if lines.Interval != 40 || len(lines.Features) < 14 || len(lines.Features) > 17 || lines.Features[0].Geometry.Type != "LineString" {
		t.Fatalf("contours: interval %d, %d lines", lines.Interval, len(lines.Features))
	}
	for _, f := range lines.Features {
		lon := f.Geometry.Coordinates[0][0]
		if want := (float64(f.Properties.Level)*0.3048-1500)/1000 - 105.5; math.Abs(lon-want) > 0.003 || f.Properties.Index != (f.Properties.Level%200 == 0) {
			t.Fatalf("the %d ft line runs at %v, want %v", f.Properties.Level, lon, want)
		}
	}
	var prof struct {
		Profile terrain.Profile
	}
	call("POST", "/api/terrain/profile", map[string]any{"path": [][2]float64{{40, -105.45}, {40, -105.25}}}, &prof)
	if p := prof.Profile; !p.Covered || math.Abs(p.Gain-200) > 6 || p.Loss != 0 || p.Length < 16000 || p.Length > 18000 {
		t.Fatalf("profile: %+v", p)
	}
	w := call("GET", "/api/terrain/tiles/10/211/387", nil, nil)
	if w.Header().Get("Content-Type") != "image/png" || w.Body.Len() < 100 {
		t.Fatal("relief tile")
	}
	if w := call("GET", "/api/terrain/tiles/10/0/0", nil, nil); !bytes.Equal(w.Body.Bytes(), terrain.FlatPNG()) {
		t.Fatal("level ground where there's nothing")
	}
}
