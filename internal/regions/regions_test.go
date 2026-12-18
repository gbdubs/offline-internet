package regions

import "testing"

func TestSelection(t *testing.T) {
	f, err := New([]Zone{
		{Type: "polygon", Points: [][2]float64{{0, 10}, {0, 14}, {4, 10}}},
		{Type: "circle", Points: [][2]float64{{40, -105}}, KM: 10},
		{Type: "circle", Points: [][2]float64{{1, 11}}, KM: 20, Exclude: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []struct {
		lat, lon float64
		want     bool
	}{
		{1, 10.5, true}, {3, 13, false}, {1, 11, false}, {0, 12, true}, {40, -105.1, true}, {40, -104, false},
	} {
		if f.Contains(p.lat, p.lon) != p.want {
			t.Errorf("wrong membership for %+v", p)
		}
	}
	if !f.Tile(0, 0, 0) || f.Tile(14, 8192, 8192) {
		t.Error("wrong tile coverage")
	}
	if f.Intersects([4]float64{11, 1, 11.01, 1.01}, [][]point{{{11, 1}, {11.01, 1}, {11, 1.01}}}) {
		t.Error("kept excluded feature")
	}
	if !f.Intersects([4]float64{9, 1, 15, 2}, [][]point{{{9, 1}, {15, 1}, {15, 2}, {9, 2}}}) {
		t.Error("missed crossing with no vertex inside")
	}
	outer := []point{{9, -1}, {15, -1}, {15, 5}, {9, 5}}
	hole := []point{{9.5, -.5}, {14.5, -.5}, {14.5, 4.5}, {9.5, 4.5}}
	box := [4]float64{9, -1, 15, 5}
	if !f.Intersects(box, [][]point{outer}) || f.Intersects(box, [][]point{outer, hole}) {
		t.Error("enclosing unit or hole misclassified")
	}
}

func TestInvalidRegion(t *testing.T) {
	for _, z := range []Zone{
		{Type: "polygon", Points: [][2]float64{{1, 2}, {2, 3}, {3, 4}}},
		{}, {Type: "polygon", Points: [][2]float64{{1, 2}, {2, 3}}},
		{Type: "circle", KM: 3, Points: [][2]float64{{95, 0}}},
		{Type: "circle", KM: 3, Points: [][2]float64{{0, 0}}, Exclude: true},
	} {
		if _, err := New([]Zone{z}); err == nil {
			t.Errorf("accepted %+v", z)
		}
	}
}
