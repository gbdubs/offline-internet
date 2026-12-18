package findex

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

// ArchiveInfo describes an installed archive.
type ArchiveInfo struct {
	Path       string
	Book       string // file name without .zim, also its link name
	ItemID     string
	Item       string // the catalog title
	Category   string
	Updated    string
	Multi      bool // the item has several archives
	StreetZoom int  // native zoom for combined street maps, zero for independent archives
}

// Builtin is an entry that lives outside any archive, such as a guide.
type Builtin struct {
	Stored
	Kind  uint8
	Extra string // searchable words that aren't shown
	Boost uint8
	Part  bool // match printed sizes as complete markings
}

// Hooks connect the index to the rest of Ark.
type Hooks struct {
	Archives func() []ArchiveInfo
	Builtins func() []Builtin
	// Busy reports that downloads or copies need the drive.
	Busy func() bool
	// SpareBytes is the room indexes may use, after promised downloads.
	SpareBytes func() int64
	// Deep reports whether articles may be read for headings.
	Deep func() bool
}

// Status summarizes indexing for the interface.
type Status struct {
	Archives int      `json:"archives"`
	Ready    int      `json:"ready"`
	Deep     int      `json:"deep"`
	Bytes    int64    `json:"bytes"`
	Docs     int      `json:"docs"`
	Building string   `json:"building,omitempty"`
	Stage    string   `json:"stage,omitempty"`
	Progress float64  `json:"progress,omitempty"`
	Paused   string   `json:"paused,omitempty"`
	Failed   []string `json:"failed,omitempty"`

	// The pass under way: "names" gives every archive an index, then
	// "headings" reads each one in full. Left is the size of the archives
	// still to do in it, counting the one being built, whose size is Size.
	Pass      string `json:"pass,omitempty"`
	PassLeft  int64  `json:"passLeft,omitempty"`
	PassCount int    `json:"passCount,omitempty"`
	Size      int64  `json:"size,omitempty"`
}

type archiveIndex struct {
	info   ArchiveInfo
	man    *Manifest
	dir    string
	zim    *zim.Archive
	shards []*openShard

	listOnce sync.Once
	list     []listed // entries in title order, for browsing

	gridOnce sync.Once
	grid     *placesGrid // a places set's points, for maps
}

func (a *archiveIndex) label() string {
	if a.info.Multi && a.man != nil && a.man.Title != "" {
		return a.man.Title
	}
	if a.info.Item != "" {
		return a.info.Item
	}
	if a.man != nil && a.man.Title != "" {
		return a.man.Title
	}
	return a.info.Book
}

func (a *archiveIndex) close() {
	if a.zim != nil {
		a.zim.Close()
	}
	for _, s := range a.shards {
		if s.f != nil {
			s.f.Close()
		}
		if s.streets != nil {
			s.streets.f.Close()
		}
	}
}

// openShard is a shard belonging to an archive (or to the built-in entries).
type openShard struct {
	s     *shard
	f     *os.File
	owner *archiveIndex
	onErr func(error)

	streets *streetDB // set on a map archive's street index
	parts   bool      // in-memory parts reference
}

// fail reports damage. Other read errors, such as a drive being ejected, say
// nothing about the index and must never cost anyone a rebuild.
func (o *openShard) fail(err error) {
	if o.onErr != nil && errors.Is(err, errBadShard) {
		o.onErr(err)
	}
}

// weight nudges kinds of result. Place names are numerous and matched only by
// name, so they shouldn't crowd out articles on a general query.
func (o *openShard) weight(kind uint8) float64 {
	switch kind {
	case KindPlace:
		return 0.7
	case KindStreet:
		return 0.6
	case KindTrail:
		return 0.65
	case KindFeature:
		return 0.7
	case KindGuide:
		return 1.1
	case KindCollection:
		return 1.15
	case KindPage:
		return 1.1
	case KindPDF:
		return 1.05
	}
	return 1
}

