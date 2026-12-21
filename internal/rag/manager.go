package rag

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Source is a collection whose passages can be indexed: an archive, or the
// library's standalone documents.
type Source struct {
	Book     string // unique; an archive's book name, or a name for the documents
	Item     string // the library item it belongs to; several archives may share one
	Title    string // for people
	Archive  string // the .zim file, for an archive
	Files    []File // for standalone documents
	Size     int64  // the archive's size, or the documents' together; an index is stale if it changes
	Priority int    // lower is indexed sooner
}

func (s Source) book(pdf *PDFReader) Book {
	if s.Archive != "" {
		return ArchiveBook{Path: s.Archive, Name: s.Book, PDF: pdf}
	}
	return FileBook{Files: s.Files, PDF: pdf}
}

func (s Source) link(doc string) string {
	if s.Archive != "" {
		return ArchiveLink(s.Book, doc)
	}
	return doc
}

// EmbedModel is an embedding model that may or may not be installed; *Helper
// is one.
type EmbedModel interface {
	Embedder
	Available() bool
	Model() string // its file, "" if not installed
}

// Scaler is an embedding model that can run as several copies; *Pool is one.
type Scaler interface {
	Size() int
	Active() int
	SetActive(n int)
}

// requestsPerCopy is how many requests are kept in flight for each copy of
// the model: enough to fill its sixteen slots four times over, so that it
// never waits for the next.
const requestsPerCopy = 4

// partPassages is how many passages go in each part of an index built here.
const partPassages = 20000

// Manager keeps passage indexes for the library's collections, building
// them in the background one at a time, and finds passages near a question.
type Manager struct {
	Dir     string     // where indexes live
	Embed   EmbedModel // the embedding model
	PDF     *PDFReader
	Wording Wording
	Bits    int
	// Sources lists what could be indexed now.
	Sources func() []Source
	// Enabled says whether indexes may be fetched or built. Finished indexes
	// are used either way.
	Enabled func() bool
	// Cache returns a shared cache for this exact archive and model, or nil.
	Cache func(context.Context, Source, Meta) *Cache
	// Prebuilt looks for a ready-made index of exactly this archive and, if
	// there is one, downloads it and returns the file, calling started
	// first. It returns "" when there is none. It may be nil.
	Prebuilt func(ctx context.Context, s Source, meta Meta, started func()) (file string, err error)
	// BuildLocally says whether a collection with no ready-made index may
	// be indexed on this computer, which is slow. Nil means yes.
	BuildLocally func(s Source) bool
	// Space returns the bytes free for indexes. A collection whose index
	// would not fit is not started, and one that runs out is stopped. Nil
	// means don't check.
	Space func() int64
	// Busy says Ark is doing something that should not be slowed down.
	Busy func() bool

	mu    sync.RWMutex
	books map[string]*BookIndex
	// prev holds, for a collection whose index is not finished, the index
	// of the version it replaced. It is searched meanwhile, and the new
	// index takes from it every passage that did not change.
	prev        map[string]previous
	sources     map[string]Source
	state       map[string]BookStatus
	saved       saved // estimates and this computer's speed, kept between runs
	estimating  atomic.Bool
	waiting     atomic.Bool // a build is held up while Ark does something else
	calibrating sync.Mutex
	ctx         context.Context
	building    string
	fetching    string  // the collection whose ready-made index is being downloaded
	rate        float64 // passages a second, lately
	lastErr     string
	kick        chan struct{}
	once        sync.Once
}

// BytesPerPassage is about what one passage adds to an index on disk.
const BytesPerPassage = 112

// spaceMargin is kept free beyond what an index is expected to need: the
// estimate is rough, and a full drive breaks other things.
const spaceMargin = 64 << 20

// Needs is about how many bytes must be free to finish a collection's index
// that has passages so far out of an estimated total.
func Needs(estimate, passages int) int64 {
	return int64(max(estimate-passages, 0))*BytesPerPassage + spaceMargin
}

