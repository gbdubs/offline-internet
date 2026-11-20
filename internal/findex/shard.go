package findex

import (
	"bytes"
	"cmp"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"io"
	"slices"
	"strings"
	"sync"
)

// A shard is one index file. Entries are numbered best-first. Layout: magic,
// sections, table of contents as JSON, then the table's offset and the magic
// again, so a truncated file is detected immediately.
const shardMagic = "ARKIDX01"

const (
	blockTerms = 32

	maskTitle  = 1 // in the title
	maskAlias  = 2 // in an alternate name
	maskExtra  = 4 // in a heading, description or keyword
	maskFirst  = 8 // first word of the title
	maskBits   = 4
	maxShardID = 1<<(32-maskBits) - 1
)

// Kinds of entry.
const (
	KindArticle uint8 = iota
	KindPlace
	KindPDF
	KindGuide
	KindCollection
	KindPage
	KindStreet
	KindTrail
	KindFeature // a peak, campsite, water source and so on
)

// KindNames are the names used in filters and the API.
var KindNames = []string{"article", "place", "pdf", "guide", "collection", "page", "street", "trail", "feature"}

// Stored holds what can't be read back from an archive.
type Stored struct {
	Title   string `json:"t"`
	Link    string `json:"l"`
	Snippet string `json:"s,omitempty"`
	Item    string `json:"i,omitempty"`
	Source  string `json:"n,omitempty"`
	Cat     string `json:"c,omitempty"`
}

type doc struct {
	ref    uint32 // archive entry
	az     uint64
	tlen   uint8 // words in the title, ignoring common words
	kind   uint8
	imp    uint8 // importance
	size   uint8 // log-scaled article size
	lang   uint8 // index into Languages
	stored *Stored
	geo    *[2]int32 // degrees times 100,000, for articles about a place
}

// linkTable records which entries link to each entry.
type linkTable struct {
	perDoc int
	slots  []uint32 // perDoc per entry, holding id+1, lowest ids kept
	totals []uint32
}

func newLinkTable(docs, perDoc int) *linkTable {
	return &linkTable{perDoc: perDoc, slots: make([]uint32, docs*perDoc), totals: make([]uint32, docs)}
}

// add notes that from links to target, keeping the most important linkers.
func (t *linkTable) add(target, from int32) {
	n := int(t.totals[target])
	t.totals[target]++
	s := t.slots[int(target)*t.perDoc : (int(target)+1)*t.perDoc]
	v := uint32(from) + 1
	if n < t.perDoc {
		s[n] = v
		return
	}
	worst := 0
	for i, x := range s {
		if x > s[worst] {
			worst = i
		}
	}
	if v < s[worst] {
		s[worst] = v
	}
}

type shardSection struct {
	Off int64  `json:"o"`
	Len int64  `json:"l"`
	CRC uint32 `json:"c"`
}

type shardTOC struct {
	Docs     int                     `json:"docs"`
	Terms    int                     `json:"terms"`
	Sections map[string]shardSection `json:"sections"`
}

func putUvarint(b *bytes.Buffer, v uint64) {
	var tmp [binary.MaxVarintLen64]byte
	b.Write(tmp[:binary.PutUvarint(tmp[:], v)])
}

