package findex

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"html"
	"math"
	"math/bits"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

// SchemaVersion changes whenever existing indexes must be rebuilt.
const SchemaVersion = 5

const (
	maxShardDocs   = 4_000_000
	maxDocWords    = 48 // extra words kept per article
	maxHeadingText = 120
)

// Manifest describes one archive's finished index.
type Manifest struct {
	Schema   int      `json:"schema"`
	Archive  string   `json:"archive"`
	Size     int64    `json:"size"`
	Title    string   `json:"title"`
	Deep     bool     `json:"deep"`
	Docs     int      `json:"docs"`
	Aliases  int      `json:"aliases"`
	Terms    int      `json:"terms"`
	Bytes    int64    `json:"bytes"`
	Suffixes []string `json:"suffixes,omitempty"`
	Shards   []string `json:"shards"`
	Streets  []string `json:"streets,omitempty"`
	Subpages bool     `json:"subpages,omitempty"` // translations stored as Page/xx
	Seconds  float64  `json:"seconds"`
}

// BuildOptions control one build.
type BuildOptions struct {
	Deep bool // also read articles for headings, lead names and sizes
	// Pace is called often. It may sleep to yield the drive to other work.
	Pace func()
	// Progress reports completion from 0 to 1.
	Progress func(float64)
}

type buildDoc struct {
	index     uint32
	cluster   uint32
	blob      uint32
	az        uint64
	key       uint64
	redirects uint32
	urlLen    uint16
	tlen      uint8
	kind      uint8
	penalty   uint8
	lang      uint8
	id        int32 // shard-local number, -1 when dropped
	shard     int16
}

type redirect struct {
	from, to uint32
	key      uint64
}

type builder struct {
	a        *zim.Archive
	opt      BuildOptions
	suffixes []string
	isMap    bool
	webStyle bool // crawled sites, whose URLs begin with a host name
	front    map[uint32]struct{}
	docs     []buildDoc
	byIndex  []int32 // docs ordered by archive index
	redirs   []redirect
	stored   []*buildStored
	baseLang uint8
	subpages bool
}

type buildStored struct {
	s     Stored
	extra string
	kind  uint8
	boost uint8
}

var hexName = regexp.MustCompile(`^[0-9a-f]{16,}$`)

func (b *builder) pace() {
	if b.opt.Pace != nil {
		b.opt.Pace()
	}
}

func (b *builder) progress(f float64) {
	if b.opt.Progress != nil {
		b.opt.Progress(f)
	}
}

func contentNS(ns byte) bool { return ns == 'C' || ns == 'A' }

func isPDF(m string) bool  { return strings.HasPrefix(m, "application/pdf") }
func isHTML(m string) bool { return strings.HasPrefix(m, "text/html") }

// classify decides whether an entry is something people would search for.
func (b *builder) classify(e *zim.Entry) (kind uint8, keep bool) {
	if !contentNS(e.Namespace) {
		return 0, false
	}
	u := e.URL
	if b.isMap {
		return KindPlace, strings.HasPrefix(u, "search/") && isHTML(e.Mime)
	}
	if strings.HasPrefix(u, "_mw_/") || strings.HasPrefix(u, "vendors/") {
		return 0, false
	}
	switch {
	case isPDF(e.Mime):
		n := strings.ToLower(zim.NameFromURL(u))
		return KindPDF, n != "" && !hexName.MatchString(n)
	case isHTML(e.Mime):
		if strings.HasPrefix(u, "_assets_/") {
			return 0, false
		}
		if b.webStyle && strings.TrimSpace(e.Title) == "" {
			return 0, false
		}
		if b.front != nil {
			if _, ok := b.front[e.Index]; !ok {
				return 0, false
			}
		}
		return KindArticle, true
	}
	return 0, false
}

func (b *builder) name(e *zim.Entry) string {
	n := e.Name()
	for _, s := range b.suffixes {
		if strings.HasSuffix(n, s) && len(n) > len(s) {
			return strings.TrimSpace(n[:len(n)-len(s)])
		}
	}
	return n
}