// fits reports whether there is room to index s, recording it if not.
func (m *Manager) fits(s Source, cachedPassages int) bool {
	if m.Space == nil {
		return true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.state[s.Book]
	est := m.saved.Estimates[s.Book]
	if est.Size != s.Size {
		est.Passages = 0
	}
	need := Needs(max(est.Passages, cachedPassages), st.Passages)
	st.NoSpace, st.Needs = m.Space() < need, need
	m.state[s.Book] = st
	return !st.NoSpace
}

type previous struct {
	book  string // the older version's name
	index *BookIndex
}

var versionSuffix = regexp.MustCompile(`_\d{4}-\d{2}[a-z]?$`)

// stem is a book's name without its release date, the same for every
// version of an archive: "wikipedia_en_all_nopic" for "..._2026-04".
func stem(book string) string { return versionSuffix.ReplaceAllString(book, "") }

// BookStatus is how far one collection's index has got.
type BookStatus struct {
	Book     string `json:"book"`
	Title    string `json:"title"`
	Passages int    `json:"passages"`
	Docs     int    `json:"docs"`
	Bytes    int64  `json:"bytes"`
	Complete bool   `json:"complete"`
	// Estimate is a guess at the passages the finished index will hold, from
	// a sample of the collection; 0 until it has been sampled.
	Estimate int    `json:"estimate,omitempty"`
	Item     string `json:"item,omitempty"`
	Size     int64  `json:"size,omitempty"` // of the collection itself
	Building bool   `json:"building,omitempty"`
	Fetching bool   `json:"fetching,omitempty"` // a ready-made index is being downloaded
	// NoSpace is set when the index was not started, or was stopped, because
	// the drive is too full; Needs is about how many bytes it wants free.
	NoSpace bool  `json:"noSpace,omitempty"`
	Needs   int64 `json:"needs,omitempty"`
}

// Status is the state of passage indexing.
type Status struct {
	Available bool         `json:"available"` // the embedding model is installed
	Books     []BookStatus `json:"books"`
	Complete  int          `json:"complete"`
	Passages  int          `json:"passages"`
	Bytes     int64        `json:"bytes"`
	Building  string       `json:"building,omitempty"` // title of the collection being indexed
	Fetching  string       `json:"fetching,omitempty"` // title of the collection whose ready-made index is being downloaded
	Rate      float64      `json:"rate,omitempty"`     // passages a second, right now
	// Chosen is how many collections are to be indexed here and are not
	// finished, and Left about how many passages they still need read.
	// Waiting is set while that reading is held up by other work.
	Chosen  int  `json:"chosen"`
	Left    int  `json:"left"`
	Read    int  `json:"read"` // passages of those collections already indexed
	Waiting bool `json:"waiting,omitempty"`
	// Copies is how many copies of the model are used to index here.
	Copies int `json:"copies"`
	// Speed is how many passages a second this computer indexes, measured
	// here; 0 until it has been measured.
	Speed float64 `json:"speed,omitempty"`
	Error string  `json:"error,omitempty"`
}

func (m *Manager) meta(s Source) Meta {
	return Meta{Schema: StoreSchema, Model: filepath.Base(m.Embed.Model()), Bits: m.Bits, Split: DefaultSplit,
		Archive: filepath.Base(s.Archive), ArchiveSize: s.Size}
}

// Kick makes the manager look again at what there is to index, after
// content or settings change.
func (m *Manager) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// Start runs the manager until ctx ends.
func (m *Manager) Start(ctx context.Context) {
	m.once.Do(func() {
		m.kick = make(chan struct{}, 1)
		m.books, m.sources, m.state = map[string]*BookIndex{}, map[string]Source{}, map[string]BookStatus{}
		m.prev = map[string]previous{}
		m.saved, m.ctx = loadSaved(m.Dir), ctx
		go m.loop(ctx)
	})
}

func (m *Manager) loop(ctx context.Context) {
	for {
		m.sync()
		m.work(ctx)
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
		case <-time.After(time.Minute):
		}
	}
}

