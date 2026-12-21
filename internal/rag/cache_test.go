package rag

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/zim"
)

func TestCacheResumesAndVerifiesParts(t *testing.T) {
	root, first, second := t.TempDir(), t.TempDir(), t.TempDir()
	meta := Meta{Schema: StoreSchema, Model: "test.gguf", Bits: 768, Split: DefaultSplit, Archive: "guide.zim", ArchiveSize: 17}
	archive, model := strings.Repeat("a", 64), strings.Repeat("b", 64)
	cache := func() *Cache { return NewCache(root, meta, archive, model, GemmaWording, true) }
	build := BuildOptions{Dir: first, Book: "guide", Meta: meta, DocText: GemmaWording.Doc, PartPassages: 50, Parallel: 1, Batch: 4}
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	if err := Build(ctx, fakeBook{n: 150}, &fakeEmbedder{stop: stop, after: 20}, build); err == nil {
		t.Fatal("expected interrupted build")
	}
	if err := cache().Save(first); err != nil {
		t.Fatal(err)
	}
	c := cache()
	if !c.Restore(t.Context(), second) {
		t.Fatal("didn't restore interrupted build")
	}
	partial := ReadManifest(second, "guide")
	if partial.Complete || partial.Passages == 0 {
		t.Fatalf("bad checkpoint: %+v", partial)
	}
	build.Dir = second
	build.PartDone = func() {
		if err := c.Save(second); err != nil {
			t.Error(err)
		}
	}
	if err := Build(t.Context(), fakeBook{n: 150}, &fakeEmbedder{}, build); err != nil {
		t.Fatal(err)
	}
	if err := cache().Save(first); err != nil {
		t.Fatal(err)
	}
	if !cache().Restore(t.Context(), first) || !ReadManifest(first, "guide").Complete {
		t.Fatal("older checkpoint displaced completed cache")
	}
	for _, bad := range []*Cache{
		NewCache(root, meta, model, model, GemmaWording, true),
		NewCache(root, meta, archive, archive, GemmaWording, true),
		NewCache(root, meta, archive, model, Wording{}, true),
		NewCache(root, meta, archive, model, GemmaWording, false),
	} {
		if bad.Restore(t.Context(), t.TempDir()) {
			t.Fatal("reused incompatible index")
		}
	}
	if NewCache(root, Meta{Archive: ".", ArchiveSize: 17}, archive, model, GemmaWording, true) != nil {
		t.Fatal("shared a standalone document")
	}
	if err := os.WriteFile(filepath.Join(c.dir, c.sums[len(c.sums)-1]+".rag"), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	dest := t.TempDir()
	if cache().Restore(t.Context(), dest) || ReadManifest(dest, "guide").Parts != 0 {
		t.Fatal("published damaged cache entry")
	}
	if err := cache().Save(second); err != nil {
		t.Fatal(err)
	}
	if !cache().Restore(t.Context(), dest) {
		t.Fatal("could not restore repaired cache")
	}
}

func TestManagerSharesIndexBeforeNetworkOrModel(t *testing.T) {
	root := t.TempDir()
	src := Source{Book: "guide", Archive: filepath.Join(root, "guide.zim"), Title: "Guide"}
	if err := zim.Write(src.Archive, zim.Book{Main: "A", Metadata: map[string]string{"Name": "guide", "Title": "Guide", "Language": "eng"}, Items: []zim.Item{
		{Path: "A", Title: "A", Mime: "text/html", Front: true, Data: []byte("<html><body><p>This paragraph is long enough to survive splitting and appear in the cached search results.</p></body></html>")},
	}}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(src.Archive)
	if err != nil {
		t.Fatal(err)
	}
	src.Size = fi.Size()
	for _, run := range []string{"build", "hit", "disconnected"} {
		model := &fakeModel{file: "model.gguf"}
		m := &Manager{Dir: t.TempDir(), Embed: model, Bits: 768, Wording: GemmaWording,
			Sources: func() []Source { return []Source{src} },
			Cache: func(_ context.Context, _ Source, meta Meta) *Cache {
				return NewCache(filepath.Join(root, "cache"), meta, strings.Repeat("a", 64), strings.Repeat("b", 64), GemmaWording, false)
			}}
		if run == "hit" {
			m.Prebuilt = func(context.Context, Source, Meta, func()) (string, error) {
				t.Error("network lookup on local hit")
				return "", nil
			}
		}
		if run == "disconnected" {
			if err := os.Rename(filepath.Join(root, "cache"), filepath.Join(root, "unplugged")); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(root, "cache"), nil, 0600); err != nil {
				t.Fatal(err)
			}
		}
		ctx, cancel := context.WithCancel(t.Context())
		m.Start(ctx)
		waitFor(t, run, func() bool {
			st := m.Status()
			return st.Complete == 1 && st.Building == ""
		})
		cancel()
		if st := m.Status(); st.Passages != 1 || (model.count() == 0) != (run == "hit") {
			t.Fatalf("%s: %d model calls, status %+v", run, model.count(), st)
		}
	}
}
