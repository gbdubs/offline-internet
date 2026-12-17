package server

import (
	"os"
	"testing"
)

func TestCheckSheetUsesThePageEngine(t *testing.T) {
	if _, err := os.Stat("/usr/bin/osascript"); err != nil {
		t.Skip("needs macOS")
	}
	lines, err := checkSheet(t.Context(), "# Water\nstock = 36 L\nuse = 13 L/day\nSupply lasts: stock / use\nunit cup_rice = 185 g\nstok / use")
	if err != nil {
		t.Fatal(err)
	}
	want := []struct{ kind, result, err string }{
		{"comment", "", ""}, {"assign", "36 L", ""}, {"assign", "13 L/day", ""}, {"value", "2.76923 days", ""},
		{"unit", "1 cup_rice = 185 g", ""}, {"error", "", "Unknown name “stok”. Define it first, like stok = 5 kg."},
	}
	if len(lines) != len(want) {
		t.Fatalf("%+v", lines)
	}
	for i, w := range want {
		l := lines[i]
		if l.Line != i+1 || l.Kind != w.kind || l.Result != w.result || l.Error != w.err {
			t.Errorf("line %d: %+v, want %+v", i+1, l, w)
		}
	}
}