// findSuffixes spots site names repeated at the end of page titles, such as
// "Earthquakes | Ready.gov", so they neither pollute search nor the display.
func findSuffixes(titles []string) []string {
	counts := map[string]int{}
	for _, t := range titles {
		for _, sep := range []string{" | ", ": ", " - ", " – ", " — "} {
			if i := strings.LastIndex(t, sep); i > 0 {
				if tail := t[i+len(sep):]; len(tail) >= 3 && len(strings.Fields(tail)) <= 6 {
					counts[t[i:]]++
				}
			}
		}
	}
	need := max(8, len(titles)/40)
	var out []string
	for s, c := range counts {
		if c >= need {
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return len(out[i]) > len(out[j]) })
	if len(out) > 12 {
		out = out[:12]
	}
	return out
}

// scan walks entries, skipping straight to place names in map archives, which
// otherwise hold tens of millions of map tiles.
func (b *builder) scan(ctx context.Context, fn func(*zim.Entry) bool) error {
	n := 0
	wrap := func(e *zim.Entry) bool {
		if n++; n%65536 == 0 {
			if ctx.Err() != nil {
				return false
			}
			b.pace()
		}
		return fn(e)
	}
	var err error
	if b.isMap {
		err = b.a.ScanPrefix('C', "search/", wrap)
	} else {
		err = b.a.Scan(wrap)
	}
	if err != nil {
		return err
	}
	return ctx.Err()
}

func (b *builder) prepare(ctx context.Context) error {
	base := filepath.Base(b.a.Path)
	b.isMap = strings.HasPrefix(base, "maps_")
	if b.isMap {
		return nil
	}
	// Sample the archive to learn its conventions.
	var titles []string
	hosts, html := 0, 0
	stride := max(1, int(b.a.Count)/60000)
	var i int
	err := b.a.Scan(func(e *zim.Entry) bool {
		i++
		if i%stride != 0 || !contentNS(e.Namespace) || !isHTML(e.Mime) {
			return i < 2_000_000 && ctx.Err() == nil
		}
		html++
		if first, _, ok := strings.Cut(e.URL, "/"); ok && strings.Contains(first, ".") {
			hosts++
		}
		if t := strings.TrimSpace(e.Title); t != "" {
			titles = append(titles, t)
		}
		return len(titles) < 30000
	})
	if err != nil {
		return err
	}
	b.webStyle = html > 0 && hosts*2 > html
	b.suffixes = findSuffixes(titles)
	if fa := b.a.FrontArticles(); len(fa) > 1 {
		b.front = make(map[uint32]struct{}, len(fa))
		for _, v := range fa {
			b.front[v] = struct{}{}
		}
	}
	return ctx.Err()
}

func titleStats(toks []Token) (tlen int) {
	for _, t := range toks {
		if !t.Extra && !IsStop(t.Text) {
			tlen++
		}
	}
	if tlen == 0 { // "The Who": only common words, so they all count
		for _, t := range toks {
			if !t.Extra {
				tlen++
			}
		}
	}
	return tlen
}

func penaltyFor(name, url string, kind uint8) uint8 {
	p := 0
	l := strings.ToLower(name)
	if strings.HasPrefix(l, "list of ") || strings.HasPrefix(l, "index of ") || strings.HasPrefix(l, "outline of ") {
		p += 30
	}
	if strings.HasSuffix(l, "(disambiguation)") {
		p += 50
	}
	if strings.Contains(name, "/") {
		p += 25
	}
	if strings.HasPrefix(url, "_assets_/") {
		p += 60
	}
	p += min(strings.Count(url, "/")*3, 24)
	if kind == KindPDF {
		p += 10
	}
	return uint8(min(p, 200))
}

