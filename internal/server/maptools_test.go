package server

import (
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
	save := func(it userdata.MapItem) {
		if _, err := s.Saved.SaveMapItem(it); err != nil {
			t.Fatal(err)
		}
	}
	save(userdata.MapItem{Kind: "closed", Title: "Bridge out", Points: [][2]float64{{34.1, -118.2}}, Meters: 40})
	save(userdata.MapItem{Kind: "closed", Points: [][2]float64{{34.3, -118.1}}, Meters: 2000, Hidden: true})
	save(userdata.MapItem{Kind: "marker", Points: [][2]float64{{34.2, -118.2}}})
	got := s.mapClosures()
	if len(got) != 1 || got[0].Lat != 34.1 || got[0].Meters != 40 {
		t.Fatalf("only closures shown on the map are avoided: %+v", got)
	}
}
