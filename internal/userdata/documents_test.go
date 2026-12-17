package userdata

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func writeExternal(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestDocumentsUpgrade(t *testing.T) {
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "maps"), 0700); err != nil {
		t.Fatal(err)
	}
	originals := map[string]string{
		"folders.json":       `[{"id":"f1","name":"Trip"}]`,
		"sheet-folders.json": `[{"id":"sf2","name":"Water","parent":"sf1"},{"id":"sf1","name":"Trip"}]`,
		"maps/folders.json":  `[{"id":"mf1","name":"Trail"}]`,
		"sheets.json":        `[{"id":"a","title":"Water","text":"2 L","folder":"sf2","chat":"chat1"},{"id":"b","title":"Water","text":"3 L","folder":"sf2"}]`,
		"bookmarks.json":     `[{"id":"mark","link":"/files/docs/book.pdf","page":7,"title":"A/B","folder":"f1"}]`,
		"maps/m1.json":       `{"id":"m1","name":"Camp","folder":"mf1","features":[]}`,
		"maps/views.json":    `{"active":"v","views":[{"id":"v","name":"Main","show":[{"map":"m1","mode":"on"}]}]}`,
	}
	for path, data := range originals {
		writeExternal(t, filepath.Join(dir, path), data)
	}
	s := Open(dir)
	got, err := s.Documents()
	if err != nil || len(got) != 9 {
		t.Fatal(got, err)
	}
	for id, want := range map[string]string{"a": "Trip 2/Water/Water.calc.txt", "b": "Trip 2/Water/Water 2.calc.txt", "mark": "Trip/A-B.bookmark.json", "m1": "Trail/Camp.ark.geojson"} {
		path, _, err := s.DocumentFile(id, false)
		if err != nil || path != filepath.Join(s.DocumentsDir(), want) {
			t.Fatal(id, path, err)
		}
	}
	if marks := s.Bookmarks(); len(marks) != 1 || marks[0].Page != 7 || marks[0].Folder != "f1" {
		t.Fatal(marks)
	}
	if m, err := s.Map("m1"); err != nil || m.Folder != "mf1" || len(m.Features) != 0 {
		t.Fatal(m, err)
	}
	if _, ok := s.ShownMaps()["m1"]; !ok {
		t.Fatal("lost map view")
	}
	if err := s.RemoveSheet("b"); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if sheets := s.Sheets(); len(sheets) != 1 || sheets[0].ID != "a" || sheets[0].Chat != "chat1" {
		t.Fatal(sheets)
	}
	for path, data := range originals {
		if got, err := os.ReadFile(filepath.Join(dir, path)); err != nil || string(got) != data {
			t.Fatalf("changed legacy file %s", path)
		}
	}
}

func TestUnreadableCollectionCanRecover(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	path := filepath.Join(dir, "sheets.json")
	writeExternal(t, path, "[")
	if _, err := s.Documents(); err == nil {
		t.Fatal("skipped unreadable sheets")
	}
	writeExternal(t, path+".bak", `[{"id":"s","title":"Water","text":"2 L"}]`)
	if sheets := s.Sheets(); len(sheets) != 1 || sheets[0].Text != "2 L" {
		t.Fatal(sheets)
	}
}