// Manager keeps the indexes current and answers searches.
type Manager struct {
	Dir   string
	hooks Hooks
	roads tileCache // decoded map tiles, for routes

	mu       sync.RWMutex
	indexes  map[string]*archiveIndex
	indexGen int       // counts changes to indexes
	links    linkCache // web addresses Ark can answer
	builtin  *archiveIndex
	status   Status
	failures map[string]time.Time

	wake   chan struct{}
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
	once   sync.Once

	cacheMu sync.Mutex
	cache   map[string]*Response
	cacheQ  []string

	synMu sync.RWMutex
	syn   *Synonyms
}

// NewManager prepares a manager. Call Start to begin indexing.
func NewManager(dir string, h Hooks) *Manager {
	ctx, cancel := context.WithCancel(context.Background())
	return &Manager{Dir: dir, hooks: h, indexes: map[string]*archiveIndex{}, failures: map[string]time.Time{},
		wake: make(chan struct{}, 1), ctx: ctx, cancel: cancel, cache: map[string]*Response{}}
}

// SetSynonyms installs the curated word groups.
func (m *Manager) SetSynonyms(s *Synonyms) {
	m.synMu.Lock()
	m.syn = s
	m.synMu.Unlock()
}

// Start loads existing indexes and begins background work.
func (m *Manager) Start() {
	m.once.Do(func() {
		m.wg.Add(1)
		go m.loop()
	})
}

// Kick asks for the library to be checked soon.
func (m *Manager) Kick() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Close stops work and releases every file, so a drive can be ejected.
func (m *Manager) Close() {
	m.cancel()
	m.wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range m.indexes {
		a.close()
	}
	m.indexes = map[string]*archiveIndex{}
}

func (m *Manager) setStatus(fn func(*Status)) {
	m.mu.Lock()
	fn(&m.status)
	m.mu.Unlock()
}

// Status returns the current state of indexing.
func (m *Manager) Status() Status {
	m.mu.RLock()
	defer m.mu.RUnlock()
	st := m.status
	st.Ready, st.Deep, st.Bytes, st.Docs = 0, 0, 0, 0
	for _, a := range m.indexes {
		st.Ready++
		if a.man.Deep {
			st.Deep++
		}
		st.Bytes += a.man.Bytes
		st.Docs += a.man.Docs
	}
	return st
}

// ItemUsage is what one library item adds to the search index.
type ItemUsage struct {
	Bytes    int64 `json:"bytes"`
	Docs     int   `json:"docs"`
	Archives int   `json:"archives"`
	Deep     bool  `json:"deep,omitempty"` // every archive has headings or streets
}

// Usage sums the ready indexes by library item, for seeing what search costs.
func (m *Manager) Usage() map[string]ItemUsage {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := map[string]ItemUsage{}
	for _, a := range m.indexes {
		id := a.info.ItemID
		if id == "" {
			id = a.info.Book
		}
		u, seen := out[id]
		u.Bytes += a.man.Bytes
		u.Docs += a.man.Docs
		u.Archives++
		u.Deep = a.man.Deep && (u.Deep || !seen)
		out[id] = u
	}
	return out
}

func (m *Manager) loop() {
	defer m.wg.Done()
	t := time.NewTicker(45 * time.Second)
	defer t.Stop()
	for {
		m.refreshBuiltin()
		more := m.step()
		if m.ctx.Err() != nil {
			return
		}
		if more {
			continue
		}
		select {
		case <-m.ctx.Done():
			return
		case <-m.wake:
		case <-t.C:
		}
	}
}

func (m *Manager) archiveDir(book string) string { return filepath.Join(m.Dir, book) }

func readManifest(dir string) *Manifest {
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		return nil
	}
	var mf Manifest
	if json.Unmarshal(b, &mf) != nil || mf.Schema != SchemaVersion {
		return nil
	}
	return &mf
}