func (b *builder) collect(ctx context.Context) error {
	seen := map[uint64]int32{} // duplicate pages in crawled sites
	type candidate struct {
		doc  int32
		lang uint8
		base uint64
	}
	var candidates []candidate
	err := b.scan(ctx, func(e *zim.Entry) bool {
		if e.IsRedirect {
			if contentNS(e.Namespace) && !b.isMap {
				b.redirs = append(b.redirs, redirect{e.Index, e.Redirect, tokensKey(Tokenize(b.name(e)))})
			}
			return true
		}
		kind, keep := b.classify(e)
		if !keep {
			return true
		}
		name := b.name(e)
		toks := Tokenize(name)
		if len(toks) == 0 {
			return true
		}
		folded := Fold(name)
		d := buildDoc{index: e.Index, cluster: e.Cluster, blob: e.Blob, az: azKey(folded), key: tokensKey(toks), kind: kind,
			urlLen: uint16(min(len(e.URL), 65535)), tlen: uint8(min(titleStats(toks), 255)), penalty: penaltyFor(name, e.URL, kind), id: -1}
		if b.webStyle {
			h := fnv.New64a()
			h.Write([]byte(folded))
			k := h.Sum64()
			if old, dup := seen[k]; dup {
				if b.docs[old].urlLen <= d.urlLen {
					return true
				}
				b.docs[old].kind = 255 // superseded by the shorter address
			}
			seen[k] = int32(len(b.docs))
		}
		d.lang = b.baseLang
		if !b.isMap {
			if l := pathLang(e.URL); l != langEnglish {
				d.lang = l
			} else if l := scriptLang(name); l != langEnglish {
				d.lang = l
			} else if l, base := subpageLang(e.URL, name); l != langEnglish {
				candidates = append(candidates, candidate{int32(len(b.docs)), l, tokensKey(Tokenize(base))})
			}
		}
		b.docs = append(b.docs, d)
		return true
	})
	if err != nil {
		return err
	}
	// "Page/es" is a translation only if "Page" itself exists.
	if len(candidates) > 0 {
		keys := make(map[uint64]bool, len(b.docs))
		for i := range b.docs {
			keys[b.docs[i].key] = true
		}
		for _, c := range candidates {
			if keys[c.base] {
				b.docs[c.doc].lang = c.lang
				b.subpages = true
			}
		}
	}
	kept := b.docs[:0]
	for _, d := range b.docs {
		if d.kind != 255 {
			kept = append(kept, d)
		}
	}
	b.docs = kept
	return nil
}

// docAt finds the document at an archive index (b.docs is in index order until
// assign runs; byIndex keeps that order afterwards).
func (b *builder) docAt(index uint32) int32 {
	i, ok := slices.BinarySearchFunc(b.byIndex, index, func(d int32, v uint32) int {
		switch x := b.docs[d].index; {
		case x < v:
			return -1
		case x > v:
			return 1
		}
		return 0
	})
	if !ok {
		return -1
	}
	return b.byIndex[i]
}

// target follows a redirect, possibly through other redirects, to a document.
func (b *builder) target(r redirect) int32 {
	to := r.to
	for hop := 0; hop < 6; hop++ {
		if d := b.docAt(to); d >= 0 {
			return d
		}
		i, ok := slices.BinarySearchFunc(b.redirs, to, func(x redirect, v uint32) int {
			switch {
			case x.from < v:
				return -1
			case x.from > v:
				return 1
			}
			return 0
		})
		if !ok {
			return -1
		}
		to = b.redirs[i].to
	}
	return -1
}

func importance(d *buildDoc) int {
	v := 70 + 14*bits.Len32(d.redirects)
	if d.tlen > 5 {
		v -= int(d.tlen-5) * 2
	}
	return v - int(d.penalty)/2
}

// assign orders documents best-first and splits them into shards.
func (b *builder) assign() (shardDocs [][]int32) {
	b.byIndex = make([]int32, len(b.docs))
	for i := range b.byIndex {
		b.byIndex[i] = int32(i)
	}
	for _, r := range b.redirs {
		// Redirects that only change capitalization or spacing say nothing.
		if d := b.target(r); d >= 0 && b.docs[d].key != r.key {
			b.docs[d].redirects++
		}
	}
	order := make([]int32, len(b.docs))
	copy(order, b.byIndex)
	slices.SortFunc(order, func(x, y int32) int {
		a, c := &b.docs[x], &b.docs[y]
		if d := importance(c) - importance(a); d != 0 {
			return d
		}
		switch {
		case a.az < c.az:
			return -1
		case a.az > c.az:
			return 1
		}
		return int(a.index) - int(c.index)
	})
	for len(order) > 0 {
		n := min(len(order), maxShardDocs)
		part := order[:n]
		order = order[n:]
		s := int16(len(shardDocs))
		for i, d := range part {
			b.docs[d].id, b.docs[d].shard = int32(i), s
		}
		shardDocs = append(shardDocs, part)
	}
	return shardDocs
}

// wordSink collects (word, entry) pairs for one shard.
type wordSink struct {
	ids   map[string]uint32
	terms []string
	pairs []uint64
}

