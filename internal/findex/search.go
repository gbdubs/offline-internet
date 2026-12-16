package findex

import (
	"cmp"
	"context"
	"math"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	postingBudget = 150_000 // entries read per word; lists are best-first
	maxClauses    = 10
	maxVariants   = 24
	collectLimit  = 30_000 // matches kept per shard before final ranking
)

// Result is one thing found.
type Result struct {
	Title    string   `json:"title"`
	Link     string   `json:"link"`
	Kind     string   `json:"kind"`
	Item     string   `json:"item,omitempty"`
	Source   string   `json:"source,omitempty"`
	Category string   `json:"category,omitempty"`
	Book     string   `json:"book,omitempty"`
	Snippet  string   `json:"snippet,omitempty"`
	Why      string   `json:"why,omitempty"` // title, alias, section, typo, begins
	Score    float64  `json:"score"`
	Size     int      `json:"size,omitempty"`
	Updated  string   `json:"updated,omitempty"`
	Also     []AlsoIn `json:"also,omitempty"`
	Lat      float64  `json:"lat,omitempty"`
	Lon      float64  `json:"lon,omitempty"`
	Zoom     int      `json:"zoom,omitempty"`
	Near     string   `json:"near,omitempty"` // the town a street is in or near
	Lang     string   `json:"lang,omitempty"` // set when not English

	az uint64
}

// AlsoIn is the same title found in another source.
type AlsoIn struct {
	Source string  `json:"source"`
	Link   string  `json:"link"`
	Lat    float64 `json:"lat,omitempty"`
	Lon    float64 `json:"lon,omitempty"`
}

// Facet counts matches for one filter value.
type Facet struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Category string `json:"category,omitempty"`
	Count    int    `json:"count"`
	More     bool   `json:"more,omitempty"` // the count is a lower bound
}

// Correction records a word Ark read differently.
type Correction struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// Response is a finished search of the index.
type Response struct {
	Results     []Result     `json:"results"`
	Total       int          `json:"total"`
	More        bool         `json:"more,omitempty"`
	Sources     []Facet      `json:"sources"`
	Types       []Facet      `json:"types"`
	Langs       []Facet      `json:"langs,omitempty"`
	Corrections []Correction `json:"corrections,omitempty"`
	DidYouMean  string       `json:"didYouMean,omitempty"`
	Ignored     []string     `json:"ignored,omitempty"`
	Partial     bool         `json:"partial,omitempty"` // not every word matched
	Synonym     string       `json:"synonym,omitempty"`
	Rewritten   string       `json:"rewritten,omitempty"` // the words with corrections applied
	Millis      int          `json:"millis"`
	exactPart   bool         // keep literal titles such as "flat washer" through synonym fallback
}

// Options steer one search.
type Options struct {
	Live   bool // the person is still typing: the last word may be incomplete
	Limit  int
	Offset int
	Items  map[string]bool // only these archives/items, when non-nil
	Skip   map[string]bool // never these

	allowStored func(*Stored) bool // filter for entries outside archives

	Near *[2]float64 // latitude and longitude to favor, for map searches
}

type variant struct {
	word   string
	weight float64
	how    uint8
}

const (
	howExact uint8 = iota
	howBegins
	howTypo
)

type clause struct {
	word      string
	variants  []variant
	idf       float64
	titleOnly bool
}

type plan struct {
	clauses []clause
	neg     []string
	phrases [][]string
	need    int
	name    string // whole-name entry for the query as typed or corrected
	nameIDF float64
	correct []Correction
	ignored []string
	dym     string
	allow   func(*Stored) bool
	live    bool
	near    *[2]float64
	lang    uint8
}

func wordWeight(how uint8, dist int) float64 {
	switch how {
	case howBegins:
		return 0.72
	case howTypo:
		if dist <= 1 {
			return 0.6
		}
		return 0.38
	}
	return 1
}