func (m *Manager) open(info ArchiveInfo, dir string, mf *Manifest) (*archiveIndex, error) {
	var za *zim.Archive
	if !isPlacesSet(info.Path) {
		var err error
		if za, err = zim.Open(info.Path); err != nil {
			return nil, err
		}
	}
	a := &archiveIndex{info: info, man: mf, dir: dir, zim: za}
	book := info.Book
	files := append([]string(nil), mf.Shards...)
	for _, n := range mf.Streets {
		files = append(files, n+".idx")
	}
	for i, name := range files {
		f, err := os.Open(filepath.Join(dir, filepath.Base(name)))
		if err != nil {
			a.close()
			return nil, err
		}
		fi, err := f.Stat()
		if err != nil {
			f.Close()
			a.close()
			return nil, err
		}
		s, err := loadShard(f, fi.Size())
		if err != nil {
			f.Close()
			a.close()
			return nil, err
		}
		o := &openShard{s: s, f: f, owner: a}
		o.onErr = func(err error) { m.shardFailed(book, err) }
		a.shards = append(a.shards, o)
		if i >= len(mf.Shards) {
			db, err := openStreetDB(filepath.Join(dir, filepath.Base(strings.TrimSuffix(name, ".idx")+".dat")))
			if err != nil {
				a.close()
				return nil, err
			}
			o.streets = db
		}
	}
	return a, nil
}

// shardFailed drops an index that can't be read, so it gets rebuilt.
func (m *Manager) shardFailed(book string, err error) {
	if _, statErr := os.Stat(m.Dir); statErr != nil || m.ctx.Err() != nil {
		return // the drive is gone, not the index
	}
	log.Printf("search index for %s: %v", book, err)
	m.mu.Lock()
	a := m.indexes[book]
	delete(m.indexes, book)
	m.indexGen++
	m.mu.Unlock()
	if a != nil {
		os.RemoveAll(a.dir)
		time.AfterFunc(30*time.Second, a.close)
		m.Kick()
	}
}

// step brings one archive up to date, reporting whether more work remains.
func (m *Manager) step() bool {
	archives := m.hooks.Archives()
	want := map[string]ArchiveInfo{}
	for _, a := range archives {
		want[a.Book] = a
	}
	m.setStatus(func(s *Status) { s.Archives = len(archives) })
	m.removeStale(want)
	slices.SortFunc(archives, func(a, b ArchiveInfo) int {
		fa, _ := os.Stat(a.Path)
		fb, _ := os.Stat(b.Path)
		if fa == nil || fb == nil {
			return 0
		}
		return int(min(max(fa.Size()-fb.Size(), -1), 1)) // small archives first
	})
	deep := m.hooks.Deep == nil || m.hooks.Deep()
	// First load what exists, then give everything a names index, then deepen.
	var names, deeper []ArchiveInfo
	sizes := map[string]int64{}
	for _, info := range archives {
		dir := m.archiveDir(info.Book)
		mf := readManifest(dir)
		fi, err := os.Stat(info.Path)
		if err != nil {
			continue
		}
		if mf != nil && mf.Size != fi.Size() {
			mf = nil
		}
		sizes[info.Book] = fi.Size()
		m.mu.RLock()
		cur := m.indexes[info.Book]
		m.mu.RUnlock()
		if mf != nil && (cur == nil || cur.man.Deep != mf.Deep) {
			if a, err := m.open(info, dir, mf); err == nil {
				m.install(info.Book, a)
				cur = a
			} else {
				log.Printf("search index for %s: %v", info.Book, err)
				os.RemoveAll(dir)
				mf = nil
			}
		}
		switch {
		case mf == nil:
			names = append(names, info)
		case deep && !mf.Deep:
			deeper = append(deeper, info)
		}
	}
	pass := func(name string, list []ArchiveInfo) {
		var left int64
		for _, a := range list {
			left += sizes[a.Book]
		}
		m.setStatus(func(s *Status) { s.Pass, s.PassLeft, s.PassCount = name, left, len(list) })
	}
	switch {
	case len(names) > 0:
		pass("names", names)
	case deep && len(deeper) > 0:
		pass("headings", deeper)
	default:
		pass("", nil)
	}
	try := func(list []ArchiveInfo, d bool) bool {
		for _, info := range list {
			m.mu.RLock()
			t, failed := m.failures[info.Book]
			m.mu.RUnlock()
			if failed && time.Since(t) < 30*time.Minute {
				continue
			}
			return m.build(info, d)
		}
		return false
	}
	if try(names, false) {
		return true
	}
	if m.hooks.Busy != nil && m.hooks.Busy() {
		// Reading whole archives would slow downloads, so headings wait.
		if len(deeper) > 0 {
			m.setStatus(func(s *Status) { s.Paused = "Section headings will be added when downloads finish." })
		}
		return false
	}
	m.setStatus(func(s *Status) { s.Paused = "" })
	return try(deeper, true)
}