func newSink() *wordSink { return &wordSink{ids: map[string]uint32{}} }

func (w *wordSink) add(t string, id int32, mask uint8) {
	if t == "" || int64(id) > maxShardID {
		return
	}
	k, ok := w.ids[t]
	if !ok {
		k = uint32(len(w.terms))
		w.ids[t] = k
		w.terms = append(w.terms, strings.Clone(t))
	}
	w.pairs = append(w.pairs, uint64(k)<<32|uint64(uint32(id))<<maskBits|uint64(mask))
}

// addName indexes a name. Common words are kept only in short names, where
// they may be the whole point ("The Who", "It").
func (w *wordSink) addName(toks []Token, id int32, mask uint8) {
	keepStop := len(toks) <= 3
	first := true
	for _, t := range toks {
		if IsStop(t.Text) && !keepStop {
			continue
		}
		m := mask
		if first && mask == maskTitle && !t.Extra {
			m |= maskFirst
		}
		first = false
		w.add(t.Text, id, m)
	}
}

// sequences of headings to skip: they appear everywhere and find nothing.
var boilerplate = func() map[string]bool {
	m := map[string]bool{}
	for _, s := range []string{"references", "reference", "see also", "external links", "notes", "further reading", "bibliography",
		"sources", "footnotes", "citations", "contents", "navigation menu", "gallery", "explanatory notes", "works cited"} {
		m[s] = true
	}
	return m
}()

var tagRE = regexp.MustCompile(`<[^>]*>`)

func plainText(b []byte) string {
	s := tagRE.ReplaceAllString(string(b), "")
	return strings.TrimSpace(html.UnescapeString(s))
}

// articleWords pulls headings and the bold names in an article's lead.
func articleWords(page []byte, emit func(text string)) {
	limit := 0
	for _, level := range []string{"<h2", "<h3"} {
		rest := page
		closing := []byte("</h" + level[2:])
		for limit < 60 {
			i := bytes.Index(rest, []byte(level))
			if i < 0 {
				break
			}
			rest = rest[i+3:]
			gt := bytes.IndexByte(rest, '>')
			if gt < 0 {
				break
			}
			end := bytes.Index(rest[gt:], closing)
			if end < 0 {
				break
			}
			if inner := rest[gt+1 : gt+end]; len(inner) < 2000 {
				if t := plainText(inner); len(t) > 1 && len(t) <= maxHeadingText && !boilerplate[Fold(t)] {
					emit(t)
					limit++
				}
			}
			rest = rest[gt+end:]
		}
	}
	// The first paragraph's bold terms are usually the subject's other names.
	if i := bytes.Index(page, []byte("<p")); i >= 0 {
		lead := page[i:]
		if len(lead) > 6000 {
			lead = lead[:6000]
		}
		if e := bytes.Index(lead, []byte("</p>")); e > 0 {
			lead = lead[:e]
		}
		rest := lead
		for n := 0; n < 6; n++ {
			s := bytes.Index(rest, []byte("<b>"))
			if s < 0 {
				break
			}
			rest = rest[s+3:]
			e := bytes.Index(rest, []byte("</b>"))
			if e < 0 {
				break
			}
			if t := plainText(rest[:e]); len(t) > 1 && len(t) <= maxHeadingText {
				emit(t)
			}
			rest = rest[e:]
		}
	}
}

type deepHit struct {
	id    int32
	size  uint8
	lang  uint8
	words []string
	links []int32
	geo   *[2]int32
}

const maxPageCoords = 4 // more than this is a list of places, not one place

var geoKey = []byte(`href="geo:`)

