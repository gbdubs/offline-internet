package findex

import (
	"cmp"
	"context"
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Map search answers "where is this?" from three thin sources: the street names
// in the map, the towns in the map, and the coordinates in encyclopedia articles.
// It tries each way of reading the query (which words are the street, which are
// the town) and ranks every position that fits, so the words that are rarest and
// most telling decide the result.

// --- places ---

// placeIndex holds a map's towns and neighborhoods, loaded on first use.
type placeIndex struct {
	names  []string
	x, y   []uint32
	size   []float32
	town   []bool
	tokens [][]string
	byWord map[string][]int32
	cells  map[uint32][]int32 // about 40 km across
}

var genericPlaceWords = map[string]bool{"city": true, "town": true, "township": true, "village": true, "borough": true, "cdp": true, "county": true}

func (d *streetDB) placeIndex() (*placeIndex, error) {
	d.indexOnce.Do(func() {
		names, err := d.placeNames()
		if err != nil {
			d.indexErr = err
			return
		}
		b, err := d.readZ(d.toc.GeoOff, d.toc.GeoLen)
		if err != nil {
			d.indexErr = err
			return
		}
		const rec = 13
		if len(b) != len(names)*rec {
			d.indexErr = errBadShard
			return
		}
		p := &placeIndex{names: names, x: make([]uint32, len(names)), y: make([]uint32, len(names)), size: make([]float32, len(names)),
			town: make([]bool, len(names)), tokens: make([][]string, len(names)), byWord: map[string][]int32{}, cells: map[uint32][]int32{}}
		for i := range names {
			r := b[i*rec:]
			p.x[i], p.y[i] = binary.LittleEndian.Uint32(r), binary.LittleEndian.Uint32(r[4:])
			p.size[i] = math.Float32frombits(binary.LittleEndian.Uint32(r[8:]))
			p.town[i] = r[12] == 1
			for _, t := range Tokenize(names[i]) {
				if !t.Extra && !IsStop(t.Text) {
					p.tokens[i] = append(p.tokens[i], t.Text)
					p.byWord[t.Text] = append(p.byWord[t.Text], int32(i))
				}
			}
			k := cellKey(p.x[i]>>8, p.y[i]>>8)
			p.cells[k] = append(p.cells[k], int32(i))
		}
		d.index = p
	})
	return d.index, d.indexErr
}

func unitsOf(lat, lon float64) (x, y uint32) {
	fx := (lon + 180) / 360 * worldUnits
	r := lat * math.Pi / 180
	fy := (1 - math.Asinh(math.Tan(r))/math.Pi) / 2 * worldUnits
	return uint32(max(fx, 0)), uint32(max(fy, 0))
}

// nearest finds the place that best describes a position, or -1 if the map has
// nothing around it.
func (p *placeIndex) nearest(x, y uint32) (near, town int32) {
	near, town = -1, -1
	best, bestTown := math.MaxFloat64, math.MaxFloat64
	cx, cy := int(x>>8), int(y>>8)
	for dx := -1; dx <= 1; dx++ {
		for dy := -1; dy <= 1; dy++ {
			if cx+dx < 0 || cy+dy < 0 {
				continue
			}
			for _, i := range p.cells[cellKey(uint32(cx+dx), uint32(cy+dy))] {
				d := math.Hypot(float64(p.x[i])-float64(x), float64(p.y[i])-float64(y))
				if s := d / (1 + float64(p.size[i])/4); s < best && d < 80 {
					near, best = i, s
				}
				if s := d / (1 + float64(p.size[i])); p.town[i] && s < bestTown {
					town, bestTown = i, s
				}
			}
		}
	}
	return near, town
}

func (p *placeIndex) label(near, town int32, skip string) string {
	name := func(i int32) string {
		if i < 0 || int(i) >= len(p.names) || p.names[i] == skip {
			return ""
		}
		return p.names[i]
	}
	a, b := name(near), name(town)
	switch {
	case a == "":
		return b
	case b == "" || a == b:
		return a
	}
	return a + ", " + b
}

func (p *placeIndex) distKM(i int32, lat, lon float64) float64 {
	la, lo := streetLatLon(p.x[i], p.y[i])
	return distanceKM(la, lo, lat, lon)
}

// reachKM is how far a place's influence extends.
func (p *placeIndex) reachKM(i int32) float64 {
	return min(45, 3+float64(p.size[i])*1.2)
}

// --- query terms ---

type mapAlt struct {
	words  []string
	weight float32
	typo   bool
	only   uint8 // limits where the words may be: maskTitle or maskAlias, or 0 for either
}

// mapTerm is one thing to find, with every way it might be written.
type mapTerm struct {
	word  string
	class uint8
	alts  []mapAlt
	idf   float64
	known bool // found as typed, or as a standard form of it
	begin bool // still being typed: any word beginning this way counts
}

func (t *mapTerm) weight() float64 {
	switch t.class {
	case termType:
		return 0.3
	case termDirection:
		return 0.35
	case termTitle:
		return 0.15
	}
	return 1
}

func (t *mapTerm) matchesToken(w string) bool {
	if t.begin && strings.HasPrefix(w, t.word) {
		return true
	}
	for i := range t.alts {
		if slices.Contains(t.alts[i].words, w) {
			return true
		}
	}
	return false
}

type tm struct {
	id   uint32
	w    float32
	mask uint8
}

// mapShard is one street index being searched.
type mapShard struct {
	points bool // a places set, using the map's towns
	sh     *openShard
	s      *shard
	db     *streetDB
	pl     *placeIndex
	lists  map[string][]tm
	local  func(uint32) bool // cached for this search
	total  float64
}

func (c *mapShard) df(w string) int {
	if t, ok := c.s.lookup(w); ok {
		return t.df
	}
	return 0
}

func (c *mapShard) idf(df int) float64 { return math.Log(1 + c.total/float64(df+1)) }

func (ms *mapSearch) budget() int {
	if ms.opt.Live {
		return postingBudget
	}
	return streetBudget
}

func wordList(s *shard, w string, mask uint8, budget int) ([]tm, error) {
	t, ok := s.lookup(w)
	if !ok {
		return nil, nil
	}
	ps, err := s.postings(t, budget)
	if err != nil {
		return nil, err
	}
	out := make([]tm, 0, len(ps))
	for _, p := range ps {
		if p.mask&mask != 0 {
			out = append(out, tm{p.id, 1, p.mask})
		}
	}
	return out, nil
}

// intersectSameField keeps entries where both words are in the same name, so
// "I 95" doesn't match Avenue I on route 95.
func intersectSameField(a, b []tm) []tm {
	out := intersectTMWith(a, b, func(x, y uint8) uint8 { return x & y })
	return slices.DeleteFunc(out, func(t tm) bool { return t.mask&(maskTitle|maskAlias) == 0 })
}

func intersectTM(a, b []tm) []tm {
	return intersectTMWith(a, b, func(x, y uint8) uint8 { return x | y })
}

func intersectTMWith(a, b []tm, join func(x, y uint8) uint8) []tm {
	if len(a) > len(b) {
		a, b = b, a
	}
	var out []tm
	j := 0
	for _, x := range a {
		k := sort.Search(len(b)-j, func(i int) bool { return b[j+i].id >= x.id }) + j
		j = k
		if j == len(b) {
			break
		}
		if b[j].id == x.id {
			out = append(out, tm{x.id, min(x.w, b[j].w), join(x.mask, b[j].mask)})
		}
	}
	return out
}

// termList finds entries containing a term in any of its forms.
func termList(s *shard, cache map[string][]tm, t *mapTerm, mask uint8, budget int) ([]tm, error) {
	key := fmt.Sprint(t.word, "|", t.class, "|", mask, "|", len(t.alts))
	if l, ok := cache[key]; ok {
		return l, nil
	}
	var all []tm
	for i := range t.alts {
		a := &t.alts[i]
		var l []tm
		m := mask
		if a.only != 0 {
			m &= a.only
		}
		for k, w := range a.words {
			x, err := wordList(s, w, m, budget)
			if err != nil {
				return nil, err
			}
			if k == 0 {
				l = x
			} else {
				l = intersectSameField(l, x)
			}
			if len(l) == 0 {
				break
			}
		}
		for _, x := range l {
			x.w = a.weight
			if x.mask&maskTitle == 0 {
				x.w *= 0.85
			}
			all = append(all, x)
		}
	}
	slices.SortFunc(all, func(a, b tm) int { return cmp.Or(cmp.Compare(a.id, b.id), cmp.Compare(b.w, a.w)) })
	all = slices.CompactFunc(all, func(a, b tm) bool { return a.id == b.id })
	cache[key] = all
	return all, nil
}

func findTM(l []tm, id uint32) *tm {
	i := sort.Search(len(l), func(i int) bool { return l[i].id >= id })
	if i < len(l) && l[i].id == id {
		return &l[i]
	}
	return nil
}

// streetTerm builds a term for a word of a street name.
func (ms *mapSearch) streetTerm(c *mapShard, word string, class uint8, last bool) *mapTerm {
	t := &mapTerm{word: word, class: class}
	seen := map[string]bool{}
	add := func(w float32, typo bool, words ...string) {
		k := strings.Join(words, " ")
		if !seen[k] {
			seen[k] = true
			t.alts = append(t.alts, mapAlt{words, w, typo, 0})
		}
	}
	add(1, false, word)
	for _, f := range wordForms[word] {
		add(0.97, false, f)
	}
	for _, f := range numberForms(word) {
		add(0.95, false, f)
	}
	for _, a := range nameAliases[word] {
		add(0.96, false, a...)
	}
	df := 0
	for i := range t.alts {
		if len(t.alts[i].words) == 1 {
			df = max(df, c.df(t.alts[i].words[0]))
		} else {
			df = max(df, c.df(t.alts[i].words[len(t.alts[i].words)-1]))
		}
	}
	t.known = df > 0
	if ms.opt.Live && last && len(word) >= 2 {
		for _, x := range prefixWords([]*openShard{c.sh}, word, 12) {
			add(0.72, false, x.word)
		}
	}
	if class == termCore && df < 3 && !(ms.opt.Live && last) {
		if d := MaxEdits(word); d > 0 {
			near := nearWords([]*openShard{c.sh}, word, d)
			for k := 1; k < len(near); k++ {
				if near[k].df > near[0].df*10 {
					near[0], near[k] = near[k], near[0]
				}
			}
			for i, x := range near {
				if i == 5 {
					break
				}
				if df == 0 || x.df > df*50 {
					add(float32(wordWeight(howTypo, x.dist)), true, x.word)
					df = max(df, x.df/4)
				}
			}
		}
		if df == 0 && len(word) >= 4 {
			for _, x := range prefixWords([]*openShard{c.sh}, word, 6) {
				add(0.6, true, x.word)
				df = max(df, x.df)
			}
		}
	}
	t.idf = c.idf(df)
	return t
}

// roadTerm reads "I 95", "US 101", "Hwy 1", "Route 66" and "County Road 12".
func roadTerm(c *mapShard, family, prefix, num string) *mapTerm {
	t := &mapTerm{word: prefix + " " + num, class: termCore}
	add := func(words ...string) { t.alts = append(t.alts, mapAlt{words, 1, false, 0}) }
	switch family {
	case "interstate":
		add("i" + num)
		add("i", num)
		add("interstate", num)
	case "us":
		add("us" + num)
		add("us", num)
		add("us", "highway", num)
		add("us", "route", num)
	case "county":
		add("county", "road", num)
		add("county", "route", num)
		add("county", "highway", num)
		add("cr" + num)
	case "fm":
		add("fm" + num)
		add("fm", num)
		add("ranch", "road", num)
	default:
		add("highway", num)
		add("hwy", num)
		add("route", num)
		add("state", "route", num)
		add("state", "road", num)
		add("us" + num)
		add("sr" + num)
		add("rt" + num)
		for i := range usStates {
			add(usStates[i].code + num)
		}
	}
	df := 0
	for i := range t.alts {
		df = max(df, min(c.df(t.alts[i].words[0]), 500))
	}
	// Route numbers are written many ways: "CA 1", "SR-1", or a stretch simply named "95".
	if family == "highway" {
		t.alts = append(t.alts, mapAlt{[]string{num}, 0.72, false, maskAlias})
	} else {
		t.alts = append(t.alts, mapAlt{[]string{num}, 0.72, false, maskTitle})
	}
	t.known = true
	t.idf = c.idf(df) + 1
	return t
}

// streetTerms reads words as a street name. Only the last type word and
// directions are treated as interchangeable details.
func (ms *mapSearch) streetTerms(c *mapShard, words []string) []*mapTerm {
	lastType := -1
	for i := len(words) - 1; i >= 0; i-- {
		cl, ok := wordClass[words[i]]
		if ok && cl == termDirection {
			continue
		}
		if ok && cl == termType && i > 0 {
			lastType = i
		}
		break
	}
	var out []*mapTerm
	for i := 0; i < len(words); i++ {
		w := words[i]
		if i+1 < len(words) {
			next := words[i+1]
			if fam, ok := roadPrefixes[w]; ok && numRE.MatchString(next) {
				out = append(out, roadTerm(c, fam, w, next))
				i++
				continue
			}
			if i+2 < len(words) && (w == "state" || w == "county") && (next == "road" || next == "rd" || next == "route" || next == "rte" || next == "highway" || next == "hwy") && numRE.MatchString(words[i+2]) {
				out = append(out, roadTerm(c, roadPrefixes[w], w+" "+next, words[i+2]))
				i += 2
				continue
			}
		}
		if ms.opt.Live && i == len(words)-1 && i > 0 && len(w) < 3 { // "golden g": too short to look up yet
			out = append(out, &mapTerm{word: w, class: termTitle, known: true, begin: true, idf: 1})
			continue
		}
		if IsStop(w) && len(words) > 1 {
			continue
		}
		class := termCore
		if cl, ok := wordClass[w]; ok {
			switch {
			case cl == termDirection || cl == termTitle:
				class = cl
			case i == lastType:
				class = termType
			case slices.ContainsFunc(wordForms[w], func(f string) bool {
				return wordClass[f] == termTitle || f == "saint" || f == "doctor" || f == "mount" || f == "fort"
			}):
				class = termTitle
			}
		}
		out = append(out, ms.streetTerm(c, w, class, i == len(words)-1))
	}
	if !slices.ContainsFunc(out, func(t *mapTerm) bool { return t.class == termCore }) {
		for _, t := range out { // "N St": nothing else to go on
			t.class = termCore
		}
	}
	return out
}

// placeTerms reads words as a town.
func (ms *mapSearch) placeTerms(c *mapShard, words []string, last bool) []*mapTerm {
	var out []*mapTerm
	if i := slices.Index(words, "new"); i >= 0 && i+1 < len(words) && words[i+1] == "york" { // its boroughs are New York too
		words = slices.Concat(words[:i], []string{"nyc"}, words[i+2:])
	}
	for i, w := range words {
		if IsStop(w) {
			continue
		}
		t := &mapTerm{word: w, known: true}
		add := func(x float32, typo bool, f ...string) {
			for k := range t.alts {
				if slices.Equal(t.alts[k].words, f) {
					return
				}
			}
			t.alts = append(t.alts, mapAlt{f, x, typo, 0})
		}
		if len(c.pl.byWord[w]) > 0 {
			add(1, false, w)
		}
		for _, f := range wordForms[w] {
			if wordClass[f] == termTitle || f == "saint" || f == "fort" || f == "mount" {
				if len(c.pl.byWord[f]) > 0 {
					add(0.97, false, f)
				}
			}
		}
		for _, a := range placeAliases[w] {
			add(0.96, false, a...)
		}
		if last && ms.opt.Live && i == len(words)-1 && len(w) >= 2 {
			for _, x := range prefixWords([]*openShard{c.sh}, w, 10) {
				if len(c.pl.byWord[x.word]) > 0 {
					add(0.7, false, x.word)
				}
			}
		}
		if len(t.alts) == 0 && MaxEdits(w) > 0 {
			t.known = false
			n := 0
			for _, x := range nearWords([]*openShard{c.sh}, w, MaxEdits(w)) {
				if len(c.pl.byWord[x.word]) > 0 {
					add(float32(wordWeight(howTypo, x.dist)), true, x.word)
					if n++; n == 4 {
						break
					}
				}
			}
		}
		if len(t.alts) == 0 {
			return nil
		}
		out = append(out, t)
	}
	return out
}

type mapAnchor struct {
	rank  float64
	place int32
	exact bool
}

// placeFit reports which terms a place's name satisfies, and whether the terms
// account for the whole name.
func placeFit(tokens []string, terms []*mapTerm) (hit uint32, exact bool) {
	used := map[string]bool{}
	for i, t := range terms {
	alts:
		for k := range t.alts {
			for _, w := range t.alts[k].words {
				if !slices.Contains(tokens, w) {
					continue alts
				}
			}
			hit |= 1 << i
			for _, w := range t.alts[k].words {
				used[w] = true
			}
			break
		}
	}
	exact = hit == 1<<len(terms)-1
	for _, w := range tokens {
		if !used[w] && !genericPlaceWords[w] {
			exact = false
		}
	}
	return hit, exact
}

// Resolve same-named towns before capping the anchors used by street,
// landmark and category searches. Exact names always precede partial ones.
func (ms *mapSearch) anchors(c *mapShard, terms []*mapTerm) []mapAnchor {
	if len(terms) == 0 {
		return nil
	}
	var from []int32
	for k := range terms[0].alts {
		from = append(from, c.pl.byWord[terms[0].alts[k].words[0]]...)
	}
	all := uint32(1)<<len(terms) - 1
	var out []mapAnchor
	seen := map[int32]bool{}
	for _, i := range from {
		if seen[i] {
			continue
		}
		seen[i] = true
		if hit, exact := placeFit(c.pl.tokens[i], terms); hit == all {
			lat, lon := streetLatLon(c.pl.x[i], c.pl.y[i])
			out = append(out, mapAnchor{place: i, exact: exact, rank: scoreAnchor*sizeScore(c.pl, i) + ms.proximity(lat, lon, 0.6)})
		}
	}
	slices.SortFunc(out, func(a, b mapAnchor) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(b.rank, a.rank), cmp.Compare(c.pl.size[b.place], c.pl.size[a.place]), cmp.Compare(a.place, b.place))
	})
	return out
}

