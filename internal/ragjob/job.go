// Package ragjob is the one job that keeps the published passage indexes
// current: for every archive in the catalog whose newest version has no
// index yet, it gets the archive, builds the index (embedding only passages
// that changed since the version before), and writes it as a Parquet file
// into a folder that mirrors what is published. It ends by dropping old
// versions and signing the list. Run it again after any interruption: what
// is finished is kept.
package ragjob

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/update"
)

// SidecarDir is the folder, beside the list, that holds the index files.
const SidecarDir = "sidecars"

// Options says where things are and what to build with.
type Options struct {
	Out  string // mirrors what is published: the list, its signature, and sidecars/
	Work string // scratch space: downloaded archives and indexes being built
	Key  string // the release signing key, as "ark keygen" wrote it

	Model     string         // the embedding model file
	Embedders []rag.Embedder // one or more running copies of it
	Wording   rag.Wording
	PDF       *rag.PDFReader

	// Libraries are folders that may already hold archives, so they need
	// not be downloaded again.
	Libraries []string
	// Only limits the job to archives whose file names match.
	Only *regexp.Regexp
	// Keep is how many versions of each archive stay published (default 2).
	Keep int

	Catalog  *catalog.Catalog
	Snapshot *catalog.Snapshot
	// Fetch downloads an archive to dest. The default uses the Kiwix mirrors.
	Fetch func(ctx context.Context, e *catalog.KiwixEntry, dest string) error
	Log   func(format string, args ...any)
}

// Result is what one run did.
type Result struct {
	Built   []rag.Sidecar
	Current int      // archives that already had an index
	Dropped []string // files of versions no longer kept
	Failed  []string // archives that could not be done, with why
}

// pool spreads requests over several copies of the model.
type pool struct {
	list []rag.Embedder
	next atomic.Uint64
}

func (p *pool) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return p.list[int(p.next.Add(1))%len(p.list)].Embed(ctx, texts)
}

func hashFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return hex.EncodeToString(h.Sum(nil)), n, err
}

// Targets lists the newest version of every archive the catalog offers from
// the Kiwix library, smallest first.
func Targets(cat *catalog.Catalog, snap *catalog.Snapshot, only *regexp.Regexp) []*catalog.KiwixEntry {
	seen := map[string]bool{}
	var out []*catalog.KiwixEntry
	for _, it := range cat.Items {
		if it.Kind != catalog.KindZIM || it.Category == "maps" {
			continue
		}
		for _, s := range it.Sources {
			if s.Kiwix == "" {
				continue
			}
			e := snap.Lookup(s.Kiwix, s.Flavour)
			if e == nil || seen[e.FileName()] || (only != nil && !only.MatchString(e.FileName())) {
				continue
			}
			seen[e.FileName()] = true
			out = append(out, e)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Size < out[j].Size })
	return out
}

func readList(dir string) *rag.Published {
	if b, err := os.ReadFile(filepath.Join(dir, rag.PublishedName)); err == nil {
		if p, err := rag.ParsePublished(b); err == nil {
			return p
		}
	}
	return nil
}

func writeList(opt Options, p *rag.Published) error {
	p.Generated = time.Now().UTC().Format(time.RFC3339)
	sort.Slice(p.Sidecars, func(i, j int) bool { return p.Sidecars[i].Archive < p.Sidecars[j].Archive })
	b, err := json.MarshalIndent(p, "", " ")
	if err != nil {
		return err
	}
	sig, err := update.Sign(opt.Key, b)
	if err != nil {
		return err
	}
	path := filepath.Join(opt.Out, rag.PublishedName)
	if err := os.WriteFile(path+".part", b, 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(path+".sig", []byte(sig), 0o644); err != nil {
		return err
	}
	return os.Rename(path+".part", path)
}

// Run brings the published folder up to date.
func Run(ctx context.Context, opt Options) (*Result, error) {
	if opt.Keep == 0 {
		opt.Keep = 2
	}
	if opt.Log == nil {
		opt.Log = func(string, ...any) {}
	}
	if opt.Fetch == nil {
		opt.Fetch = func(ctx context.Context, e *catalog.KiwixEntry, dest string) error {
			_, err := download.Fetch(ctx, download.Request{URLs: []string{e.URL}, Dest: dest, Size: e.Size})
			return err
		}
	}
	if len(opt.Embedders) == 0 {
		return nil, errors.New("no embedding model is running")
	}
	for _, d := range []string{filepath.Join(opt.Out, SidecarDir), opt.Work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return nil, err
		}
	}
	modelSHA, _, err := hashFile(opt.Model)
	if err != nil {
		return nil, err
	}
	list := readList(opt.Out)
	fresh := &rag.Published{Schema: 1, Model: filepath.Base(opt.Model), ModelSHA256: modelSHA, Bits: rag.CodeBytes * 8, Split: rag.DefaultSplit, Store: rag.StoreSchema}
	if list == nil {
		list = fresh
	} else if list.ModelSHA256 != modelSHA || list.Store != rag.StoreSchema || list.Split != rag.DefaultSplit || list.Bits != fresh.Bits {
		// A new model or layout: nothing published before can be kept or reused.
		opt.Log("the model or index layout changed; every index will be rebuilt")
		for _, s := range list.Sidecars {
			os.Remove(filepath.Join(opt.Out, filepath.FromSlash(s.File)))
		}
		list = fresh
	}
	res := &Result{}
	emb := &pool{list: opt.Embedders}
	for _, e := range Targets(opt.Catalog, opt.Snapshot, opt.Only) {
		if ctx.Err() != nil {
			break
		}
		name := e.FileName()
		have := false
		for _, s := range list.Sidecars {
			have = have || s.Archive == name
		}
		if have {
			res.Current++
			continue
		}
		sc, err := buildOne(ctx, opt, emb, list, e)
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			opt.Log("%s: failed: %v", name, err)
			res.Failed = append(res.Failed, name+": "+err.Error())
			continue
		}
		list.Sidecars = append(list.Sidecars, *sc)
		res.Built = append(res.Built, *sc)
		if err := writeList(opt, list); err != nil { // so an interruption loses nothing finished
			return res, err
		}
	}
	if err := ctx.Err(); err != nil {
		return res, err
	}
	res.Dropped = list.Prune(opt.Keep)
	if err := writeList(opt, list); err != nil {
		return res, err
	}
	for _, f := range res.Dropped {
		os.Remove(filepath.Join(opt.Out, filepath.FromSlash(f)))
	}
	return res, nil
}