// df sums how often a word occurs across shards.
func dfOf(shards []*openShard, w string) int {
	n := 0
	for _, s := range shards {
		if t, ok := s.s.lookup(w); ok {
			n += t.df
		}
	}
	return n
}

type wordCount struct {
	word string
	dist int
	df   int
}

func nearWords(shards []*openShard, q string, maxD int) []wordCount {
	collect := func(pinned bool) []wordCount {
		m := map[string]*wordCount{}
		var mu sync.Mutex
		var wg sync.WaitGroup
		for _, s := range shards {
			wg.Add(1)
			go func(s *openShard) {
				defer wg.Done()
				s.s.near(q, maxD, pinned, func(w string, d int, t term) {
					if w == q {
						return
					}
					mu.Lock()
					if c := m[w]; c != nil {
						c.df += t.df
					} else {
						m[w] = &wordCount{w, d, t.df}
					}
					mu.Unlock()
				})
			}(s)
		}
		wg.Wait()
		out := make([]wordCount, 0, len(m))
		for _, c := range m {
			out = append(out, *c)
		}
		return out
	}
	out := collect(true)
	if len(out) == 0 && len(q) >= 5 {
		out = collect(false)
	}
	slices.SortFunc(out, func(a, b wordCount) int {
		if a.dist != b.dist {
			return a.dist - b.dist
		}
		if a.df != b.df {
			return b.df - a.df
		}
		return strings.Compare(a.word, b.word)
	})
	return out
}

func prefixWords(shards []*openShard, p string, limit int) []wordCount {
	m := map[string]int{}
	for _, s := range shards {
		n := 0
		s.s.withPrefix(p, func(w string, t term) bool {
			if w != p {
				m[w] += t.df
			}
			n++
			return n < 20000
		})
	}
	out := make([]wordCount, 0, len(m))
	for w, df := range m {
		out = append(out, wordCount{w, 0, df})
	}
	slices.SortFunc(out, func(a, b wordCount) int { return cmp.Or(b.df-a.df, strings.Compare(a.word, b.word)) })
	if len(out) > limit {
		out = out[:limit]
	}
	return out
}

