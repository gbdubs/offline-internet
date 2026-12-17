package weatherradio

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestMergeDirectory(t *testing.T) {
	stations, err := parseStations(fixture(t, "stations.js"))
	if err != nil {
		t.Fatal(err)
	}
	if err := compareStateListings(fixture(t, "state-listings.js"), stations); err != nil {
		t.Fatal(err)
	}
	d, err := mergeDirectory(stations, fixture(t, "same.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := []area{
		{Code: "008013", Name: "Boulder", State: "CO", Listings: []listing{
			{Callsign: "WXM51", Note: "ALL"},
			{Callsign: "WXM99", Note: "North & central"},
			{Callsign: "WXM51", Partial: "108013", Note: "NORTHWEST"},
		}},
		{Code: "008025", Name: "Crowley", State: "CO", NoCoverage: true},
		{Code: "008027", Name: "Custer", State: "CO"},
		{Code: "056001", Name: "St. John's & Peña", State: "WY", Listings: []listing{{Callsign: "WXM99"}}},
	}
	if !reflect.DeepEqual(d.Areas, want) {
		t.Fatalf("got %+v, want %+v", d.Areas, want)
	}
	if len(d.Stations) != 2 || d.Stations["WXM99"] != (station{Name: "Cheyenne", State: "WY", Frequency: "162.550"}) {
		t.Fatalf("unexpected transmitter directory: %+v", d.Stations)
	}
	if point := d.Stations["WXM51"].Point; point == nil || *point != [2]float64{40.2, -105.1} {
		t.Fatalf("unexpected transmitter coordinates: %v", point)
	}
	b, err := json.Marshal(d)
	if err != nil || bytes.Contains(b, []byte("OUT OF SERVICE")) {
		t.Fatalf("saved operating status in directory: %v", err)
	}
}

func TestMalformedRefreshKeepsSnapshot(t *testing.T) {
	stations := fixture(t, "stations.js")
	state := fixture(t, "state-listings.js")
	codes := fixture(t, "same.txt")
	edit := func(b []byte, old, replacement string) []byte {
		return []byte(strings.Replace(string(b), old, replacement, 1))
	}
	for _, tc := range []struct {
		name                  string
		stations, state, same []byte
		want                  string
	}{
		{"script expression", append(slices.Clone(stations), []byte("runSomething();")...), state, codes, "station data"},
		{"missing digits", edit(stations, "008013", "8013"), edit(state, "008013", "8013"), codes, "invalid or duplicate county"},
		{"bad frequency", edit(stations, "162.475", "162.490"), edit(state, "162.475", "162.490"), codes, "invalid or duplicate transmitter"},
		{"unknown blank callsign", edit(stations, "---No  NWR Coverage---", "Unknown"), edit(state, "---No  NWR Coverage---", "Unknown"), codes, "unexpected blank callsign"},
		{"state listing mismatch", stations, edit(state, "162.475", "162.425"), codes, "state listings disagree"},
		{"county and SAME state mismatch", stations, state, edit(codes, "Boulder, CO", "Boulder, WY"), "state mismatch"},
		{"malformed text list", stations, state, []byte("008013,Boulder\n"), "wrong number of fields"},
		{"partial national download", stations, state, codes, "incomplete US directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := filepath.Join(t.TempDir(), "directory.json")
			if err := os.WriteFile(out, Snapshot, 0644); err != nil {
				t.Fatal(err)
			}
			date := time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC)
			err := refreshSnapshot(out, tc.stations, tc.state, tc.same, date, date)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("got %v, want %q", err, tc.want)
			}
			saved, err := os.ReadFile(out)
			if err != nil || !bytes.Equal(saved, Snapshot) {
				t.Fatal("last good snapshot changed")
			}
		})
	}
}

func TestBundledBoulder(t *testing.T) {
	var d directory
	if err := json.Unmarshal(Snapshot, &d); err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(d.Areas, func(a area) bool { return a.Code == "008013" })
	if i < 0 {
		t.Fatal("Boulder SAME code missing")
	}
	boulder := d.Areas[i]
	var whole, partial []string
	for _, l := range boulder.Listings {
		if l.Partial == "" {
			whole = append(whole, l.Callsign+" "+d.Stations[l.Callsign].Frequency)
		} else {
			partial = append(partial, l.Partial)
		}
	}
	if boulder.State != "CO" || boulder.Name != "Boulder" || boulder.NoCoverage ||
		!slices.Equal(whole, []string{"WNG550 162.450", "WXJ45 162.500", "WXM51 162.475"}) ||
		!slices.Equal(partial, []string{"108013", "308013", "708013", "908013"}) {
		t.Fatalf("unexpected Boulder snapshot: %+v, %v, %v", boulder, whole, partial)
	}
}