// writeShard writes docs and the (term index, doc<<bits|mask) pairs.
func writeShard(w io.Writer, docs []doc, terms []string, pairs []uint64, links ...*linkTable) (int64, error) {
	order := make([]uint32, len(terms))
	for i := range order {
		order[i] = uint32(i)
	}
	slices.SortFunc(order, func(a, b uint32) int { return strings.Compare(terms[a], terms[b]) })
	rank := make([]uint32, len(terms))
	for r, t := range order {
		rank[t] = uint32(r)
	}
	for i, p := range pairs {
		pairs[i] = uint64(rank[p>>32])<<32 | p&0xffffffff
	}
	slices.Sort(pairs)

	var post, dict, blocks bytes.Buffer
	i, written := 0, 0
	var prev string
	var scratch [4]byte
	for r, t := range order {
		term := terms[t]
		start := post.Len()
		df := 0
		last := uint64(0)
		for i < len(pairs) && pairs[i]>>32 == uint64(r) {
			v := pairs[i] & 0xffffffff
			id, mask := v>>maskBits, v&(1<<maskBits-1)
			for i+1 < len(pairs) && pairs[i+1]>>maskBits == pairs[i]>>maskBits {
				i++
				mask |= pairs[i] & (1<<maskBits - 1)
			}
			putUvarint(&post, (id-last)<<maskBits|mask)
			last = id
			df++
			i++
		}
		if df == 0 {
			continue
		}
		if written%blockTerms == 0 {
			binary.LittleEndian.PutUint32(scratch[:], uint32(dict.Len()))
			blocks.Write(scratch[:])
			putUvarint(&dict, uint64(start))
			prev = ""
		}
		shared := 0
		for shared < len(prev) && shared < len(term) && prev[shared] == term[shared] {
			shared++
		}
		putUvarint(&dict, uint64(shared))
		putUvarint(&dict, uint64(len(term)-shared))
		dict.WriteString(term[shared:])
		putUvarint(&dict, uint64(df))
		putUvarint(&dict, uint64(post.Len()-start))
		prev = term
		written++
	}

	n := len(docs)
	ref, az := make([]byte, 4*n), make([]byte, 8*n)
	tlen, kind, imp, size, langs := make([]byte, n), make([]byte, n), make([]byte, n), make([]byte, n), make([]byte, n)
	stored := map[int]*Stored{}
	for i, d := range docs {
		binary.LittleEndian.PutUint32(ref[i*4:], d.ref)
		binary.LittleEndian.PutUint64(az[i*8:], d.az)
		tlen[i], kind[i], imp[i], size[i], langs[i] = d.tlen, d.kind, d.imp, d.size, d.lang
		if d.stored != nil {
			stored[i] = d.stored
		}
	}
	var geo []byte
	for i, d := range docs {
		if d.geo != nil {
			geo = binary.LittleEndian.AppendUint32(geo, uint32(i))
			geo = binary.LittleEndian.AppendUint32(geo, uint32(d.geo[0]))
			geo = binary.LittleEndian.AppendUint32(geo, uint32(d.geo[1]))
		}
	}
	var linkIdx, linkData bytes.Buffer
	if len(links) > 0 && links[0] != nil {
		t := links[0]
		var off [4]byte
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint32(off[:], uint32(linkData.Len()))
			linkIdx.Write(off[:])
			if t.totals[i] == 0 {
				continue
			}
			ids := slices.DeleteFunc(slices.Clone(t.slots[i*t.perDoc:(i+1)*t.perDoc]), func(v uint32) bool { return v == 0 })
			slices.Sort(ids)
			putUvarint(&linkData, uint64(t.totals[i]))
			putUvarint(&linkData, uint64(len(ids)))
			last := uint32(0)
			for _, v := range ids {
				putUvarint(&linkData, uint64(v-last))
				last = v
			}
		}
		binary.LittleEndian.PutUint32(off[:], uint32(linkData.Len()))
		linkIdx.Write(off[:])
	}
	storedJSON, err := json.Marshal(stored)
	if err != nil {
		return 0, err
	}
	toc := shardTOC{Docs: n, Terms: written, Sections: map[string]shardSection{}}
	var off int64
	put := func(b []byte) error {
		_, err := w.Write(b)
		off += int64(len(b))
		return err
	}
	if err := put([]byte(shardMagic)); err != nil {
		return 0, err
	}
	for _, s := range []struct {
		name string
		b    []byte
	}{{"ref", ref}, {"az", az}, {"tlen", tlen}, {"kind", kind}, {"imp", imp}, {"size", size}, {"lang", langs},
		{"geo", geo}, {"linkx", linkIdx.Bytes()}, {"links", linkData.Bytes()}, {"blocks", blocks.Bytes()}, {"dict", dict.Bytes()}, {"post", post.Bytes()}, {"stored", storedJSON}} {
		toc.Sections[s.name] = shardSection{Off: off, Len: int64(len(s.b)), CRC: crc32.ChecksumIEEE(s.b)}
		if err := put(s.b); err != nil {
			return 0, err
		}
	}
	tocAt := off
	tb, err := json.Marshal(toc)
	if err != nil {
		return 0, err
	}
	if err := put(tb); err != nil {
		return 0, err
	}
	var tail [16]byte
	binary.LittleEndian.PutUint64(tail[:], uint64(tocAt))
	copy(tail[8:], shardMagic)
	if err := put(tail[:]); err != nil {
		return 0, err
	}
	return off, nil
}

var errBadShard = errors.New("index file is damaged")

