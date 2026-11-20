package rag

import (
	"math/rand"
	"path/filepath"
	"testing"
)

func randVec(r *rand.Rand, n int) []float32 {
	v := make([]float32, n)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return v
}

func TestStoreRoundTripAndSearch(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	path := filepath.Join(t.TempDir(), "book.rag")
	w, err := NewWriter(path, Meta{Model: "test", Bits: 128, Archive: "book.zim", ArchiveSize: 42})
	if err != nil {
		t.Fatal(err)
	}
	var want []float32
	for d := 0; d < 50; d++ {
		w.AddDoc("A/" + string(rune('a'+d%26)) + string(rune('a'+d/26)))
		for p := 0; p < 40; p++ {
			v := randVec(r, 128)
			if d == 27 && p == 13 {
				want = v
			}
			w.Add(p, uint64(d*100+p), v)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	m, err := ReadMeta(path)
	if err != nil || m.Passages != 2000 || m.Docs != 50 || m.ArchiveSize != 42 {
		t.Fatalf("meta = %+v, %v", m, err)
	}
	x, err := OpenIndex(path)
	if err != nil {
		t.Fatal(err)
	}
	// A slightly disturbed copy of one passage's vector must find that passage first.
	q := make([]float32, len(want))
	for i := range q {
		q[i] = want[i] + 0.3*float32(r.NormFloat64())
	}
	got := x.Search(q, 5)
	if len(got) != 5 {
		t.Fatalf("got %d matches", len(got))
	}
	if got[0].Doc != "A/bb" || got[0].Position != 13 || got[0].Hash != 2713 {
		t.Errorf("best match = %+v, want A/bb passage 13", got[0])
	}
	for i := 1; i < len(got); i++ {
		if got[i].Score > got[i-1].Score {
			t.Errorf("matches are not sorted: %v", got)
		}
	}
}

func TestOpenIndexRejectsOtherFiles(t *testing.T) {
	if _, err := OpenIndex(filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Error("opened a missing file")
	}
	if _, err := NewWriter("x", Meta{Bits: 100}); err == nil {
		t.Error("accepted a code length that is not a multiple of 64")
	}
}
