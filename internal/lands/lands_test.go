package lands

import (
	"math"
	"path/filepath"
	"testing"
)

func square(w, s, e, n float64, clockwise bool) Ring {
	r := Ring{{w, s}, {w, n}, {e, n}, {e, s}, {w, s}}
	if !clockwise {
		r = Ring{{w, s}, {e, s}, {e, n}, {w, n}, {w, s}}
	}
	return r
}

func TestWriteOpenAndFind(t *testing.T) {
	forest := Area{Name: "Arapaho National Forest", Kind: "National Forest", Manager: "U.S. Forest Service", Access: AccessOpen, Acres: 700000,
		Label: [2]float64{-105.7, 40.0}}
	// A forest with a private inholding cut out of it.
	rings := []Ring{square(-106, 39.5, -105.4, 40.5, true), square(-105.9, 39.6, -105.8, 39.7, false)}
	for lv := range forest.Rings {
		forest.Rings[lv] = rings
	}
	wild := Area{Name: "Indian Peaks Wilderness", Kind: "Wilderness", Manager: "U.S. Forest Service", Access: AccessOpen, Acres: 77000,
		Label: [2]float64{-105.65, 40.1}}
	for lv := range wild.Rings {
		wild.Rings[lv] = []Ring{square(-105.75, 40.0, -105.55, 40.2, true)}
	}
	far := Area{Name: "Far Park", Kind: "State Park", Access: AccessRestricted, Acres: 100, Label: [2]float64{-80, 30}}
	far.Rings[Detail] = []Ring{square(-80.01, 29.99, -79.99, 30.01, true)}
	p := filepath.Join(t.TempDir(), "x"+Ext)
	if err := Write(p, "Public lands", []Area{forest, wild, far}); err != nil {
		t.Fatal(err)
	}
	s, err := Open(p)
	if err != nil || s.Len() != 3 || s.Title != "Public lands" {
		t.Fatalf("%v %d", err, s.Len())
	}
	names := func(list []Info) (out []string) {
		for _, a := range list {
			out = append(out, a.Name)
		}
		return
	}
	if got := names(s.At(-105.65, 40.1)); len(got) != 2 || got[0] != "Indian Peaks Wilderness" || got[1] != "Arapaho National Forest" {
		t.Fatalf("in the wilderness, inside the forest: %v", got)
	}
	if got := s.At(-105.85, 39.65); len(got) != 0 {
		t.Fatalf("the inholding isn't public land: %v", names(got))
	}
	if got := names(s.At(-105.5, 39.6)); len(got) != 1 || got[0] != "Arapaho National Forest" {
		t.Fatalf("in the forest: %v", got)
	}
	if got := s.At(-104, 39.6); len(got) != 0 {
		t.Fatal("outside everything")
	}
	if got := names(s.In([4]float64{-106.5, 39, -105, 41})); len(got) != 2 || got[0] != "Arapaho National Forest" {
		t.Fatalf("in view, largest first: %v", got)
	}
	a := s.At(-79.995, 30.0)
	if len(a) != 1 || a[0].Access != AccessText(AccessRestricted) || a[0].Open {
		t.Fatalf("access: %+v", a)
	}
	out := s.Outline(0, Detail, nil)
	if len(out) != 2 || math.Abs(out[0][2][0]+105.4) > 1e-4 || math.Abs(out[0][2][1]-40.5) > 1e-4 {
		t.Fatalf("outline: %v", out)
	}
	if p := Polygons(out); len(p) != 1 || len(p[0]) != 2 {
		t.Fatalf("one forest with one hole: %d polygons", len(p))
	}
	if p := Polygons(append(out, square(-104, 39, -103.9, 39.1, true))); len(p) != 2 || len(p[1]) != 1 {
		t.Fatalf("a second piece is its own polygon: %v", p)
	}
	if s.Outline(2, Overview, nil) != nil {
		t.Fatal("a small park has no overview outline")
	}
	if got := s.Outline(0, Detail, &[4]float64{-105.85, 39.65, -105.84, 39.66}); len(got) != 2 {
		t.Fatalf("both rings reach that box: %d", len(got))
	}
}

func TestSimplifyAndLabel(t *testing.T) {
	// A square with many points along each side keeps just its corners.
	var r Ring
	for i := 0; i <= 10; i++ {
		r = append(r, [2]float64{float64(i) / 10, 0})
	}
	for i := 1; i <= 10; i++ {
		r = append(r, [2]float64{1, float64(i) / 10})
	}
	for i := 9; i >= 0; i-- {
		r = append(r, [2]float64{float64(i) / 10, 1})
	}
	for i := 9; i >= 0; i-- {
		r = append(r, [2]float64{0, float64(i) / 10})
	}
	if s := simplify(r, 0.01); len(s) != 5 {
		t.Fatalf("kept %d points: %v", len(s), s)
	}
	// An L shape: the label lands inside it, not in the notch.
	l := Ring{{0, 0}, {0, 3}, {1, 3}, {1, 1}, {3, 1}, {3, 0}, {0, 0}}
	p := labelPoint(l)
	if !inside([]Ring{l}, p[0], p[1]) {
		t.Fatalf("label %v is outside", p)
	}
	if a := areaKM2(square(0, 0, 0.01, 0.01, true)); math.Abs(a-1.239) > 0.01 {
		t.Fatalf("area %v", a)
	}
}
