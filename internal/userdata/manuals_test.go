package userdata

import (
	"os"
	"path/filepath"
	"testing"
)

func TestManualsValidationAndRecovery(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	m := Manuals{Records: []Record{}, Folders: []Folder{{ID: "a", Name: "A", Parent: "b"}, {ID: "b", Name: "B", Parent: "a"}}}
	if _, err := s.SaveManuals(m); err == nil {
		t.Fatal("accepted circular move")
	}
	m.Folders[0].Parent = ""
	m.Records = []Record{{Kind: "manual", Name: "Repair", ID: "rec", Folder: "b", Blocks: []Block{{Kind: "attachment", Asset: "../history.json"}}}}
	if _, err := s.SaveManuals(m); err == nil {
		t.Fatal("accepted non-asset")
	}
	m.Records[0].Blocks = []Block{{Kind: "grid", Cells: [][]string{{"1", "=A1+1"}, {"2"}}}}
	if _, err := s.SaveManuals(m); err == nil {
		t.Fatal("accepted ragged table")
	}
	m.Records[0].Blocks = []Block{{Kind: "excerpt", Text: "<b>inert</b>", License: "CC BY", Link: "/files/docs/test.pdf"}}
	var err error
	m.Version, err = s.SaveManuals(m)
	if err != nil {
		t.Fatal(err)
	}
	m.Records[0].Name = "Renamed"
	if _, err = s.SaveManuals(m); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(dir, "manuals.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := Open(dir).Manuals()
	if err != nil || len(got.Records) != 1 || got.Records[0].Name != "Repair" || got.Records[0].Blocks[0].License != "CC BY" {
		t.Fatal(got, err)
	}
}
