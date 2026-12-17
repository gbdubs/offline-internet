package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func TestRoutesAvoidShownClosures(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	closed := func(lat, m float64, hidden bool) userdata.Feature {
		return userdata.Feature{Kind: "closed", Points: [][2]float64{{lat, -118.2}}, Meters: m, Hidden: hidden}
	}
	a, err := s.Saved.SaveMap(userdata.Map{MapInfo: userdata.MapInfo{Name: "Fire"}, Features: []userdata.Feature{
		closed(34.1, 40, false), closed(34.3, 2000, true), {Kind: "point", Points: [][2]float64{{34.2, -118.2}}}}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Saved.SaveMap(userdata.Map{MapInfo: userdata.MapInfo{Name: "Old"}, Features: []userdata.Feature{closed(35, 40, false)}})
	if err != nil {
		t.Fatal(err)
	}
	if got := mapClosures(s.Saved); len(got) != 2 {
		t.Fatalf("closures on both shown maps are avoided: %+v", got)
	}
	_, _, v := s.Saved.Maps()
	for i, l := range v.Views[0].Show {
		if l.Map == b.ID {
			v.Views[0].Show[i].Mode = "off"
		}
	}
	if _, err := s.Saved.SaveMapViews(v); err != nil {
		t.Fatal(err)
	}
	got := mapClosures(s.Saved)
	if len(got) != 1 || got[0].Lat != 34.1 || got[0].Meters != 40 {
		t.Fatalf("only closures shown on the map are avoided: %+v", got)
	}
	_ = a
}

func TestMapRoutes(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	call := func(method, path, body string, out any) int {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = "127.0.0.1"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if out != nil {
			_ = json.Unmarshal(w.Body.Bytes(), out)
		}
		return w.Code
	}
	var m userdata.Map
	if code := call("POST", "/api/maps/map", `{"name":"Trip","features":[{"kind":"point","title":"Camp","icon":"tent","points":[[40,-105]]},{"kind":"area","fill":30,"points":[[40,-105],[40.1,-105],[40.1,-105.1]]}]}`, &m); code != http.StatusOK || m.ID == "" {
		t.Fatalf("save: %d %+v", code, m)
	}
	var list struct {
		Maps  []userdata.MapInfo           `json:"maps"`
		Shown map[string]userdata.ShownMap `json:"shown"`
		Icons []string                     `json:"icons"`
	}
	call("GET", "/api/maps", "", &list)
	if len(list.Maps) != 1 || list.Shown[m.ID].Mode != "on" || len(list.Icons) == 0 {
		t.Fatalf("list: %+v", list)
	}
	var got userdata.Map
	if call("GET", "/api/maps/map?id="+m.ID, "", &got); len(got.Features) != 2 || got.Features[1].Fill != 30 {
		t.Fatalf("read: %+v", got)
	}

	// Export to a file and import it again as a new map.
	dir := t.TempDir()
	for _, name := range []string{"trip.gpx", "trip.geojson"} {
		path := filepath.Join(dir, name)
		if code := call("POST", "/api/maps/export", `{"ids":["`+m.ID+`"],"path":"`+path+`"}`, nil); code != http.StatusOK {
			t.Fatalf("export %s: %d", name, code)
		}
		if b, _ := os.ReadFile(path); (name == "trip.gpx") != strings.Contains(string(b), "<gpx") {
			t.Fatalf("%s is in the wrong format: %.80s", name, b)
		}
		var imp struct {
			Count int              `json:"count"`
			Map   userdata.MapInfo `json:"map"`
		}
		if code := call("POST", "/api/maps/import", `{"path":"`+path+`"}`, &imp); code != http.StatusOK || imp.Count != 2 || imp.Map.Name != "trip" || imp.Map.Count["area"] != 1 {
			t.Fatalf("import %s: %d %+v", name, code, imp)
		}
	}

	// Maps people make stay on the Mac, like the rest of what is saved.
	for _, method := range []string{"GET", "POST"} {
		req := httptest.NewRequest(method, "/api/maps/remove", strings.NewReader(`{"ids":["`+m.ID+`"]}`))
		if method == "GET" {
			req = httptest.NewRequest(method, "/api/maps", nil)
		}
		req.RemoteAddr, req.Host = "10.7.0.2:5000", "10.7.0.1"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("a remote client used %s on maps: %d", method, w.Code)
		}
	}
}
