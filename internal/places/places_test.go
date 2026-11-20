package places

import (
	"path/filepath"
	"testing"
)

func TestWriteReadAndDedupe(t *testing.T) {
	pts := dedupe([]Point{
		{"Mount Elbert", 39.1178, -106.4454, "Peak"},
		{"Mount  Elbert", 39.1179, -106.4455, "Peak"}, // the same place twice
		{"Mount Elbert", 47.0, -120.0, "Peak"},        // same name, elsewhere
		{"Hidden\tSpring", 40.1, -105.2, "Spring"},
		{"", 40.1, -105.2, "Spring"},
		{"Nowhere", 0, 0, "Peak"},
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
