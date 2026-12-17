package rag

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
)

// Doc is one document of a book, already cut into passages.
type Doc struct {
	Path     string // within the book; with the book's name it makes the link
	Title    string
	Passages []Passage
}

// Book yields a collection's documents in a fixed order, so that building
// its index can stop and later carry on from the same place.
type Book interface {
	// Docs calls fn with each document after the first skip. It stops when
	// fn returns false.
	Docs(ctx context.Context, skip int, fn func(Doc) bool) error
}

// Embedder turns texts into vectors; *Helper is one.
type Embedder interface {
	Embed(ctx context.Context, texts []string) ([][]float32, error)
}

// Manifest records how far a book's index has got. The index itself is a
// run of part files beside it, each an index of the next stretch of
// documents; they are searched together and never merged, so an unfinished
// index is already useful.
type Manifest struct {
	Meta     Meta `json:"meta"`
	Parts    int  `json:"parts"`
	Docs     int  `json:"docs"`     // documents read so far, with or without passages
	Passages int  `json:"passages"` // passages indexed so far
	Reused   int  `json:"reused"`   // of those, how many took their code from an earlier index
	Complete bool `json:"complete"`
}

func manifestPath(dir, book string) string { return filepath.Join(dir, book+".json") }
func partPath(dir, book string, n int) string {
	return filepath.Join(dir, fmt.Sprintf("%s.%04d.rag", book, n))
}

// ReadManifest returns a book's manifest, or a zero one if it has none.
func ReadManifest(dir, book string) Manifest {
	var m Manifest
	if b, err := os.ReadFile(manifestPath(dir, book)); err == nil {
		if json.Unmarshal(b, &m) != nil {
			return Manifest{}
		}
	}
	return m
}

func writeManifest(dir, book string, m Manifest) error {
	b, _ := json.Marshal(m)
	tmp := manifestPath(dir, book) + ".part"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, manifestPath(dir, book))
}

// RemoveBook deletes a book's index.
func RemoveBook(dir, book string) {
	parts, _ := filepath.Glob(filepath.Join(dir, book+".*.rag*"))
	for _, p := range parts {
		os.Remove(p)
	}
	os.Remove(manifestPath(dir, book))
}

// same reports whether an index built with meta a can be continued or used
// for meta b: same archive, model, code length, splitting and layout.
func same(a, b Meta) bool {
	return a.Schema == StoreSchema && a.Model == b.Model && a.Bits == b.Bits && a.Split == b.Split &&
		a.Archive == b.Archive && a.ArchiveSize == b.ArchiveSize
}

// compatible reports whether codes made for meta a can be reused for b:
// same model, code length, splitting and layout, whatever the archive.
func compatible(a, b Meta) bool {
	return a.Schema == StoreSchema && a.Model == b.Model && a.Bits == b.Bits && a.Split == b.Split
}

// ReuseFrom makes a BuildOptions.Reuse that looks in the given indexes, then
// in next (which may be nil). The indexes must stay open while it is used.
func ReuseFrom(next func(uint64) []uint64, books ...*BookIndex) func(uint64) []uint64 {
	type ref struct {
		x *Index
		i int32
	}
	known := map[uint64]ref{}
	for _, b := range books {
		for _, x := range b.parts {
			for i := 0; i < x.Meta.Passages; i++ {
				known[binary.LittleEndian.Uint64(x.recs[i*recSize+6:])] = ref{x, int32(i)}
			}
		}
	}
	return func(h uint64) []uint64 {
		if r, ok := known[h]; ok {
			return r.x.codes[int(r.i)*r.x.words : (int(r.i)+1)*r.x.words]
		}
		if next != nil {
			return next(h)
		}
		return nil
	}
}

// BuildOptions says how to build one book's index.
type BuildOptions struct {
	Dir  string // where the index lives
	Book string
	Meta Meta // Model, Bits, Split, Archive and ArchiveSize
	// DocText is what the embedding model reads for a passage; models differ
	// in the wording they were trained with.
	DocText func(title, section, text string) string
	// Progress is told the documents and passages done so far.
	Progress func(docs, passages int)
	// PartDone is called when a part of the index has been written and can
	// be searched.
	PartDone func()
	// Pause is called between batches and may block while Ark has better
	// things to do.
	Pause func()
	// PartPassages is how many passages go in a part (default 20,000).
	// Smaller parts lose less work to an interruption.
	PartPassages int
	// Reuse returns the code made earlier for a passage with this hash, or
	// nil. Passages it knows are not embedded again. The codes must come
	// from the same model and code length. An index this build replaces,
	// such as one for the archive's previous version, is reused without
	// being named here.
	Reuse func(hash uint64) []uint64
	// Batch is how many passages are embedded in one request (default 16),
	// and Parallel how many requests run at once (default 4).
	Batch, Parallel int
}

