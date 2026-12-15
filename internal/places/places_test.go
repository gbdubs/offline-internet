package places

import (
	"path/filepath"
	"testing"
)

func TestWriteReadAndDedupe(t *testing.T) {
	pts := dedupe([]Point{
		{Name: "Mount Elbert", Lat: 39.1178, Lon: -106.4454, Type: "Peak"},
		{Name: "Mount  Elbert", Lat: 39.1179, Lon: -106.4455, Type: "Peak"}, // the same place twice
		{Name: "Mount Elbert", Lat: 47.0, Lon: -120.0, Type: "Peak"},        // same name, elsewhere
		{Name: "Hidden\tSpring", Lat: 40.1, Lon: -105.2, Type: "Spring"},
		{Name: "", Lat: 40.1, Lon: -105.2, Type: "Spring"},
		{Name: "Nowhere", Lat: 0, Lon: 0, Type: "Peak"},
	}, 0.005)
	if len(pts) != 3 {
		t.Fatalf("dedupe kept %d: %+v", len(pts), pts)
	}
	p := filepath.Join(t.TempDir(), "x"+Ext)
	if err := Write(p, "Test set", pts); err != nil {
		t.Fatal(err)
	}
	var got []Point
	title, err := Read(p, func(x Point) { got = append(got, x) })
	if err != nil || title != "Test set" || len(got) != 3 {
		t.Fatalf("%q %v %+v", title, err, got)
	}
	if got[0].Name != "Hidden Spring" || got[1].Name != "Mount Elbert" {
		t.Fatalf("names are cleaned and sorted: %+v", got)
	}
	if titleCase("BEAR CREEK TRAIL OF THE WEST") != "Bear Creek Trail of the West" || titleCase("Bear Creek") != "Bear Creek" {
		t.Fatal("title case")
	}
}
