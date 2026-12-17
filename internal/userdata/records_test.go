package userdata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProjectMigrationAndPortability(t *testing.T) {
	dir := t.TempDir()
	for _, sub := range []string{"assets", "conversations", "maps"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0700); err != nil {
			t.Fatal(err)
		}
	}
	asset := strings.Repeat("a", 64) + ".pdf"
	writeExternal(t, filepath.Join(dir, "assets", asset), "PDF bytes")
	writeExternal(t, filepath.Join(dir, "manuals.json"), "{")
	writeExternal(t, filepath.Join(dir, "manuals.json.bak"), `{"folders":[{"id":"f","name":"Shop"}],"print":{"paper":"A4"},"records":[
 {"kind":"manual","id":"book","folder":"f","name":"Repair","blocks":[{"kind":"excerpt","license":"CC BY","text":"a note"},{"kind":"pdf","page":1,"pages":2,"asset":"`+asset+`","title":"Pump.pdf"}]},
 {"kind":"note","id":"note","name":"Ideas","blocks":[{"kind":"text","text":"# First"}]},
 {"kind":"pdf","id":"original","name":"Original","blocks":[{"kind":"attachment","asset":"`+asset+`"}]}]}`)
	writeExternal(t, filepath.Join(dir, "conversations", "chat123.json"), `{"id":"chat123","title":"Tools","chat":[{"role":"user","text":"fix","files":[{"text":"contents"}]}]}`)
	writeExternal(t, filepath.Join(dir, "maps", "m1.json"), `{"id":"m1","name":"Camp","features":[]}`)
	writeExternal(t, filepath.Join(dir, "maps", "views.json"), `{"active":"view1","views":[{"id":"view1","name":"Trip","show":[{"map":"m1","mode":"hi"}]}]}`)
	s := Open(dir)
	r, err := s.Record("book")
	if err != nil || r.Blocks[1].Path != "Pump.pdf" || r.Print.Paper != "A4" {
		t.Fatal(r, err)
	}
	for path, want := range map[string]string{"Ideas.md": "# First", "Original.pdf": "PDF bytes", "Shop/Pump.pdf": "PDF bytes"} {
		if data, err := os.ReadFile(filepath.Join(s.DocumentsDir(), path)); err != nil || string(data) != want {
			t.Fatal(path, err)
		}
	}
	target := Open(t.TempDir())
	if err := os.CopyFS(target.DocumentsDir(), os.DirFS(s.DocumentsDir())); err != nil {
		t.Fatal(err)
	}
	files, err := target.Documents()
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]string{}
	for _, f := range files {
		ids[f.Path] = f.ID
	}
	r, err = target.Record(ids["Shop/Repair.document.json"])
	if err != nil || r.Blocks[1].Asset != ids["Shop/Pump.pdf"] || r.Blocks[0].License != "CC BY" {
		t.Fatal(r, err)
	}
	if target.ShownMaps()[ids["Camp.ark.geojson"]].Mode != "hi" {
		t.Fatal("lost map reference", ids)
	}
	_, _, views := target.Maps()
	writeExternal(t, filepath.Join(target.DocumentsDir(), "Trip.view.json"), `{"show":[]}`)
	if _, err := target.SaveMapViews(views); err == nil {
		t.Fatal("overwrote external view")
	}
	c, err := target.Conversation(ids["Tools.chat.json"])
	if err != nil || c.ID == "chat123" || !strings.Contains(string(c.Chat[0]), "contents") {
		t.Fatal(c, err)
	}
	c.Chat = append(c.Chat, json.RawMessage(`{"role":"assistant","text":"new answer"}`))
	if err := target.SaveConversation(*c); err != nil {
		t.Fatal(err)
	}
	if err := target.SaveConversation(*c); err == nil {
		t.Fatal("accepted stale conversation")
	}
	if got, _ := s.Conversation("chat123"); len(got.Chat) != 1 {
		t.Fatal("changed original")
	}
}