// shard is an open index file. The columns and word list are held in memory.
type shard struct {
	r      io.ReaderAt
	toc    shardTOC
	tlen   []byte
	kind   []byte
	imp    []byte
	size   []byte
	lang   []byte
	blocks []byte
	dict   []byte
	stored map[int]*Stored

	azOnce sync.Once
	az     []byte

	geoOnce sync.Once
	geo     []byte

	gridOnce sync.Once
	grid     *geoGrid // articles with coordinates, by area, for maps

	refOnce sync.Once
	byRef   []refDoc
}

type refDoc struct{ ref, id uint32 }

// docForRef finds the entry for an archive position.
func (s *shard) docForRef(ref uint32) (uint32, bool) {
	s.refOnce.Do(func() {
		b, err := readSection(s.r, s.toc.Sections["ref"])
		if err != nil || len(b) != 4*s.toc.Docs {
			return
		}
		s.byRef = make([]refDoc, s.toc.Docs)
		for i := range s.byRef {
			s.byRef[i] = refDoc{binary.LittleEndian.Uint32(b[i*4:]), uint32(i)}
		}
		slices.SortFunc(s.byRef, func(a, b refDoc) int { return cmp.Compare(a.ref, b.ref) })
	})
	i, ok := slices.BinarySearchFunc(s.byRef, ref, func(d refDoc, v uint32) int { return cmp.Compare(d.ref, v) })
	if !ok || s.stored[int(s.byRef[i].id)] != nil {
		return 0, false
	}
	return s.byRef[i].id, true
}

// backlinks returns how many entries link to id, and the most important ones.
func (s *shard) backlinks(id uint32) (int, []uint32, error) {
	idx, data := s.toc.Sections["linkx"], s.toc.Sections["links"]
	if idx.Len == 0 || int64(id)*4+8 > idx.Len {
		return 0, nil, nil
	}
	var b [8]byte
	if _, err := s.r.ReadAt(b[:], idx.Off+int64(id)*4); err != nil {
		return 0, nil, err
	}
	from, to := int64(binary.LittleEndian.Uint32(b[:])), int64(binary.LittleEndian.Uint32(b[4:]))
	if from == to {
		return 0, nil, nil
	}
	if from > to || to > data.Len {
		return 0, nil, errBadShard
	}
	buf := make([]byte, to-from)
	if _, err := s.r.ReadAt(buf, data.Off+from); err != nil {
		return 0, nil, err
	}
	read := func() (uint64, bool) {
		v, n := binary.Uvarint(buf)
		if n <= 0 {
			return 0, false
		}
		buf = buf[n:]
		return v, true
	}
	total, ok1 := read()
	count, ok2 := read()
	if !ok1 || !ok2 {
		return 0, nil, errBadShard
	}
	out := make([]uint32, 0, count)
	cur := uint64(0)
	for ; count > 0; count-- {
		d, ok := read()
		if !ok {
			return 0, nil, errBadShard
		}
		cur += d
		if cur == 0 || cur > uint64(s.toc.Docs) {
			return 0, nil, errBadShard
		}
		out = append(out, uint32(cur-1))
	}
	return int(total), out, nil
}

func readSection(r io.ReaderAt, s shardSection) ([]byte, error) {
	b := make([]byte, s.Len)
	if _, err := r.ReadAt(b, s.Off); err != nil {
		return nil, err
	}
	if crc32.ChecksumIEEE(b) != s.CRC {
		return nil, errBadShard
	}
	return b, nil
}