// plan turns words into clauses, deciding per word how far to stretch based on
// its length and whether the library actually contains it.
func makePlan(q *Query, shards []*openShard, total int, opt Options) *plan {
	p := &plan{live: opt.Live, near: opt.Near}
	smart := q.Match != "exact"
	// Millions of street names would otherwise count as real words and hide
	// typos ("hurricaine road"), so they are consulted separately.
	var streetShards, plain []*openShard
	for _, s := range shards {
		if s.streets != nil {
			streetShards = append(streetShards, s)
		} else {
			plain = append(plain, s)
		}
	}
	if len(plain) > 0 {
		shards = plain
	} else {
		streetShards = nil
	}
	type wanted struct {
		text               string
		prefix, exact, ttl bool
	}
	var words []wanted
	for _, t := range q.Terms {
		if t.Neg {
			p.neg = append(p.neg, t.Words...)
			continue
		}
		if t.Phrase && len(t.Words) > 1 {
			p.phrases = append(p.phrases, t.Words)
		}
		for _, w := range t.Words {
			words = append(words, wanted{w, t.Prefix, t.Exact || t.Phrase, t.Title})
		}
	}
	// Join words typed apart ("fire arm") or split ones typed together.
	joins := map[string]string{}
	if smart {
		for i := 0; i+1 < len(words); i++ {
			a, b := words[i], words[i+1]
			if a.exact || b.exact || a.prefix || b.prefix || len(a.text)+len(b.text) > 18 {
				continue
			}
			joined := Stem(a.text + b.text)
			if dfOf(shards, joined) == 0 {
				continue
			}
			if dfOf(shards, a.text) == 0 || dfOf(shards, b.text) == 0 {
				p.correct = append(p.correct, Correction{a.text + " " + b.text, joined})
				words[i].text = joined
				words = slices.Delete(words, i+1, i+2)
			} else {
				// Both are real words, so accept either reading.
				joins[a.text], joins[b.text] = joined, joined
			}
		}
	}
	// Long, sentence-like queries: common words add nothing.
	content := 0
	for _, w := range words {
		if !IsStop(w.text) {
			content++
		}
	}
	if content > 0 {
		kept := words[:0:0]
		for _, w := range words {
			if !IsStop(w.text) || w.exact {
				kept = append(kept, w)
			}
		}
		words = kept
	}
	seen := map[string]bool{}
	for i, w := range words {
		if seen[w.text] {
			continue
		}
		seen[w.text] = true
		df := dfOf(shards, w.text)
		sdf := 0
		if df == 0 {
			sdf = dfOf(streetShards, w.text)
		}
		streetWord := sdf >= 5 // common enough among streets not to be a typo
		c := clause{word: w.text, titleOnly: w.ttl}
		if df > 0 {
			c.variants = append(c.variants, variant{w.text, 1, howExact})
		}
		if j := joins[w.text]; j != "" {
			c.variants = append(c.variants, variant{j, 0.95, howExact})
		}
		last := i == len(words)-1
		// Words run together: "newyork". Checked first because the start of such
		// a word also looks like a prefix of something obscure.
		if smart && df == 0 && !streetWord && len(w.text) >= 6 && !w.exact && !w.prefix && !(opt.Live && last) {
			best, bi := 0, 0
			for k := 2; k <= len(w.text)-2; k++ {
				if IsStop(w.text[:k]) || IsStop(w.text[k:]) {
					continue
				}
				l, r := dfOf(shards, w.text[:k]), dfOf(shards, w.text[k:])
				if m := min(l, r); m > best {
					best, bi = m, k
				}
			}
			if best > 0 && (best >= 5 || len(prefixWords(shards, w.text, 1)) == 0) && len(nearWords(shards, w.text, 1)) == 0 {
				p.correct = append(p.correct, Correction{w.text, w.text[:bi] + " " + w.text[bi:]})
				for _, part := range []string{w.text[:bi], w.text[bi:]} {
					p.clauses = append(p.clauses, clause{word: part, variants: []variant{{part, 0.9, howExact}}, titleOnly: w.ttl})
				}
				continue
			}
		}
		canPrefix := !w.exact && smart && len(w.text) >= 1
		if w.prefix || (canPrefix && ((opt.Live && last) || (df == 0 && !streetWord && len(w.text) >= 3))) {
			limit := 32
			if len(w.text) <= 2 {
				limit = 12
			}
			for _, x := range prefixWords(shards, w.text, limit) {
				c.variants = append(c.variants, variant{x.word, wordWeight(howBegins, 0), howBegins})
			}
			if len(w.text) >= 3 {
				for _, x := range prefixWords(streetShards, w.text, 8) {
					c.variants = append(c.variants, variant{x.word, wordWeight(howBegins, 0), howBegins})
				}
			}
		}
		maxD := MaxEdits(w.text)
		// Typos: always when the word is unknown; when it's merely rare, only a
		// much more common neighbor counts, so real rare words aren't disturbed.
		if smart && !streetWord && !w.exact && !w.prefix && maxD > 0 && (df == 0 || df < 8) {
			near := nearWords(shards, w.text, maxD)
			if len(near) == 0 && df == 0 && sdf == 0 && len(streetShards) > 0 {
				near = nearWords(streetShards, w.text, maxD)
			}
			// A far more common word one edit further away is the likelier intent.
			for k := 1; k < len(near); k++ {
				if near[k].df > near[0].df*10 {
					near[0], near[k] = near[k], near[0]
				}
			}
			taken := 0
			for _, x := range near {
				if df > 0 && x.df < df*50 {
					continue
				}
				if taken == 0 && df > 0 && p.dym == "" {
					p.dym = x.word
					break // the word exists: suggest, don't substitute
				}
				if taken == 0 && df == 0 && !(opt.Live && last) {
					p.correct = append(p.correct, Correction{w.text, x.word})
				}
				c.variants = append(c.variants, variant{x.word, wordWeight(howTypo, x.dist), howTypo})
				if taken++; taken >= 6 {
					break
				}
			}
		}
		if sdf > 0 {
			c.variants = append(c.variants, variant{w.text, 1, howExact})
		}
		if len(c.variants) == 0 {
			p.ignored = append(p.ignored, w.text)
			continue
		}
		if len(c.variants) > maxVariants {
			c.variants = c.variants[:maxVariants]
		}
		p.clauses = append(p.clauses, c)
	}
	// idf from the variants actually used.
	for i := range p.clauses {
		c := &p.clauses[i]
		df := 0
		for _, v := range c.variants {
			df += dfOf(shards, v.word)
		}
		c.idf = math.Log(1 + float64(total+1)/float64(df+1))
	}
	// Keep the most telling words of a very long query.
	if len(p.clauses) > maxClauses {
		slices.SortStableFunc(p.clauses, func(a, b clause) int { return cmp.Compare(b.idf, a.idf) })
		p.clauses = p.clauses[:maxClauses]
	}
	if len(p.clauses) > 0 && len(p.clauses) <= 8 {
		words := make([]string, 0, len(p.clauses))
		for _, c := range p.clauses {
			words = append(words, c.variants[0].word)
			p.nameIDF += c.idf
		}
		p.name = nameTerm(nameKey(words))
	}
	n := len(p.clauses)
	switch {
	case n <= 3:
		p.need = n
	default:
		p.need = int(math.Ceil(float64(n) * 0.7))
	}
	return p
}

