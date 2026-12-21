package main

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/zim"
)

type cacheArchive struct {
	name, path, sum, category string
	size                      int64
}

func (a cacheArchive) priority() int {
	switch {
	case a.category == "survival", a.category == "medical", strings.HasPrefix(a.name, "ready.gov_"):
		return 0
	case strings.HasPrefix(a.name, "wiktionary"), strings.HasPrefix(a.name, "ark_en_word-books"), strings.HasPrefix(a.name, "ark_en_moby-thesaurus"):
		return 1
	case strings.HasPrefix(a.name, "wikipedia_"):
		return 2
	case a.category == "practical", a.category == "qa":
		return 3
	}
	return 4
}

// cachedArchives identifies pinned ZIMs by the embedded catalog and the
// archive's name. Size in the catalog is rounded to KiB. Verify the digest
// before reading any cached file as an archive.
func cachedArchives(ctx context.Context, dir string, books map[string]cacheArchive) error {
	snap, err := catalog.LoadSnapshot(nil)
	if err != nil {
		return err
	}
	files, err := filepath.Glob(filepath.Join(dir, "sha256", "??", "*"))
	if err != nil {
		return err
	}
	for _, path := range files {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		fi, err := os.Stat(path)
		if err != nil || !fi.Mode().IsRegular() {
			continue
		}
		for _, e := range snap.Entries {
			if e.Size-fi.Size() > 1024 || fi.Size()-e.Size > 1024 {
				continue
			}
			name := e.FileName()
			if _, ok := books[name]; ok || !strings.HasSuffix(name, ".zim") || strings.HasPrefix(name, "maps_") {
				continue
			}
			sum, err := download.HashFile(ctx, path, nil)
			if err != nil || sum != filepath.Base(path) {
				break
			}
			a, err := zim.Open(path)
			if err != nil {
				break
			}
			match := a.Metadata("Name") == e.Name
			a.Close()
			if match {
				books[name] = cacheArchive{name, path, sum, e.Category, fi.Size()}
				break
			}
		}
	}
	return nil
}