// --- reading the query ---

// mapReading is one way of understanding the words.
type mapReading struct {
	street, second []*mapTerm
	place          []*mapTerm
	anchors        []mapAnchor
	exactPlace     bool  // the words must be a place's whole name
	stateIsPlace   bool  // "Washington" was read as the city, not the state
	toward         int32 // when the town can't be matched, prefer what's closest to it
	placeText      string
	penalty        float64
	label          string
}

func wordsOf(w []mapWord) []string {
	out := make([]string, len(w))
	for i := range w {
		out[i] = w[i].text
	}
	return out
}

// readings lists the plausible ways to split the query into street and town,
// including with two words joined: "peach tree" for "Peachtree".
func (ms *mapSearch) readings(c *mapShard, relax int) []*mapReading {
	out := ms.readWords(c, ms.q.words, relax, 0)
	if ms.q.cross >= 0 {
		return out
	}
	w := ms.q.words
	for i := 0; i+1 < len(w); i++ {
		joined := w[i].text + w[i+1].text
		if w[i].seg != w[i+1].seg || len(joined) > 18 || c.df(joined) < 3 || wordClass[w[i].text] != 0 && wordForms[w[i].text] != nil || wordForms[w[i+1].text] != nil {
			continue
		}
		v := slices.Concat(w[:i], []mapWord{{joined, w[i].seg}}, w[i+2:])
		out = append(out, ms.readWords(c, v, relax, 3)...)
	}
	return out
}

