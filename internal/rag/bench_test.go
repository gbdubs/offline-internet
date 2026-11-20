package rag

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// nullEmbedder answers at once, so a build measures only the work Ark does
// itself: reading the archive, taking the text out of pages, cutting it into
// passages and writing the index.
type nullEmbedder struct {
	mu           sync.Mutex
	texts, bytes int
}

func (e *nullEmbedder) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	v := make([]float32, 768)
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, t := range texts {
		out[i] = v
		e.bytes += len(t)
	}
	e.texts += len(texts)
	return out, nil
}

// BenchmarkPrepare measures how many passages a second Ark can get ready for
// the embedding model from a real archive, which must comfortably exceed
// what the model can take. Run it with, for example:
//
//	ARK_BENCH_ZIM=/path/to/archive.zim ARK_BENCH_DOCS=20000 go test ./internal/rag -run xxx -bench Prepare -cpuprofile cpu.out
func BenchmarkPrepare(b *testing.B) {
	archive := os.Getenv("ARK_BENCH_ZIM")
	if archive == "" {
		b.Skip("set ARK_BENCH_ZIM to an archive")
	}
	limit, _ := strconv.Atoi(os.Getenv("ARK_BENCH_DOCS"))
	st, err := os.Stat(archive)
	if err != nil {
		b.Fatal(err)
	}
	// With ARK_BENCH_MODEL and ARK_BENCH_LLAMA set, the real model is used
	// (ARK_BENCH_INSTANCES copies of it), and the figure is the whole
	// pipeline's: compare it with what the model manages when fed flat out.
	var real Embedder
	if model, llama := os.Getenv("ARK_BENCH_MODEL"), os.Getenv("ARK_BENCH_LLAMA"); model != "" && llama != "" {
		n, _ := strconv.Atoi(os.Getenv("ARK_BENCH_INSTANCES"))
		pool := NewPool(max(n, 1), func(i int) *Helper {
			return &Helper{Name: "bench", Binary: func() string { return llama }, Weights: func() string { return model }, Args: EmbedArgs}
		})
		pool.SetActive(max(n, 1))
		defer pool.Stop()
		if _, err := pool.Embed(context.Background(), []string{"warm up"}); err != nil {
			b.Fatal(err)
		}
		real = pool
	}
	par := 4
	if p, ok := real.(*Pool); ok {
		par = 4 * p.Active()
	}
	for i := 0; i < b.N; i++ {
		emb := &nullEmbedder{}
		var use Embedder = emb
		if real != nil {
			use = countingEmbedder{real, emb}
		}
		ctx, cancel := context.WithCancel(context.Background())
		docs := 0
		start := time.Now()
		var pdf *PDFReader
		if h := os.Getenv("ARK_BENCH_PDFTEXT"); h != "" { // read the PDFs inside the archive too, from scratch
			pdf = &PDFReader{Helper: h, Cache: b.TempDir()}
		}
		err := Build(ctx, ArchiveBook{Path: archive, Name: "bench", PDF: pdf}, use, BuildOptions{Dir: b.TempDir(), Book: "bench", DocText: GemmaWording.Doc, Parallel: par,
			Meta: Meta{Model: "none", Bits: 768, Archive: filepath.Base(archive), ArchiveSize: st.Size()},
			Progress: func(d, p int) {
				if docs = d; limit > 0 && d >= limit {
					cancel()
				}
			}})
		cancel()
		if err != nil && ctx.Err() == nil {
			b.Fatal(err)
		}
		secs := time.Since(start).Seconds()
		b.ReportMetric(float64(emb.texts)/secs, "passages/s")
		b.ReportMetric(float64(docs)/secs, "articles/s")
		b.ReportMetric(float64(emb.bytes)/secs/1e6, "MB/s")
	}
}

// countingEmbedder counts what goes to a real model.
type countingEmbedder struct {
	Embedder
	n *nullEmbedder
}

func (c countingEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	c.n.Embed(ctx, texts)
	return c.Embedder.Embed(ctx, texts)
}