// pageGeo finds the coordinates of the place an article is about, as degrees
// times 100,000. The marked title coordinates win; otherwise the page's first.
func pageGeo(page []byte) *[2]int32 {
	if !bytes.Contains(page, geoKey) {
		return nil
	}
	read := func(b []byte) *[2]int32 {
		i := bytes.Index(b, geoKey)
		if i < 0 {
			return nil
		}
		b = b[i+len(geoKey):]
		e := bytes.IndexAny(b, `";?`)
		if e < 0 || e > 60 {
			return nil
		}
		a, c, ok := strings.Cut(string(b[:e]), ",")
		if !ok {
			return nil
		}
		lat, e1 := strconv.ParseFloat(a, 64)
		lon, e2 := strconv.ParseFloat(c, 64)
		if e1 != nil || e2 != nil || math.Abs(lat) > 90 || math.Abs(lon) > 180 || (lat == 0 && lon == 0) {
			return nil
		}
		return &[2]int32{int32(math.Round(lat * 1e5)), int32(math.Round(lon * 1e5))}
	}
	if i := bytes.Index(page, []byte(`id="coordinates"`)); i >= 0 {
		end := min(len(page), i+1500)
		if g := read(page[i:end]); g != nil {
			return g
		}
	}
	if bytes.Count(page, geoKey) > maxPageCoords {
		return nil
	}
	return read(page)
}

const (
	maxPageLinks = 300
	backlinksPer = 16
)

type urlRef struct {
	hash uint64
	id   int32
}

func hashURL(u string) uint64 {
	h := uint64(14695981039346656037)
	for i := 0; i < len(u); i++ {
		h = (h ^ uint64(u[i])) * 1099511628211
	}
	return h
}

// ResolveLink turns an href in the page at dir into an archive path.
func ResolveLink(dir, href string) string {
	if href == "" || href[0] == '#' || strings.HasPrefix(href, "//") || strings.Contains(strings.SplitN(href, "/", 2)[0], ":") {
		return ""
	}
	if i := strings.IndexAny(href, "#?"); i >= 0 {
		href = href[:i]
	}
	if href == "" {
		return ""
	}
	if d, err := url.PathUnescape(href); err == nil {
		href = html.UnescapeString(d)
	}
	p := path.Join("/", dir, href)
	return strings.TrimPrefix(p, "/")
}

// pageHrefs calls fn with each link in a page's body.
func pageHrefs(page []byte, limit int, fn func(string)) {
	rest := page
	if i := bytes.Index(rest, []byte("<body")); i >= 0 {
		rest = rest[i:]
	}
	key := []byte(`href="`)
	for n := 0; n < limit; {
		i := bytes.Index(rest, key)
		if i < 0 {
			return
		}
		rest = rest[i+len(key):]
		e := bytes.IndexByte(rest, '"')
		if e < 0 {
			return
		}
		if e > 0 && e < 400 {
			fn(string(rest[:e]))
			n++
		}
		rest = rest[e:]
	}
}

// deepen reads the articles of one shard, cluster by cluster so each is
// decompressed once, adding their headings and sizes.
func (b *builder) deepen(ctx context.Context, part []int32, docs []doc, sink *wordSink, urls []urlRef, dirs map[int32]string, links *linkTable, done func(float64)) error {
	target := func(u string) int32 {
		h := hashURL(u)
		i, ok := slices.BinarySearchFunc(urls, h, func(r urlRef, v uint64) int { return cmp.Compare(r.hash, v) })
		if !ok {
			return -1
		}
		return urls[i].id
	}
	type slot struct{ blob, doc uint32 }
	byCluster := map[uint32][]slot{}
	for _, d := range part {
		x := &b.docs[d]
		if x.kind == KindArticle {
			byCluster[x.cluster] = append(byCluster[x.cluster], slot{x.blob, uint32(x.id)})
		}
	}
	clusters := make([]uint32, 0, len(byCluster))
	for c := range byCluster {
		clusters = append(clusters, c)
	}
	slices.Sort(clusters)
	workers := max(2, min(runtime.NumCPU()/2, 6))
	jobs := make(chan uint32)
	results := make(chan []deepHit, workers*2)
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for c := range jobs {
				raw, err := b.a.RawCluster(c)
				if err != nil {
					results <- nil
					continue
				}
				cl, err := zim.DecodeCluster(raw)
				if err != nil {
					results <- nil // one damaged cluster shouldn't stop the index
					continue
				}
				hits := make([]deepHit, 0, len(byCluster[c]))
				for _, sl := range byCluster[c] {
					page, err := zim.Blob(cl, sl.blob)
					if err != nil {
						continue
					}
					h := deepHit{id: int32(sl.doc), size: sizeBucket(len(page)), lang: pageLang(page), geo: pageGeo(page)}
					linked := map[int32]bool{}
					pageHrefs(page, maxPageLinks, func(href string) {
						if u := ResolveLink(dirs[h.id], href); u != "" {
							if t := target(u); t >= 0 && t != h.id && !linked[t] {
								linked[t] = true
								h.links = append(h.links, t)
							}
						}
					})
					seen := map[string]bool{}
					articleWords(page, func(text string) {
						for _, t := range Tokenize(text) {
							if len(seen) < maxDocWords && !seen[t.Text] && !IsStop(t.Text) && len(t.Text) > 1 {
								seen[t.Text] = true
								h.words = append(h.words, t.Text)
							}
						}
					})
					hits = append(hits, h)
				}
				results <- hits
			}
		}()
	}
	go func() {
		defer close(jobs)
		for _, c := range clusters {
			if ctx.Err() != nil {
				return
			}
			b.pace()
			jobs <- c
		}
	}()
	go func() { wg.Wait(); close(results) }()
	n := 0
	for hits := range results {
		for _, h := range hits {
			docs[h.id].size = h.size
			docs[h.id].geo = h.geo
			if docs[h.id].lang == langEnglish {
				docs[h.id].lang = h.lang
			}
			for _, t := range h.links {
				links.add(t, h.id)
			}
			for _, t := range h.words {
				sink.add(t, h.id, maskExtra)
			}
		}
		if n++; n%64 == 0 {
			done(float64(n) / float64(max(1, len(clusters))))
		}
	}
	return ctx.Err()
}

