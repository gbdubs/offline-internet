package ragjob

import (
	"context"
	"fmt"
	"hash/fnv"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/update"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// countingModel gives equal texts equal vectors and counts the texts it is given.
type countingModel struct{ n atomic.Int64 }

func (m *countingModel) Embed(_ context.Context, texts []string) ([][]float32, error) {
	m.n.Add(int64(len(texts)))
	out := make([][]float32, len(texts))
	for i, t := range texts {
		h := fnv.New64a()
		h.Write([]byte(t))
		r := rand.New(rand.NewSource(int64(h.Sum64())))
		out[i] = make([]float32, 768)
		for j := range out[i] {
			out[i][j] = float32(r.NormFloat64())
		}
	}
	return out, nil
}

// writeArchive makes a small archive of ten articles; revised ones have a
// changed second paragraph.
func writeArchive(t *testing.T, path string, revised ...int) {
	t.Helper()
	b := zim.Book{Main: "A0", Metadata: map[string]string{"Name": "guide_en_all", "Title": "Guide", "Language": "eng"}}
	for i := 0; i < 10; i++ {
		second := fmt.Sprintf("The second paragraph of article %d says a little more about the same subject as the first one did.", i)
		for _, r := range revised {
			if r == i {
				second = fmt.Sprintf("Article %d was revised, and its second paragraph now says something else at a similar length.", i)
			}
		}
		html := fmt.Sprintf("<html><head><title>Article %d</title></head><body><h1>Article %d</h1><p>The first paragraph of article %d, which is long enough to be kept as a passage in the index.</p><h2>More</h2><p>%s</p></body></html>", i, i, i, second)
		b.Items = append(b.Items, zim.Item{Path: fmt.Sprintf("A%d", i), Title: fmt.Sprintf("Article %d", i), Mime: "text/html", Data: []byte(html), Front: true})
	}
	if err := zim.Write(path, b); err != nil {
		t.Fatal(err)
	}
}

func TestMonthlyJobBuildsReusesPrunesAndSigns(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "key")
	pub, err := update.Keygen(key)
	if err != nil {
		t.Fatal(err)
	}
	model := filepath.Join(dir, "model.gguf")
	os.WriteFile(model, []byte("weights"), 0o644)
	remote := filepath.Join(dir, "kiwix") // stands in for the Kiwix download server
	os.MkdirAll(remote, 0o755)
	cat := &catalog.Catalog{Items: []*catalog.Item{
		{ID: "guide", Kind: catalog.KindZIM, Category: "survival", Sources: []catalog.Source{{Kiwix: "guide_en_all"}}},
		{ID: "maps", Kind: catalog.KindZIM, Category: "maps", Sources: []catalog.Source{{Kiwix: "maps_en"}}},
		{ID: "llm", Kind: catalog.KindModel},
	}}
	snapshot := func(date string) *catalog.Snapshot {
		s, err := catalog.LoadSnapshot([]byte(fmt.Sprintf(`{"generated":"x","entries":[
			{"n":"guide_en_all","t":"Guide","z":1000,"u":"https://example.org/guide_en_all_%s.zim","d":"%s"},
			{"n":"maps_en","t":"Maps","z":5000,"u":"https://example.org/maps_en_%s.zim","d":"%s"}]}`, date, date, date, date)))
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	m := &countingModel{}
	fetched := 0
	opt := Options{Out: filepath.Join(dir, "out"), Work: filepath.Join(dir, "work"), Key: key, Model: model, Embedders: []rag.Embedder{m}, Catalog: cat,
		Fetch: func(_ context.Context, e *catalog.KiwixEntry, dest string) error {
			fetched++
			b, err := os.ReadFile(filepath.Join(remote, e.FileName()))
			if err != nil {
				return err
			}
			return os.WriteFile(dest, b, 0o644)
		}}
	run := func(date string) *Result {
		t.Helper()
		opt.Snapshot = snapshot(date)
		res, err := Run(context.Background(), opt)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Failed) > 0 {
			t.Fatalf("failed: %v", res.Failed)
		}
		return res
	}
	list := func() *rag.Published {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(opt.Out, rag.PublishedName))
		if err != nil {
			t.Fatal(err)
		}
		sig, _ := os.ReadFile(filepath.Join(opt.Out, rag.PublishedName+".sig"))
		if err := update.VerifySignature(b, sig, pub); err != nil {
			t.Fatalf("the list's signature: %v", err)
		}
		p, err := rag.ParsePublished(b)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}

	// First month: everything is embedded. Maps are never indexed.
	writeArchive(t, filepath.Join(remote, "guide_en_all_2026-01.zim"))
	res := run("2026-01")
	if len(res.Built) != 1 || res.Built[0].Passages != 20 || res.Built[0].Reused != 0 || int(m.n.Load()) != 20 || fetched != 1 {
		t.Fatalf("first run built %+v with %d texts embedded and %d downloads", res.Built, int(m.n.Load()), fetched)
	}
	if left, _ := filepath.Glob(filepath.Join(opt.Work, "*.zim")); len(left) != 0 {
		t.Errorf("downloaded archives were left behind: %v", left)
	}
	// Running again in the same month does nothing.
	if res := run("2026-01"); len(res.Built) != 0 || res.Current != 1 || int(m.n.Load()) != 20 || fetched != 1 {
		t.Fatalf("second run in the same month: %+v, %d texts, %d downloads", res, int(m.n.Load()), fetched)
	}

	// Second month: two articles changed, so two passages go to the model.
	writeArchive(t, filepath.Join(remote, "guide_en_all_2026-02.zim"), 3, 7)
	res = run("2026-02")
	if len(res.Built) != 1 || res.Built[0].Passages != 20 || res.Built[0].Reused != 18 || int(m.n.Load()) != 22 {
		t.Fatalf("second month built %+v with %d texts embedded in all, want 18 reused and 22", res.Built, int(m.n.Load()))
	}
	if p := list(); len(p.Sidecars) != 2 || len(res.Dropped) != 0 {
		t.Fatalf("after two months %d versions are published, want 2", len(p.Sidecars))
	}

	// Third month: an archive already on this computer is not downloaded,
	// and the oldest version is dropped.
	local := filepath.Join(dir, "library")
	os.MkdirAll(local, 0o755)
	writeArchive(t, filepath.Join(local, "guide_en_all_2026-03.zim"), 3, 7, 8)
	opt.Libraries = []string{local}
	res = run("2026-03")
	if len(res.Built) != 1 || res.Built[0].Reused != 19 || fetched != 2 {
		t.Fatalf("third month built %+v with %d downloads", res.Built, fetched)
	}
	p := list()
	if len(p.Sidecars) != 2 || p.Sidecars[0].Archive != "guide_en_all_2026-02.zim" || p.Sidecars[1].Archive != "guide_en_all_2026-03.zim" {
		t.Fatalf("published versions = %+v, want February and March", p.Sidecars)
	}
	if len(res.Dropped) != 1 || !strings.Contains(res.Dropped[0], "2026-01") {
		t.Errorf("dropped %v, want January", res.Dropped)
	}
	files, _ := filepath.Glob(filepath.Join(opt.Out, SidecarDir, "*.parquet"))
	if len(files) != 2 {
		t.Errorf("%d index files remain, want 2: %v", len(files), files)
	}

	// What is published is what a reader's Ark needs: it finds the index for
	// its exact archive, and the file imports and searches.
	fi, _ := os.Stat(filepath.Join(local, "guide_en_all_2026-03.zim"))
	meta := rag.Meta{Model: "model.gguf", Bits: 768, Split: rag.DefaultSplit, Archive: "guide_en_all_2026-03.zim", ArchiveSize: fi.Size()}
	sc := p.Find(meta)
	if sc == nil {
		t.Fatal("the list has no index for the March archive")
	}
	wrong := meta
	wrong.ArchiveSize++
	if p.Find(wrong) != nil {
		t.Error("found an index for an archive of a different size")
	}
	got := filepath.Join(dir, "reader")
	if err := rag.Import(filepath.Join(opt.Out, filepath.FromSlash(sc.File)), got, "guide_en_all_2026-03", meta); err != nil {
		t.Fatal(err)
	}
	if b := rag.OpenBook(got, "guide_en_all_2026-03", meta); b == nil || b.Manifest.Passages != 20 {
		t.Errorf("imported index = %+v", b)
	}

	// A different model makes everything published before useless.
	os.WriteFile(model, []byte("other weights"), 0o644)
	res = run("2026-03")
	if len(res.Built) != 1 || res.Built[0].Reused != 0 || len(list().Sidecars) != 1 {
		t.Errorf("after a model change: built %+v, %d published", res.Built, len(list().Sidecars))
	}
}