// sync opens the indexes that match the library and forgets the rest.
func (m *Manager) sync() {
	if m.Embed.Model() == "" {
		return // without the model there is nothing to compare indexes against; keep them
	}
	srcs := m.Sources()
	m.mu.Lock()
	defer m.mu.Unlock()
	want := map[string]Source{}
	for _, s := range srcs {
		want[s.Book] = s
	}
	for name, b := range m.books {
		if s, ok := want[name]; !ok || !same(b.Manifest.Meta, m.meta(s)) {
			b.Close()
			delete(m.books, name)
			delete(m.state, name)
		}
	}
	// Indexes of collections no longer in the library are deleted, except
	// that the index of an archive's previous version is kept until the new
	// version's is finished.
	if mans, err := filepath.Glob(filepath.Join(m.Dir, "*.json")); err == nil {
		for _, p := range mans {
			name := strings.TrimSuffix(filepath.Base(p), ".json")
			if _, ok := want[name]; ok {
				continue
			}
			var next *Source
			for _, s := range srcs {
				if stem(s.Book) == stem(name) && s.Archive != "" {
					next = &s
					break
				}
			}
			old := ReadManifest(m.Dir, name)
			if next != nil && compatible(old.Meta, m.meta(*next)) {
				if cur := ReadManifest(m.Dir, next.Book); !(cur.Complete && same(cur.Meta, m.meta(*next))) {
					if m.prev[next.Book].book != name {
						if p := m.prev[next.Book]; p.index != nil {
							p.index.Close()
						}
						delete(m.prev, next.Book)
						if x := openParts(m.Dir, name, old); x != nil {
							m.prev[next.Book] = previous{name, x}
						}
					}
					continue
				}
			}
			for book, p := range m.prev {
				if p.book == name {
					p.index.Close()
					delete(m.prev, book)
				}
			}
			RemoveBook(m.Dir, name)
		}
	}
	m.sources = want
	if m.allowed() && m.estimating.CompareAndSwap(false, true) {
		go m.estimate(srcs)
	}
	for name, s := range want {
		if _, open := m.books[name]; !open {
			m.openLocked(s)
		}
		if _, ok := m.state[name]; !ok {
			m.state[name] = BookStatus{Book: name, Title: s.Title}
		}
	}
}

// openLocked (re)opens a source's index, if it has one.
func (m *Manager) openLocked(s Source) {
	if old := m.books[s.Book]; old != nil {
		old.Close()
		delete(m.books, s.Book)
	}
	st := BookStatus{Book: s.Book, Title: s.Title, NoSpace: m.state[s.Book].NoSpace, Needs: m.state[s.Book].Needs}
	if b := OpenBook(m.Dir, s.Book, m.meta(s)); b != nil {
		m.books[s.Book] = b
		st.Passages, st.Docs, st.Complete, st.Bytes = b.Manifest.Passages, b.Manifest.Docs, b.Manifest.Complete, b.Bytes()
	} else if man := ReadManifest(m.Dir, s.Book); man.Complete && same(man.Meta, m.meta(s)) {
		st.Complete, st.Docs = true, man.Docs // a collection with no passages
	}
	m.state[s.Book] = st
}

// todo lists the collections without a finished index, the most useful first.
func (m *Manager) todo() []Source {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var todo []Source
	for name, s := range m.sources {
		if !m.state[name].Complete {
			todo = append(todo, s)
		}
	}
	sort.Slice(todo, func(i, j int) bool {
		if todo[i].Priority != todo[j].Priority {
			return todo[i].Priority < todo[j].Priority
		}
		if todo[i].Size != todo[j].Size {
			return todo[i].Size < todo[j].Size
		}
		return todo[i].Book < todo[j].Book
	})
	return todo
}

func (m *Manager) allowed() bool {
	return m.Embed.Available() && (m.Enabled == nil || m.Enabled())
}