func sizeBucket(n int) uint8 {
	if n <= 0 {
		return 0
	}
	return uint8(min(255, int(math.Log2(float64(n))*10)))
}

// nautilusDB reads the title list of "zimgit" document libraries, whose PDFs
// otherwise have names like "Knots (3).pdf".
func nautilusDB(a *zim.Archive) []map[string]any {
	e, err := a.Find('C', "database.js")
	if err != nil {
		return nil
	}
	b, err := a.Content(e)
	if err != nil {
		return nil
	}
	i := bytes.IndexByte(b, '[')
	if i < 0 {
		return nil
	}
	p := &jsParser{b: b, i: i}
	v, ok := p.value()
	if !ok {
		return nil
	}
	list, _ := v.([]any)
	out := make([]map[string]any, 0, len(list))
	for _, x := range list {
		if m, ok := x.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// jsParser reads the JavaScript literals used in those lists, which allow
// single-quoted strings and so aren't JSON.
type jsParser struct {
	b []byte
	i int
}

func (p *jsParser) space() {
	for p.i < len(p.b) && strings.IndexByte(" \t\r\n,", p.b[p.i]) >= 0 {
		p.i++
	}
}

func (p *jsParser) str(q byte) (string, bool) {
	p.i++
	var s strings.Builder
	for p.i < len(p.b) {
		c := p.b[p.i]
		p.i++
		switch c {
		case q:
			return s.String(), true
		case '\\':
			if p.i >= len(p.b) {
				return "", false
			}
			e := p.b[p.i]
			p.i++
			switch e {
			case 'n':
				s.WriteByte(' ')
			case 'x', 'u':
				n := 2
				if e == 'u' {
					n = 4
				}
				if p.i+n <= len(p.b) {
					if v, err := strconv.ParseUint(string(p.b[p.i:p.i+n]), 16, 32); err == nil {
						s.WriteRune(rune(v))
					}
					p.i += n
				}
			default:
				s.WriteByte(e)
			}
		default:
			s.WriteByte(c)
		}
	}
	return "", false
}

func (p *jsParser) value() (any, bool) {
	p.space()
	if p.i >= len(p.b) {
		return nil, false
	}
	switch c := p.b[p.i]; c {
	case '\'', '"':
		return p.str(c)
	case '[':
		p.i++
		out := []any{}
		for {
			p.space()
			if p.i >= len(p.b) {
				return nil, false
			}
			if p.b[p.i] == ']' {
				p.i++
				return out, true
			}
			v, ok := p.value()
			if !ok {
				return nil, false
			}
			out = append(out, v)
		}
	case '{':
		p.i++
		out := map[string]any{}
		for {
			p.space()
			if p.i >= len(p.b) {
				return nil, false
			}
			if p.b[p.i] == '}' {
				p.i++
				return out, true
			}
			k, ok := p.value()
			if !ok {
				return nil, false
			}
			key, isStr := k.(string)
			p.space()
			if !isStr || p.i >= len(p.b) || p.b[p.i] != ':' {
				return nil, false
			}
			p.i++
			v, ok := p.value()
			if !ok {
				return nil, false
			}
			out[key] = v
		}
	}
	st := p.i
	for p.i < len(p.b) && strings.IndexByte(",]} \t\r\n", p.b[p.i]) < 0 {
		p.i++
	}
	return string(p.b[st:p.i]), p.i > st
}

// DocumentTitles returns the titles of a document library's files by their
// path in the archive ("files/Knots (3).pdf"), or nil for other archives.
func DocumentTitles(a *zim.Archive) map[string]string {
	var out map[string]string
	for _, m := range nautilusDB(a) {
		title, _ := m["ti"].(string)
		files, _ := m["fp"].([]any)
		if title = strings.TrimSpace(title); title == "" {
			continue
		}
		for _, f := range files {
			if file, _ := f.(string); file != "" {
				if out == nil {
					out = map[string]string{}
				}
				out["files/"+file] = title
			}
		}
	}
	return out
}

// documents turns a document library's list into stored entries.
func (b *builder) documents(book string) {
	for _, m := range nautilusDB(b.a) {
		title, _ := m["ti"].(string)
		files, _ := m["fp"].([]any)
		if strings.TrimSpace(title) == "" || len(files) == 0 {
			continue
		}
		file, _ := files[0].(string)
		if file == "" {
			continue
		}
		desc, _ := m["dsc"].(string)
		author, _ := m["aut"].(string)
		b.stored = append(b.stored, &buildStored{kind: KindPDF, extra: desc + " " + author,
			s: Stored{Title: title, Link: "files/" + file, Snippet: desc}})
	}
}

// BuildArchive writes an archive's index into dir, which must not exist yet.
func BuildArchive(ctx context.Context, archive, dir string, opt BuildOptions) (*Manifest, error) {
	start := time.Now()
	a, err := zim.Open(archive)
	if err != nil {
		return nil, err
	}
	defer a.Close()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	report := opt.Progress
	withStreets := opt.Deep && strings.HasPrefix(filepath.Base(archive), "maps_")
	if withStreets && report != nil { // nearly all the work is in the streets
		opt.Progress = func(f float64) { report(f * 0.03) }
	}
	b := &builder{a: a, opt: opt, baseLang: archiveLang(a.Metadata("Language"))}
	if err := b.prepare(ctx); err != nil {
		return nil, err
	}
	book := strings.TrimSuffix(filepath.Base(archive), ".zim")
	b.documents(book)
	if len(b.stored) > 0 {
		// The library's list replaces its generically named files.
		b.front = map[uint32]struct{}{}
	}
	b.progress(0.02)
	if err := b.collect(ctx); err != nil {
		return nil, err
	}
	if len(b.stored) > 0 {
		filtered := b.docs[:0]
		for _, d := range b.docs {
			if d.kind != KindPDF {
				filtered = append(filtered, d)
			}
		}
		b.docs = filtered
	}
	b.progress(0.10)
	parts := b.assign()
	if len(parts) == 0 {
		parts = [][]int32{nil}
	}
	m := &Manifest{Schema: SchemaVersion, Archive: filepath.Base(archive), Size: a.Size, Title: strings.TrimSpace(a.Metadata("Title")),
		Deep: opt.Deep, Docs: len(b.docs), Suffixes: b.suffixes, Subpages: b.subpages}
	for si, part := range parts {
		lo, hi := float64(si)/float64(len(parts)), float64(si+1)/float64(len(parts))
		stage := func(f float64) { b.progress(0.10 + 0.88*(lo+(hi-lo)*f)) }
		name := fmt.Sprintf("s%02d.idx", si)
		terms, bytesOut, aliases, err := b.writePart(ctx, int16(si), part, filepath.Join(dir, name), si == 0, stage)
		if err != nil {
			return nil, err
		}
		m.Shards = append(m.Shards, name)
		m.Terms += terms
		m.Bytes += bytesOut
		m.Aliases += aliases
	}
	m.Docs += len(b.stored)
	if withStreets {
		so := opt
		so.Progress = func(f float64) {
			if report != nil {
				report(0.03 + 0.96*f)
			}
		}
		names, docs, terms, size, err := BuildStreets(ctx, a, dir, so)
		if err != nil {
			return nil, err
		}
		m.Streets = names
		m.Docs += docs
		m.Terms += terms
		m.Bytes += size
	}
	m.Seconds = time.Since(start).Seconds()
	raw, _ := json.MarshalIndent(m, "", " ")
	if err := writeSynced(filepath.Join(dir, "manifest.json"), raw); err != nil {
		return nil, err
	}
	b.progress(1)
	return m, nil
}

func writeSynced(path string, data []byte) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if _, err = f.Write(data); err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	return err
}

func (b *builder) writePart(ctx context.Context, si int16, part []int32, path string, withStored bool, stage func(float64)) (terms int, size int64, aliases int, err error) {
	docs := make([]doc, len(part), len(part)+len(b.stored))
	for i, d := range part {
		x := &b.docs[d]
		docs[i] = doc{ref: x.index, az: x.az, tlen: x.tlen, kind: x.kind, imp: uint8(max(0, min(255, importance(x)))), lang: x.lang}
	}
	sink := newSink()
	inShard := func(index uint32) int32 {
		d := b.docAt(index)
		if d < 0 || b.docs[d].shard != si {
			return -1
		}
		return b.docs[d].id
	}
	redirectTo := map[uint32]int32{}
	if !b.isMap {
		for _, r := range b.redirs {
			if d := b.target(r); d >= 0 && b.docs[d].shard == si && b.docs[d].key != r.key {
				redirectTo[r.from] = b.docs[d].id
			}
		}
	}
	var urls []urlRef
	dirs := map[int32]string{}
	wantLinks := b.opt.Deep && !b.isMap
	err = b.scan(ctx, func(e *zim.Entry) bool {
		if wantLinks {
			id, ok := int32(-1), false
			if e.IsRedirect {
				id, ok = redirectTo[e.Index]
			} else if id = inShard(e.Index); id >= 0 {
				ok = true
				if i := strings.LastIndexByte(e.URL, '/'); i > 0 {
					dirs[id] = e.URL[:i]
				}
			}
			if ok {
				urls = append(urls, urlRef{hashURL(e.URL), id})
			}
		}
		if e.IsRedirect {
			if id, ok := redirectTo[e.Index]; ok {
				toks := Tokenize(b.name(e))
				sink.addName(toks, id, maskAlias)
				sink.add(nameTerm(tokensKey(toks)), id, maskAlias)
				aliases++
			}
			return true
		}
		if id := inShard(e.Index); id >= 0 {
			sink.addName(Tokenize(b.name(e)), id, maskTitle)
		}
		return true
	})
	if err != nil {
		return 0, 0, 0, err
	}
	stage(0.3)
	var links *linkTable
	if wantLinks {
		slices.SortFunc(urls, func(a, c urlRef) int { return cmp.Compare(a.hash, c.hash) })
		links = newLinkTable(len(docs), backlinksPer)
		if err := b.deepen(ctx, part, docs, sink, urls, dirs, links, func(f float64) { stage(0.3 + 0.6*f) }); err != nil {
			return 0, 0, 0, err
		}
	}
	if withStored {
		for _, s := range b.stored {
			id := int32(len(docs))
			toks := Tokenize(s.s.Title)
			st := s.s
			docs = append(docs, doc{az: azKey(Fold(s.s.Title)), tlen: uint8(min(titleStats(toks), 255)), kind: s.kind, imp: 110 + s.boost, stored: &st})
			sink.addName(toks, id, maskTitle)
			for _, t := range Tokenize(s.extra) {
				if !IsStop(t.Text) {
					sink.add(t.Text, id, maskExtra)
				}
			}
		}
	}
	stage(0.92)
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return 0, 0, 0, err
	}
	defer os.Remove(tmp)
	if links != nil && len(links.totals) < len(docs) { // documents listed by the archive have no links
		grown := newLinkTable(len(docs), backlinksPer)
		copy(grown.slots, links.slots)
		copy(grown.totals, links.totals)
		links = grown
	}
	size, err = writeShard(f, docs, sink.terms, sink.pairs, links)
	if err == nil {
		err = f.Sync()
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return 0, 0, 0, err
	}
	return len(sink.terms), size, aliases, os.Rename(tmp, path)
}
