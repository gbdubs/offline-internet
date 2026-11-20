package findex

import (
	"cmp"
	"context"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/gbdubs/offline-internet/internal/zim"
)

// listed is one entry in an archive's title-ordered list.
type listed struct {
	shard uint16
	id    uint32
	az    uint64
}

func (m *Manager) archive(book string) *archiveIndex {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.indexes[book]
}

func (a *archiveIndex) textShards() []*openShard {
	out := make([]*openShard, 0, len(a.shards))
	for _, s := range a.shards {
		if s.streets == nil {
			out = append(out, s)
		}
	}
	return out
}

func (a *archiveIndex) listing() []listed {
	a.listOnce.Do(func() {
		for si, s := range a.textShards() {
			for id := 0; id < s.s.toc.Docs; id++ {
				a.list = append(a.list, listed{uint16(si), uint32(id), s.s.azOf(uint32(id))})
			}
		}
		slices.SortFunc(a.list, func(x, y listed) int { return cmp.Or(cmp.Compare(x.az, y.az), cmp.Compare(x.id, y.id)) })
	})
	return a.list
}

// BookLink splits a library link into its archive and path.
func BookLink(link string) (book, entry string, ok bool) {
	rest, found := strings.CutPrefix(link, "/kiwix/content/")
	if !found {
		return "", "", false
	}
	if i := strings.IndexAny(rest, "?#"); i >= 0 {
		rest = rest[:i]
	}
	book, entry, _ = strings.Cut(rest, "/")
	if d, err := url.PathUnescape(entry); err == nil {
		entry = d
	}
	return book, entry, book != ""
}

func findEntry(a *zim.Archive, u string) (*zim.Entry, error) {
	if a == nil {
		return nil, errBadShard
	}
	e, err := a.Find('C', u)
	if err != nil {
		e, err = a.Find('A', u)
	}
	if err != nil {
		return nil, err
	}
	return a.Resolve(e)
}

func (m *Manager) locate(a *archiveIndex, entry string) (*openShard, uint32, *zim.Entry, bool) {
	e, err := findEntry(a.zim, entry)
	if err != nil {
		return nil, 0, nil, false
	}
	for _, s := range a.textShards() {
		if id, ok := s.s.docForRef(e.Index); ok {
			return s, id, e, true
		}
	}
	return nil, 0, e, false
}

func wantedLang(lang string) uint8 {
	switch lang {
	case "all":
		return langAll
	case "":
		return langEnglish
	}
	return langIndex[lang]
}

func (m *Manager) resultFor(s *openShard, id uint32) *Result {
	r, err := m.hydrate(&hit{s: s, id: id})
	if err != nil || r == nil {
		return nil
	}
	return r
}

// Links describes what connects to an article.
type Links struct {
	Found  bool     `json:"found"`
	Title  string   `json:"title,omitempty"`
	Book   string   `json:"book,omitempty"`
	Source string   `json:"source,omitempty"`
	Item   string   `json:"item,omitempty"`
	Total  int      `json:"linkedFromTotal"`
	Headed bool     `json:"linksKnown"` // the archive's links have been indexed
	From   []Result `json:"linkedFrom"`
	To     []Result `json:"linksTo"`
	Nearby []Result `json:"nearby"`
}