func loadShard(r io.ReaderAt, size int64) (*shard, error) {
	if size < 24 {
		return nil, errBadShard
	}
	var tail [16]byte
	if _, err := r.ReadAt(tail[:], size-16); err != nil {
		return nil, err
	}
	at := int64(binary.LittleEndian.Uint64(tail[:]))
	if string(tail[8:]) != shardMagic || at < 8 || at > size-16 || size-16-at > 1<<20 {
		return nil, errBadShard
	}
	tb := make([]byte, size-16-at)
	if _, err := r.ReadAt(tb, at); err != nil {
		return nil, err
	}
	s := &shard{r: r}
	if err := json.Unmarshal(tb, &s.toc); err != nil {
		return nil, errBadShard
	}
	for name, sec := range s.toc.Sections {
		if sec.Off < 8 || sec.Len < 0 || sec.Off+sec.Len > at {
			return nil, fmt.Errorf("%w: section %s", errBadShard, name)
		}
	}
	for _, x := range []struct {
		name string
		to   *[]byte
	}{{"tlen", &s.tlen}, {"kind", &s.kind}, {"imp", &s.imp}, {"size", &s.size}, {"lang", &s.lang}, {"blocks", &s.blocks}, {"dict", &s.dict}} {
		b, err := readSection(r, s.toc.Sections[x.name])
		if err != nil {
			return nil, err
		}
		*x.to = b
	}
	n := s.toc.Docs
	if len(s.tlen) != n || len(s.kind) != n || len(s.imp) != n || len(s.size) != n || len(s.lang) != n || len(s.blocks)%4 != 0 {
		return nil, errBadShard
	}
	if b, err := readSection(r, s.toc.Sections["stored"]); err != nil {
		return nil, err
	} else if err := json.Unmarshal(b, &s.stored); err != nil {
		return nil, errBadShard
	}
	return s, nil
}

// geoCount is how many entries have coordinates.
func (s *shard) geoCount() int { return int(s.toc.Sections["geo"].Len / 12) }

// geoData is the geo section: entry, latitude and longitude, 12 bytes each.
func (s *shard) geoData() []byte {
	s.geoOnce.Do(func() {
		if s.geoCount() > 0 {
			s.geo, _ = readSection(s.r, s.toc.Sections["geo"])
		}
	})
	return s.geo
}

// geoOf returns the coordinates of an entry, if it has any.
func (s *shard) geoOf(id uint32) (lat, lon float64, ok bool) {
	g := s.geoData()
	lo, hi := 0, len(g)/12
	for lo < hi {
		mid := (lo + hi) / 2
		switch v := binary.LittleEndian.Uint32(g[mid*12:]); {
		case v < id:
			lo = mid + 1
		case v > id:
			hi = mid
		default:
			return float64(int32(binary.LittleEndian.Uint32(g[mid*12+4:]))) / 1e5,
				float64(int32(binary.LittleEndian.Uint32(g[mid*12+8:]))) / 1e5, true
		}
	}
	return 0, 0, false
}

func (s *shard) memory() int64 {
	return int64(len(s.tlen)*5 + len(s.blocks) + len(s.dict) + len(s.az))
}

func (s *shard) ref(id uint32) (uint32, error) {
	var b [4]byte
	sec := s.toc.Sections["ref"]
	if int64(id)*4+4 > sec.Len {
		return 0, errBadShard
	}
	if _, err := s.r.ReadAt(b[:], sec.Off+int64(id)*4); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(b[:]), nil
}

// azKeys loads the alphabetical keys the first time they're needed.
func (s *shard) azKeys() []byte {
	s.azOnce.Do(func() {
		if b, err := readSection(s.r, s.toc.Sections["az"]); err == nil && len(b) == 8*s.toc.Docs {
			s.az = b
		}
	})
	return s.az
}

func (s *shard) azOf(id uint32) uint64 {
	b := s.azKeys()
	if int(id)*8+8 > len(b) {
		return 0
	}
	return binary.LittleEndian.Uint64(b[id*8:])
}

// term is one word in a shard's list.
type term struct {
	df       int
	off, len int64
}

// termIter walks the word list in order. Text is valid until the next call.
type termIter struct {
	s      *shard
	block  int
	p      int
	inBlk  int
	off    int64
	text   []byte
	shared int
	t      term
}

func (s *shard) blockCount() int { return len(s.blocks) / 4 }

func (it *termIter) seekBlock(b int) bool {
	s := it.s
	if b >= s.blockCount() {
		return false
	}
	p := int(binary.LittleEndian.Uint32(s.blocks[b*4:]))
	if p >= len(s.dict) {
		return false
	}
	off, n := binary.Uvarint(s.dict[p:])
	if n <= 0 {
		return false
	}
	it.block, it.p, it.inBlk, it.off = b, p+n, 0, int64(off)
	it.text = it.text[:0]
	return true
}

