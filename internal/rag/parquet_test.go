package rag

import (
	"context"
	"path/filepath"
	"testing"
)

func TestExportAndImportKeepEveryPassage(t *testing.T) {
	dir := t.TempDir()
	meta := Meta{Model: "m.gguf", Bits: 768, Archive: "book_2026-01.zim", ArchiveSize: 7}
	opt := BuildOptions{Dir: filepath.Join(dir, "built"), Book: "book_2026-01", Meta: meta, PartPassages: 40, Batch: 8,
		DocText: func(title, section, text string) string { return text }}
	if err := Build(context.Background(), fakeBook{n: 60}, &fakeEmbedder{}, opt); err != nil {
		t.Fatal(err)
	}
	built := OpenBook(opt.Dir, opt.Book, meta)
	defer built.Close()
	file := filepath.Join(dir, "book_2026-01.parquet")
	if err := Export(built, file); err != nil {
		t.Fatal(err)
	}
	if got, err := PublishedMeta(file); err != nil || got.Archive != meta.Archive || got.Model != "m.gguf" || got.Bits != 768 {
		t.Fatalf("published meta = %+v, %v", got, err)
	}
	// A file made for one archive or model is not accepted for another.
	other := meta
	other.ArchiveSize = 8
	if err := Import(file, filepath.Join(dir, "got"), opt.Book, other); err == nil {
		t.Error("imported an index made for a different archive")
	}
	other = meta
	other.Model = "other.gguf"
	if err := Import(file, filepath.Join(dir, "got"), opt.Book, other); err == nil {
		t.Error("imported an index made with a different model")
	}
	if err := Import(file, filepath.Join(dir, "got"), opt.Book, meta); err != nil {
		t.Fatal(err)
	}
	got := OpenBook(filepath.Join(dir, "got"), opt.Book, meta)
	if got == nil {
		t.Fatal("no index after import")
	}
	defer got.Close()
	if !got.Manifest.Complete || got.Manifest.Passages != built.Manifest.Passages {
		t.Fatalf("imported manifest = %+v, built = %+v", got.Manifest, built.Manifest)
	}
	type row struct {
		doc  string
		pos  int
		hash uint64
		c0   uint64
	}
	var a, b []row
	built.rows(func(doc string, pos int, hash uint64, code []uint64) error {
		a = append(a, row{doc, pos, hash, code[0] ^ code[11]})
		return nil
	})
	got.rows(func(doc string, pos int, hash uint64, code []uint64) error {
		b = append(b, row{doc, pos, hash, code[0] ^ code[11]})
		return nil
	})
	if len(a) != len(b) || len(a) == 0 {
		t.Fatalf("%d passages built, %d imported", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("passage %d: built %+v, imported %+v", i, a[i], b[i])
		}
	}
	hit := got.Search(textVec("passage 2 of document 41"), 1)
	if len(hit) != 1 || hit[0].Doc != "doc041" || hit[0].Position != 2 {
		t.Errorf("search of the imported index = %+v", hit)
	}
}