func (m *Manager) install(book string, a *archiveIndex) {
	m.mu.Lock()
	old := m.indexes[book]
	m.indexes[book] = a
	m.indexGen++
	m.mu.Unlock()
	m.clearCache()
	if old != nil {
		time.AfterFunc(30*time.Second, old.close) // searches may still be using it
	}
}

func (m *Manager) removeStale(want map[string]ArchiveInfo) {
	m.mu.Lock()
	var drop []*archiveIndex
	for book, a := range m.indexes {
		if _, ok := want[book]; !ok {
			drop = append(drop, a)
			delete(m.indexes, book)
			m.indexGen++
		}
	}
	m.mu.Unlock()
	for _, a := range drop {
		a.close()
	}
	if len(drop) > 0 {
		m.clearCache()
	}
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() || strings.HasPrefix(n, "._") {
			continue
		}
		book := strings.TrimSuffix(strings.TrimSuffix(n, ".build"), ".old")
		if _, ok := want[book]; !ok || n != book {
			os.RemoveAll(filepath.Join(m.Dir, n))
		}
	}
}

// pace yields the drive: indexing never competes hard with downloads.
func (m *Manager) pace(last *time.Time) {
	if m.hooks.Busy == nil || !m.hooks.Busy() {
		return
	}
	if d := time.Since(*last); d > 0 {
		select {
		case <-time.After(min(d, 200*time.Millisecond)):
		case <-m.ctx.Done():
		}
	}
	*last = time.Now()
}