// Build makes or continues a book's index. It returns nil when the index is
// complete, and ctx's error if stopped early; what was finished is kept.
func Build(ctx context.Context, src Book, emb Embedder, opt BuildOptions) error {
	if opt.PartPassages == 0 {
		opt.PartPassages = 20000
	}
	if opt.Batch == 0 {
		opt.Batch = 16
	}
	if opt.Parallel == 0 {
		opt.Parallel = 4
	}
	if opt.Meta.Split.Target == 0 {
		opt.Meta.Split = DefaultSplit
	}
	opt.Meta.Schema = StoreSchema
	if err := os.MkdirAll(opt.Dir, 0o755); err != nil {
		return err
	}
	man := ReadManifest(opt.Dir, opt.Book)
	reuse := opt.Reuse
	if !same(man.Meta, opt.Meta) {
		// The documents changed. What was indexed before still serves for
		// every passage that did not.
		if old := openParts(opt.Dir, opt.Book, man); old != nil && compatible(man.Meta, opt.Meta) {
			defer old.Close() // its files are removed now but stay readable until closed
			reuse = ReuseFrom(reuse, old)
		}
		RemoveBook(opt.Dir, opt.Book)
		man = Manifest{Meta: opt.Meta}
	}
	if man.Complete {
		return nil
	}

	// The work is a pipeline, so that the model is never left waiting: this
	// goroutine reads documents and cuts them into passages, groups of
	// passages go to the model several at a time, and as each group comes
	// back, in order, it is written to the part.
	type pending struct {
		doc      int // which document of the book, counting from where this run began
		position int
		hash     uint64
		text     string   // to embed, unless
		code     []uint64 // it was embedded before
	}
	type group struct {
		items []pending
		vecs  [][]float32 // for the items with text, in order
		err   error
		done  chan struct{}
	}
	var (
		w        *Writer
		paths    []string                // of the documents read in this run
		partBase int                     // the first document of the part being written
		wrote    = -1                    // the last document with a passage in the part
		wroteAt  int                     // how many passages the part held before that document's
		seen     = map[uint64]struct{}{} // passages already indexed, to skip repeats such as site boilerplate
		cur      = &group{}              // being filled
		texts    int                     // passages in cur that need the model
		flight   []*group                // sent, oldest first
		maxAhead = opt.Parallel * 3      // groups read ahead of the writer: enough that a slow document doesn't starve the model
	)
	newPart := func() (err error) {
		w, err = NewWriter(partPath(opt.Dir, opt.Book, man.Parts), opt.Meta)
		wrote, wroteAt = -1, 0
		return err
	}
	if err := newPart(); err != nil {
		return err
	}
	// finish writes the part, which holds every passage of the documents
	// before upto and nothing else, and records that those are done.
	finish := func(upto int, complete bool) error {
		if w.Passages() > 0 {
			if err := w.Close(); err != nil {
				return err
			}
			man.Parts++
			man.Passages += w.Passages()
		}
		man.Docs += upto - partBase
		partBase = upto
		man.Complete = complete
		if err := writeManifest(opt.Dir, opt.Book, man); err != nil {
			return err
		}
		if opt.PartDone != nil {
			opt.PartDone()
		}
		if opt.Progress != nil {
			opt.Progress(man.Docs, man.Passages)
		}
		return newPart()
	}
	// Dispatch in reading order. Racing a goroutine per group for a
	// semaphore could leave a gap on cancellation even with one worker.
	queue := make(chan *group, maxAhead)
	defer close(queue)
	for range opt.Parallel {
		go func() {
			for g := range queue {
				var in []string
				for _, p := range g.items {
					if p.code == nil {
						in = append(in, p.text)
					}
				}
				if len(in) > 0 {
					if g.err = ctx.Err(); g.err == nil {
						g.vecs, g.err = emb.Embed(ctx, in)
					}
				}
				close(g.done)
			}
		}()
	}
	send := func() {
		if len(cur.items) == 0 {
			return
		}
		cur.done = make(chan struct{})
		flight = append(flight, cur)
		queue <- cur
		cur, texts = &group{}, 0
	}
	// write adds a finished group to the part, starting a new part first if
	// this one is full and the group begins a new document.
	write := func(g *group) error {
		v := 0
		for _, p := range g.items {
			if p.doc != wrote {
				if w.Passages() >= opt.PartPassages {
					if err := finish(p.doc, false); err != nil {
						return err
					}
				}
				for w.docCount() <= p.doc-partBase {
					w.AddDoc(paths[partBase+w.docCount()])
				}
				wrote, wroteAt = p.doc, w.Passages()
			}
			if p.code != nil {
				w.AddCode(p.position, p.hash, p.code)
				man.Reused++
				continue
			}
			w.Add(p.position, p.hash, g.vecs[v])
			v++
		}
		return nil
	}
	// drain writes the groups that have come back, oldest first. With wait
	// it waits for the oldest, which holds this goroutine back when it has
	// read far enough ahead.
	drain := func(wait bool) error {
		for len(flight) > 0 {
			g := flight[0]
			if wait {
				<-g.done
				wait = false
			} else {
				select {
				case <-g.done:
				default:
					return nil
				}
			}
			if g.err != nil {
				return g.err
			}
			if err := write(g); err != nil {
				return err
			}
			flight = flight[1:]
			if opt.Progress != nil {
				opt.Progress(man.Docs+wrote+1-partBase, man.Passages+w.Passages())
			}
			if opt.Pause != nil {
				opt.Pause()
			}
		}
		return nil
	}

	var failed error
	err := src.Docs(ctx, man.Docs, func(d Doc) bool {
		doc := len(paths)
		paths = append(paths, d.Path)
		for n, p := range d.Passages {
			// Text that repeats across a collection, whatever heading it
			// sits under, is site boilerplate: index it once.
			t := PassageHash("", p.Text)
			if _, dup := seen[t]; dup {
				continue
			}
			seen[t] = struct{}{}
			q := pending{doc: doc, position: n, hash: PassageHash(p.Section, p.Text)}
			if reuse != nil {
				q.code = reuse(q.hash)
			}
			if q.code == nil {
				q.text = opt.DocText(d.Title, p.Section, p.Text)
				texts++
			}
			cur.items = append(cur.items, q)
			if texts >= opt.Batch || len(cur.items) >= 1024 {
				send()
				if failed = drain(len(flight) >= maxAhead); failed != nil {
					return false
				}
			}
		}
		return ctx.Err() == nil
	})
	if failed == nil && err == nil && ctx.Err() == nil {
		send()
		for len(flight) > 0 && failed == nil {
			failed = drain(true)
		}
	}
	// However it ended, let every request finish, and keep each group that
	// came back whole and in order.
	for _, g := range flight {
		<-g.done
	}
	for len(flight) > 0 && flight[0].err == nil && (failed != nil || err != nil || ctx.Err() != nil) {
		if werr := write(flight[0]); werr != nil {
			return werr
		}
		flight = flight[1:]
	}
	stopped := ctx.Err()
	if stopped == nil && failed == nil && err == nil {
		return finish(len(paths), true)
	}
	// Stopped part of the way through. Keep the documents that are wholly
	// in the part, so that almost nothing is read twice: the last one
	// written may be missing passages that never came back.
	upto := len(paths)
	if len(flight) > 0 || len(cur.items) > 0 {
		upto = wrote
		if wrote >= 0 {
			w.rewind(wroteAt, wrote-partBase)
		} else {
			upto = partBase
		}
	}
	if ferr := finish(max(upto, partBase), false); ferr != nil {
		return ferr
	}
	if stopped != nil {
		return stopped
	}
	if failed != nil {
		return failed
	}
	return err
}

