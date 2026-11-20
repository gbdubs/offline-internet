package userdata

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func feature(kind string, pts ...[2]float64) Feature { return Feature{Kind: kind, Points: pts} }

func TestMapFiles(t *testing.T) {
	d := t.TempDir()
	s := Open(d)
	trips, err := s.SaveMapFolder(Folder{Name: "Trips"})
	if err != nil {
		t.Fatal(err)
	}
	m, err := s.SaveMap(Map{MapInfo: MapInfo{Name: " Lake loop ", Folder: trips.ID}, Features: []Feature{
		{Kind: "point", Title: "Camp <1>", Icon: "tent", Points: [][2]float64{{40.3, -105.6}}},
		{Kind: "point", Icon: "no-such-icon", Points: [][2]float64{{40.31, -105.6}}},
		{Kind: "line", Width: 99, Dash: "zigzag", Points: [][2]float64{{40.3, -105.6}, {40.31, -105.61}}},
		{Kind: "area", Fill: 140, Points: [][2]float64{{40.3, -105.6}, {40.31, -105.6}, {40.31, -105.61}}},
		{Kind: "closed", Points: [][2]float64{{40.2, -105.5}}, Meters: 3},
	}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Name != "Lake loop" || m.Folder != trips.ID || m.Count["point"] != 2 || m.Bounds[0] != 40.2 || m.Bounds[3] != -105.5 {
		t.Fatalf("summary: %+v", m.MapInfo)
	}
	f := m.Features
	if f[0].ID == "" || f[0].ID == f[1].ID || f[1].Icon != "pin" || f[2].Width != 16 || f[2].Dash != "" || f[3].Fill != 100 {
		t.Fatalf("features cleaned: %+v", f)
	}
	if f[4].Title != "Closed road" || f[4].Meters != minClosedM {
		t.Fatalf("a closure reaches at least across a road: %+v", f[4])
	}
	for _, bad := range []Feature{feature("area", [2]float64{1, 1}, [2]float64{2, 2}), feature("point"), feature("line", [2]float64{91, 0}, [2]float64{0, 0}), feature("circle", [2]float64{0, 0})} {
		if _, err := s.SaveMap(Map{MapInfo: MapInfo{ID: m.ID, Name: "x"}, Features: []Feature{bad}}); err == nil {
			t.Errorf("saved a bad feature: %+v", bad)
		}
	}

	// Read back from the files.
	r := Open(d)
	maps, folders, views := r.Maps()
	if len(maps) != 1 || len(folders) != 1 || maps[0].ID != m.ID {
		t.Fatalf("not saved: %+v %+v", maps, folders)
	}
	got, err := r.Map(m.ID)
	if err != nil || len(got.Features) != 5 || got.Features[0].Title != "Camp <1>" {
		t.Fatalf("read: %+v %v", got, err)
	}
	if len(views.Views) != 1 || len(views.Views[0].Show) != 1 || views.Views[0].Show[0].Map != m.ID {
		t.Fatalf("a new map shows in the active view: %+v", views)
	}

	// Copying keeps what is on it, under new names.
	c, err := r.CopyMap(m.ID, "", nil)
	if err != nil || c.Name != "Lake loop copy" || c.Folder != trips.ID || len(c.Features) != 5 || c.Features[0].ID == m.Features[0].ID {
		t.Fatalf("copy: %+v %v", c.MapInfo, err)
	}
	if err := r.MoveMaps([]string{c.ID}, ""); err != nil {
		t.Fatal(err)
	}
	if err := r.MoveMaps([]string{c.ID}, "missing"); err == nil {
		t.Fatal("moved into a folder that doesn't exist")
	}
	if err := r.RemoveMaps([]string{c.ID, "../../etc"}); err != nil {
		t.Fatal(err)
	}
	if maps, _, v := Open(d).Maps(); len(maps) != 1 || len(v.Views[0].Show) != 1 {
		t.Fatalf("removed maps leave every view: %+v %+v", maps, v)
	}
	if _, err := os.Stat(filepath.Join(d, "maps", c.ID+".json")); !os.IsNotExist(err) {
		t.Fatal("the removed map's file is still there")
	}
}

func TestMapFoldersAndViews(t *testing.T) {
	s := Open(t.TempDir())
	outer, _ := s.SaveMapFolder(Folder{Name: "Region"})
	inner, _ := s.SaveMapFolder(Folder{Name: "Water", Parent: outer.ID})
	a, _ := s.SaveMap(Map{MapInfo: MapInfo{Name: "Springs", Folder: inner.ID}, Features: []Feature{{Kind: "closed", Points: [][2]float64{{1, 1}}, Meters: 40}}})
	b, _ := s.SaveMap(Map{MapInfo: MapInfo{Name: "Roads", Folder: outer.ID}, Features: []Feature{{Kind: "closed", Points: [][2]float64{{2, 2}}, Meters: 40}}})
	loose, _ := s.SaveMap(Map{MapInfo: MapInfo{Name: "Loose"}})

	// A view showing the outer folder shows both maps; one listed by itself keeps its own settings.
	_, _, v := s.Maps()
	v.Views = append(v.Views, MapView{Name: "Hiking", Layers: json.RawMessage(`{"fade":60}`), Show: []ViewLayer{
		{Folder: outer.ID, Mode: "hi", Opacity: 3},
		{Map: b.ID, Mode: "on", OpenClosures: true},
		{Map: "missing", Mode: "on"},
		{Map: a.ID, Folder: outer.ID},
	}})
	v.Active = "not-yet-saved"
	saved, err := s.SaveMapViews(v)
	if err != nil {
		t.Fatal(err)
	}
	hiking := saved.Views[1]
	if hiking.ID == "" || len(hiking.Show) != 2 || hiking.Show[0].Opacity != 10 || string(hiking.Layers) != `{"fade":60}` {
		t.Fatalf("view cleaned: %+v", hiking)
	}
	if saved.Active != saved.Views[0].ID {
		t.Fatalf("an unknown active view falls back to the first: %q", saved.Active)
	}
	saved.Active = hiking.ID
	if _, err := s.SaveMapViews(saved); err != nil {
		t.Fatal(err)
	}
	shown := s.ShownMaps()
	if len(shown) != 2 || shown[a.ID].Mode != "hi" || shown[a.ID].Via != outer.ID || shown[b.ID].Mode != "on" || shown[b.ID].Via != "" {
		t.Fatalf("shown: %+v", shown)
	}
	if _, ok := shown[loose.ID]; ok {
		t.Fatal("a map the view doesn't list showed")
	}
	if c := s.Closures(); len(c) != 1 || c[0].Points[0][0] != 1 {
		t.Fatalf("routes go around closures on shown maps, unless the view opens them: %+v", c)
	}

	// Copying a folder copies what is inside it, and it shows where the original did.
	cp, err := s.CopyMapFolder(outer.ID)
	if err != nil || cp.Name != "Region copy" {
		t.Fatalf("copy folder: %+v %v", cp, err)
	}
	maps, folders, v := s.Maps()
	if len(maps) != 5 || len(folders) != 4 {
		t.Fatalf("folder copy holds copies: %d maps, %d folders", len(maps), len(folders))
	}
	if !strings.Contains(string(mustJSON(v)), cp.ID) {
		t.Fatal("the copied folder isn't in the view that showed the original")
	}

	// Deleting a folder moves its contents up, and views show them instead.
	if err := s.RemoveMapFolder(outer.ID); err != nil {
		t.Fatal(err)
	}
	shown = s.ShownMaps()
	if len(shown) != 4 || shown[a.ID].Via != inner.ID || shown[a.ID].Mode != "hi" || shown[b.ID].Via != "" {
		t.Fatalf("after deleting the folder: %+v", shown)
	}
	if m, _ := s.Map(b.ID); m.Folder != "" {
		t.Fatalf("its map moved up: %+v", m.MapInfo)
	}
	if _, err := s.SaveMapViews(MapViews{}); err == nil {
		t.Fatal("there must be a view")
	}
}

func mustJSON(v any) []byte { b, _ := json.Marshal(v); return b }

func TestMigrateMapItems(t *testing.T) {
	d := t.TempDir()
	old := `{"items":[
		{"id":"m1","kind":"marker","title":"Camp","color":"#1f6fd1","folder":"f1","points":[[40,-105]]},
		{"id":"m2","kind":"path","title":"Hike","folder":"f1","points":[[40,-105],[40.1,-105.1]],"waypoints":[[40,-105],[40.1,-105.1]],"mode":"trail","meters":1200},
		{"id":"m3","kind":"path","title":"Fence","points":[[40,-105],[40.1,-105.1]],"mode":"straight"},
		{"id":"m4","kind":"closed","title":"Bridge out","points":[[40.2,-105]],"meters":40,"hidden":true}],
		"folders":[{"id":"f1","name":"Trip"}]}`
	if err := os.WriteFile(filepath.Join(d, "maps.json"), []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Open(d)
	maps, _, v := s.Maps()
	if len(maps) != 2 || maps[0].Name != "My map" || maps[1].Name != "Trip" {
		t.Fatalf("each old folder becomes a map: %+v", maps)
	}
	trip, _ := s.Map(maps[1].ID)
	if trip.Features[0].Kind != "point" || trip.Features[0].Icon != "pin" || trip.Features[0].Color != "#1f6fd1" || trip.Features[1].Kind != "track" || trip.Features[1].Mode != "trail" {
		t.Fatalf("trip: %+v", trip.Features)
	}
	mine, _ := s.Map(maps[0].ID)
	if mine.Features[0].Kind != "line" || mine.Features[1].Kind != "closed" || !mine.Features[1].Hidden {
		t.Fatalf("loose items: %+v", mine.Features)
	}
	if len(v.Views[0].Show) != 2 {
		t.Fatalf("migrated maps show: %+v", v)
	}
	if _, err := os.Stat(filepath.Join(d, "maps.json")); !os.IsNotExist(err) {
		t.Fatal("the old file should be set aside")
	}
	if _, err := os.Stat(filepath.Join(d, "maps-before-files.json")); err != nil {
		t.Fatal("the old file should be kept")
	}
	if maps, _, _ := Open(d).Maps(); len(maps) != 2 {
		t.Fatalf("migration runs once: %d maps", len(maps))
	}
}

func TestGPXAndGeoJSON(t *testing.T) {
	features := []Feature{
		{Kind: "point", Title: "Camp <1>", Icon: "tent", Points: [][2]float64{{40.3, -105.6}}},
		{Kind: "closed", Title: "Bridge out", Meters: 40, Points: [][2]float64{{40.2, -105.5}}},
		{Kind: "track", Title: "Hike", Mode: "trail", Points: [][2]float64{{40.3, -105.6}, {40.31, -105.61}}},
		{Kind: "area", Title: "Burn", Fill: 40, Color: "#c92a2a", Points: [][2]float64{{40.3, -105.6}, {40.31, -105.6}, {40.31, -105.61}}},
	}
	var b bytes.Buffer
	if err := WriteGPX(&b, features); err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(b.Bytes(), []byte("<type>Closed</type>")) || !bytes.Contains(b.Bytes(), []byte("Closed within 40 m")) {
		t.Fatalf("closures export as waypoints that say what they are: %s", b.String())
	}
	back, err := ReadGPX(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 4 || back[0].Title != "Camp <1>" || back[0].Icon != "tent" || back[1].Kind != "closed" || back[1].Meters != 40 ||
		back[2].Kind != "track" || back[2].Meters < 1300 || back[2].Meters > 1500 || back[3].Kind != "area" || len(back[3].Points) != 3 {
		t.Fatalf("GPX round trip: %+v", back)
	}
	if _, err := ReadGPX(bytes.NewReader([]byte("<html>"))); err == nil {
		t.Fatal("a non-GPX file was read")
	}

	b.Reset()
	if err := WriteGeoJSON(&b, features); err != nil {
		t.Fatal(err)
	}
	back, err = ReadGeoJSON(&b)
	if err != nil {
		t.Fatal(err)
	}
	if len(back) != 4 || back[0].Icon != "tent" || back[1].Kind != "closed" || back[2].Kind != "track" || back[2].Mode != "trail" ||
		back[3].Kind != "area" || back[3].Fill != 40 || back[3].Color != "#c92a2a" || len(back[3].Points) != 3 || back[3].Points[0] != [2]float64{40.3, -105.6} {
		t.Fatalf("GeoJSON round trip: %+v", back)
	}
	bare, err := ReadGeoJSON(strings.NewReader(`{"type":"MultiLineString","coordinates":[[[-105,40],[-105.1,40.1]],[[-106,41]]]}`))
	if err != nil || len(bare) != 1 || bare[0].Kind != "line" || bare[0].Points[0] != [2]float64{40, -105} {
		t.Fatalf("a bare geometry: %+v %v", bare, err)
	}
}

func TestSplitAndCleanFeatures(t *testing.T) {
	long := make([][2]float64, 70_000)
	for i := range long {
		long[i] = [2]float64{40 + float64(i)*1e-6, -105}
	}
	tracks := []Feature{{Kind: "track", Points: long}, {Kind: "track", Points: long}, {Kind: "track", Points: long}}
	parts := splitMap(Map{MapInfo: MapInfo{Name: "Trip"}, Features: tracks})
	if len(parts) != 2 || parts[1].Name != "Trip 2" || len(parts[0].Features) != 2 {
		t.Fatalf("a map over its limit is split: %d parts", len(parts))
	}
	got := CleanFeatures([]Feature{
		{Kind: "point", Note: strings.Repeat("é", 3000), Points: [][2]float64{{1, 1}}},
		{Kind: "point", Points: [][2]float64{{95, 1}}},
	})
	if len(got) != 1 || len(got[0].Note) > 4000 || !utf8.ValidString(got[0].Note) {
		t.Fatalf("bad features are dropped and long notes shortened: %d", len(got))
	}
}
