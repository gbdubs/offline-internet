package rag

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"sync"
	"testing"
)

// fakeBook has n documents of three passages each; every fifth document
// repeats the same boilerplate passage.
type fakeBook struct {
	n       int
	changed map[int]bool // documents whose second passage has new text
}

func (b fakeBook) Docs(ctx context.Context, skip int, fn func(Doc) bool) error {
	for i := skip; i < b.n; i++ {
		d := Doc{Path: fmt.Sprintf("doc%03d", i), Title: fmt.Sprintf("Doc %d", i)}
		for p := 0; p < 3; p++ {
			text := fmt.Sprintf("passage %d of document %d", p, i)
			if i%5 == 0 && p == 0 {
				text = "Skip navigation"
			}
			if b.changed[i] && p == 1 {
				text += ", revised"
			}
			d.Passages = append(d.Passages, Passage{Text: text})
		}
		if !fn(d) {
			return nil
		}
	}
	return nil
}

// fakeEmbedder gives each text a vector that depends only on the text.
type fakeEmbedder struct {
	mu    sync.Mutex
	calls int
	stop  func() // called once the embedder has been used stopAfter times
	after int
}

func (e *fakeEmbedder) count() int {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.calls
}

func textVec(s string) []float32 {
	h := fnv.New64a()
	h.Write([]byte(s))
	return randVec(rand.New(rand.NewSource(int64(h.Sum64()))), 768)
}

func (e *fakeEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	e.mu.Lock()
	e.calls++
	if e.stop != nil && e.calls == e.after {
		e.stop()
	}
	e.mu.Unlock()
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = textVec(t)
	}
	return out, nil
}

func TestBuildStopsAndResumes(t *testing.T) {
	dir := t.TempDir()
	meta := Meta{Model: "m", Bits: 128, Archive: "book.zim", ArchiveSize: 7}
	docText := func(title, section, text string) string { return text }
	opt := BuildOptions{Dir: dir, Book: "book", Meta: meta, DocText: docText, PartPassages: 40, Batch: 4, Parallel: 1}

	// First run is interrupted part of the way through.
	ctx, cancel := context.WithCancel(context.Background())
	emb := &fakeEmbedder{stop: cancel, after: 12}
	if err := Build(ctx, fakeBook{n: 100}, emb, opt); err == nil {
		t.Fatal("interrupted build reported success")
	}
	man := ReadManifest(dir, "book")
	if man.Complete || man.Parts == 0 || man.Docs == 0 || man.Docs >= 100 {
		t.Fatalf("after interruption manifest = %+v, want some finished parts", man)
	}
	if b := OpenBook(dir, "book", meta); b == nil || len(b.Search(textVec("passage 1 of document 3"), 1)) != 1 {
		t.Fatalf("an unfinished index should already be searchable")
	}
	if calls := emb.count(); calls != emb.after {
		t.Fatalf("ran %d batches after stopping at %d", calls, emb.after)
	}
	done := man.Docs
	if done < 16 { // the model was stopped at its twelfth call of four passages: 48 passages, three a document
		t.Errorf("an interrupted build kept %d documents; it should keep all that were embedded", done)
	}

	// Second run carries on from where the first stopped.
	emb2 := &fakeEmbedder{}
	var lastDocs int
	opt.Progress = func(docs, passages int) { lastDocs = docs }
	if err := Build(context.Background(), fakeBook{n: 100}, emb2, opt); err != nil {
		t.Fatal(err)
	}
	man = ReadManifest(dir, "book")
	// 100 documents of 3 passages, less the 19 repeats of the boilerplate
	// (a resumed build may index the boilerplate once more).
	if !man.Complete || man.Docs != 100 || lastDocs != 100 || man.Passages < 281 || man.Passages > 282 {
		t.Fatalf("finished manifest = %+v (progress %d)", man, lastDocs)
	}
	if total := (300 + 15) / 4; done > 20 && emb2.calls >= total {
		t.Errorf("second run made %d embedding calls, as many as a build from scratch", emb2.calls)
	}
	b := OpenBook(dir, "book", meta)
	if b == nil {
		t.Fatal("no index")
	}
	got := b.Search(textVec("passage 2 of document 57"), 1)
	if len(got) != 1 || got[0].Doc != "doc057" || got[0].Position != 2 {
		t.Errorf("search = %+v, want doc057 passage 2", got)
	}
	got = b.Search(textVec("passage 1 of document 99"), 1)
	if len(got) != 1 || got[0].Doc != "doc099" || got[0].Position != 1 {
		t.Errorf("search = %+v, want doc099 passage 1", got)
	}

	// A finished index is left alone; a different archive starts over.
	emb3 := &fakeEmbedder{}
	if err := Build(context.Background(), fakeBook{n: 100}, emb3, opt); err != nil || emb3.calls != 0 {
		t.Errorf("rebuilt a finished index: %d calls, %v", emb3.calls, err)
	}
	if OpenBook(dir, "book", Meta{Model: "m", Bits: 128, Archive: "book.zim", ArchiveSize: 8}) != nil {
		t.Errorf("opened an index built from a different archive")
	}
	// A new version of the archive is indexed afresh, but only the passages
	// that changed go to the model; the rest keep their codes.
	opt.Meta.ArchiveSize = 8
	emb4 := &fakeEmbedder{}
	if err := Build(context.Background(), fakeBook{n: 100, changed: map[int]bool{7: true, 42: true}}, emb4, opt); err != nil {
		t.Fatal(err)
	}
	man = ReadManifest(dir, "book")
	if !man.Complete || man.Docs != 100 || man.Meta.ArchiveSize != 8 || man.Passages != 281 || man.Reused != 279 {
		t.Fatalf("manifest after an update = %+v, want 281 passages of which 279 reused", man)
	}
	if emb4.calls != 1 {
		t.Errorf("an update with two changed passages made %d embedding calls, want 1", emb4.calls)
	}
	b = OpenBook(dir, "book", opt.Meta)
	if b == nil {
		t.Fatal("no index after the update")
	}
	defer b.Close()
	for text, want := range map[string]string{"passage 1 of document 42, revised": "doc042", "passage 2 of document 42": "doc042", "passage 1 of document 99": "doc099"} {
		got := b.Search(textVec(text), 1)
		if len(got) != 1 || got[0].Doc != want || got[0].Hash != PassageHash("", text) {
			t.Errorf("after the update, search for %q = %+v, want %s", text, got, want)
		}
	}
}
