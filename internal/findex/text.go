// Package findex is Ark's quick index: a small on-disk index of the names of
// things in the library (article titles, alternate names, section headings,
// place names and document titles) that answers as you type, tolerates typos
// and works on archives that have no full-text index of their own.
//
// Design in brief:
//
//   - One index per archive, so adding, updating or removing content only
//     touches that archive's index. Indexes are disposable and always rebuilt
//     from the archive, so damage is never serious.
//   - The index stores no titles. It stores words and the position of each
//     entry in the archive, then reads the few titles it actually shows.
//   - Entries are numbered best-first, so walking a word's list can stop early
//     and the most important matches are always considered.
//   - The word list is kept in memory. Typos are found by walking it with a
//     bounded edit distance, sharing work between words with common prefixes.
package findex

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

const maxToken = 40

var stopwords = func() map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(`a an and are as at be but by can could did do does for from had has have he her his how i if in into
		is it its me my no not of on or our she should so than that the their them then there these they this to
		was we were what when where which who why will with would you your about`) {
		m[Stem(w)] = true
	}
	return m
}()

var folds = strings.NewReplacer("ß", "ss", "æ", "ae", "œ", "oe", "ø", "o", "ł", "l", "đ", "d", "ð", "d", "þ", "th", "ı", "i")
var symbols = strings.NewReplacer("c++", " cpp ", "c#", " csharp ", "f#", " fsharp ", ".net", " dotnet ")

// Fold lowercases text and removes accents.
func Fold(s string) string {
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToLower(s)
	}
	s = folds.Replace(strings.ToLower(s))
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range norm.NFKD.String(s) {
		if !unicode.Is(unicode.Mn, r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana, unicode.Hangul)
}

// Token is one searchable word. Extra tokens are alternate forms, such as
// "xray" for "x-ray", and don't count toward a title's length.
type Token struct {
	Text  string
	Extra bool
}

// Tokenize splits text into normalized words.
func Tokenize(s string) []Token {
	f := Fold(s)
	if strings.ContainsAny(f, "+#") || strings.Contains(f, ".net") {
		f = symbols.Replace(f)
	}
	var out []Token
	var cur []rune
	var cjk []rune
	seg, hyphen := 0, false
	var prev string
	flush := func(joined bool) {
		if len(cur) > 0 {
			t := string(cur)
			if len(t) > maxToken {
				t = t[:maxToken]
			}
			t = Stem(t)
			out = append(out, Token{Text: t})
			if hyphen && prev != "" && len(prev)+len(t) <= 16 {
				out = append(out, Token{Text: prev + t, Extra: true})
			}
			prev, hyphen = t, joined
			cur, seg = cur[:0], 0
		} else if !joined {
			prev, hyphen = "", false
		}
	}
	flushCJK := func() {
		switch {
		case len(cjk) == 1:
			out = append(out, Token{Text: string(cjk)})
		case len(cjk) > 1:
			for i := 0; i+1 < len(cjk); i++ {
				out = append(out, Token{Text: string(cjk[i : i+2])})
			}
		}
		cjk = cjk[:0]
	}
	rs := []rune(f)
	for i, r := range rs {
		switch {
		case isCJK(r):
			flush(false)
			cjk = append(cjk, r)
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			flushCJK()
			cur = append(cur, r)
			seg++
		case (r == '\'' || r == '’') && len(cur) > 0:
			// o'brien, don't
		case r == '.' && seg == 1 && i+1 < len(rs) && unicode.IsLetter(rs[i+1]):
			seg = 0 // u.s.a
		case r == '-' || r == '‐' || r == '‑':
			flushCJK()
			flush(true)
		default:
			flushCJK()
			flush(false)
		}
	}
	flushCJK()
	flush(false)
	return out
}