func TestDocumentEditsCopiesAndStars(t *testing.T) {
	s := Open(t.TempDir())
	sh, err := s.SaveSheet(Sheet{Title: "Water", Text: "2 L", Chat: "private"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeDocument(sh.ID, "star", "", ""); err != nil {
		t.Fatal(err)
	}
	path, _, err := s.DocumentFile(sh.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	renamed := filepath.Join(s.DocumentsDir(), "Drinking water.calc.txt")
	if err := os.Rename(path, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSheet(sh); err == nil {
		t.Fatal("undid Finder rename")
	}
	sh = s.Sheets()[0]
	if sh.Title != "Drinking water" || sh.Chat != "private" {
		t.Fatal(sh)
	}
	writeExternal(t, path, "4 L")
	if err := os.Rename(path, renamed); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSheet(sh); err == nil {
		t.Fatal("overwrote external edit")
	}
	cp, err := s.CopySheet(sh.ID)
	if err != nil || cp.Text != "4 L" || cp.Chat != "" || cp.ID == sh.ID {
		t.Fatal(cp, err)
	}
	list, err := s.Documents()
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	for _, f := range list {
		if f.Starred != (f.ID == sh.ID) {
			t.Fatal(f)
		}
	}
}

func TestSharedDocumentsFolder(t *testing.T) {
	s := Open(t.TempDir())
	f, err := s.SaveMapFolder(Folder{Name: "Trip"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveBookmark(Bookmark{Link: "/files/book.pdf", Title: "Book", Folder: f.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveSheet(Sheet{Title: "Plan", Folder: f.ID}); err != nil {
		t.Fatal(err)
	}
	for _, parent := range []string{"", f.ID} {
		if _, err := s.NewDocument(parent, "notes.md", []byte(parent)); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.RemoveFolder(f.ID); err == nil {
		t.Fatal("promoted over existing file")
	}
	if s.Sheets()[0].Folder != f.ID || s.Bookmarks()[0].Folder != f.ID {
		t.Fatal("partial move")
	}
	if err := os.Rename(filepath.Join(s.DocumentsDir(), "notes.md"), filepath.Join(s.DocumentsDir(), "other.md")); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveSheetFolder(f.ID); err != nil {
		t.Fatal(err)
	}
	if s.Sheets()[0].Folder != "" || s.Bookmarks()[0].Folder != "" {
		t.Fatal("contents did not move up")
	}
	if b, err := os.ReadFile(filepath.Join(s.DocumentsDir(), "notes.md")); err != nil || string(b) != f.ID {
		t.Fatal(string(b), err)
	}
}

func TestDocumentNamesAndLinks(t *testing.T) {
	s := Open(t.TempDir())
	for _, name := range []string{"../outside", "/tmp/file", "folder/child", ".hidden", "."} {
		if _, err := s.NewDocument("", name, nil); err == nil {
			t.Fatal(name)
		}
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(s.DocumentsDir(), "elsewhere")); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Documents(); err != nil || len(got) != 0 {
		t.Fatal(got, err)
	}
	if _, err := s.NewDocument("elsewhere", "x", nil); err == nil {
		t.Fatal("accepted path as folder id")
	}
}

func TestEditableMapDocument(t *testing.T) {
	s := Open(t.TempDir())
	f, err := s.SaveFolder(Folder{Name: "Trip"})
	if err != nil {
		t.Fatal(err)
	}
	track := Feature{Kind: "track", Title: "Loop", Points: [][2]float64{{40.123456789, -105}, {41, -104}}, Waypoints: [][2]float64{{40.123456789, -105}, {41, -104}}, Hidden: true, Mode: "walk", Width: 3, Dash: "dot"}
	m, err := s.SaveMap(Map{MapInfo: MapInfo{Name: "Camp", Note: "Routes"}, Features: []Feature{track}})
	if err != nil {
		t.Fatal(err)
	}
	path, b, err := s.DocumentFile(m.ID, true)
	if err != nil || !json.Valid(b) || !bytes.Contains(b, []byte(`"coordinates":[[-105,40.123456789],[-104,41]]`)) {
		t.Fatal(string(b), err)
	}
	got, err := s.Map(m.ID)
	if err != nil || got.Note != m.Note || !got.Created.Equal(m.Created) || len(got.Features) != 1 {
		t.Fatal(got, err)
	}
	x := got.Features[0]
	if x.ID != m.Features[0].ID || !x.At.Equal(m.Features[0].At) || !x.Hidden || x.Mode != "walk" || x.Width != 3 || x.Dash != "dot" || !slices.Equal(x.Waypoints, track.Waypoints) {
		t.Fatal(x)
	}
	edit := bytes.Replace(b, []byte(`"Loop"`), []byte(`"From another app", "rating": 5`), 1)
	writeExternal(t, path, string(edit))
	if _, err := s.SaveMap(m); err == nil {
		t.Fatal("overwrote changed GeoJSON")
	}
	if err := s.MoveMaps([]string{m.ID}, f.ID); err != nil {
		t.Fatal(err)
	}
	if _, data, err := s.DocumentFile(m.ID, true); err != nil || !bytes.Equal(data, edit) {
		t.Fatal("move rewrote map", err)
	}
	got, err = s.Map(m.ID)
	if err != nil || got.Features[0].Title != "From another app" || got.Folder != f.ID {
		t.Fatal(got, err)
	}

	if exported, err := s.MapFeatures(nil, f.ID); err != nil || len(exported) != 1 || exported[0].Title != "From another app" {
		t.Fatal(exported, err)
	}
	got.Note = "Revised in Ark"
	if _, err := s.SaveMap(*got); err != nil {
		t.Fatal(err)
	}
	if _, data, err := s.DocumentFile(m.ID, true); err != nil || !bytes.Contains(data, []byte(`"rating":5`)) {
		t.Fatal("lost external attribute", err)
	}
}

func TestFinderProjectNeedsNoIndex(t *testing.T) {
	s := Open(t.TempDir())
	folder := filepath.Join(s.DocumentsDir(), "Outside", "Route")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"Stops.GeoJSON":         `{"type":"Feature","geometry":{"type":"Point","coordinates":[-105,40,1300]},"properties":{"title":"Lookout","rating":5}}`,
		"Trail.GPX":             `<gpx><rte><name>Walk</name><rtept lat="40" lon="-105"/><rtept lat="41" lon="-105"/></rte></gpx>`,
		"Water.CALC copy 2.TXT": "\ufeff2 * 4 L",
		"Gear.bookmark 2.json":  `{"link":"/files/book.pdf","page":2}`,
		"Plan.txt":              "food = 4 kg",
		"bad.gpx":               "incomplete",
		"bad.calc.txt":          "\x00\xff",
		"notes.csv":             "A,B",
	}
	for name, data := range files {
		writeExternal(t, filepath.Join(folder, name), data)
	}
	docs, err := s.Documents()
	if err != nil || len(docs) != len(files)+2 {
		t.Fatal(docs, err)
	}
	var route, plan string
	for _, f := range docs {
		switch filepath.Base(f.Path) {
		case "Route":
			route = f.ID
		case "Plan.txt":
			plan = f.ID
		}
	}
	if route == "" || plan == "" {
		t.Fatal(docs)
	}
	sheets := s.Sheets()
	if len(sheets) != 1 || sheets[0].Title != "Water copy 2" || sheets[0].Text != "2 * 4 L" || sheets[0].Folder != route {
		t.Fatal(sheets)
	}
	sh, err := s.CalculationFromText(plan)
	if err != nil || sh.Title != "Plan" || sh.Folder != route || sh.Text != files["Plan.txt"] {
		t.Fatal(sh, err)
	}
	marks := s.Bookmarks()
	if len(marks) != 1 || marks[0].Title != "Gear 2" || marks[0].Folder != route || marks[0].At.IsZero() {
		t.Fatal(marks)
	}
	maps, _, views, err := s.MapFiles()
	if err != nil || len(maps) != 2 || maps[0].Source != "geojson" || maps[1].Source != "gpx" || views.Views[0].Show == nil || len(views.Views[0].Show) != 0 {
		t.Fatal(maps, views, err)
	}
	for _, info := range maps {
		m, err := s.Map(info.ID)
		if err != nil || m.Folder != route || len(m.Features) != 1 || m.Features[0].Points[0] != [2]float64{40, -105} {
			t.Fatal(m, err)
		}
		if _, err := s.SaveMap(*m); err == nil {
			t.Fatal("overwrote a source file")
		}
		again, err := s.Map(info.ID)
		if err != nil || again.Features[0].ID != m.Features[0].ID {
			t.Fatal("unstable feature", err)
		}
		copy, err := s.CopyMap(info.ID, "", nil)
		if err != nil || copy.Source != "" || copy.Folder != route || copy.ID == info.ID {
			t.Fatal(copy, err)
		}
		got, err := s.Map(copy.ID)
		if err != nil || len(got.Features) != 1 {
			t.Fatal(got, err)
		}
		if info.Source == "geojson" && got.Features[0].Properties["rating"] != float64(5) {
			t.Fatal(got.Features)
		}
	}
	if exported, err := s.MapFeatures([]string{maps[1].ID}, ""); err != nil || len(exported) != 1 || exported[0].Title != "Walk" {
		t.Fatal(exported, err)
	}
	for name, want := range files {
		if got, err := os.ReadFile(filepath.Join(folder, name)); err != nil || string(got) != want {
			t.Fatalf("changed %s", name)
		}
	}
}

func TestFinderDuplicatesAreIndependent(t *testing.T) {
	s := Open(t.TempDir())
	sh, err := s.SaveSheet(Sheet{Title: "Bags", Text: "5 kg", Chat: "original"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeDocument(sh.ID, "star", "", ""); err != nil {
		t.Fatal(err)
	}
	writeExternal(t, filepath.Join(s.DocumentsDir(), "Bags.calc copy.txt"), sh.Text)
	writeExternal(t, filepath.Join(s.DocumentsDir(), "Camp.ark copy.geojson"), `{"type":"FeatureCollection","features":[]}`)
	if got := s.Sheets(); len(got) != 2 {
		t.Fatal(got)
	} else {
		for _, sheet := range got {
			if sheet.ID != sh.ID && (sheet.Chat != "" || sheet.Title != "Bags copy") {
				t.Fatal(sheet)
			}
		}
	}
	if maps, _, _ := s.Maps(); len(maps) != 1 || maps[0].Source != "" || maps[0].Name != "Camp copy" {
		t.Fatal(maps)
	}
	list, err := s.Documents()
	if err != nil {
		t.Fatal(err)
	}
	for _, doc := range list {
		if doc.Starred != (doc.ID == sh.ID) {
			t.Fatal(doc)
		}
	}
}
