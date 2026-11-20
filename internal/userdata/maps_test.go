package userdata

import (
	"bytes"
	"testing"
)

func TestMapItemsAndGPX(t *testing.T) {
	d := t.TempDir()
	s := Open(d)
	f, err := s.SaveMapFolder(MapFolder{Name: "Trip"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.SaveMapItem(MapItem{Kind: "marker", Title: "Camp <1>", Folder: f.ID, Points: [][2]float64{{40.3, -105.6}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMapItem(MapItem{Kind: "path", Points: [][2]float64{{40.3, -105.6}, {40.31, -105.61}}, Meters: 1400}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMapItem(MapItem{Kind: "path", Points: [][2]float64{{91, 0}, {0, 0}}}); err == nil {
		t.Fatal("a position off the map was saved")
	}
	items, folders := Open(d).MapItems()
	if len(items) != 2 || len(folders) != 1 || items[0].Folder != f.ID || items[1].Title != "Path" {
		t.Fatalf("not saved: %+v %+v", items, folders)
	}
	hidden := true
	if err := s.SetMapItems([]string{m.ID}, nil, &hidden); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveMapFolder(f.ID, false); err != nil {
		t.Fatal(err)
	}
	items, _ = Open(d).MapItems()
	if !items[0].Hidden || items[0].Folder != "" {
		t.Fatalf("folder removal: %+v", items[0])
	}
	var b bytes.Buffer
	if err := WriteGPX(&b, items); err != nil {
		t.Fatal(err)
	}
	back, err := ReadGPX(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 2 || back[0].Title != "Camp <1>" || back[1].Kind != "path" || back[1].Meters < 1300 || back[1].Meters > 1500 {
		t.Fatalf("round trip: %+v", back)
	}
	if _, err := ReadGPX(bytes.NewReader([]byte("<html>"))); err == nil {
		t.Fatal("a non-GPX file was read")
	}
}