// hit is a scored match.
type hit struct {
	s       *openShard
	id      uint32
	score   float64
	matched int
	why     uint8
	az      uint64
	plan    *plan
	inName  uint32 // clauses matched by the name rather than other words
}

const (
	whyTitle uint8 = iota
	whyAlias
	whySection
	whyTypo
	whyBegins
)

var whyNames = []string{"title", "alias", "section", "typo", "begins"}

type scored struct {
	id    uint32
	sc    float32
	exact bool // an exact word in the title or an alternate name
	mask  uint8
	how   uint8
}

func fieldWeight(mask uint8, titleOnly bool) float64 {
	switch {
	case mask&maskTitle != 0:
		return 1
	case mask&maskAlias != 0:
		return 0.5 // its words may come from different alternate names
	case titleOnly:
		return 0
	case mask&maskExtra != 0:
		return 0.36
	}
	return 0
}

// clauseList reads every variant of a clause, keeping the best per entry.
func clauseList(ctx context.Context, sh *openShard, c *clause, budget int) ([]scored, error) {
	var lists [][]scored
	for _, v := range c.variants {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		t, ok := sh.s.lookup(v.word)
		if !ok {
			continue
		}
		ps, err := sh.s.postings(t, budget)
		if err != nil {
			return nil, err
		}
		l := make([]scored, 0, len(ps))
		for _, p := range ps {
			f := fieldWeight(p.mask, c.titleOnly)
			if f == 0 {
				continue
			}
			l = append(l, scored{id: p.id, sc: float32(f * v.weight), exact: v.how == howExact && p.mask&maskTitle != 0, mask: p.mask, how: v.how})
		}
		lists = append(lists, l)
	}
	if len(lists) == 1 {
		return lists[0], nil
	}
	n := 0
	for _, l := range lists {
		n += len(l)
	}
	all := make([]scored, 0, n)
	for _, l := range lists {
		all = append(all, l...)
	}
	slices.SortFunc(all, func(a, b scored) int {
		if a.id != b.id {
			return cmp.Compare(a.id, b.id)
		}
		return cmp.Compare(b.sc, a.sc)
	})
	out := all[:0]
	for _, x := range all {
		if len(out) == 0 || out[len(out)-1].id != x.id {
			out = append(out, x)
		}
	}
	return out, nil
}