// Stem conflates simple English plurals only. Heavier stemming merges words
// people mean differently, and typo handling covers most of the remainder.
func Stem(t string) string {
	n := len(t)
	if n < 4 || t[n-1] != 's' {
		return t
	}
	switch {
	case strings.HasSuffix(t, "ies") && n > 4:
		return t[:n-3] + "y"
	case strings.HasSuffix(t, "sses"), strings.HasSuffix(t, "shes"), strings.HasSuffix(t, "ches"), strings.HasSuffix(t, "xes"):
		return t[:n-2]
	case strings.HasSuffix(t, "ss"), strings.HasSuffix(t, "us"), strings.HasSuffix(t, "is"):
		return t
	}
	return t[:n-1]
}

// IsStop reports whether a normalized word is too common to be useful alone.
func IsStop(t string) bool { return stopwords[t] }

// MaxEdits is how many typos a word of this form may contain. Short words have
// too many neighbors, and numbers and codes such as "n95" must match exactly.
func MaxEdits(t string) int {
	for i := 0; i < len(t); i++ {
		if t[i] >= '0' && t[i] <= '9' {
			return 0
		}
	}
	switch {
	case len(t) < 4:
		return 0
	case len(t) < 8:
		return 1
	}
	return 2
}

// nameKey identifies a whole name regardless of case and common words, so a
// search can recognize that it is exactly one of a thing's alternate names.
func nameKey(words []string) uint64 {
	h := uint64(14695981039346656037)
	mix := func(s string) {
		for i := 0; i < len(s); i++ {
			h = (h ^ uint64(s[i])) * 1099511628211
		}
		h = (h ^ ' ') * 1099511628211
	}
	content := 0
	for _, w := range words {
		if !IsStop(w) {
			content++
		}
	}
	for _, w := range words {
		if content == 0 || !IsStop(w) {
			mix(w)
		}
	}
	return h
}

func tokensKey(toks []Token) uint64 {
	words := make([]string, 0, len(toks))
	for _, t := range toks {
		if !t.Extra {
			words = append(words, t.Text)
		}
	}
	return nameKey(words)
}

// nameTerm is the index entry for a whole name. It starts with a control byte,
// which sorts before every word, and is never matched as a word.
func nameTerm(k uint64) string {
	return string([]byte{1, byte(k >> 32), byte(k >> 24), byte(k >> 16), byte(k >> 8), byte(k)})
}

// azKey packs the start of a name so entries from different archives can be
// put in alphabetical order without reading their titles.
func azKey(folded string) uint64 {
	var k uint64
	n := 0
	for i := 0; i < len(folded) && n < 8; i++ {
		c := folded[i]
		if c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c >= 0x80 {
			k |= uint64(c) << (56 - 8*n)
			n++
		} else if c == ' ' && n > 0 {
			n++ // keeps "a b" before "ab"
		}
	}
	return k
}

// editor measures bounded edit distance (with adjacent swaps) one letter at a
// time, so words sharing a prefix share work.
type editor struct {
	q    string
	max  int
	rows [][]uint8
	word [maxToken + 2]byte
}

func newEditor(q string, max int) *editor {
	e := &editor{q: q, max: max, rows: make([][]uint8, maxToken+2)}
	backing := make([]uint8, (maxToken+2)*(len(q)+1))
	for i := range e.rows {
		e.rows[i] = backing[i*(len(q)+1) : (i+1)*(len(q)+1)]
	}
	for j := range e.rows[0] {
		e.rows[0][j] = uint8(j)
	}
	return e
}

// push extends the word at depth d (1-based) with c. It returns whether any
// word with this prefix could still be within range.
func (e *editor) push(d int, c byte) bool {
	e.word[d] = c
	row, up := e.rows[d], e.rows[d-1]
	row[0] = uint8(d)
	best := row[0]
	for j := 1; j <= len(e.q); j++ {
		cost := uint8(1)
		if e.q[j-1] == c {
			cost = 0
		}
		v := min(up[j]+1, row[j-1]+1, up[j-1]+cost)
		if d > 1 && j > 1 && c == e.q[j-2] && e.word[d-1] == e.q[j-1] {
			v = min(v, e.rows[d-2][j-2]+1)
		}
		row[j] = v
		best = min(best, v)
	}
	return int(best) <= e.max
}

func (e *editor) dist(d int) int { return int(e.rows[d][len(e.q)]) }