// cachePassages reads installed archives without starting a server, opening
// a profile, publishing anything or changing either library's indexes.
func cachePassages(args []string) error {
	fs := flag.NewFlagSet("passages cache", flag.ContinueOnError)
	root := fs.String("root", "", "Ark folder with Passage finder installed")
	also := fs.String("also", "", "another Ark folder to read archives and existing indexes from")
	until := fs.String("until", "", "stop and save progress at this RFC3339 time")
	cached := fs.Bool("downloads", false, "include matching pinned archives in the download cache")
	seed := fs.Bool("seed-only", false, "only copy compatible indexes, without running the model")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := download.PassageCacheDir()
	if *root == "" || dir == "" {
		return errors.New("passages cache needs -root and a connected download cache")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if *until != "" {
		end, err := time.Parse(time.RFC3339, *until)
		if err != nil || !end.After(time.Now()) {
			return fmt.Errorf("expected a future RFC3339 deadline, got %q", *until)
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithDeadline(ctx, end)
		defer cancel()
		log.Printf("Stopping at %s", end)
	}
	var model, expected, runtime string
	var seeds []string
	books := map[string]cacheArchive{}
	for _, path := range []string{*root, *also} {
		if path == "" {
			continue
		}
		lib, err := library.OpenExisting(path)
		if err != nil {
			return err
		}
		defer lib.Close()
		if path == *root {
			runtime = lib.RuntimeDir()
			if d := filepath.Join(lib.Root, "Ark.app", "Contents", "Resources", "runtime", library.Platform()); os.Getenv("ARK_RUNTIME") == "" {
				if _, err := os.Stat(d); err == nil {
					runtime = d
				}
			}
			if in := lib.Get("passage-models"); in != nil {
				for _, f := range in.Files {
					if f.Role == "embed" {
						model, expected = lib.Path(f.Path), f.SHA256
					}
				}
			}
		}
		seeds = append(seeds, lib.Path("passages"))
		for _, in := range lib.List() {
			if in.Item == nil || in.Item.Kind != catalog.KindZIM || in.Item.Category == "maps" {
				continue
			}
			for _, f := range in.Files {
				name := filepath.Base(f.Path)
				if _, ok := books[name]; ok || !strings.HasSuffix(name, ".zim") || strings.HasPrefix(name, "._") {
					continue
				}
				books[name] = cacheArchive{name, lib.Path(f.Path), f.SHA256, in.Item.Category, f.Size}
			}
		}
	}
	modelSHA, err := download.HashFile(ctx, model, nil)
	if err != nil || modelSHA != expected {
		return errors.New("missing or mismatched Passage finder model")
	}
	helper := &rag.Helper{Name: "cache", Binary: func() string { return filepath.Join(runtime, "llama", "llama-server") },
		Weights: func() string { return model }, Args: rag.EmbedArgs}
	defer helper.Stop()
	if err := os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	work, err := os.MkdirTemp(dir, ".work-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	pdf := &rag.PDFReader{Helper: filepath.Join(runtime, "pdftext"), Cache: filepath.Join(work, "text")}
	if !helper.Available() || !pdf.Available() {
		return errors.New("missing llama-server or pdftext runtime")
	}
	if *cached {
		log.Print("Checking pinned ZIM downloads")
		if err := cachedArchives(ctx, filepath.Dir(dir), books); err != nil {
			return err
		}
	}
	var queue []cacheArchive
	for _, a := range books {
		queue = append(queue, a)
	}
	slices.SortFunc(queue, func(a, b cacheArchive) int {
		if d := a.priority() - b.priority(); d != 0 {
			return d
		}
		if d := cmp.Compare(a.size, b.size); d != 0 {
			return d
		}
		return strings.Compare(a.name, b.name)
	})
	log.Printf("%d eligible archives, cache %s", len(queue), dir)
	return runCacheQueue(ctx, queue, dir, work, modelSHA, seeds, helper, pdf, *seed)
}

type cacheTarget struct {
	cacheArchive
	book  string
	meta  rag.Meta
	cache *rag.Cache
}

func runCacheQueue(ctx context.Context, queue []cacheArchive, dir, work, modelSHA string, seeds []string, helper *rag.Helper, pdf *rag.PDFReader, seedOnly bool) error {
	var todo []cacheTarget
	var ready, total, failed int
	// Seed every available index first, before any expensive embedding.
	for _, a := range queue {
		if ctx.Err() != nil {
			break
		}
		book := strings.TrimSuffix(a.name, ".zim")
		fi, err := os.Stat(a.path)
		if err != nil || fi.Size() != a.size || !filepath.IsLocal(book) || strings.ContainsAny(book, "*?[]") {
			log.Printf("Skipping changed or unavailable archive %s", a.name)
			failed++
			continue
		}
		if a.sum == "" {
			a.sum, err = download.HashFile(ctx, a.path, nil)
			if err != nil {
				return err
			}
		}
		meta := rag.Meta{Schema: rag.StoreSchema, Model: filepath.Base(helper.Model()), Bits: 768, Split: rag.DefaultSplit, Archive: a.name, ArchiveSize: a.size}
		cache := rag.NewCache(dir, meta, a.sum, modelSHA, rag.GemmaWording, true)
		if cache == nil {
			return fmt.Errorf("invalid archive details for %s", a.name)
		}
		cache.Restore(ctx, work)
		m := rag.ReadManifest(work, book)
		for _, src := range seeds {
			if m.Complete {
				break
			}
			prev := rag.ReadManifest(src, book)
			if !prev.Complete || prev.Meta != meta {
				continue
			}
			c := rag.NewCache(dir, meta, a.sum, modelSHA, rag.GemmaWording, true)
			if err := c.Save(src); err != nil {
				log.Printf("Skipping damaged seed %s: %v", a.name, err)
				continue
			}
			m = prev
		}
		if m.Complete {
			ready++
			total += m.Passages
			log.Printf("Reused %s, %d passages", a.name, m.Passages)
			rag.RemoveBook(work, book)
			continue
		}
		todo = append(todo, cacheTarget{a, book, meta, cache})
	}
	log.Printf("%d ready (%d passages), %d queued", ready, total, len(todo))
	for _, t := range todo {
		if seedOnly || ctx.Err() != nil {
			break
		}
		if d, err := sysinfo.DiskAt(dir); err != nil || d.Free < 1<<30 {
			return errors.New("cache drive unavailable or less than 1 GiB free")
		}
		log.Printf("Indexing %s", t.name)
		err, saveErr := t.build(ctx, work, helper, pdf)
		if saveErr != nil {
			return saveErr
		}
		m := rag.ReadManifest(work, t.book)
		total += m.Passages
		if ctx.Err() != nil {
			log.Printf("Stopped at %s, saved %d passages", t.name, m.Passages)
			break
		}
		if err != nil {
			log.Printf("Failed %s: %v", t.name, err)
			failed++
			continue
		}
		ready++
		log.Printf("Finished %s, %d passages", t.name, m.Passages)
		rag.RemoveBook(work, t.book)
	}
	log.Printf("Saved %d passages. %d/%d archives complete, %d failed.", total, ready, len(queue), failed)
	if failed > 0 {
		return fmt.Errorf("%d archive failures", failed)
	}
	return nil
}

// Return cache errors separately. One unreadable book should not stop the
// queue, but there is no use running the model if the drive is gone.
func (t cacheTarget) build(ctx context.Context, work string, helper rag.Embedder, pdf *rag.PDFReader) (error, error) {
	last := time.Now()
	var saveErr error
	buildCtx, cancel := context.WithCancel(ctx)
	err := rag.Build(buildCtx, rag.ArchiveBook{Path: t.path, Name: t.book, PDF: pdf}, helper, rag.BuildOptions{
		Dir: work, Book: t.book, Meta: t.meta, DocText: rag.GemmaWording.Doc,
		Progress: func(docs, passages int) {
			if time.Since(last) > time.Minute {
				log.Printf("%s: %d articles, %d passages", t.name, docs, passages)
				last = time.Now()
			}
		},
		PartDone: func() {
			if saveErr == nil {
				saveErr = t.cache.Save(work)
			}
			if saveErr != nil {
				cancel()
			}
		},
	})
	cancel()
	return err, saveErr
}