type shardResult struct {
	hits    []hit
	matched int
	byKind  [16]int
	langs   [128]int
	capped  bool
}

// evalShard finds and scores matches in one shard.
func evalShard(ctx context.Context, sh *openShard, p *plan, kinds, notKinds map[uint8]bool, need int) (*shardResult, error) {
	res := &shardResult{}
	s := sh.s
	lists := make([][]scored, len(p.clauses))
	budget := postingBudget
	if sh.streets != nil && !p.live {
		budget = streetBudget
	}
	for i := range p.clauses {
		l, err := clauseList(ctx, sh, &p.clauses[i], budget)
		if err != nil {
			return nil, err
		}
		lists[i] = l
		res.capped = res.capped || len(l) >= budget
	}
	banned := map[uint32]bool{}
	for _, w := range p.neg {
		if t, ok := s.lookup(w); ok {
			ps, err := s.postings(t, postingBudget)
			if err != nil {
				return nil, err
			}
			for _, x := range ps {
				if x.mask&(maskTitle|maskAlias) != 0 {
					banned[x.id] = true
				}
			}
		}
	}
	// Entries for which the whole query is one of their alternate names.
	named := map[uint32]bool{}
	if p.name != "" {
		if t, ok := s.lookup(p.name); ok {
			ps, err := s.postings(t, 256)
			if err != nil {
				return nil, err
			}
			for _, x := range ps {
				named[x.id] = true
			}
		}
	}
	builtin := sh.owner.info.Book == ""
	finish := func(id uint32, sum float64, matched, exact, whole int, first bool, why uint8, inName uint32) {
		k := s.kind[id]
		if notKinds[k] {
			return
		}
		if builtin && p.allow != nil {
			if st := s.stored[int(id)]; st != nil && !p.allow(st) {
				return
			}
		}
		if l := s.lang[id]; int(l) < len(res.langs) {
			res.langs[l]++
			if p.lang != langAll && l != p.lang {
				return
			}
		}
		res.byKind[k]++
		if kinds != nil && !kinds[k] {
			return
		}
		res.matched++
		if len(res.hits) >= collectLimit {
			res.capped = true
			return
		}
		tlen := int(s.tlen[id])
		cover := float64(matched) / float64(len(p.clauses))
		score := sum * cover * cover
		// A name that is exactly what was asked for beats everything.
		switch {
		case tlen > 0 && exact == len(p.clauses) && tlen == exact:
			score *= 3.2
		case tlen > 0 && whole == len(p.clauses) && tlen == whole:
			score = p.nameIDF * 2.9 // the whole title, allowing for a typo
		case named[id]:
			score = p.nameIDF * 2.7
			why = whyAlias
		case tlen > 0 && matched == len(p.clauses) && tlen == matched:
			score *= 2
		case tlen > 0:
			score *= 1 + 0.6*min(1, float64(matched)/float64(tlen))
		}
		if first {
			score *= 1.12
		}
		score *= 1 + float64(s.imp[id])/255*0.9 + float64(s.size[id])/255*0.25
		score *= sh.weight(k)
		res.hits = append(res.hits, hit{s: sh, id: id, score: score, matched: matched, why: why, inName: inName})
	}
	pos := make([]int, len(lists))
	for {
		// The next entry present in any list.
		next := uint32(math.MaxUint32)
		for i, l := range lists {
			if pos[i] < len(l) && l[pos[i]].id < next {
				next = l[pos[i]].id
			}
		}
		if next == math.MaxUint32 {
			break
		}
		matched, exact, whole, titled := 0, 0, 0, 0
		var inName uint32
		var sum float64
		why := uint8(255)
		first := false
		for i := range lists {
			if pos[i] >= len(lists[i]) || lists[i][pos[i]].id != next {
				continue
			}
			x := lists[i][pos[i]]
			pos[i]++
			matched++
			sum += float64(x.sc) * p.clauses[i].idf
			if x.exact {
				exact++
			}
			if x.mask&(maskTitle|maskAlias) != 0 {
				inName |= 1 << i
			}
			if x.mask&maskTitle != 0 {
				titled++
				if x.how != howBegins {
					whole++
				}
			}
			first = first || x.mask&maskFirst != 0
			w := whySection
			switch {
			case x.how == howTypo:
				w = whyTypo
			case x.how == howBegins:
				w = whyBegins
			case x.mask&maskTitle != 0:
				w = whyTitle
			case x.mask&maskAlias != 0:
				w = whyAlias
			}
			if why == 255 || w > why && why != whyTypo {
				why = w
			}
		}
		seenNamed := named[next]
		if seenNamed {
			delete(named, next)
		}
		// A street must match by name; being near "Denver" isn't enough.
		if banned[next] || (matched < need && !seenNamed) || (sh.streets != nil && titled == 0) {
			continue
		}
		if seenNamed {
			named[next] = true
		}
		finish(next, sum, matched, exact, whole, first, why, inName)
		if seenNamed {
			delete(named, next)
		}
	}
	// Named entries too far down a long word list to have been reached.
	for id := range named {
		if !banned[id] {
			finish(id, p.nameIDF, len(p.clauses), 0, 0, false, whyAlias, 1<<len(p.clauses)-1)
		}
	}
	return res, nil
}