// BookIndex is a book's index: its parts, searched as one.
type BookIndex struct {
	Book     string
	Manifest Manifest
	parts    []*Index
}

// OpenBook loads the parts of a book's index that are finished. It returns
// nil if there are none, or they were built from a different archive or
// model than want describes.
func OpenBook(dir, book string, want Meta) *BookIndex {
	man := ReadManifest(dir, book)
	want.Schema = StoreSchema
	if want.Split.Target == 0 {
		want.Split = DefaultSplit
	}
	if !same(man.Meta, want) {
		return nil
	}
	return openParts(dir, book, man)
}

// openParts loads whatever parts a manifest lists.
func openParts(dir, book string, man Manifest) *BookIndex {
	if man.Parts == 0 {
		return nil
	}
	b := &BookIndex{Book: book, Manifest: man}
	for n := 0; n < man.Parts; n++ {
		x, err := OpenIndex(partPath(dir, book, n))
		if err != nil {
			continue // a damaged part costs its passages, not the book
		}
		b.parts = append(b.parts, x)
	}
	if len(b.parts) == 0 {
		return nil
	}
	return b
}

// Close releases the book's index.
func (b *BookIndex) Close() {
	for _, p := range b.parts {
		p.Close()
	}
}

// Search returns the k passages of the book nearest the query vector.
func (b *BookIndex) Search(q []float32, k int) []Match {
	var all []Match
	for _, p := range b.parts {
		all = append(all, p.Search(q, k)...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Score > all[j].Score })
	if len(all) > k {
		all = all[:k]
	}
	return all
}

// Bytes is the size of the book's index in memory and, nearly, on disk.
func (b *BookIndex) Bytes() int64 {
	var n int64
	for _, p := range b.parts {
		n += int64(len(p.recs) + 8*len(p.codes))
		for _, d := range p.docs {
			n += int64(len(d)) + 1
		}
	}
	return n
}