func (m *Manager) build(info ArchiveInfo, deep bool) bool {
	fi, err := os.Stat(info.Path)
	if err != nil {
		return false
	}
	need := EstimateBytes(fi.Size(), 0, deep && strings.HasPrefix(info.Book, "maps_"))
	if m.hooks.SpareBytes != nil && m.hooks.SpareBytes() < need {
		m.setStatus(func(s *Status) { s.Paused = "Not enough free space to index everything yet." })
		return false
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return false
	}
	stage := "Names"
	if deep {
		stage = "Headings"
		if strings.HasPrefix(info.Book, "maps_") {
			stage = "Streets"
		}
	}
	var size int64
	if fi, err := os.Stat(info.Path); err == nil {
		size = fi.Size()
	}
	m.setStatus(func(s *Status) { s.Building, s.Stage, s.Progress, s.Size = info.Book, stage, 0, size })
	defer m.setStatus(func(s *Status) { s.Building, s.Stage, s.Progress, s.Size = "", "", 0, 0 })
	tmp := m.archiveDir(info.Book) + ".build"
	os.RemoveAll(tmp)
	last := time.Now()
	var mf *Manifest
	if isPlacesSet(info.Path) {
		mf, err = BuildPlaces(m.ctx, info.Path, tmp)
	} else {
		mf, err = BuildArchive(m.ctx, info.Path, tmp, BuildOptions{Deep: deep,
			Pace:     func() { m.pace(&last) },
			Progress: func(f float64) { m.setStatus(func(s *Status) { s.Progress = f }) }})
	}
	if err != nil {
		os.RemoveAll(tmp)
		if m.ctx.Err() == nil {
			log.Printf("search index for %s: %v", info.Book, err)
			m.noteFailure(info.Book)
			m.setStatus(func(s *Status) {
				if !slices.Contains(s.Failed, info.Book) {
					s.Failed = append(s.Failed, info.Book)
				}
			})
		}
		return true
	}
	m.mu.Lock()
	delete(m.failures, info.Book)
	m.mu.Unlock()
	final := m.archiveDir(info.Book)
	old := final + ".old"
	os.RemoveAll(old)
	if _, err := os.Stat(final); err == nil {
		if err := os.Rename(final, old); err != nil {
			os.RemoveAll(tmp)
			return false
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		os.Rename(old, final)
		return false
	}
	a, err := m.open(info, final, mf)
	if err != nil {
		log.Printf("search index for %s: %v", info.Book, err)
		os.RemoveAll(final)
		m.noteFailure(info.Book)
		return true
	}
	m.install(info.Book, a)
	time.AfterFunc(40*time.Second, func() { os.RemoveAll(old) })
	m.setStatus(func(s *Status) {
		s.Failed = slices.DeleteFunc(s.Failed, func(b string) bool { return b == info.Book })
	})
	return true
}

// Rebuild discards every index and starts again.
func (m *Manager) Rebuild() {
	m.mu.Lock()
	olds := m.indexes
	m.indexes = map[string]*archiveIndex{}
	m.status.Failed = nil
	m.failures = map[string]time.Time{}
	m.mu.Unlock()
	for book, a := range olds {
		a := a
		os.RemoveAll(m.archiveDir(book))
		time.AfterFunc(30*time.Second, a.close)
	}
	m.clearCache()
	m.Kick()
}

func (m *Manager) noteFailure(book string) {
	m.mu.Lock()
	m.failures[book] = time.Now()
	m.mu.Unlock()
}

// CleanTitle removes a site name repeated at the end of an archive's titles.
func (m *Manager) CleanTitle(book, title string) string {
	m.mu.RLock()
	a := m.indexes[book]
	m.mu.RUnlock()
	if a == nil {
		return title
	}
	return stripSuffix(title, a.man.Suffixes)
}

// memReader serves an in-memory shard.
type memReader struct{ b *bytes.Reader }

func (r memReader) ReadAt(p []byte, off int64) (int, error) { return r.b.ReadAt(p, off) }

func (m *Manager) refreshBuiltin() {
	if m.hooks.Builtins == nil {
		return
	}
	items := m.hooks.Builtins()
	sum, _ := json.Marshal(items)
	key := fmt.Sprintf("%d-%x", len(sum), hashBytes(sum))
	m.mu.RLock()
	same := m.builtin != nil && m.builtin.man.Archive == key
	m.mu.RUnlock()
	if same {
		return
	}
	// Parts need their own reading of measurements. Leave archive and other
	// built-in searches on the normal query plan.
	a := &archiveIndex{info: ArchiveInfo{ItemID: "ark", Item: "Ark", Category: "ark"}, man: &Manifest{Archive: key, Title: "Ark"}}
	for _, parts := range []bool{false, true} {
		sh, err := builtinShard(items, parts)
		if err != nil {
			return
		}
		if sh != nil {
			a.shards = append(a.shards, &openShard{s: sh, owner: a, parts: parts})
		}
	}
	m.mu.Lock()
	m.builtin = a
	m.mu.Unlock()
	m.clearCache()
}

func builtinShard(items []Builtin, parts bool) (*shard, error) {
	docs := make([]doc, 0, len(items))
	sink := newSink()
	for j := range items {
		it := &items[j]
		if it.Part != parts {
			continue
		}
		i := int32(len(docs))
		st := it.Stored
		toks := Tokenize(st.Title)
		docs = append(docs, doc{az: azKey(Fold(st.Title)), tlen: uint8(min(titleStats(toks), 255)), kind: it.Kind, imp: 120 + it.Boost, stored: &st})
		sink.addName(toks, i, maskTitle)
		if parts {
			indexPartSizes(sink, st.Title, i, maskTitle)
			indexPartSizes(sink, it.Extra, i, maskExtra)
		}
		for _, t := range Tokenize(it.Extra) {
			if !IsStop(t.Text) && len(t.Text) > 1 {
				sink.add(t.Text, i, maskExtra)
			}
		}
	}
	if len(docs) == 0 {
		return nil, nil
	}
	var buf bytes.Buffer
	n, err := writeShard(&buf, docs, sink.terms, sink.pairs)
	if err != nil {
		return nil, err
	}
	return loadShard(memReader{bytes.NewReader(buf.Bytes())}, n)
}

func hashBytes(b []byte) uint64 {
	h := uint64(14695981039346656037)
	for _, c := range b {
		h = (h ^ uint64(c)) * 1099511628211
	}
	return h
}

func (m *Manager) clearCache() {
	m.cacheMu.Lock()
	m.cache = map[string]*Response{}
	m.cacheQ = nil
	m.cacheMu.Unlock()
}

// MatchSources resolves what someone typed after in: to "book|item" keys: an
// exact id, a category, or words in a title or archive name.
func (m *Manager) MatchSources(values []string) map[string]bool {
	if len(values) == 0 {
		return nil
	}
	out := map[string]bool{}
	m.mu.RLock()
	defer m.mu.RUnlock()
	all := make([]*archiveIndex, 0, len(m.indexes)+1)
	for _, a := range m.indexes {
		all = append(all, a)
	}
	if m.builtin != nil {
		all = append(all, m.builtin)
	}
	for _, raw := range values {
		v := Fold(strings.TrimSpace(raw))
		if v == "" {
			continue
		}
		exact := false
		for _, a := range all {
			if Fold(a.info.ItemID) == v || Fold(a.info.Category) == v || Fold(a.info.Book) == v {
				out[a.info.Book+"|"+a.info.ItemID] = true
				exact = true
			}
		}
		if exact {
			continue
		}
		for _, a := range all {
			hay := Fold(a.label() + " " + a.info.Item + " " + a.info.ItemID + " " + a.info.Book + " " + a.info.Category)
			if strings.Contains(hay, v) {
				out[a.info.Book+"|"+a.info.ItemID] = true
			}
		}
	}
	return out
}

// MatchStored reports whether an entry outside the archives (a guide, a
// document) matches any of the values given to in: or -in:.
func MatchStored(values []string, item, cat, source string) bool {
	for _, raw := range values {
		v := Fold(strings.TrimSpace(raw))
		if v != "" && (Fold(item) == v || Fold(cat) == v || strings.Contains(Fold(source+" "+item), v)) {
			return true
		}
	}
	return false
}

func storedLabel(st *Stored) string {
	switch st.Item {
	case "guides":
		return "Learning guides"
	case "ark":
		return "Ark"
	}
	return st.Source
}

// Search runs a query against the index.
func (m *Manager) Search(ctx context.Context, q *Query, opt Options) *Response {
	key := ""
	if !opt.Live && opt.Near == nil {
		b, _ := json.Marshal([]any{q.Raw, q.Text, q.In, q.Not, q.Types, q.NotTypes, q.Sort, q.Match, q.Lang, opt.Limit, opt.Offset})
		key = string(b)
		m.cacheMu.Lock()
		r := m.cache[key]
		m.cacheMu.Unlock()
		if r != nil {
			c := *r
			c.Millis = 0
			return &c
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	in := m.MatchSources(q.In)
	not := m.MatchSources(q.Not)
	var shards []*openShard
	m.mu.RLock()
	all := make([]*archiveIndex, 0, len(m.indexes)+1)
	for _, a := range m.indexes {
		all = append(all, a)
	}
	if m.builtin != nil {
		all = append(all, m.builtin)
	}
	m.mu.RUnlock()
	for _, a := range all {
		k := a.info.Book + "|" + a.info.ItemID
		if a.info.Book != "" && ((in != nil && !in[k]) || not[k]) {
			continue
		}
		shards = append(shards, a.shards...)
	}
	if len(q.In) > 0 || len(q.Not) > 0 {
		opt.allowStored = func(st *Stored) bool {
			if len(q.In) > 0 && !MatchStored(q.In, st.Item, st.Cat, st.Source) {
				return false
			}
			return !MatchStored(q.Not, st.Item, st.Cat, st.Source)
		}
	}
	resp := searchShards(ctx, q, shards, opt, m.hydrate)
	// A curated synonym rescues searches that found little under their own words.
	if !opt.Live && q.Match != "exact" && resp.Total < 5 && !resp.exactPart {
		m.synMu.RLock()
		syn := m.syn
		m.synMu.RUnlock()
		if alt := syn.Rewrite(q.Text); alt != "" {
			q2 := *q
			parsed := ParseQuery(alt)
			q2.Terms, q2.Text = append(parsed.Terms, negatives(q)...), alt
			r2 := searchShards(ctx, &q2, shards, opt, m.hydrate)
			if r2.Total > resp.Total {
				r2.Synonym = alt
				r2.Millis += resp.Millis
				resp = r2
			}
		}
	}
	if key != "" && ctx.Err() == nil {
		m.cacheMu.Lock()
		if len(m.cacheQ) >= 128 {
			delete(m.cache, m.cacheQ[0])
			m.cacheQ = m.cacheQ[1:]
		}
		m.cache[key] = resp
		m.cacheQ = append(m.cacheQ, key)
		m.cacheMu.Unlock()
	}
	return resp
}

// HasStreets reports whether a map archive's street names are searchable.
func (m *Manager) HasStreets(book string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()
	a := m.indexes[book]
	if a != nil && a.info.StreetZoom > 0 {
		for _, other := range m.indexes {
			if other.info.StreetZoom > 0 && len(other.man.Streets) > 0 {
				return true
			}
		}
	}
	return a != nil && len(a.man.Streets) > 0
}

func negatives(q *Query) []QTerm {
	var out []QTerm
	for _, t := range q.Terms {
		if t.Neg {
			out = append(out, t)
		}
	}
	return out
}

func stripSuffix(n string, suffixes []string) string {
	for _, s := range suffixes {
		if strings.HasSuffix(n, s) && len(n) > len(s) {
			return strings.TrimSpace(n[:len(n)-len(s)])
		}
	}
	return n
}

// hydrate turns a hit into something to show, reading its name from the archive.
func (m *Manager) hydrate(h *hit) (*Result, error) {
	a := h.s.owner
	s := h.s.s
	r := &Result{Kind: KindNames[min(int(s.kind[h.id]), len(KindNames)-1)], Item: a.info.ItemID, Source: a.label(), Category: a.info.Category,
		Book: a.info.Book, Updated: a.info.Updated}
	if l := s.lang[h.id]; l != langEnglish {
		r.Lang = langCode(l)
	}
	if h.s.streets != nil {
		return m.hydrateStreet(h, r)
	}
	if sz := s.size[h.id]; sz > 0 {
		r.Size = int(pow2(float64(sz) / 10))
	}
	if st := s.stored[int(h.id)]; st != nil {
		r.Title, r.Snippet = st.Title, st.Snippet
		if st.Source != "" {
			r.Source = st.Source
		}
		if st.Item != "" {
			r.Item = st.Item
		}
		if st.Cat != "" {
			r.Category = st.Cat
		}
		r.Link = st.Link
		if a.info.Book != "" && !strings.HasPrefix(st.Link, "/") && !strings.HasPrefix(st.Link, "#") {
			r.Link = "/kiwix/content/" + a.info.Book + "/" + escapeZimURL(st.Link)
		}
		return r, nil
	}
	if a.zim == nil {
		return nil, errBadShard
	}
	idx, err := s.ref(h.id)
	if err != nil {
		return nil, err
	}
	e, err := a.zim.Entry(idx)
	if err != nil {
		return nil, err
	}
	r.Title = stripSuffix(e.Name(), a.man.Suffixes)
	r.Link = "/kiwix/content/" + a.info.Book + "/" + escapeZimURL(e.URL)
	if s.kind[h.id] == KindPlace {
		if page, err := a.zim.Content(e); err == nil {
			if lat, lon, zoom, ok := zim.MapSpot(page); ok {
				r.Lat, r.Lon, r.Zoom = lat, lon, min(max(zoom, 10), 14)
				r.Link = mapLink(a.info.Book, lat, lon, r.Zoom)
				r.Snippet = coordText(lat, lon)
			}
		}
	}
	return r, nil
}

func pow2(x float64) float64 {
	v := 1.0
	for x >= 1 {
		v *= 2
		x--
	}
	return v * (1 + 0.6931*x)
}