// Search looks a query up in the given shards.
func searchShards(ctx context.Context, q *Query, shards []*openShard, opt Options, hydrate func(*hit) (*Result, error)) *Response {
	start := time.Now()
	resp := &Response{Results: []Result{}, Sources: []Facet{}, Types: []Facet{}}
	defer func() { resp.Millis = int(time.Since(start).Milliseconds()) }()
	if len(shards) == 0 {
		return resp
	}
	total, streets := 0, 0
	for _, s := range shards {
		if s.streets != nil {
			streets += s.s.toc.Docs
		} else {
			total += s.s.toc.Docs
		}
	}
	if total == 0 {
		total = streets
	}
	p := makePlan(q, shards, total, opt)
	p.allow = opt.allowStored
	switch q.Lang {
	case "all":
		p.lang = langAll
	case "":
		p.lang = langEnglish
	default:
		p.lang = langIndex[q.Lang]
	}
	resp.Corrections, resp.Ignored, resp.DidYouMean = p.correct, p.ignored, p.dym
	if len(p.correct) > 0 {
		words := make([]string, 0, len(p.clauses))
		for _, c := range p.clauses {
			words = append(words, c.variants[0].word)
		}
		resp.Rewritten = strings.Join(words, " ")
	}
	var sizes *plan
	for _, sh := range shards {
		if sh.parts {
			sizes = partSizePlan(q, shards, total, opt)
			if sizes != nil {
				sizes.allow, sizes.lang = p.allow, p.lang
			}
			break
		}
	}
	if len(p.clauses) == 0 && (sizes == nil || sizes.need == 0) {
		return resp
	}
	var kinds map[uint8]bool
	if len(q.Types) > 0 {
		kinds = map[uint8]bool{}
		for _, t := range q.Types {
			kinds[kindByName(t)] = true
		}
	}
	notKinds := map[uint8]bool{}
	for _, t := range q.NotTypes {
		notKinds[kindByName(t)] = true
	}
	run := func(need int) ([]*shardResult, bool) {
		out := make([]*shardResult, len(shards))
		sem := make(chan struct{}, 6)
		var wg sync.WaitGroup
		failed := false
		var mu sync.Mutex
		for i, sh := range shards {
			wg.Add(1)
			go func(i int, sh *openShard) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				query, required := p, need
				if sh.parts && sizes != nil {
					query, required = sizes, sizes.need
				}
				if required == 0 {
					return
				}
				r, err := evalShard(ctx, sh, query, kinds, notKinds, required)
				if err != nil {
					sh.fail(err)
					mu.Lock()
					failed = true
					mu.Unlock()
					return
				}
				out[i] = r
			}(i, sh)
		}
		wg.Wait()
		return out, failed
	}
	results, _ := run(p.need)
	count := func(rs []*shardResult) int {
		n := 0
		for _, r := range rs {
			if r != nil {
				n += r.matched
			}
		}
		return n
	}
	// Nothing for all the words: accept most of them rather than nothing.
	if count(results) == 0 && len(p.clauses) > 2 && q.Match != "exact" {
		for need := p.need - 1; need >= max(2, (len(p.clauses)+1)/2); need-- {
			p.need = need
			results, _ = run(need)
			if count(results) > 0 {
				resp.Partial = true
				break
			}
		}
	}
	// Facets.
	bySource := map[*archiveIndex]*Facet{}
	builtinFacets := map[string]*Facet{}
	var byKind [16]int
	var langs [128]int
	capped := false
	var hits []hit
	raw := strings.TrimSpace(q.Raw)
	for _, r := range results {
		if r == nil {
			continue
		}
		capped = capped || r.capped
		// Word scoring can tie 5.2 and 2.5. Compare the literal title too,
		// including dimension separators that word splitting discards.
		if len(r.hits) > 0 && r.hits[0].s.parts {
			for i := range r.hits {
				h := &r.hits[i]
				title := h.s.s.stored[int(h.id)].Title
				if strings.EqualFold(title, raw) || strings.EqualFold(title, q.Text) {
					resp.exactPart = true
					h.score *= 3.2
				}
			}
		}
		hits = append(hits, r.hits...)
		for k, n := range r.byKind {
			byKind[k] += n
		}
		for k, n := range r.langs {
			langs[k] += n
		}
	}
	for _, r := range results {
		if r == nil || len(r.hits) == 0 {
			continue
		}
		a := r.hits[0].s.owner
		if a.info.Book == "" { // guides, documents and pages each have their own source
			for _, h := range r.hits {
				st := h.s.s.stored[int(h.id)]
				if st == nil {
					continue
				}
				if m := builtinFacets[st.Item]; m != nil {
					m.Count++
				} else {
					builtinFacets[st.Item] = &Facet{ID: st.Item, Title: storedLabel(st), Category: st.Cat, Count: 1}
				}
			}
			continue
		}
		f := bySource[a]
		if f == nil {
			f = &Facet{ID: a.info.ItemID, Title: a.label(), Category: a.info.Category}
			bySource[a] = f
		}
		f.Count += r.matched
		f.More = f.More || r.capped
	}
	merged := map[string]*Facet{}
	for _, f := range bySource {
		id := f.ID
		if m := merged[id]; m != nil {
			m.Count += f.Count
			m.More = m.More || f.More
		} else {
			c := *f
			merged[id] = &c
		}
	}
	for id, f := range builtinFacets {
		if m := merged[id]; m != nil {
			m.Count += f.Count
		} else {
			merged[id] = f
		}
	}
	for _, f := range merged {
		resp.Sources = append(resp.Sources, *f)
	}
	slices.SortFunc(resp.Sources, func(a, b Facet) int { return cmp.Or(b.Count-a.Count, strings.Compare(a.Title, b.Title)) })
	for k, n := range byKind {
		if n > 0 && k < len(KindNames) {
			resp.Types = append(resp.Types, Facet{ID: KindNames[k], Title: KindNames[k], Count: n, More: capped})
		}
	}
	for k, n := range langs {
		if n > 0 && k < len(Languages) {
			resp.Langs = append(resp.Langs, Facet{ID: Languages[k].Code, Title: Languages[k].Name, Count: n})
		}
	}
	slices.SortFunc(resp.Langs, func(a, b Facet) int { return b.Count - a.Count })
	resp.Total = count(results)
	resp.More = capped

	// Order.
	sortKey := q.Sort
	if sortKey == "az" || sortKey == "za" {
		for i := range hits {
			hits[i].az = hits[i].s.s.azOf(hits[i].id)
		}
	}
	byScore := func(a, b *hit) int { return cmp.Compare(b.score, a.score) }
	slices.SortStableFunc(hits, func(a, b hit) int {
		switch sortKey {
		case "az":
			return cmp.Or(cmp.Compare(a.az, b.az), byScore(&a, &b))
		case "za":
			return cmp.Or(cmp.Compare(b.az, a.az), byScore(&a, &b))
		case "source":
			return cmp.Or(strings.Compare(a.s.owner.label(), b.s.owner.label()), byScore(&a, &b))
		case "newest":
			return cmp.Or(strings.Compare(b.s.owner.info.Updated, a.s.owner.info.Updated), byScore(&a, &b))
		case "longest":
			return cmp.Or(cmp.Compare(b.s.s.size[b.id], a.s.s.size[a.id]), byScore(&a, &b))
		}
		return byScore(&a, &b)
	})

	limit := opt.Limit
	if limit <= 0 {
		limit = 30
	}
	// Read titles for the page, folding the same title from several sources
	// into one result when ranking by relevance.
	collapse := sortKey == "" || sortKey == "best"
	seen := map[string]int{}
	skipped := 0
	for i := range hits {
		if len(resp.Results) >= limit || ctx.Err() != nil {
			break
		}
		if i > (opt.Offset+limit)*40+400 {
			break
		}
		h := &hits[i]
		h.plan = p
		r, err := hydrate(h)
		if err != nil {
			continue
		}
		if r == nil {
			resp.Total--
			continue
		}
		if len(p.phrases) > 0 && !hasPhrases(r.Title, r.Snippet, p.phrases) && h.why != whySection {
			resp.Total--
			continue
		}
		key := Fold(r.Title) + "\x00" + r.Kind
		if at, dup := seen[key]; dup && collapse {
			if len(resp.Results[at].Also) < 6 && resp.Results[at].Source != r.Source {
				resp.Results[at].Also = append(resp.Results[at].Also, AlsoIn{Source: r.Source, Link: r.Link})
			}
			continue
		}
		if skipped < opt.Offset {
			skipped++
			seen[key] = -1
			if collapse {
				delete(seen, key)
			}
			continue
		}
		seen[key] = len(resp.Results)
		r.Why = whyNames[min(int(h.why), len(whyNames)-1)]
		r.Score = math.Round(h.score*100) / 100
		resp.Results = append(resp.Results, *r)
	}
	// The stored keys cover the start of each name; finish the order exactly.
	if sortKey == "az" || sortKey == "za" {
		slices.SortStableFunc(resp.Results, func(a, b Result) int {
			c := strings.Compare(Fold(a.Title), Fold(b.Title))
			if sortKey == "za" {
				return -c
			}
			return c
		})
	}
	return resp
}

func kindByName(n string) uint8 {
	for i, k := range KindNames {
		if k == n {
			return uint8(i)
		}
	}
	return 255
}

func hasPhrases(title, snippet string, phrases [][]string) bool {
	var words []string
	for _, t := range Tokenize(title + " . " + snippet) {
		if !t.Extra {
			words = append(words, t.Text)
		}
	}
	joined := " " + strings.Join(words, " ") + " "
	for _, p := range phrases {
		if !strings.Contains(joined, " "+strings.Join(p, " ")+" ") {
			return false
		}
	}
	return true
}

// escapeZimURL builds a link path for an archive entry.
func escapeZimURL(u string) string {
	parts := strings.Split(u, "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}