// Restore local cache hits first so that a long build doesn't keep other
// collections waiting. Then try published indexes and build what's missing.
func (m *Manager) work(ctx context.Context) {
	caches := map[string]*Cache{}
	noSpace := map[string]bool{}
	if m.Cache != nil {
		for _, s := range m.todo() {
			if ctx.Err() != nil || !m.allowed() {
				return
			}
			if s.Archive == "" || (m.BuildLocally != nil && !m.BuildLocally(s)) {
				continue
			}
			c := m.Cache(ctx, s, m.meta(s))
			if c == nil {
				continue
			}
			caches[s.Book] = c
			hit := c.read()
			if hit.Meta.Schema == 0 {
				continue
			}
			if !m.fits(s, hit.Passages) {
				noSpace[s.Book] = true
				continue
			}
			if c.restore(ctx, m.Dir, hit) {
				m.mu.Lock()
				m.openLocked(s)
				m.mu.Unlock()
			}
		}
	}
	for _, s := range m.todo() {
		if ctx.Err() != nil || !m.allowed() {
			return
		}
		m.mu.RLock()
		cur, ok := m.sources[s.Book]
		m.mu.RUnlock()
		if !ok || cur.Size != s.Size {
			return // the library changed meanwhile: look again
		}
		if noSpace[s.Book] || !m.fits(s, 0) {
			continue
		}
		if m.fetch(ctx, s) {
			if c := caches[s.Book]; c != nil {
				// Import replaced the whole index, including any local parts.
				c.sums, c.passages = nil, 0
				_ = c.Save(m.Dir)
			}
			continue
		}
		if m.BuildLocally == nil || m.BuildLocally(s) {
			m.calibrate()
			m.build(ctx, s, caches[s.Book])
		}
	}
}

// fetch installs a ready-made index for s, if there is one.
func (m *Manager) fetch(ctx context.Context, s Source) bool {
	if m.Prebuilt == nil {
		return false
	}
	meta := m.meta(s)
	defer func() {
		m.mu.Lock()
		if m.fetching == s.Book {
			m.fetching = ""
		}
		m.mu.Unlock()
	}()
	file, err := m.Prebuilt(ctx, s, meta, func() {
		m.mu.Lock()
		m.fetching = s.Book
		m.mu.Unlock()
	})
	if err == nil && file == "" {
		return false
	}
	if err == nil {
		err = Import(file, m.Dir, s.Book, meta)
		os.Remove(file)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if err != nil {
		if ctx.Err() == nil {
			m.lastErr = s.Title + ": " + err.Error()
		}
		return false
	}
	m.lastErr = ""
	m.openLocked(s)
	return true
}

func (m *Manager) build(ctx context.Context, s Source, cache *Cache) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.mu.Lock()
	m.building = s.Book
	m.mu.Unlock()
	var since time.Time
	var from int
	var reuse func(uint64) []uint64
	m.mu.RLock()
	if p := m.prev[s.Book]; p.index != nil {
		reuse = ReuseFrom(nil, p.index)
	}
	m.mu.RUnlock()
	parallel := requestsPerCopy
	if sc, ok := m.Embed.(Scaler); ok {
		m.mu.RLock()
		sc.SetActive(max(m.saved.Copies, 1))
		m.mu.RUnlock()
		parallel *= sc.Active()
	}
	err := Build(ctx, s.book(m.PDF), m.Embed, BuildOptions{
		Dir: m.Dir, Book: s.Book, Meta: m.meta(s), DocText: m.Wording.Doc, Reuse: reuse, Parallel: parallel, PartPassages: partPassages,
		Progress: func(docs, passages int) {
			m.mu.Lock()
			st := m.state[s.Book]
			st.Docs, st.Passages, st.Building = docs, passages, true
			m.state[s.Book] = st
			if since.IsZero() {
				since, from = time.Now(), passages
			} else if secs := time.Since(since).Seconds(); secs > 5 {
				m.rate = float64(passages-from) / secs
			}
			m.mu.Unlock()
		},
		PartDone: func() { // search the part from now on
			m.mu.Lock()
			m.openLocked(s)
			m.mu.Unlock()
			if cache != nil && cache.Save(m.Dir) != nil {
				cache = nil // a missing or full drive must not stop local indexing
			}
		},
		Pause: func() {
			if m.Space != nil && m.Space() < spaceMargin/2 {
				m.mu.Lock()
				st := m.state[s.Book]
				st.NoSpace, st.Needs = true, Needs(st.Estimate, st.Passages)
				m.state[s.Book] = st
				m.mu.Unlock()
				cancel() // the drive filled up: stop here, keeping what is finished
				return
			}
			if m.BuildLocally != nil && !m.BuildLocally(s) {
				cancel() // no longer wanted: stop here, keeping what is finished
				return
			}
			for ctx.Err() == nil && ((m.Busy != nil && m.Busy()) || (m.Enabled != nil && !m.Enabled())) {
				if m.Enabled != nil && !m.Enabled() {
					cancel() // turned off: stop here, keeping what is finished
					return
				}
				since = time.Time{}
				m.waiting.Store(true)
				time.Sleep(2 * time.Second)
			}
			m.waiting.Store(false)
		},
	})
	m.mu.Lock()
	if m.rate > 0 && time.Since(since) > time.Minute { // a real build is the best measure of this computer
		m.saved.Rate, m.saved.RateAt = m.rate, time.Now()
		m.saved.store(m.Dir)
	}
	m.building, m.rate = "", 0
	if cur, ok := m.sources[s.Book]; ok && cur.Size == s.Size {
		m.openLocked(s)
	}
	if err != nil && ctx.Err() == nil {
		m.lastErr = s.Title + ": " + err.Error()
	} else if err == nil {
		m.lastErr = ""
	}
	m.mu.Unlock()
}

