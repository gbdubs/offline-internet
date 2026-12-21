package server

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/routing"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func serverWithPlacePack(t *testing.T, extra ...string) *Server {
	t.Helper()
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	var data bytes.Buffer
	z := gzip.NewWriter(&data)
	if _, err := z.Write([]byte(`{"Node":[1,397400000,-1049900000],"Kind":"address","Name":"1200 Bannock Street"}`)); err != nil {
		t.Fatal(err)
	}
	for i, name := range extra {
		if _, err := fmt.Fprintf(z, "\n"+`{"Node":[%d,397400000,%d],"Kind":"cafe","Name":%q}`, i+2, -1049900000+i*1000, name); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	tile := routing.Tile{ID: "places_397_-1050", Layer: "places", Bounds: [4]float64{39.7, -105, 39.8, -104.9}, Size: int64(data.Len()), SHA: fmt.Sprintf("%x", sha256.Sum256(data.Bytes())), Zone: "UTC", Version: "2026-12-14"}
	if err := library.WriteFileAtomic(lib.Path("routing", "inbox", tile.ID+".gz"), data.Bytes()); err != nil {
		t.Fatal(err)
	}
	plan := routing.Plan{Pending: []routing.Tile{tile}}
	if err := plan.Install(t.Context(), lib.Path("routing"), nil); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestRoutePreview(t *testing.T) {
	// Only place data is installed. A preview must not need a road network.
	h := serverWithPlacePack(t).Handler()
	for _, tc := range []struct {
		points, q    string
		valid, match bool
	}{
		{"39.73,-104.99;39.75,-104.99", "1200 Ban", true, true},
		{"39.73,-104.99;39.75,-104.99", "grocery", true, false},
		{"39.73,-104.92;39.75,-104.92", "1200 Ban", true, false},
		{"39,-105", "gas", false, false},
		{"39,-105;40,-105", "", false, false},
		{"39,-105;40,-105", "g", false, false},
		{strings.Repeat("39,-105;", 200) + "40,-105", "gas", false, false},
	} {
		v := url.Values{"live": {"1"}, "points": {tc.points}, "along": {tc.q}}
		req := httptest.NewRequest("GET", "/api/map/route?"+v.Encode(), nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if (w.Code == 200) != tc.valid {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body)
		}
		if !tc.valid {
			continue
		}
		var stops []routing.Place
		if err := json.Unmarshal(w.Body.Bytes(), &stops); err != nil || (len(stops) > 0) != tc.match {
			t.Fatalf("%+v: %v %s", tc, err, w.Body)
		}
		if tc.match && (stops[0].Name != "1200 Bannock Street" || stops[0].Added != nil || stops[0].Ahead <= 0) {
			t.Fatalf("unexpected preview: %+v", stops)
		}
	}
}

func TestPackPinBookmark(t *testing.T) {
	s := serverWithPlacePack(t)
	h := s.Handler()
	request := func(method, path string, body []byte) []byte {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewReader(body))
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return w.Body.Bytes()
	}
	var result findex.MapResponse
	raw := request("GET", "/api/find/map?q=1200+Bannock&book=maps_colorado_2026-12", nil)
	if err := json.Unmarshal(raw, &result); err != nil || len(result.Pins) != 1 {
		t.Fatalf("search: %v %s", err, raw)
	}
	pin := result.Pins[0]
	if pin.Link != "/kiwix/content/maps_colorado_2026-12/index.html#lat=39.74000&lon=-104.99000&zoom=17" {
		t.Fatalf("search pin link: %q", pin.Link)
	}
	body, _ := json.Marshal(userdata.Bookmark{Link: pin.Link, Title: pin.Title})
	request("POST", "/api/saved/bookmarks", body)
	if b := s.Saved.Bookmarks(); len(b) != 1 || b[0].Link != "/kiwix/content/maps_colorado/index.html#lat=39.74000&lon=-104.99000&zoom=17" {
		t.Fatalf("saved bookmark: %+v", b)
	}
}

func TestCoverageLocalOnly(t *testing.T) {
	h := newTestServer(t)
	for _, tc := range []struct {
		body, remote string
		ok           bool
	}{
		{`{"preset":"pocket","ids":["W105_N35","W105_N35"]}`, "127.0.0.1:1000", true},
		{`{"action":"remove","ids":["W105_N35"]}`, "127.0.0.1:1000", false},
		{`{"action":"install","budget":1,"ids":["W105_N35"]}`, "127.0.0.1:1000", false},
		{`{}`, "192.168.1.6:1337", false},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/map/coverage", strings.NewReader(tc.body))
		req.Host = "localhost"
		req.RemoteAddr = tc.remote
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if (w.Code == 200) != tc.ok || tc.ok && !strings.Contains(w.Body.String(), `"download":22018899`) {
			t.Fatalf("%s %d %.160s", tc.body, w.Code, w.Body.String())
		}
	}
	for _, raw := range []string{"NaN,0", "0,Inf", "-86,1", "0,200"} {
		if _, err := positions(raw); err == nil {
			t.Fatal(raw)
		}
	}
}