// Related gathers the entries linked with one article. page is its HTML.
func (m *Manager) Related(link string, page []byte, lang string) *Links {
	out := &Links{From: []Result{}, To: []Result{}, Nearby: []Result{}}
	book, entry, ok := BookLink(link)
	if !ok {
		return out
	}
	a := m.archive(book)
	if a == nil || a.zim == nil {
		return out
	}
	out.Book, out.Source, out.Item = book, a.label(), a.info.ItemID
	want := wantedLang(lang)
	fits := func(s *openShard, id uint32) bool { return want == langAll || s.s.lang[id] == want }
	s, id, e, ok := m.locate(a, entry)
	if !ok {
		return out
	}
	out.Found, out.Headed = true, a.man.Deep
	self := m.resultFor(s, id)
	if self != nil {
		out.Title = self.Title
	}
	total, from, err := s.s.backlinks(id)
	if err != nil {
		s.fail(err)
	}
	out.Total = total
	for _, f := range from {
		if fits(s, f) {
			if r := m.resultFor(s, f); r != nil {
				out.From = append(out.From, *r)
			}
		}
	}
	// Links out of this page, most important first.
	dir := ""
	if i := strings.LastIndexByte(e.URL, '/'); i > 0 {
		dir = e.URL[:i]
	}
	seen := map[uint32]bool{id: true}
	type out_ struct {
		s  *openShard
		id uint32
	}
	var targets []out_
	pageHrefs(page, maxPageLinks, func(href string) {
		u := ResolveLink(path.Clean(dir), href)
		if dir == "" {
			u = ResolveLink("", href)
		}
		if u == "" || len(targets) >= 200 {
			return
		}
		if ts, tid, _, ok := m.locate(a, u); ok && ts == s && !seen[tid] && fits(ts, tid) {
			seen[tid] = true
			targets = append(targets, out_{ts, tid})
		}
	})
	slices.SortFunc(targets, func(x, y out_) int { return cmp.Compare(x.id, y.id) })
	for _, t := range targets[:min(len(targets), 40)] {
		if r := m.resultFor(t.s, t.id); r != nil {
			out.To = append(out.To, *r)
		}
	}
	// Neighbors in the source's alphabetical list.
	if self != nil {
		list := a.listing()
		az := azKey(Fold(self.Title))
		at, _ := slices.BinarySearchFunc(list, az, func(l listed, v uint64) int { return cmp.Compare(l.az, v) })
		shards := a.textShards()
		add := func(l listed) {
			if sh := shards[l.shard]; !(sh == s && l.id == id) && fits(sh, l.id) {
				if r := m.resultFor(sh, l.id); r != nil {
					out.Nearby = append(out.Nearby, *r)
				}
			}
		}
		for i := max(0, at-5); i < min(len(list), at+7) && len(out.Nearby) < 10; i++ {
			add(list[i])
		}
	}
	return out
}

// Page is one screen of a source's contents.
type Page struct {
	Book   string   `json:"book"`
	Source string   `json:"source"`
	Item   string   `json:"item,omitempty"`
	Items  []Result `json:"items"`
	Pos    int      `json:"pos"`
	Next   int      `json:"next"`
	Prev   int      `json:"prev"`
	Total  int      `json:"total"`
}

// Browse lists a source in title order, from a title or a list position.
func (m *Manager) Browse(ctx context.Context, book, at string, pos, limit int, lang string) *Page {
	p := &Page{Book: book, Items: []Result{}, Next: -1, Prev: -1}
	a := m.archive(book)
	if a == nil {
		return p
	}
	p.Source, p.Item = a.label(), a.info.ItemID
	list := a.listing()
	shards := a.textShards()
	p.Total = len(list)
	if at != "" {
		key := azKey(Fold(at))
		pos, _ = slices.BinarySearchFunc(list, key, func(l listed, v uint64) int { return cmp.Compare(l.az, v) })
	}
	pos = min(max(pos, 0), len(list))
	p.Pos = pos
	want := wantedLang(lang)
	fits := func(l listed) bool {
		return want == langAll || shards[l.shard].s.lang[l.id] == want
	}
	i := pos
	for ; i < len(list) && len(p.Items) < limit && ctx.Err() == nil; i++ {
		if fits(list[i]) {
			if r := m.resultFor(shards[list[i].shard], list[i].id); r != nil {
				p.Items = append(p.Items, *r)
			}
		}
	}
	if i < len(list) {
		p.Next = i
	}
	back, n := pos, 0
	for back > 0 && n < limit {
		back--
		if fits(list[back]) {
			n++
		}
	}
	if pos > 0 {
		p.Prev = back
	}
	slices.SortStableFunc(p.Items, func(x, y Result) int { return strings.Compare(Fold(x.Title), Fold(y.Title)) })
	return p
}

// TextLang guesses the language of a full-text result from what is known
// without opening it.
func (m *Manager) TextLang(book, link, title, snippet string) string {
	_, entry, _ := BookLink(link)
	l := pathLang(entry)
	if a := m.archive(book); a != nil && l == langEnglish {
		l = a.baseLangOf(entry, title)
	}
	if l == langEnglish {
		l = scriptLang(title)
	}
	if l == langEnglish {
		l, _ = textLang(snippet, 5)
	}
	return langCode(l)
}

func (a *archiveIndex) baseLangOf(entry, title string) uint8 {
	if a.man != nil && a.man.Subpages {
		if l, _ := subpageLang(entry, title); l != langEnglish {
			return l
		}
	}
	return langEnglish
}