// estimate samples collections that have no estimate yet. Only time the
// model when a local build is needed, after checking the cache.
func (m *Manager) estimate(srcs []Source) {
	defer m.estimating.Store(false)
	for _, s := range srcs {
		if m.ctx.Err() != nil || !m.allowed() {
			return
		}
		m.mu.RLock()
		old, ok := m.saved.Estimates[s.Book]
		m.mu.RUnlock()
		if ok && old.Size == s.Size {
			continue
		}
		var est Estimate
		if s.Archive != "" {
			var err error
			if est, err = EstimateArchive(m.ctx, s.Archive); err != nil {
				continue
			}
		} else {
			est = EstimateFiles(m.ctx, s.Files, m.PDF)
		}
		est.Size = s.Size
		m.mu.Lock()
		m.saved.Estimates[s.Book] = est
		m.saved.store(m.Dir)
		m.mu.Unlock()
	}
}

// calibrate times the model on this computer, once: how fast it indexes,
// and whether a second copy of it makes that faster. It is done before the
// first index is built, so that the build uses the answer.
func (m *Manager) calibrate() {
	m.calibrating.Lock()
	defer m.calibrating.Unlock()
	m.mu.RLock()
	known, busy := m.saved.Copies > 0, m.building != ""
	m.mu.RUnlock()
	if known || busy || !m.allowed() {
		return
	}
	rate, err := MeasureRate(m.ctx, m.Embed, requestsPerCopy)
	if err != nil || rate <= 0 {
		return
	}
	// A second copy of the model helps where one cannot keep the graphics
	// processor busy, which is so on the faster Macs. Keep it only if it
	// earns its memory.
	copies := 1
	if sc, ok := m.Embed.(Scaler); ok && sc.Size() > 1 {
		sc.SetActive(2)
		if two, err := MeasureRate(m.ctx, m.Embed, 2*requestsPerCopy); err == nil && two > 1.15*rate {
			copies, rate = 2, two
		}
		sc.SetActive(copies)
	}
	m.mu.Lock()
	m.saved.Rate, m.saved.RateAt, m.saved.Copies = rate, time.Now(), copies
	m.saved.store(m.Dir)
	m.mu.Unlock()
}