func (ms *mapSearch) readWords(c *mapShard, w []mapWord, relax int, extra float64) []*mapReading {
	q := ms.q
	var out []*mapReading
	try := func(street, second, place []string, need bool, penalty float64) {
		r := &mapReading{toward: -1, penalty: penalty + extra, stateIsPlace: q.state != nil && len(place) > 0 && slices.Equal(place, q.stateAs)}
		if len(place) > 0 {
			r.place = ms.placeTerms(c, place, true)
			if r.place == nil {
				return
			}
			r.anchors = ms.anchors(c, r.place)
			if need {
				r.exactPlace = true
				exact := r.anchors[:0:0]
				for _, a := range r.anchors {
					if a.exact {
						exact = append(exact, a)
					}
				}
				r.anchors = exact
			}
			if len(r.anchors) == 0 {
				return
			}
			if q.state != nil && !r.stateIsPlace {
				var in []mapAnchor
				for _, a := range r.anchors {
					la, lo := streetLatLon(c.pl.x[a.place], c.pl.y[a.place])
					if q.state.has(la, lo) {
						in = append(in, a)
					}
				}
				if len(in) == 0 {
					return
				}
				r.anchors = in
			}
			if len(r.anchors) > 16 {
				r.anchors = r.anchors[:16]
			}
			r.placeText = c.pl.names[r.anchors[0].place]
		}
		r.street = ms.streetTerms(c, street)
		if len(r.street) == 0 {
			return
		}
		if second != nil {
			r.second = ms.streetTerms(c, second)
			if len(r.second) == 0 {
				return
			}
		}
		out = append(out, r)
	}
	all := wordsOf(w)
	n := len(all)
	if n == 0 {
		return nil
	}
	if relax >= 1 { // the town isn't helping: look for the street anywhere
		end := n
		for end > 1 && w[end-1].seg != w[0].seg {
			end--
		}
		toward := func(words []string) int32 {
			if pt := ms.placeTerms(c, words, false); pt != nil {
				if a := ms.anchors(c, pt); len(a) > 0 && a[0].exact {
					return a[0].place
				}
			}
			return -1
		}
		try(all[:end], nil, nil, false, 0)
		if end < n && len(out) > 0 {
			out[len(out)-1].toward = toward(all[end:])
		}
		if end == n {
			for k := n - 1; k >= 1; k-- {
				before := len(out)
				try(all[:k], nil, nil, false, float64(n-k)*6)
				if len(out) > before {
					out[before].toward = toward(all[k:])
				}
			}
		}
		return out
	}
	if q.cross > 0 && q.cross < n {
		a, b := all[:q.cross], all[q.cross:]
		if len(ms.q.stateAs) > 0 {
			try(a, b, ms.q.stateAs, true, 0)
		}
		try(a, b, nil, false, 0)
		for k := len(b) - 1; k >= 1; k-- {
			try(a, b[:k], b[k:], true, 0)
		}
		for k := 1; k < len(a); k++ { // the town first: "chicago state and madison"
			try(a[k:], b, a[:k], true, 2)
		}
	}
	// Commas say where the town is.
	if w[n-1].seg != w[0].seg {
		end := 1
		for end < n && w[end].seg == w[0].seg {
			end++
		}
		try(all[:end], nil, all[end:], false, 0)
		// A last part may be a county or neighborhood: use what is left.
		lastSeg := n
		for lastSeg > end && w[lastSeg-1].seg == w[n-1].seg {
			lastSeg--
		}
		if lastSeg > end {
			try(all[:end], nil, all[lastSeg:], false, 3)
			try(all[:end], nil, all[end:lastSeg], false, 3)
		}
		try(all[end:], nil, all[:end], false, 6) // written the other way around
	}
	try(all, nil, nil, false, 0)
	if len(ms.q.stateAs) > 0 { // "Main St, New York": the state is also a city
		try(all, nil, ms.q.stateAs, true, 0)
	}
	for k := n - 1; k >= 1; k-- { // street, then town
		try(all[:k], nil, all[k:], true, splitPenalty)
	}
	for k := 1; k < n; k++ { // town, then street
		try(all[k:], nil, all[:k], true, splitPenalty+3)
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

// --- scoring ---

// mapCand is one possible answer.
type mapCand struct {
	MapPin
	score  float64
	core   string // the distinctive words of the name
	town   int32
	places *placeIndex // town IDs are local to an index
	split  bool        // some words were taken to be a town
	whole  bool        // the entire query is exactly this thing's name
}

const (
	scoreName     = 100.0
	scorePlace    = 62.0
	scoreState    = 26.0
	scoreExact    = 16.0
	scoreFeature  = 12.0
	scoreLandmark = 22.0
	scoreImport   = 10.0
	scoreTownSize = 11.0
	scoreAnchor   = 26.0 // a bigger town is the likelier one of its name
	scoreCenter   = 12.0 // and its center the likelier part of it
	wholeBeatsAll = 46.0 // what a split reading loses to an exact name
	splitPenalty  = 30.0 // reading some words as a town, when none were marked
)

// SearchCenter suppresses incidental proximity in a world view, including
// when looking up places in routing packs or a map still being indexed.
func (opt MapOptions) SearchCenter() *[2]float64 {
	if opt.Zoom <= 3 || opt.Bounds != nil && opt.Bounds[3]-opt.Bounds[1] >= 300 {
		return nil
	}
	return opt.Near
}

// Measure distance in half-screens. Give even the corners most of the
// bonus, then taper it off beyond the visible area. A small distance term
// separates nearby branches and keeps the transition at the edge smooth.
func (ms *mapSearch) proximity(lat, lon, strength float64) float64 {
	p := ms.opt.SearchCenter()
	if p == nil {
		return 0
	}
	km := distanceKM(p[0], p[1], lat, lon)
	reach := max(0.5, 40075*math.Cos(p[0]*math.Pi/180)/math.Exp2(ms.opt.Zoom))
	edge := km / reach
	if b := ms.opt.Bounds; b != nil {
		height := b[2] - p[0]
		if lat < p[0] {
			height = p[0] - b[0]
		}
		width := (b[3] - b[1]) / 2
		if height > 0 && width > 0 {
			edge = max(math.Abs(lat-p[0])/height, math.Abs(math.Remainder(lon-p[1], 360))/width)
		}
	}
	weight := min(76, 11*(ms.opt.Zoom-3)) * strength
	return weight * (0.72/(1+2*max(0, edge-1)) + 0.28/(1+km/reach))
}

// nameFit measures how well a name and the query's words explain each other.
func (c *mapShard) nameFit(name string, terms []*mapTerm, hits []*tm) (fit, detail float64, core string, exact bool) {
	toks := Tokenize(name)
	conflict := false
	var total, got float64
	for i, t := range terms {
		w := t.idf * t.weight()
		if t.begin {
			w = 4
			if slices.ContainsFunc(toks, func(x Token) bool { return strings.HasPrefix(x.Text, t.word) }) {
				got += w
			}
		}
		total += w
		if hits[i] != nil {
			got += w * float64(hits[i].w)
		}
	}
	var nameTotal, nameGot float64
	var coreWords []string
	ordered, pos := true, 0
	dirWanted, typeWanted := false, false
	for i, t := range terms {
		dirWanted = dirWanted || t.class == termDirection
		typeWanted = typeWanted || t.class == termType
		if hits[i] != nil && t.class == termDirection {
			detail += 10
		}
		if hits[i] != nil && t.class == termType {
			detail += 4
		}
		if hits[i] == nil && t.class == termDirection {
			detail -= 3
		}
	}
	for _, x := range toks {
		if x.Extra || IsStop(x.Text) {
			continue
		}
		// Optional road types and directions still matter for exactness.
		// Neither "Park City" nor "City Park Road" is "City Park".
		if pos >= len(terms) || terms[pos].word != x.Text && !slices.Contains(wordForms[terms[pos].word], x.Text) {
			ordered = false
		}
		pos++
		w := c.idf(c.df(x.Text))
		cl, generic := wordClass[x.Text]
		if generic {
			w *= 0.3
		} else {
			coreWords = append(coreWords, x.Text)
		}
		nameTotal += w
		matched := false
		for _, t := range terms {
			if t.matchesToken(x.Text) {
				matched = true
				break
			}
		}
		if matched {
			nameGot += w
		} else if generic && (cl == termDirection && dirWanted || cl == termType && typeWanted) {
			conflict = true
		}
	}
	q := got / max(total, 1e-9)
	n := nameGot / max(nameTotal, 1e-9)
	if nameTotal == 0 {
		n = 1
	}
	if nameGot == 0 && q > 0.9 { // found by its route number or another name
		n = 0.7
	}
	if conflict {
		detail -= 14
	}
	return q * q * (0.45 + 0.55*n), detail, strings.Join(coreWords, " "), ordered && pos == len(terms) && !conflict
}

// A store may append its category to its trading name ("CVS Pharmacy").
// Require an ordered name and the store's own category, so an arbitrary
// business with the same first word does not get this credit.
func storeName(name string, terms []*mapTerm, label string) bool {
	tokens := Tokenize(name)
	if len(tokens) != len(terms)+1 || !slices.Contains(categoryWords[tokens[len(terms)].Text], label) {
		return false
	}
	for i, t := range terms {
		if t.word != tokens[i].Text {
			return false
		}
	}
	return true
}

// cleanName picks the part of a multi-valued name that the query is about.
func cleanName(name string, terms []*mapTerm) string {
	if !strings.Contains(name, ";") {
		return name
	}
	best, score := "", -1
	for _, part := range strings.Split(name, ";") {
		n := 0
		for _, x := range Tokenize(part) {
			for _, t := range terms {
				if t.matchesToken(x.Text) {
					n++
				}
			}
		}
		if n > score {
			best, score = strings.TrimSpace(part), n
		}
	}
	return best
}

type mapDoc struct {
	id   uint32
	hits []*tm
	pre  float64
}

// matchDocs finds entries whose names contain the required terms.
func (ms *mapSearch) matchDocs(c *mapShard, terms []*mapTerm, place []*mapTerm, need float64, limit int) ([]mapDoc, error) {
	var required, optional []int
	for i, t := range terms {
		if t.class == termCore {
			required = append(required, i)
		} else {
			optional = append(optional, i)
		}
	}
	lists := make([][]tm, len(terms))
	for i, t := range terms {
		l, err := termList(c.s, c.lists, t, maskTitle|maskAlias, ms.budget())
		if err != nil {
			return nil, err
		}
		lists[i] = l
	}
	slices.SortFunc(required, func(a, b int) int { return cmp.Compare(len(lists[a]), len(lists[b])) })
	mustHave := len(required)
	if need < 1 {
		mustHave = max(1, int(math.Ceil(float64(len(required))*need)))
	}
	var seed []tm
	if mustHave == len(required) {
		seed = lists[required[0]]
		for _, i := range required[1:] {
			seed = intersectTM(seed, lists[i])
		}
	} else { // most of the words: any entry with the rarer ones
		seen := map[uint32]int{}
		for _, i := range required {
			for _, x := range lists[i] {
				seen[x.id]++
			}
		}
		for id, n := range seen {
			if n >= mustHave {
				seed = append(seed, tm{id: id})
			}
		}
	}
	placeLists := make([][]tm, len(place))
	for i, t := range place {
		l, err := termList(c.s, c.lists, t, maskExtra|maskTitle, ms.budget())
		if err != nil {
			return nil, err
		}
		placeLists[i] = l
	}
	out := make([]mapDoc, 0, min(len(seed), 4096))
	for _, x := range seed {
		inPlace := true
		for _, l := range placeLists {
			if findTM(l, x.id) == nil {
				inPlace = false
				break
			}
		}
		if !inPlace {
			continue
		}
		d := mapDoc{id: x.id, hits: make([]*tm, len(terms))}
		matched := 0
		for i := range terms {
			if h := findTM(lists[i], x.id); h != nil {
				d.hits[i] = h
				d.pre += terms[i].idf * terms[i].weight() * float64(h.w)
				matched++
			}
		}
		tl := max(int(c.s.tlen[x.id]), 1)
		d.pre *= (0.4 + 0.6*min(1, float64(matched)/float64(tl))) * (1 + float64(c.s.imp[x.id])/255)
		out = append(out, d)
	}
	slices.SortFunc(out, func(a, b mapDoc) int { return cmp.Or(cmp.Compare(b.pre, a.pre), cmp.Compare(a.id, b.id)) })
	if len(out) > limit {
		// The global shortlist is ordered by text and importance alone. Keep
		// it intact and also read a bounded number of local matches. Their
		// actual positions (not the hints) decide the final score.
		tail := out[limit:]
		out = out[:limit]
		if p := ms.opt.SearchCenter(); p != nil && len(place) == 0 && ms.opt.Zoom >= 7 && (ms.q.state == nil || ms.q.state.has(p[0], p[1])) {
			if c.local == nil {
				local, err := c.localNames(*p)
				if err != nil {
					return nil, err
				}
				c.local = local
			}
			for _, d := range tail {
				if c.local(d.id) {
					out = append(out, d)
					if len(out) >= limit+min(60, limit) {
						break
					}
				}
			}
		}
	}
	return out, nil
}

// localNames uses existing index data so installed maps need no rebuild.
// Places sets have a precise spatial grid. On street maps the extra field
// lists nearby towns and neighborhoods for each name.
func (c *mapShard) localNames(center [2]float64) (func(uint32) bool, error) {
	x, y := unitsOf(center[0], center[1])
	if c.points {
		keys := map[uint64]bool{}
		if g := c.sh.owner.placesGrid(); g != nil {
			const cells = worldUnits >> 8
			for dx := -1; dx <= 1; dx++ {
				for dy := -1; dy <= 1; dy++ {
					k := cellKey(uint32((int(x>>8)+dx+cells)%cells), uint32(int(y>>8)+dy))
					for _, i := range g.cells[k] {
						keys[azKey(Fold(g.names[g.rec[i]]))] = true
					}
				}
			}
		}
		return func(id uint32) bool { return keys[c.s.azOf(id)] }, nil
	}
	near, town := c.pl.nearest(x, y)
	var lists [][]tm
	for _, i := range []int32{near, town} {
		if i < 0 || len(c.pl.tokens[i]) == 0 {
			continue
		}
		word := slices.MinFunc(c.pl.tokens[i], func(a, b string) int { return cmp.Compare(c.df(a), c.df(b)) })
		l, err := wordList(c.s, word, maskExtra, postingBudget)
		if err != nil {
			return nil, err
		}
		lists = append(lists, l)
		if near == town {
			break
		}
	}
	return func(id uint32) bool {
		for _, l := range lists {
			if findTM(l, id) != nil {
				return true
			}
		}
		return false
	}, nil
}

// placeMatcher scores how well a position fits the town asked for.
type placeMatcher struct {
	c     *mapShard
	r     *mapReading
	memo  map[int32]uint32
	exact map[int32]bool
	full  uint32
}

func newPlaceMatcher(c *mapShard, r *mapReading) *placeMatcher {
	return &placeMatcher{c, r, map[int32]uint32{}, map[int32]bool{}, 1<<len(r.place) - 1}
}

func (p *placeMatcher) bits(i int32) uint32 {
	if i < 0 || int(i) >= len(p.c.pl.tokens) {
		return 0
	}
	v, ok := p.memo[i]
	if !ok {
		var e bool
		v, e = placeFit(p.c.pl.tokens[i], p.r.place)
		p.memo[i], p.exact[i] = v, e
	}
	return v
}

// fit returns 0 to 1, or 0 when the position isn't in that place, along with
// the place it matched.
func (p *placeMatcher) fit(o *streetOcc, lat, lon float64) (float64, int32) {
	best, at := 0.0, int32(-1)
	if p.bits(o.town) == p.full && (p.exact[o.town] || !p.r.exactPlace) {
		best, at = 0.9, o.town
		if p.exact[o.town] {
			best = 1
		}
	}
	if p.bits(o.near) == p.full && (p.exact[o.near] || !p.r.exactPlace) {
		v := 0.85
		if p.exact[o.near] {
			v = 0.97
		}
		if v > best {
			best, at = v, o.near
		}
	}
	if best == 0 && !p.r.exactPlace && p.bits(o.near)|p.bits(o.town) == p.full {
		best = 0.7
	}
	for k, a := range p.r.anchors {
		if k == 6 {
			break
		}
		reach := p.c.pl.reachKM(a.place)
		if d := p.c.pl.distKM(a.place, lat, lon); d < reach {
			v := 0.82 * (1 - d/reach*0.5)
			if !a.exact {
				v *= 0.8
			}
			if v > best {
				best, at = v, a.place
			}
		}
	}
	return best, at
}

// centered favors positions toward the middle of the biggest matching town.
func (p *placeMatcher) centered(lat, lon float64) float64 {
	if len(p.r.anchors) == 0 {
		return 0
	}
	a := p.r.anchors[0].place
	s := scoreCenter * max(0, 1-p.c.pl.distKM(a, lat, lon)/p.c.pl.reachKM(a))
	// "New York" on its own almost always means Manhattan.
	if p.r.place[0].word == "nyc" && lat > 40.70 && lat < 40.88 && lon > -74.02 && lon < -73.91 {
		s += 16
	}
	return s
}

func sizeScore(p *placeIndex, i int32) float64 {
	if i < 0 || int(i) >= len(p.size) {
		return 0
	}
	return min(1, math.Log2(1+float64(p.size[i]))/5.5)
}

// evalStreets turns matching names into scored positions.
func (ms *mapSearch) evalStreets(c *mapShard, r *mapReading, need float64) ([]mapCand, error) {
	limit := 140
	if ms.opt.Live {
		limit = 50
	}
	var place []*mapTerm
	if len(r.place) > 0 {
		place = r.place
	}
	docs, err := ms.matchDocs(c, r.street, place, need, limit)
	if err != nil {
		return nil, err
	}
	if len(docs) == 0 && len(r.place) > 0 { // named differently, but close to the town
		if docs, err = ms.matchDocs(c, r.street, nil, need, limit); err != nil {
			return nil, err
		}
	}
	var pm *placeMatcher
	if len(r.place) > 0 {
		pm = newPlaceMatcher(c, r)
	}
	st := ms.q.state
	if r.stateIsPlace {
		st = nil
	}
	road := ms.q.house != "" || r.street[0].word == "rue" || slices.ContainsFunc(r.street, func(t *mapTerm) bool {
		return t.class == termType && roadSuffix(t.word)
	})
	var out []mapCand
	book := c.sh.owner.info.Book
	for i := range docs {
		if ms.ctx.Err() != nil {
			break
		}
		d := &docs[i]
		ref, err := c.s.ref(d.id)
		if err != nil {
			return nil, err
		}
		name, feature, occ, err := c.db.record(ref)
		if err != nil {
			return nil, err
		}
		if ms.hasDrinkingWater && feature == featureByLabel(mappedDrinkingWater) {
			continue
		}
		fit, detail, core, exact := c.nameFit(name, r.street, d.hits)
		isPlace := c.s.kind[d.id] == KindPlace
		kindName, baseZoom, typeLabel := "street", 14, ""
		switch c.s.kind[d.id] {
		case KindPlace:
			kindName = "place"
		case KindTrail:
			kindName = "trail"
		case KindFeature:
			if int(feature) < len(featureTypes) {
				kindName, baseZoom, typeLabel = "feature", featureTypes[feature].zoom, featureTypes[feature].label
			}
		}
		base := scoreName*fit - r.penalty + scoreImport*float64(c.s.imp[d.id])/255 + detail
		if exact {
			base += scoreExact
		}
		// Keep the full viewport preference between equally good names.
		// A partial road match should not win solely by crossing the center.
		strength := 1.0
		switch {
		case road && kindName == "street":
			base += scoreFeature
		case road:
			strength = 0.5
		case kindName == "feature" && exact:
			base += scoreFeature
			last := r.street[len(r.street)-1].word
			if slices.Contains(categoryWords[last], typeLabel) || slices.Contains(strings.Fields(featureTypes[feature].words), last) {
				base += scoreFeature
			}
		case kindName == "feature" && isStore(feature) && storeName(name, r.street, typeLabel):
			base += scoreName*(1-fit) + scoreFeature
		case (kindName == "street" || kindName == "trail") && !exact && len(r.street) == 1 && core == r.street[0].word:
			// A bare name can mean any segment, e.g. North Broadway.
			base += scoreExact
		case (kindName == "street" || kindName == "trail") && !exact && len(r.street) > 1:
			strength = 0.4
		case !exact:
			strength = min(1, fit)
		}
		if kindName == "trail" && slices.ContainsFunc(r.street, func(t *mapTerm) bool { return t.word == "trail" || t.word == "trl" || t.word == "path" }) {
			base += 18 // someone asking for a trail means the footpath, not a subdivision street
		}
		if isPlace {
			if !exact {
				base -= 18
			}
			if len(r.place) > 0 {
				base -= 10
			}
		}
		title := cleanName(name, r.street)
		if numRE.MatchString(title) { // a stretch named only "95" is shown as the road asked for
			for _, t := range r.street {
				if strings.HasSuffix(t.word, " "+title) {
					title = strings.ToUpper(t.word)
				}
			}
		}
		byTown := map[int32]*mapCand{}
		for k := range occ {
			o := &occ[k]
			lat, lon := streetLatLon(o.x, o.y)
			s := base
			if st != nil {
				if !st.has(lat, lon) {
					continue
				}
				s += scoreState
			}
			explicit := false
			if pm != nil {
				f, at := pm.fit(o, lat, lon)
				if f == 0 {
					continue
				}
				s += scorePlace*f + scoreAnchor*sizeScore(c.pl, at) + pm.centered(lat, lon)
				if len(r.anchors) > 1 {
					s += ms.proximity(lat, lon, 0.5)
				}
				explicit = true
			}
			if isPlace {
				s += 30 * sizeScore(c.pl, o.near)
			} else {
				s += scoreTownSize * sizeScore(c.pl, o.town)
			}
			if r.toward >= 0 {
				s += 70 / (1 + c.pl.distKM(r.toward, lat, lon)/80)
			} else if !explicit {
				weight := strength
				if st != nil {
					weight *= 0.5
				}
				s += ms.proximity(lat, lon, weight)
			}
			key := o.town
			switch {
			case c.points && isStore(feature):
				// Branches can share a tile. Rank each occurrence before
				// deduplication at the collection's precise coordinates.
				key = -2 - int32(k)
			case key < 0:
				key = -2 - int32(o.x>>9)
			}
			if b := byTown[key]; b != nil && b.score >= s {
				continue
			}
			kind, zoom := kindName, baseZoom
			near := c.pl.label(o.near, o.town, "")
			if near == "" && c.points {
				n, t := c.pl.nearest(o.x, o.y)
				near = c.pl.label(n, t, title)
			}
			if isPlace {
				kind, zoom, near = "place", 12, c.pl.label(-1, o.town, name)
				if c.pl.size[max(o.near, 0)] > 12 {
					zoom = 11
				}
			}
			byTown[key] = &mapCand{MapPin: MapPin{Title: title, Kind: kind, Lat: lat, Lon: lon, Zoom: zoom, Near: near, Link: mapLink(book, lat, lon, zoom), Source: c.sh.owner.label(), Type: typeLabel},
				score: s, core: core, town: o.town, places: c.pl, split: r.exactPlace, whole: exact && len(r.place) == 0 && r.penalty == 0 && st == nil}
		}
		found := make([]*mapCand, 0, len(byTown))
		for _, x := range byTown {
			found = append(found, x)
		}
		slices.SortFunc(found, func(a, b *mapCand) int { return compareCandidates(*a, *b) })
		keep := max(12, ms.opt.Limit)
		if pm != nil {
			keep = min(keep, max(3, len(r.anchors)))
		}
		var grid *placesGrid
		if c.points {
			grid = c.sh.owner.placesGrid()
		}
		for k, x := range found {
			if k == keep {
				break
			}
			x.score -= float64(k) * 0.4 // prefer variety across names
			if grid != nil {            // the index knows places to a block or so; the set knows exactly
				if i := grid.exact(name, feature, x.Lat, x.Lon); i >= 0 {
					la, lo := float64(grid.lat[i]), float64(grid.lon[i])
					x.Lat, x.Lon, x.Link = la, lo, mapLink(book, la, lo, x.Zoom)
					x.Water = grid.water[i]
				}
			}
			out = append(out, *x)
		}
	}
	return out, nil
}

// evalCross finds where two named streets meet.
func (ms *mapSearch) evalCross(c *mapShard, r *mapReading) ([]mapCand, error) {
	const each = 40
	a, err := ms.matchDocs(c, r.street, r.place, 1, each)
	if err != nil || len(a) == 0 {
		return nil, err
	}
	b, err := ms.matchDocs(c, r.second, r.place, 1, each)
	if err != nil || len(b) == 0 {
		return nil, err
	}
	type spot struct {
		o    streetOcc
		imp  float64
		lat  float64
		lon  float64
		name string
		fit  float64
		core string
	}
	imp := func(id uint32) float64 { return scoreImport * float64(c.s.imp[id]) / 255 }
	cells := map[uint32][]spot{}
	var pm *placeMatcher
	if len(r.place) > 0 {
		pm = newPlaceMatcher(c, r)
	}
	st := ms.q.state
	if r.stateIsPlace {
		st = nil
	}
	admit := func(o *streetOcc, lat, lon float64) (float64, bool) {
		if st != nil && !st.has(lat, lon) {
			return 0, false
		}
		if pm == nil {
			return 0, true
		}
		f, at := pm.fit(o, lat, lon)
		return f + 0.4*sizeScore(c.pl, at) + pm.centered(lat, lon)/scorePlace, f > 0
	}
	for i := range b {
		ref, err := c.s.ref(b[i].id)
		if err != nil {
			return nil, err
		}
		if c.s.kind[b[i].id] != KindStreet && c.s.kind[b[i].id] != KindTrail {
			continue
		}
		name, _, occ, err := c.db.record(ref)
		if err != nil {
			return nil, err
		}
		fit, _, core, _ := c.nameFit(name, r.second, b[i].hits)
		for k := range occ {
			o := occ[k]
			lat, lon := streetLatLon(o.x, o.y)
			if _, ok := admit(&o, lat, lon); ok {
				key := cellKey(o.x>>5, o.y>>5)
				cells[key] = append(cells[key], spot{o, imp(b[i].id), lat, lon, cleanName(name, r.second), fit, core})
			}
		}
	}
	best := map[string]*mapCand{}
	book := c.sh.owner.info.Book
	for i := range a {
		if ms.ctx.Err() != nil {
			break
		}
		if c.s.kind[a[i].id] != KindStreet && c.s.kind[a[i].id] != KindTrail {
			continue
		}
		ref, err := c.s.ref(a[i].id)
		if err != nil {
			return nil, err
		}
		name, _, occ, err := c.db.record(ref)
		if err != nil {
			return nil, err
		}
		fit, _, core, _ := c.nameFit(name, r.street, a[i].hits)
		title := cleanName(name, r.street)
		for k := range occ {
			o := &occ[k]
			lat, lon := streetLatLon(o.x, o.y)
			f, ok := admit(o, lat, lon)
			if !ok {
				continue
			}
			cx, cy := int(o.x>>5), int(o.y>>5)
			for dx := -1; dx <= 1; dx++ {
				for dy := -1; dy <= 1; dy++ {
					if cx+dx < 0 || cy+dy < 0 {
						continue
					}
					for _, s := range cells[cellKey(uint32(cx+dx), uint32(cy+dy))] {
						if s.core == core {
							continue
						}
						d := distanceKM(lat, lon, s.lat, s.lon)
						if d > 4 {
							continue
						}
						mla, mlo := (lat+s.lat)/2, (lon+s.lon)/2
						score := scoreName*(fit+s.fit)/2 + scorePlace*f + 22/(1+d) + scoreTownSize*sizeScore(c.pl, o.town) - r.penalty + imp(a[i].id) + s.imp
						if st != nil {
							score += scoreState
						}
						if ms.q.crossSur {
							score += 14
						}
						if pm == nil || len(r.anchors) > 1 {
							score += ms.proximity(mla, mlo, 1)
						}
						key := fmt.Sprint(core, "|", s.core, "|", o.town)
						if x := best[key]; x == nil || x.score < score {
							best[key] = &mapCand{MapPin: MapPin{Title: title + " & " + s.name, Kind: "intersection", Lat: mla, Lon: mlo, Zoom: 14, Near: c.pl.label(o.near, o.town, ""),
								Link: mapLink(book, mla, mlo, 14), Source: c.sh.owner.label()}, score: score, core: core + " & " + s.core, town: o.town}
						}
					}
				}
			}
		}
	}
	out := make([]mapCand, 0, len(best))
	for _, x := range best {
		out = append(out, *x)
	}
	return out, nil
}

// --- landmarks from articles ---

func (ms *mapSearch) landmarkTerm(s *shard, shards []*openShard, total float64, w string) *mapTerm {
	t := &mapTerm{word: w, known: true}
	t.alts = append(t.alts, mapAlt{[]string{w}, 1, false, 0})
	df := 0
	if x, ok := s.lookup(w); ok {
		df = x.df
	}
	for _, f := range wordForms[w] {
		if wordClass[f] == termTitle || f == "saint" || f == "mount" || f == "fort" {
			t.alts = append(t.alts, mapAlt{[]string{f}, 0.95, false, 0})
		}
	}
	for _, f := range numberForms(w) {
		t.alts = append(t.alts, mapAlt{[]string{f}, 0.9, false, 0})
	}
	if df == 0 && len(t.alts) == 1 && MaxEdits(w) > 0 {
		t.known = false
		for i, x := range nearWords(shards, w, MaxEdits(w)) {
			if i == 4 {
				break
			}
			t.alts = append(t.alts, mapAlt{[]string{x.word}, float32(wordWeight(howTypo, x.dist)), true, 0})
			df = max(df, x.df)
		}
	}
	if ms.opt.Live && w == ms.q.lastWord() && len(w) >= 3 {
		for _, x := range prefixWords(shards, w, 8) {
			t.alts = append(t.alts, mapAlt{[]string{x.word}, 0.7, false, 0})
			df = max(df, x.df)
		}
	}
	t.idf = math.Log(1 + total/float64(df+1))
	return t
}

func (q *mapQuery) lastWord() string {
	if len(q.all) == 0 {
		return ""
	}
	return q.all[len(q.all)-1]
}

type landmarkHit struct {
	sh    *openShard
	id    uint32
	score float64
	fit   float64
	exact bool
	lat   float64
	lon   float64
	loc   bool
	split bool
}

// evalLandmarks looks for places named in articles that carry coordinates.
func (ms *mapSearch) evalLandmarks(words []string, place []mapAnchor, c *mapShard, penalty float64, relax bool) []landmarkHit {
	var out []landmarkHit
	content := words[:0:0]
	for i, w := range words {
		if ms.opt.Live && i == len(words)-1 && i > 0 && len(w) < 3 {
			continue // checked against the titles afterward
		}
		if !IsStop(w) {
			content = append(content, w)
		}
	}
	if len(content) == 0 {
		return nil
	}
	for rank, sh := range ms.articles {
		s := sh.s
		total := float64(s.toc.Docs)
		sourcePenalty := float64(rank) * 3 // the broadest encyclopedia speaks first
		cache := map[string][]tm{}
		terms := make([]*mapTerm, 0, len(content))
		for _, w := range content {
			terms = append(terms, ms.landmarkTerm(s, []*openShard{sh}, total, w))
		}
		lists := make([][]tm, len(terms))
		missing := 0
		for i, t := range terms {
			l, err := termList(s, cache, t, maskTitle|maskAlias, postingBudget)
			if err != nil {
				sh.fail(err)
				return out
			}
			lists[i] = l
			if len(l) == 0 {
				missing++
			}
		}
		named := map[uint32]bool{}
		if t, ok := s.lookup(nameTerm(nameKey(content))); ok {
			if ps, err := s.postings(t, 64); err == nil {
				for _, p := range ps {
					named[p.id] = true
				}
			}
		}
		var seed []tm
		if missing == 0 {
			order := make([]int, len(lists))
			for i := range order {
				order[i] = i
			}
			slices.SortFunc(order, func(a, b int) int { return cmp.Compare(len(lists[a]), len(lists[b])) })
			seed = lists[order[0]]
			for _, i := range order[1:] {
				seed = intersectTM(seed, lists[i])
			}
		} else if relax && len(terms) > 2 && missing == 1 {
			var rest []tm
			for _, l := range lists {
				if len(l) == 0 {
					continue
				}
				if rest == nil {
					rest = l
				} else {
					rest = intersectTM(rest, l)
				}
			}
			seed = rest
		}
		for id := range named {
			if findTM(seed, id) == nil {
				seed = append(seed, tm{id: id})
			}
		}
		for _, x := range seed {
			if s.kind[x.id] != KindArticle || s.lang[x.id] != langEnglish {
				continue
			}
			lat, lon, ok := s.geoOf(x.id)
			if !ok {
				continue
			}
			if ms.q.state != nil && len(place) >= 0 && penalty >= 0 && ms.stateRequired(words) && !ms.q.state.has(lat, lon) {
				continue
			}
			var got, all float64
			matched, titled := 0, 0
			for i, t := range terms {
				w := t.idf
				all += w
				if h := findTM(lists[i], x.id); h != nil {
					got += w * float64(h.w)
					matched++
					if h.mask&maskTitle != 0 {
						titled++
					}
				}
			}
			q := got / max(all, 1e-9)
			tl := max(int(s.tlen[x.id]), 1)
			cover := min(1, float64(titled)/float64(tl))
			exact := titled == tl && titled == len(terms) && q > 0.98 || named[x.id] && all >= 7 // a common word isn't enough for a nickname
			fit := q * q * (0.35 + 0.65*cover)
			if exact {
				fit = 1
			}
			score := scoreName*fit + 18*float64(s.imp[x.id])/255 + 8*float64(s.size[x.id])/255 - penalty - sourcePenalty
			if exact {
				score += scoreExact + scoreLandmark
			}
			loc := false
			if len(place) > 0 && c != nil {
				bestF := 0.0
				for k, a := range place {
					if k == 8 {
						break
					}
					reach := c.pl.reachKM(a.place) * 1.5
					if d := c.pl.distKM(a.place, lat, lon); d < reach {
						bestF = max(bestF, 1-d/reach*0.4)
					}
				}
				if bestF == 0 {
					continue
				}
				score += scorePlace * bestF
				loc = true
			}
			if ms.q.state != nil && ms.q.state.has(lat, lon) {
				score += scoreState
			}
			if !loc || len(place) > 1 {
				score += ms.proximity(lat, lon, 0.9)
			}
			if ms.opt.Live {
				score += 26 * float64(s.imp[x.id]) / 255 // while typing, the well-known come first
			}
			out = append(out, landmarkHit{sh, x.id, score, fit, exact, lat, lon, loc, loc})
		}
	}
	return out
}

// stateRequired is whether the state was given in addition to these words.
func (ms *mapSearch) stateRequired(words []string) bool {
	return len(ms.q.stateAs) == 0 || !containsAll(words, ms.q.stateAs)
}

func containsAll(words, want []string) bool {
	for _, w := range want {
		if !slices.Contains(words, Stem(w)) {
			return false
		}
	}
	return true
}

// A local search may omit a geographic qualifier in an article title,
// e.g. "Philadelphia City Hall". Check the prefix against the map.
func (p *placeIndex) qualifiedLandmark(title, query string, lat, lon float64) bool {
	prefix, ok := strings.CutSuffix(Fold(title), " "+Fold(query))
	if !ok {
		return false
	}
	if state := stateByName[prefix]; prefix == "united states" || state != nil && state.has(lat, lon) {
		return true
	}
	near, town := p.nearest(unitsOf(lat, lon))
	return near >= 0 && Fold(p.names[near]) == prefix || town >= 0 && Fold(p.names[town]) == prefix
}

func (ms *mapSearch) landmarkCand(h *landmarkHit, streets []*mapShard) (mapCand, bool) {
	a := h.sh.owner
	if a.zim == nil {
		return mapCand{}, false
	}
	idx, err := h.sh.s.ref(h.id)
	if err != nil {
		return mapCand{}, false
	}
	e, err := a.zim.Entry(idx)
	if err != nil {
		return mapCand{}, false
	}
	title := stripSuffix(e.Name(), a.man.Suffixes)
	article := "/kiwix/content/" + a.info.Book + "/" + escapeZimURL(e.URL)
	zoom := 14
	for _, t := range Tokenize(title) {
		if areaWords[t.Text] {
			zoom = 10
		}
	}
	score := h.score
	if !h.exact && !h.split && len(streets) > 0 && ms.opt.SearchCenter() != nil &&
		streets[0].pl.qualifiedLandmark(title, ms.q.raw, h.lat, h.lon) {
		// Restore the exact article score locally, tapering off for
		// places outside the view and at wider zooms.
		local := min(1, ms.proximity(h.lat, h.lon, 1)/42)
		score += local * (scoreName*(1-h.fit) + scoreExact + scoreLandmark)
	}
	if last := ms.q.lastWord(); ms.opt.Live && len(last) < 3 && len(ms.q.all) > 1 {
		if slices.ContainsFunc(Tokenize(title), func(t Token) bool { return strings.HasPrefix(t.Text, last) }) {
			score += 40
		}
	}
	p := MapPin{Title: title, Kind: "landmark", Lat: h.lat, Lon: h.lon, Zoom: zoom, Link: mapLink(ms.book, h.lat, h.lon, zoom), Article: article, Source: a.label()}
	return mapCand{MapPin: p, score: score, town: -1, core: Fold(title), split: h.split, whole: h.exact && !h.split}, true
}

// areaWords mark things better seen from further out.
var areaWords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields("national forest lake canyon river bay island mountains range desert valley county wilderness reservoir sound") {
		m[Stem(w)] = true
	}
	return m
}()

// --- searching ---

// MapOptions steer a map search.
type MapOptions struct {
	Book   string
	Near   *[2]float64
	Bounds *[4]float64 // south, west, north, east (longitude may wrap past 180)
	Zoom   float64
	Live   bool
	Limit  int
}

// MapResponse is what a map search found.
type MapResponse struct {
	Pins          []MapPin      `json:"pins"`
	Outside       []MapPin      `json:"outside,omitempty"` // real places this map doesn't cover
	Total         int           `json:"total"`
	Understood    MapUnderstood `json:"understood"`
	Relaxed       string        `json:"relaxed,omitempty"` // how the search was loosened
	Corrections   []Correction  `json:"corrections,omitempty"`
	Streets       bool          `json:"streets"`
	DrinkingWater string        `json:"drinkingWater,omitempty"`
	Millis        int           `json:"millis"`
}

// FilterDistant narrows the entire interactive result list, including Show
// more, only when the leading result fits both the name and the local view.
// Filter each pin separately: a nearby alternative can rank below a distant
// namesake. Leave broad views and searches for another city alone.
func (r *MapResponse) FilterDistant(opt MapOptions) {
	if opt.Zoom < 9 || opt.SearchCenter() == nil || len(r.Pins) == 0 || r.Relaxed != "" {
		return
	}
	ms := mapSearch{opt: opt}
	best := r.Pins[0]
	local := ms.proximity(best.Lat, best.Lon, 1)
	if local < scoreExact || best.score-local < scoreName {
		return
	}
	distant := func(p MapPin) bool {
		return ms.proximity(p.Lat, p.Lon, 1) < local/5
	}
	n := len(r.Pins)
	r.Pins = slices.DeleteFunc(r.Pins, distant)
	r.Outside = slices.DeleteFunc(r.Outside, distant)
	if len(r.Pins) < n {
		r.Total = len(r.Pins)
	}
}

// InitialCount chooses the first page after all sources have been merged.
// Stop at a gap as large as the exact-name bonus, or a gradual decline
// worth both that bonus and the named-feature bonus. Keep the tail for
// Show more, including on searches where only one result stands out.
func (r *MapResponse) InitialCount(opt MapOptions) int {
	n := min(30, len(r.Pins))
	if n < 2 {
		return n
	}
	ms := mapSearch{opt: opt}
	best := r.Pins[0]
	local := ms.proximity(best.Lat, best.Lon, 1)
	// Offer just a few alternatives when we had to drop query words
	// or even the leader is a distant, low-scoring fallback.
	if r.Relaxed != "" || opt.Zoom >= 7 && opt.SearchCenter() != nil && local < scoreExact && best.score < scoreName+scorePlace {
		n = min(n, 3)
	}
	for i := 1; i < n; i++ {
		p := r.Pins[i]
		if r.Pins[i-1].score-p.score >= scoreExact || best.score-p.score > scoreExact+scoreFeature {
			return i
		}
		// A distant namesake can be nearly tied with a local result.
		if local >= scoreExact && ms.proximity(p.Lat, p.Lon, 1) < local/5 {
			return i
		}
	}
	return n
}

type mapSearch struct {
	ctx              context.Context
	q                *mapQuery
	opt              MapOptions
	book             string // the map being searched
	articles         []*openShard
	hasDrinkingWater bool
}

var coordRE = regexp.MustCompile(`^(?:geo:)?\s*(-?[0-9]{1,2}(?:\.[0-9]+)?)\s*°?\s*([NSns]?)[,\s]+(-?[0-9]{1,3}(?:\.[0-9]+)?)\s*°?\s*([EWew]?)\s*$`)

// parseCoordinates reads "39.74, -104.99" or "39.74 N 104.99 W".
func parseCoordinates(s string) (lat, lon float64, ok bool) {
	m := coordRE.FindStringSubmatch(strings.TrimSpace(s))
	if m == nil || !strings.Contains(m[1]+m[3], ".") {
		return 0, 0, false
	}
	lat, _ = strconv.ParseFloat(m[1], 64)
	lon, _ = strconv.ParseFloat(m[3], 64)
	if strings.EqualFold(m[2], "s") {
		lat = -lat
	}
	if strings.EqualFold(m[4], "w") {
		lon = -lon
	}
	return lat, lon, math.Abs(lat) <= 90 && math.Abs(lon) <= 180
}

// SearchMap finds streets, intersections, towns and landmarks for a map.
func (m *Manager) SearchMap(ctx context.Context, raw string, opt MapOptions) *MapResponse {
	start := time.Now()
	limit := opt.Limit
	if limit <= 0 {
		limit = 30
	}
	q := parseMapQuery(raw)
	resp := &MapResponse{Pins: []MapPin{}, Understood: MapUnderstood{House: q.house, Unit: q.unit, Zip: q.zip}}
	defer func() { resp.Millis = int(time.Since(start).Milliseconds()) }()
	if lat, lon, ok := parseCoordinates(raw); ok {
		resp.Understood = MapUnderstood{}
		resp.Pins = append(resp.Pins, MapPin{Title: fmt.Sprintf("%.5f, %.5f", lat, lon), Kind: "coordinates", Lat: lat, Lon: lon, Zoom: 14, Link: mapLink(opt.Book, lat, lon, 14), Source: "Coordinates"})
		resp.Total, resp.Streets = 1, true
		return resp
	}
	if q.state != nil {
		resp.Understood.State = strings.ToUpper(q.state.code)
	}
	if len(q.all) == 0 {
		return resp
	}
	ms := &mapSearch{q: q, opt: opt}
	var streets, points []*mapShard
	var legacy []string
	m.mu.RLock()
	selected := m.indexes[opt.Book]
	combined := selected != nil && selected.info.StreetZoom > 0
	for _, a := range m.indexes {
		isMap := a.info.Book == opt.Book || (combined && a.info.StreetZoom > 0) || (opt.Book == "" && a.info.Category == "maps")
		for _, sh := range a.shards {
			switch {
			case sh.streets != nil && isMap:
				streets = append(streets, &mapShard{sh: sh, s: sh.s, db: sh.streets, lists: map[string][]tm{}, total: float64(sh.s.toc.Docs)})
			case sh.streets != nil && a.info.Category == "places":
				points = append(points, &mapShard{sh: sh, s: sh.s, db: sh.streets, lists: map[string][]tm{}, total: float64(sh.s.toc.Docs)})
			case sh.streets == nil && !isMap && sh.s.geoCount() > 0:
				ms.articles = append(ms.articles, sh)
			}
		}
		if isMap && len(a.man.Streets) == 0 {
			legacy = append(legacy, a.info.Book)
		}
	}
	m.mu.RUnlock()
	slices.SortFunc(ms.articles, func(a, b *openShard) int { return cmp.Compare(b.s.geoCount(), a.s.geoCount()) })
	// Nearby features come from detailed tiles. Prefer their shard for
	// local labels and for ties between the two editions.
	slices.SortStableFunc(streets, func(a, b *mapShard) int {
		return b.sh.owner.info.StreetZoom - a.sh.owner.info.StreetZoom
	})
	usable := streets[:0]
	for _, c := range streets {
		pl, err := c.db.placeIndex()
		if err != nil {
			c.sh.fail(err)
			continue
		}
		c.pl = pl
		usable = append(usable, c)
	}
	streets = usable
	// Loading the town index on first use can take longer than the live
	// query budget. Start that budget once the map is ready to search.
	wait := 4 * time.Second
	if opt.Live {
		wait = 1200 * time.Millisecond
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	ms.ctx = ctx
	resp.Streets = len(streets) > 0
	ms.book = opt.Book
	if ms.book == "" && len(streets) > 0 {
		ms.book = streets[0].sh.owner.info.Book
	}
	waterSet := m.drinkingWaterSet()
	ms.hasDrinkingWater = waterSet != nil
	if location, bottlesOnly, ok := drinkingWaterQuery(q); ok {
		ms.searchDrinkingWater(resp, waterSet, streets, location, bottlesOnly, limit)
		return resp
	}
	if publicSpringQuery(q) {
		cands := ms.nearby(m, streets, true)
		slices.SortStableFunc(cands, compareCandidates)
		resp.Total = len(cands)
		resp.Pins, _ = dedupeCands(cands, streets, limit)
		return resp
	}
	// Places sets have no towns of their own: they borrow the map's, for
	// reading "near Moab" and for labels.
	for _, c := range points {
		if len(streets) > 0 {
			c.pl = streets[0].pl
		} else if pl, err := c.db.placeIndex(); err == nil {
			c.pl = pl
		} else {
			continue
		}
		c.points = true
		streets = append(streets, c)
	}
	ms.book = opt.Book
	if ms.book == "" && len(streets) > 0 {
		ms.book = streets[0].sh.owner.info.Book
	}
	var cands []mapCand
	var best *mapReading
	bestScore := math.Inf(-1)
	run := func(relax int) {
		for _, c := range streets {
			need := 1.0
			if relax >= 2 {
				need = 0.67
			}
			for _, r := range ms.readings(c, relax) {
				var got []mapCand
				var err error
				if r.second != nil {
					got, err = ms.evalCross(c, r)
				} else {
					got, err = ms.evalStreets(c, r, need)
				}
				if err != nil {
					c.sh.fail(err)
					break
				}
				for i := range got {
					if got[i].score > bestScore {
						bestScore, best = got[i].score, r
					}
				}
				cands = append(cands, got...)
			}
		}
	}
	// Read local category matches before broad name scans can exhaust
	// the live budget. Preserve the source order for equal scores.
	nearby := ms.nearby(m, streets, false)
	run(0)
	lm := ms.landmarks(streets, false)
	cands = append(cands, lm...)
	for _, x := range lm {
		if x.score > bestScore {
			bestScore, best = x.score, nil
		}
	}
	cands = append(cands, nearby...)
	if len(cands) == 0 && q.state != nil && q.ambiguousState { // "Hollywood LA" isn't in Louisiana
		q.state, resp.Understood.State = nil, ""
		run(0)
	}
	if len(cands) == 0 && !opt.Live {
		run(1)
		if len(cands) > 0 {
			resp.Relaxed = "place"
		} else {
			run(2)
			cands = append(cands, ms.landmarks(streets, true)...)
			if len(cands) > 0 {
				resp.Relaxed = "words"
			}
		}
	}
	if best != nil {
		resp.Understood.Place = best.placeText
		resp.Corrections = corrections(append(append(append([]*mapTerm{}, best.street...), best.second...), best.place...))
	}
	// Maps still being indexed can at least offer their named places.
	if legacy != nil {
		pq := ParseQuery(strings.Join(wordsOf(q.words), " "))
		pq.In, pq.Types = legacy, []string{"place"}
		r := m.Search(ctx, pq, Options{Live: opt.Live, Limit: max(60, limit), Near: opt.SearchCenter()})
		for _, p := range MapPins(r, opt.SearchCenter(), opt.Zoom, limit) {
			cands = append(cands, mapCand{MapPin: p, score: 60 + p.score, town: -1, core: Fold(p.Title)})
		}
	}
	// A state's name on its own: show the state.
	if s := stateByName[strings.Join(q.rawWords, " ")]; s != nil && opt.Book != "" {
		lat, lon := (s.lat1+s.lat2)/2, (s.lon1+s.lon2)/2
		for _, c := range streets {
			x, y := unitsOf(lat, lon)
			if n, t := c.pl.nearest(x, y); n >= 0 || t >= 0 || s.code == "ak" || s.code == "hi" {
				cands = append(cands, mapCand{MapPin: MapPin{Title: strings.ToUpper(s.name[:1]) + titleWords(s.name[1:]), Kind: "place", Lat: lat, Lon: lon, Zoom: 6, Link: mapLink(ms.book, lat, lon, 6), Source: "State"},
					score: 158, town: -1, core: s.name, whole: true})
				break
			}
		}
	}
	if slices.ContainsFunc(cands, func(c mapCand) bool { return c.whole && c.Kind != "street" }) {
		for i := range cands {
			if cands[i].split {
				cands[i].score -= wholeBeatsAll
			}
		}
	}
	slices.SortStableFunc(cands, compareCandidates)
	resp.Total = len(cands)
	pins, outside := dedupeCands(cands, streets, limit)
	if q.state != nil { // the state asked for is a safe label even near a border
		code := strings.ToUpper(q.state.code)
		for i := range pins {
			if q.state.has(pins[i].Lat, pins[i].Lon) && !strings.HasSuffix(pins[i].Near, code) && pins[i].Source != "State" {
				if pins[i].Near != "" {
					pins[i].Near += ", "
				}
				pins[i].Near += code
			}
		}
	}
	resp.Pins, resp.Outside = pins, outside
	return resp
}

func titleWords(s string) string {
	b := []byte(s)
	for i := 1; i < len(b); i++ {
		if b[i-1] == ' ' && b[i] >= 'a' && b[i] <= 'z' {
			b[i] -= 32
		}
	}
	return string(b)
}

func corrections(terms []*mapTerm) []Correction {
	var out []Correction
	for _, t := range terms {
		if !t.known && len(t.alts) > 0 {
			for i := range t.alts {
				if t.alts[i].typo {
					out = append(out, Correction{t.word, strings.Join(t.alts[i].words, " ")})
					break
				}
			}
		}
	}
	return out
}

// landmarks searches articles for the query as a name, with and without a town.
func (ms *mapSearch) landmarks(streets []*mapShard, relax bool) []mapCand {
	if len(ms.articles) == 0 {
		return nil
	}
	q := ms.q
	var hits []landmarkHit
	seen := map[string]bool{}
	tryWords := func(w []string, place []mapAnchor, c *mapShard, penalty float64) {
		k := strings.Join(w, " ") + fmt.Sprint(len(place))
		if len(w) == 0 || seen[k] {
			return
		}
		seen[k] = true
		hits = append(hits, ms.evalLandmarks(w, place, c, penalty, relax)...)
	}
	tryWords(q.all, nil, nil, 0)
	words := wordsOf(q.words)
	tryWords(words, nil, nil, 1)
	var c *mapShard
	if len(streets) > 0 {
		c = streets[0]
	}
	if c != nil {
		for k := len(words) - 1; k >= 1; k-- {
			pt := ms.placeTerms(c, words[k:], true)
			if pt == nil {
				continue
			}
			var a []mapAnchor
			for _, x := range ms.anchors(c, pt) {
				if x.exact {
					a = append(a, x)
				}
			}
			if len(a) > 0 {
				tryWords(words[:k], a, c, splitPenalty)
			}
		}
	}
	slices.SortFunc(hits, func(a, b landmarkHit) int { return cmp.Compare(b.score, a.score) })
	var out []mapCand
	got := map[string]bool{}
	for i := range hits {
		if len(out) == max(24, ms.opt.Limit) || ms.ctx.Err() != nil {
			break
		}
		h := &hits[i]
		k := fmt.Sprint(h.sh.owner.info.Book, h.id)
		if got[k] {
			continue
		}
		got[k] = true
		if x, ok := ms.landmarkCand(h, streets); ok {
			out = append(out, x)
		}
	}
	return out
}

// MergePackPins ranks routing-pack matches alongside indexed names. A
// verified house number or shared road node beats an approximate street.
// A substring in a distant address should not displace a local place.
func (r *MapResponse) MergePackPins(raw string, opt MapOptions, extra []MapPin) {
	ms := mapSearch{opt: opt, q: parseMapQuery(raw)}
	q := Fold(raw)
	words := wordsOf(ms.q.words)
	_, categories := categoryKinds(words)
	center := opt.SearchCenter()
	for _, p := range extra {
		if st := ms.q.state; st != nil && !ms.q.ambiguousState && !st.has(p.Lat, p.Lon) {
			continue
		}
		name := Fold(p.Title)
		switch {
		case p.Type == "shared road node" || ms.q.house != "" && strings.HasPrefix(p.Type, "address"):
			p.score = 225
			if strings.Contains(p.Type, "approximate") {
				p.score -= 1
			}
		case name == q:
			p.score = scoreName + scoreExact + scoreFeature
		case strings.HasPrefix(p.Type, "address"):
			p.score = 20
		case strings.HasPrefix(name, q):
			p.score = 85
		default:
			p.score = 60
		}
		strength := 1.0
		if p.score < scoreName {
			strength = 0.4 // a prefix or substring, as with partial road names
		}
		p.score += ms.proximity(p.Lat, p.Lon, strength)
		if p.Kind == "feature" && categories > 0 && categories == len(words) && center != nil && opt.Zoom >= 7 {
			// Compare pack POIs with the distance scores used by nearby().
			if km := distanceKM(center[0], center[1], p.Lat, p.Lon); km <= 40 {
				p.score = nearbyCategoryScore + 20 - 3*km + ms.proximity(p.Lat, p.Lon, 0.2)
			}
		}
		r.Pins = append(r.Pins, p)
		r.Total++
	}
	slices.SortStableFunc(r.Pins, func(a, b MapPin) int { return cmp.Compare(b.score, a.score) })
	// The same business may be in both an installed collection and a pack.
	limit := opt.Limit
	if limit <= 0 {
		limit = 30
	}
	kept := r.Pins[:0]
	for _, p := range r.Pins {
		if slices.ContainsFunc(kept, func(k MapPin) bool {
			return strings.EqualFold(k.Title, p.Title) && distanceKM(k.Lat, k.Lon, p.Lat, p.Lon) < 0.075
		}) {
			continue
		}
		kept = append(kept, p)
		if len(kept) == limit {
			break
		}
	}
	r.Pins = kept
}

func compareCandidates(a, b mapCand) int {
	return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(a.Title, b.Title), cmp.Compare(a.Lat, b.Lat), cmp.Compare(a.Lon, b.Lon))
}

// dedupeCands keeps the best of near-duplicates: one name written two ways, or
// an article about a town the map also lists. Articles become attached to the
// map's own entry, and those outside the map are set aside.
func dedupeCands(cands []mapCand, streets []*mapShard, limit int) (pins, outside []MapPin) {
	pins = []MapPin{}
	var kept []*mapCand
	var titles []string
	sameArea := func(a, b *mapCand, km float64) bool { return distanceKM(a.Lat, a.Lon, b.Lat, b.Lon) < km }
	locate := func(c *mapCand) bool {
		if len(streets) == 0 {
			return true
		}
		x, y := unitsOf(c.Lat, c.Lon)
		for _, s := range streets {
			near, town := s.pl.nearest(x, y)
			if near >= 0 || town >= 0 {
				if c.Near == "" {
					c.Near = s.pl.label(near, town, c.Title)
				}
				return true
			}
		}
		return false
	}
next:
	for i := range cands {
		c := &cands[i]
		if len(pins) >= limit {
			break
		}
		if c.Kind == "landmark" && !locate(c) {
			if c.whole && len(outside) < 3 && !slices.ContainsFunc(outside, func(p MapPin) bool { return p.Title == c.Title }) {
				outside = append(outside, c.MapPin)
			}
			continue
		}
		fc := Fold(c.Title)
		for j, k := range kept {
			same := k.core == c.core
			fk := titles[j]
			switch {
			case c.Water != nil && k.Water != nil:
				if sameArea(c, k, 0.008) {
					continue next
				}
			case c.Kind == "landmark" && k.Kind == "landmark":
				if fc == fk || sameArea(c, k, 0.3) && same {
					continue next
				}
			case c.Kind == "landmark" || k.Kind == "landmark":
				if titlesAgree(fc, fk) && sameArea(c, k, 30) {
					for p := range pins { // one pin, with the best of both
						if pins[p].Title != k.Title || pins[p].Lat != k.Lat {
							continue
						}
						if c.Kind == "landmark" {
							pins[p].Article = c.Article
						} else {
							pins[p].Zoom, pins[p].Near, pins[p].Link = c.Zoom, c.Near, c.Link
							if c.Kind == "place" {
								pins[p].Kind = "place"
							}
						}
					}
					continue next
				}
			case same && c.Kind == k.Kind && sameArea(c, k, 2.5):
				if c.Kind == "feature" && isStore(featureByLabel(c.Type)) && !sameArea(c, k, 0.1) {
					continue // two stores of one chain can be a few blocks apart
				}
				continue next
			case same && c.Kind == k.Kind && c.town >= 0 && c.town == k.town && c.places == k.places && c.Kind == "street":
				continue next
			case fc == fk && c.Kind == "place" && k.Kind == "place" && sameArea(c, k, 8):
				continue next
			}
		}
		kept = append(kept, c)
		titles = append(titles, fc)
		c.MapPin.score = c.score
		pins = append(pins, c.MapPin)
	}
	for i := range pins {
		if s := stateAt(pins[i].Lat, pins[i].Lon); s != "" && pins[i].Source != "State" {
			if pins[i].Near != "" {
				pins[i].Near += ", "
			}
			pins[i].Near += s
		}
	}
	return pins, outside
}

// stateAt names the state at a position when only one state's box contains it.
func stateAt(lat, lon float64) string {
	found := ""
	for i := range usStates {
		s := &usStates[i]
		if lat >= s.lat1 && lat <= s.lat2 && lon >= s.lon1 && lon <= s.lon2 {
			if found != "" {
				return ""
			}
			found = strings.ToUpper(s.code)
		}
	}
	return found
}

// titlesAgree compares names, ignoring ", State" and the way words are shortened.
func titlesAgree(a, b string) bool {
	words := func(s string) []string {
		if i := strings.IndexAny(s, ",("); i > 0 {
			s = s[:i]
		}
		var out []string
		for _, t := range Tokenize(s) {
			if !t.Extra {
				out = append(out, t.Text)
			}
		}
		return out
	}
	x, y := words(a), words(b)
	if len(x) != len(y) || len(x) == 0 {
		return false
	}
	for i := range x {
		if x[i] != y[i] && !slices.Contains(wordForms[x[i]], y[i]) {
			return false
		}
	}
	return true
}