func (it *termIter) next() bool {
	s := it.s
	if it.inBlk == blockTerms && !it.seekBlock(it.block+1) {
		return false
	}
	d := s.dict
	if it.p >= len(d) {
		return false
	}
	read := func() (uint64, bool) {
		v, n := binary.Uvarint(d[it.p:])
		if n <= 0 {
			return 0, false
		}
		it.p += n
		return v, true
	}
	shared, ok1 := read()
	suffix, ok2 := read()
	if !ok1 || !ok2 || int(shared) > len(it.text) || it.p+int(suffix) > len(d) {
		return false
	}
	it.text = append(it.text[:shared], d[it.p:it.p+int(suffix)]...)
	it.p += int(suffix)
	df, ok1 := read()
	plen, ok2 := read()
	if !ok1 || !ok2 {
		return false
	}
	it.shared = int(shared)
	it.t = term{df: int(df), off: it.off, len: int64(plen)}
	it.off += int64(plen)
	it.inBlk++
	return true
}

// seek positions an iterator at the block that could hold the first word >= t.
func (s *shard) seek(t string) *termIter {
	it := &termIter{s: s}
	lo, hi := 0, s.blockCount()
	for lo < hi {
		mid := (lo + hi) / 2
		probe := termIter{s: s}
		if probe.seekBlock(mid) && probe.next() && string(probe.text) <= t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	if lo > 0 {
		lo--
	}
	if !it.seekBlock(lo) {
		return nil
	}
	return it
}

func (s *shard) lookup(t string) (term, bool) {
	it := s.seek(t)
	if it == nil {
		return term{}, false
	}
	for it.next() {
		switch c := strings.Compare(string(it.text), t); {
		case c == 0:
			return it.t, true
		case c > 0:
			return term{}, false
		}
	}
	return term{}, false
}

// withPrefix calls fn for words starting with p until it returns false.
func (s *shard) withPrefix(p string, fn func(string, term) bool) {
	it := s.seek(p)
	if it == nil {
		return
	}
	for it.next() {
		w := string(it.text)
		if w < p {
			continue
		}
		if !strings.HasPrefix(w, p) || !fn(w, it.t) {
			return
		}
	}
}

// near calls fn with every word within max edits of q. When pinned, only words
// sharing q's first letter are walked, which is far faster and catches the
// great majority of typos.
func (s *shard) near(q string, max int, pinned bool, fn func(w string, dist int, t term)) {
	if len(q) == 0 || len(q) > maxToken {
		return
	}
	var it *termIter
	if pinned {
		it = s.seek(q[:1])
	} else {
		it = s.seek("\x02") // past the whole-name entries
	}
	if it == nil {
		return
	}
	ed := newEditor(q, max)
	alive := 0 // deepest prefix length known to be viable
	for it.next() {
		w := it.text
		if len(w) > 0 && w[0] < 2 {
			continue
		}
		if pinned && (len(w) == 0 || w[0] != q[0]) {
			if len(w) > 0 && w[0] > q[0] {
				return
			}
			continue
		}
		if len(w) > maxToken {
			continue
		}
		d := min(it.shared, alive)
		ok := true
		for d < len(w) {
			if ok = ed.push(d+1, w[d]); !ok {
				alive = d
				break
			}
			d++
		}
		if !ok {
			continue
		}
		alive = len(w)
		if abs(len(w)-len(q)) <= max && len(w) > 0 && ed.dist(len(w)) <= max {
			fn(string(w), ed.dist(len(w)), it.t)
		}
	}
}

func abs(a int) int {
	if a < 0 {
		return -a
	}
	return a
}

// posting is one decoded list entry.
type posting struct {
	id   uint32
	mask uint8
}

// postings reads up to limit entries of a word's list: the most important ones.
func (s *shard) postings(t term, limit int) ([]posting, error) {
	sec := s.toc.Sections["post"]
	n := t.len
	if max := int64(limit) * 6; n > max {
		n = max
	}
	if t.off < 0 || t.off+t.len > sec.Len {
		return nil, errBadShard
	}
	b := make([]byte, n)
	if _, err := s.r.ReadAt(b, sec.Off+t.off); err != nil {
		return nil, err
	}
	out := make([]posting, 0, min(t.df, limit))
	id := uint64(0)
	for p := 0; p < len(b) && len(out) < limit; {
		v, c := binary.Uvarint(b[p:])
		if c <= 0 {
			if n < t.len {
				break // cut off by the read limit
			}
			return nil, errBadShard
		}
		p += c
		id += v >> maskBits
		if id >= uint64(s.toc.Docs) {
			return nil, errBadShard
		}
		out = append(out, posting{uint32(id), uint8(v & (1<<maskBits - 1))})
	}
	return out, nil
}