func TestWritingFilesKeepFormat(t *testing.T) {
	s := Open(t.TempDir())
	for _, ext := range []string{".md", ".markdown", ".TXT"} {
		const original = "\ufeff# Notes\r\n"
		f, err := s.NewDocument("", "Notes"+ext, []byte(original))
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.Record(f.ID)
		if err != nil || r.Name != f.Path || r.Blocks[0].Text != original {
			t.Fatal(r, err)
		}
		r.Name = "Edited"
		r.Blocks[0].Text += "Water\r\n"
		saved, err := s.SaveRecord(r)
		if err != nil || saved.Name != "Edited"+ext {
			t.Fatal(saved, err)
		}
		path := filepath.Join(s.DocumentsDir(), saved.Name)
		if b, err := os.ReadFile(path); err != nil || string(b) != r.Blocks[0].Text {
			t.Fatal(string(b), err)
		}
		writeExternal(t, path, "outside edit")
		if _, err = s.SaveRecord(saved); err == nil {
			t.Fatal("accepted stale edit")
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != "outside edit" {
			t.Fatal(string(b), err)
		}
	}
}

func TestDocumentValidationAndEdits(t *testing.T) {
	s := Open(t.TempDir())
	r := Record{Kind: "equipment", Name: "Repair", Blocks: []Block{{Kind: "attachment", Asset: "../history.json"}}}
	if _, err := s.SaveRecord(r); err == nil {
		t.Fatal("accepted non-asset")
	}
	r.Blocks = []Block{{Kind: "grid", Cells: [][]string{{"1", "=A1+1"}, {"2"}}}}
	if _, err := s.SaveRecord(r); err == nil {
		t.Fatal("accepted ragged table")
	}
	r.Blocks[0].Cells = r.Blocks[0].Cells[:1]
	r, err := s.SaveRecord(r)
	if err != nil {
		t.Fatal(err)
	}
	r.Name = "Renamed"
	if _, err = s.SaveRecord(r); err != nil {
		t.Fatal(err)
	}
	if _, err = s.SaveRecord(r); err == nil {
		t.Fatal("accepted stale edit")
	}
	if r, err = s.Record(r.ID); err != nil || r.Name != "Renamed" || r.Blocks[0].Cells[0][1] != "=A1+1" {
		t.Fatal(r, err)
	}
}

func TestPlanFiles(t *testing.T) {
	s := Open(t.TempDir())
	for _, ext := range []string{CoverageExt, PlantingExt} {
		p := Plan{Name: "Trip" + ext, Data: json.RawMessage(`{"budget":1}`)}
		saved, err := s.SavePlan(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.SavePlan(p); err == nil {
			t.Fatal("overwrote existing plan")
		}
		p.Import = true
		for range 2 {
			if _, err := s.SavePlan(p); err != nil {
				t.Fatal(err)
			}
		}
		saved.Data = json.RawMessage(`{"budget":2}`)
		if _, err := s.SavePlan(saved); err != nil {
			t.Fatal(err)
		}
		if _, err := s.SavePlan(saved); err == nil {
			t.Fatal("accepted stale plan")
		}
		if loaded, err := s.Plan(saved.ID); err != nil || !strings.Contains(string(loaded.Data), "2") {
			t.Fatal(loaded, err)
		}
	}
	if got, err := s.Documents(); err != nil || len(got) != 4 {
		t.Fatal(got, err)
	}
	folder, err := s.SaveFolder(Folder{Name: "Spring"})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.SavePlan(Plan{Name: "Seeds" + PlantingExt, Folder: folder.ID, Data: json.RawMessage(`{}`)})
	if err != nil || p.Path != "Spring/Seeds.planting.json" {
		t.Fatal(p, err)
	}
	if loaded, err := s.Plan(p.ID); err != nil || loaded.Path != p.Path {
		t.Fatal(loaded, err)
	}
}

func TestMoveViewAndCopyRecordIntoProject(t *testing.T) {
	s := Open(t.TempDir())
	folder, err := s.SaveFolder(Folder{Name: "Garden"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveMap(Map{MapInfo: MapInfo{Name: "Beds", Folder: folder.ID}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ChangeDocument("v-main", "move", folder.ID, ""); err != nil {
		t.Fatal(err)
	}
	asset, err := s.NewDocument(folder.ID, "Soil.txt", []byte("compost"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := s.SaveRecord(Record{Kind: "document", Name: "Survey", Blocks: []Block{{Kind: "attachment", Asset: asset.ID}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CopyDocument(doc.ID, folder.ID, "Report.document.json"); err != nil {
		t.Fatal(err)
	}
	fresh := Open(t.TempDir())
	if err = os.CopyFS(fresh.DocumentsDir(), os.DirFS(filepath.Join(s.DocumentsDir(), "Garden"))); err != nil {
		t.Fatal(err)
	}
	files, err := fresh.Documents()
	if err != nil || len(files) != 4 {
		t.Fatal(files, err)
	}
	ids := map[string]string{}
	for _, f := range files {
		ids[f.Path] = f.ID
	}
	got, err := fresh.Record(ids["Report.document.json"])
	if err != nil || got.Blocks[0].Asset != ids["Soil.txt"] {
		t.Fatal(got, err)
	}
	if _, ok := fresh.ShownMaps()[ids["Beds.ark.geojson"]]; !ok {
		t.Fatal("lost view")
	}
}
