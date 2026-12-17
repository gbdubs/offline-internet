package server

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gbdubs/offline-internet/internal/radio"
	"github.com/gbdubs/offline-internet/internal/weatherradio"
)

func TestRadioDirectoryOnEmptyLibrary(t *testing.T) {
	if size := len(radio.Stations) + len(radio.Repeaters) + len(radio.Sources) + len(radio.Formats) + len(weatherradio.Snapshot); size > 20_000_000 {
		t.Fatalf("bundled radio data is %d bytes, over the 20 MB limit", size)
	}
	h := newTestServer(t)
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1/api/radio", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET /api/radio: %d", w.Code)
	}
	type row struct {
		Band, Call, Name, Country, Source string
		Hz                                int
		Point                             *[2]float64
	}
	var data struct {
		Stations  []row
		Repeaters []row
		Sources   map[string]struct{ Name, URL string }
		Formats   map[string][]string
	}
	if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	counts := make(map[string]int)
	broadcasts := make(map[string]bool)
	for _, s := range append(data.Stations, data.Repeaters...) {
		counts[s.Country+"/"+s.Band]++
		source := data.Sources[s.Source]
		if s.Hz <= 0 || (s.Call == "" && s.Name == "") || source.Name == "" || source.URL == "" {
			t.Fatalf("incomplete listing: %+v", s)
		}
		if p := s.Point; p != nil && (p[0] < -90 || p[0] > 90 || p[1] < -180 || p[1] > 180) {
			t.Fatalf("invalid transmitter point: %+v", s)
		}
		if s.Band == "am" || s.Band == "fm" {
			broadcasts[fmt.Sprintf("%s/%s/%d", s.Country, s.Call, s.Hz)] = true
		}
	}
	if len(data.Formats) < 1000 || !slices.Contains(data.Formats["US/KUVO/89300000"], "Jazz") {
		t.Fatal("missing bundled broadcast formats")
	}
	for key, formats := range data.Formats {
		if !broadcasts[key] || len(formats) == 0 || len(formats) > 3 {
			t.Fatalf("invalid broadcast format record %q: %v", key, formats)
		}
	}
	for service, count := range map[string]int{"US/am": 3000, "US/fm": 10000, "CA/fm": 1000, "MX/fm": 100, "US/scanner": 20, "US/emergency": 10, "US/amateur": 30, "US/shortwave": 10} {
		if found := counts[service]; found < count {
			t.Errorf("%s has %d listings, expected at least %d", service, found, count)
		}
	}
	for _, want := range []row{
		{Call: "KOA", Country: "US", Hz: 850000},
		{Call: "CBLA-FM", Country: "CA", Hz: 99100000},
		{Call: "XETRA-FM", Country: "MX", Hz: 91100000},
	} {
		found := false
		for _, s := range data.Stations {
			if s.Call == want.Call && s.Country == want.Country && s.Hz == want.Hz && s.Point != nil {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("missing transmitter coordinates for %s", want.Call)
		}
	}
}