// Remove deletes a collection's index. If the collection may still be
// indexed here, it will be built again.
func (m *Manager) Remove(book string) {
	m.mu.Lock()
	if b := m.books[book]; b != nil {
		b.Close()
		delete(m.books, book)
	}
	if s, ok := m.sources[book]; ok {
		m.state[book] = BookStatus{Book: book, Title: s.Title}
	}
	RemoveBook(m.Dir, book)
	m.mu.Unlock()
}

// Status reports progress.
func (m *Manager) Status() Status {
	st := Status{Available: m.Embed.Available()}
	if m.books == nil {
		return st
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, b := range m.state {
		b.Building = b.Book == m.building
		if src, ok := m.sources[b.Book]; ok {
			b.Item, b.Size = src.Item, src.Size
			if e, ok := m.saved.Estimates[b.Book]; ok && e.Size == src.Size {
				b.Estimate = e.Passages
			}
		}
		if b.Complete {
			b.Estimate = b.Passages
		} else if src, ok := m.sources[b.Book]; ok && (m.BuildLocally == nil || m.BuildLocally(src)) {
			st.Chosen++
			st.Left += max(b.Estimate-b.Passages, 0)
			st.Read += b.Passages
		}
		if b.Fetching = b.Book == m.fetching; b.Fetching {
			st.Fetching = b.Title
		}
		st.Books = append(st.Books, b)
		st.Passages += b.Passages
		st.Bytes += b.Bytes
		if b.Complete {
			st.Complete++
		}
		if b.Building {
			st.Building = b.Title
		}
	}
	sort.Slice(st.Books, func(i, j int) bool { return st.Books[i].Title < st.Books[j].Title })
	st.Copies = max(m.saved.Copies, 1)
	st.Rate, st.Error, st.Speed, st.Waiting = m.rate, m.lastErr, m.saved.Rate, m.waiting.Load() && m.building != ""
	return st
}

// Ready reports whether any passages are indexed and can be searched.
func (m *Manager) Ready() bool {
	if m == nil || m.books == nil || !m.Embed.Available() {
		return false
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	return len(m.books) > 0 || len(m.prev) > 0
}

// Near returns the k indexed passages nearest the question in meaning, best
// first. Only is an optional set of book names to look in.
func (m *Manager) Near(ctx context.Context, question string, k int, only map[string]bool) []Located {
	if !m.Ready() {
		return nil
	}
	vecs, err := m.Embed.Embed(ctx, []string{m.Wording.Question(question)})
	if err != nil {
		return nil
	}
	type found struct {
		Match
		src Source
	}
	var all []found
	m.mu.RLock()
	for name, b := range m.books {
		if only != nil && !only[name] {
			continue
		}
		for _, hit := range b.Search(vecs[0], k) {
			all = append(all, found{hit, m.sources[name]})
		}
	}
	// A collection being reindexed after an update is also searched through
	// its previous version's index. Passages that changed are caught later
	// by their hashes.
	for name, p := range m.prev {
		if (only == nil || only[name]) && !m.state[name].Complete {
			for _, hit := range p.index.Search(vecs[0], k) {
				all = append(all, found{hit, m.sources[name]})
			}
		}
	}
	m.mu.RUnlock()
	sort.SliceStable(all, func(i, j int) bool { return all[i].Score > all[j].Score })
	if len(all) > k {
		all = all[:k]
	}
	out := make([]Located, len(all))
	for i, f := range all {
		out[i] = Located{Article: Article{Link: f.src.link(f.Doc), Source: f.src.Title}, Position: f.Position, Hash: f.Hash}
	}
	return out
}

// Usage is the disk space the indexes and kept document text take.
func (m *Manager) Usage() int64 {
	var n int64
	filepath.Walk(m.Dir, func(_ string, fi os.FileInfo, err error) error {
		if err == nil && !fi.IsDir() {
			n += fi.Size()
		}
		return nil
	})
	return n
}