func TestCoverageWithoutInbox(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	id := "roads_0_0"
	tile := routing.Tile{ID: id, Layer: "roads", Bounds: [4]float64{0, 0, .1, .1}, Size: 10, SHA: strings.Repeat("a", 64), Zone: "UTC", Version: "2026-12-14"}
	data, _ := json.Marshal([]routing.Tile{tile})
	if err := library.WriteFileAtomic(lib.Path("routing", "active.json"), data); err != nil {
		t.Fatal(err)
	}
	res, err := s.apiCoverage(httptest.NewRecorder(), httptest.NewRequest("POST", "/api/map/coverage", strings.NewReader(`{"ids":["roads_0_0"]}`)))
	if err != nil {
		t.Fatal(err)
	}
	info := res.(map[string]any)
	if !slices.Contains(info["tiles"].([]routing.Tile), tile) || info["plan"].(routing.Plan).Download != 0 {
		t.Fatal("installed tile is missing from the editor")
	}
}

func TestRoutePriorityParameter(t *testing.T) {
	h := serverWithPlacePack(t).Handler()
	for _, priority := range []string{"", "fast", "short", "unknown"} {
		v := url.Values{"priority": {priority}, "mode": {"drive"}, "points": {"39,-105;40,-105"}}
		req := httptest.NewRequest("GET", "/api/map/route?"+v.Encode(), nil)
		req.Host, req.RemoteAddr = "localhost", "127.0.0.1:1000"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		// A valid priority reaches the router. This library only has places.
		want := routing.ErrMissing.Error()
		if priority == "unknown" {
			want = "unknown route priority"
		}
		if w.Code == 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatalf("priority %q: %d %s", priority, w.Code, w.Body)
		}
	}
}

func TestMapPackLimitAndViewport(t *testing.T) {
	var cafes []string
	for i := 0; i < 135; i++ {
		cafes = append(cafes, fmt.Sprintf("Shop %d", i))
	}
	s := serverWithPlacePack(t, cafes...)
	for _, tc := range []struct {
		query string
		count int
	}{
		{"coffee&lat=39.74&lon=-104.99&zoom=14", 30},
		{"coffee&lat=39.74&lon=-104.99&zoom=14&limit=45", 45},
		{"coffee&lat=39.74&lon=-104.99&zoom=14&limit=9999", 120},
		{"Bannock+near+me&lat=39.74&lon=-104.99&zoom=14&bbox=39.70,-105,39.80,-104.90&limit=1", 1},
		{"Bannock+near+me&lat=39.74&lon=-104.99&zoom=2&limit=1", 0},
		{"Bannock&lat=NaN&lon=0&zoom=NaN", 1},
	} {
		req := httptest.NewRequest("GET", "/api/find/map?q="+tc.query, nil)
		got, err := s.apiFindMap(httptest.NewRecorder(), req)
		if err != nil {
			t.Fatal(err)
		}
		if pins := got.(map[string]any)["pins"].([]findex.MapPin); len(pins) != tc.count {
			t.Errorf("%s: %+v", tc.query, pins)
		}
		if initial := got.(map[string]any)["initialCount"]; initial != min(tc.count, 30) {
			t.Errorf("%s: first page after merging pack results: %v", tc.query, initial)
		}
	}
}

func TestStreetEstimate(t *testing.T) {
	for _, o := range []routing.Options{
		{Mode: "bike"},
		{Mode: "drive", Avoid: map[string]bool{"tolls": true}},
		{Mode: "walk", Approach: []routing.Point{{0, 0}}},
	} {
		if supportsStreetEstimate(o) {
			t.Fatalf("ignored route constraint: %+v", o)
		}
	}
	// A real failed access check, with a pack containing only a private road.
	s := serverWithPlacePack(t)
	var data bytes.Buffer
	z := gzip.NewWriter(&data)
	if _, err := z.Write([]byte(`{"Way":1,"Path":[[1,0,0],[2,0,500000]],"Tags":{"highway":"residential","access":"private"}}`)); err != nil {
		t.Fatal(err)
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	tile := routing.Tile{ID: "roads_0_0", Zone: "UTC", Version: "2026-12-01", Bounds: [4]float64{0, 0, .1, .1}, Layer: "roads", SHA: fmt.Sprintf("%x", sha256.Sum256(data.Bytes())), Size: int64(data.Len())}
	if err := library.WriteFileAtomic(s.Lib.Path("routing", "inbox", tile.ID+".gz"), data.Bytes()); err != nil {
		t.Fatal(err)
	}
	plan := routing.Plan{Pending: []routing.Tile{tile}}
	if err := plan.Install(t.Context(), s.Lib.Path("routing"), nil); err != nil {
		t.Fatal(err)
	}
	o := routing.Options{Mode: "drive", Stops: []routing.Point{{0, 0}, {0, .05}}}
	_, _, access := routing.Load(t.Context(), s.Lib.Path("routing"), []routing.Tile{tile}, o)
	if !routing.Unconnected(access) || !supportsStreetEstimate(o) {
		t.Fatal(access)
	}
	for _, tc := range []struct {
		cause             error
		guidance, warning string
	}{
		{access, "none", "planning only"},
		{routing.ErrMissing, "shape", "covers"},
		{context.DeadlineExceeded, "shape", "limits"},
	} {
		r := &findex.RouteResult{Guidance: "shape", Segments: []*findex.RouteResult{{Guidance: "shape"}, {Guidance: "shape"}}}
		markStreetEstimate(r, tc.cause)
		for _, leg := range append(r.Segments, r) {
			if leg.Guidance != tc.guidance || !strings.Contains(strings.Join(leg.Warnings, " "), tc.warning) {
				t.Fatalf("%v: %+v", tc.cause, leg)
			}
		}
	}
}
