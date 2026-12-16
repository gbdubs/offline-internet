package server

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestPartsBuiltinsOnEmptyDrive(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Lib: lib}
	want := map[string]string{
		"#/parts?family=needle":     "roller",
		"#/parts?family=pvc-mpt":    "NPT",
		"#/parts?id=hk1012":         "HK 1012",
		"#/parts?id=pvc-mpt-1":      "436-010",
		"#/parts":                   "measurement sheet",
		"#/parts?id=m6x1":           "M6x1",
		"#/parts?id=inch-1-4-20":    "20 TPI",
		"#/parts?id=tire-37-622":    "ETRTO",
		"#/parts?id=nitrile":        "Buna-N",
		"#/parts?id=plywood":        "veneer",
		"#/parts?id=silicone,latex": "",
		"#/parts?id=cts-1-2":        "FlowGuard",
		"#/parts?id=dc-55-25":       "PP3-002B",
	}
	for _, entry := range s.indexBuiltins() {
		alias, ok := want[entry.Stored.Link]
		if !ok {
			continue
		}
		if entry.Kind != findex.KindPage || entry.Stored.Title == "" || !strings.Contains(entry.Extra, alias) {
			t.Errorf("expected a named page with %q in %+v", alias, entry)
		}
		if entry.Stored.Link == "#/parts?id=silicone,latex" && (entry.Extra != "" || !strings.Contains(entry.Stored.Snippet, "bath-rated")) {
			t.Errorf("expected job advice without generic keywords: %+v", entry)
		}
		delete(want, entry.Stored.Link)
	}
	if len(want) != 0 {
		t.Errorf("missing search entries: %v", want)
	}
}

func TestPartsSearchOnEmptyDrive(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Lib: lib}
	m := findex.NewManager(lib.Path("index"), findex.Hooks{Archives: s.indexArchives, Builtins: s.indexBuiltins})
	m.Start()
	defer m.Close()
	for deadline := time.Now().Add(5 * time.Second); len(m.MatchSources([]string{"ark"})) == 0; {
		if time.Now().After(deadline) {
			t.Fatal("built-ins not indexed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	search := func(q string) []string {
		r := m.Search(t.Context(), findex.ParseQuery(q), findex.Options{Limit: 30})
		if strings.Contains(q, "1/16") && (r.Total != 25 || r.Partial || len(r.Corrections) != 0) {
			t.Errorf("%q: total %d, partial %v, corrections %v", q, r.Total, r.Partial, r.Corrections)
		}
		var ids []string
		for _, hit := range r.Results {
			if id, ok := strings.CutPrefix(hit.Link, "#/parts?id="); ok {
				ids = append(ids, id)
			}
		}
		return ids
	}
	for _, q := range []string{"1/16 oring", "1/16 O-ring", "oring 1/16 match:exact"} {
		got := search(q)
		want := make(map[string]bool)
		for n := 6; n <= 30; n++ {
			want[fmt.Sprintf("ring-%03d", n)] = true
		}
		for _, id := range got {
			delete(want, id)
		}
		if len(got) != 25 || len(want) != 0 {
			t.Errorf("%q: expected only rings 006 through 030, got %v", q, got)
		}
	}
	for q, want := range map[string]string{
		"AS568-116":               "ring-116",
		"M10x1":                   "m10x1",
		"M10x1.0":                 "m10x1",
		"M10 × 1.250":             "m10x1-25",
		"M10x1.2":                 "",
		"1/2 PVC bell socket":     "pvc-1-2",
		"1 1/2 PVC bell socket":   "pvc-1-1-2",
		"repair photograph":       "",
		"frame family photograph": "frame-clear,frame-uv",
	} {
		if got := strings.Join(search(q), " "); got != want {
			t.Errorf("%q: got %q, want %q", q, got, want)
		}
	}
}