func buildOne(ctx context.Context, opt Options, emb rag.Embedder, list *rag.Published, e *catalog.KiwixEntry) (*rag.Sidecar, error) {
	name := e.FileName()
	book := strings.TrimSuffix(name, ".zim")
	start := time.Now()

	// The archive: one already on this computer, or a download kept only
	// until its index is written.
	archive := ""
	for _, dir := range opt.Libraries {
		if fi, err := os.Stat(filepath.Join(dir, name)); err == nil && !fi.IsDir() {
			archive = filepath.Join(dir, name)
			break
		}
	}
	if archive == "" {
		archive = filepath.Join(opt.Work, name)
		opt.Log("%s: downloading (%.1f GB)", name, float64(e.Size)/1e9)
		if err := opt.Fetch(ctx, e, archive); err != nil {
			return nil, err
		}
		defer os.Remove(archive)
	}
	fi, err := os.Stat(archive)
	if err != nil {
		return nil, err
	}
	meta := rag.Meta{Model: list.Model, Bits: list.Bits, Split: list.Split, Archive: name, ArchiveSize: fi.Size()}

	// The version before, if one is published, supplies every passage that
	// has not changed.
	var reuse func(uint64) []uint64
	var prev *rag.Sidecar
	for i := range list.Sidecars {
		if s := &list.Sidecars[i]; rag.Stem(s.Archive) == rag.Stem(name) && (prev == nil || s.Archive > prev.Archive) {
			prev = s
		}
	}
	index := filepath.Join(opt.Work, "index")
	if prev != nil {
		file := filepath.Join(opt.Out, filepath.FromSlash(prev.File))
		if pm, err := rag.PublishedMeta(file); err == nil {
			prevDir, prevBook := filepath.Join(opt.Work, "previous"), strings.TrimSuffix(prev.Archive, ".zim")
			defer os.RemoveAll(prevDir)
			if err := rag.Import(file, prevDir, prevBook, pm); err == nil {
				if old := rag.OpenBook(prevDir, prevBook, pm); old != nil {
					defer old.Close()
					reuse = rag.ReuseFrom(nil, old)
				}
			}
		}
	}
	defer rag.RemoveBook(index, book)
	last := time.Now()
	err = rag.Build(ctx, rag.ArchiveBook{Path: archive, Name: book, PDF: opt.PDF}, emb, rag.BuildOptions{
		Dir: index, Book: book, Meta: meta, DocText: opt.Wording.Doc, Reuse: reuse, Parallel: 4 * len(opt.Embedders),
		Progress: func(docs, passages int) {
			if time.Since(last) > time.Minute {
				last = time.Now()
				opt.Log("%s: %d articles, %d passages", name, docs, passages)
			}
		},
	})
	if err != nil {
		return nil, err
	}
	built := rag.OpenBook(index, book, meta)
	if built == nil { // an archive with nothing to index still gets an (empty) entry
		return nil, errors.New("the archive has no passages")
	}
	defer built.Close()
	rel := SidecarDir + "/" + book + ".parquet"
	file := filepath.Join(opt.Out, filepath.FromSlash(rel))
	if err := rag.Export(built, file); err != nil {
		return nil, err
	}
	sum, size, err := hashFile(file)
	if err != nil {
		return nil, err
	}
	man := built.Manifest
	opt.Log("%s: %d passages, %d reused, %d embedded, %.1f MB, %s", name, man.Passages, man.Reused, man.Passages-man.Reused, float64(size)/1e6, time.Since(start).Round(time.Second))
	return &rag.Sidecar{Archive: name, ArchiveSize: fi.Size(), File: rel, Size: size, SHA256: sum, Passages: man.Passages, Reused: man.Reused,
		Built: time.Now().UTC().Format(time.RFC3339)}, nil
}

// Summary describes a run in a few lines.
func (r *Result) Summary() string {
	var sb strings.Builder
	var passages, reused int
	for _, s := range r.Built {
		passages += s.Passages
		reused += s.Reused
	}
	fmt.Fprintf(&sb, "%d built (%d passages, %d reused, %d embedded), %d already current, %d old versions dropped, %d failed\n",
		len(r.Built), passages, reused, passages-reused, r.Current, len(r.Dropped), len(r.Failed))
	for _, f := range r.Failed {
		sb.WriteString("  failed: " + f + "\n")
	}
	return sb.String()
}
