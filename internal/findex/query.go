package findex

import (
	"strings"
	"unicode"
)

// Query is a parsed search. Everything that can be typed as an operator can
// also be set by the filter controls; both end up here.
type Query struct {
	Raw   string  `json:"raw"`
	Text  string  `json:"text"` // the query without operators
	Terms []QTerm `json:"-"`

	In       []string `json:"in,omitempty"`       // sources to include
	Not      []string `json:"not,omitempty"`      // sources to leave out
	Types    []string `json:"types,omitempty"`    // kinds to include
	NotTypes []string `json:"notTypes,omitempty"` // kinds to leave out
	Sort     string   `json:"sort,omitempty"`     // best, az, za, source, newest, longest
	Match    string   `json:"match,omitempty"`    // smart or exact
	Scope    string   `json:"scope,omitempty"`    // all, names or text
	Lang     string   `json:"lang,omitempty"`     // a language code, or "all"; English by default
}

// QTerm is one word or quoted phrase.
type QTerm struct {
	Text   string
	Words  []string // normalized
	Neg    bool     // -word
	Phrase bool     // "two words"
	Prefix bool     // word*
	Exact  bool     // =word
	Title  bool     // title:word
}

var sorts = map[string]string{"best": "best", "relevance": "best", "az": "az", "a-z": "az", "title": "az", "za": "za", "z-a": "za",
	"source": "source", "newest": "newest", "new": "newest", "longest": "longest", "long": "longest"}

// typeAliases lets people use natural words in type: filters.
var typeAliases = map[string]string{"article": "article", "articles": "article", "page": "article", "pages": "article",
	"place": "place", "places": "place", "map": "place", "maps": "place", "location": "place",
	"pdf": "pdf", "pdfs": "pdf", "doc": "pdf", "docs": "pdf", "document": "pdf", "documents": "pdf", "book": "pdf", "books": "pdf",
	"guide": "guide", "guides": "guide", "collection": "collection", "collections": "collection", "library": "collection",
	"tool": "page", "ark": "page", "street": "street", "streets": "street", "road": "street", "roads": "street",
	"trail": "trail", "trails": "trail", "hike": "trail", "hiking": "trail", "feature": "feature", "features": "feature", "peak": "feature", "peaks": "feature"}

// NormalizeType maps a typed type name to a kind name, or "".
func NormalizeType(s string) string { return typeAliases[strings.ToLower(strings.TrimSpace(s))] }

// NormalizeSort maps a typed sort name to its canonical form, or "".
func NormalizeSort(s string) string { return sorts[strings.ToLower(strings.TrimSpace(s))] }

// lexeme is one space-separated piece of the query.
type lexeme struct {
	neg    bool
	key    string
	value  string
	quoted bool
}

func lex(s string) []lexeme {
	var out []lexeme
	r := []rune(s)
	i := 0
	readValue := func() (string, bool) {
		if i < len(r) && (r[i] == '"' || r[i] == '“') {
			i++
			st := i
			for i < len(r) && r[i] != '"' && r[i] != '”' {
				i++
			}
			v := string(r[st:i])
			if i < len(r) {
				i++
			}
			return v, true
		}
		st := i
		for i < len(r) && !unicode.IsSpace(r[i]) {
			i++
		}
		return string(r[st:i]), false
	}
	for i < len(r) {
		if unicode.IsSpace(r[i]) {
			i++
			continue
		}
		l := lexeme{}
		if r[i] == '-' && i+1 < len(r) && !unicode.IsSpace(r[i+1]) {
			l.neg = true
			i++
		}
		// A key is letters followed by a colon and something to apply it to.
		j := i
		for j < len(r) && unicode.IsLetter(r[j]) {
			j++
		}
		if j > i && j+1 < len(r) && r[j] == ':' && !unicode.IsSpace(r[j+1]) {
			if k := strings.ToLower(string(r[i:j])); operators[k] {
				l.key = k
				i = j + 1
			}
		}
		l.value, l.quoted = readValue()
		if l.value != "" {
			out = append(out, l)
		}
	}
	return out
}

var operators = map[string]bool{"in": true, "source": true, "from": true, "not": true, "type": true, "kind": true, "is": true, "cat": true,
	"category": true, "sort": true, "match": true, "scope": true, "title": true, "intitle": true, "lang": true, "language": true}

// ParseQuery reads the search language:
//
//	bleeding -nose          leave out a word
//	"first aid"             exact phrase
//	tourn*                  word beginning
//	=mercury                this exact word, no typo matching
//	title:compass           only in names
//	in:medical -in:reddit   choose sources (collection, category or archive)
//	type:pdf -type:place    choose kinds of result
//	sort:az                 best, az, za, source, newest, longest
//	match:exact             no typo or synonym matching
//	scope:names             names only (fastest); scope:text for full text only
func ParseQuery(raw string) *Query {
	if len(raw) > 600 {
		raw = raw[:600]
	}
	q := &Query{Raw: raw}
	var text []string
	for _, l := range lex(raw) {
		switch l.key {
		case "in", "source", "from":
			if l.neg {
				q.Not = append(q.Not, l.value)
			} else {
				q.In = append(q.In, l.value)
			}
			continue
		case "not":
			q.Not = append(q.Not, l.value)
			continue
		case "type", "kind", "is":
			if t := NormalizeType(l.value); t != "" {
				if l.neg {
					q.NotTypes = append(q.NotTypes, t)
				} else {
					q.Types = append(q.Types, t)
				}
				continue
			}
			if l.key == "is" {
				l.value = "is:" + l.value
				break
			}
			continue
		case "cat", "category":
			if l.neg {
				q.Not = append(q.Not, l.value)
			} else {
				q.In = append(q.In, l.value)
			}
			continue
		case "sort":
			if s := NormalizeSort(l.value); s != "" {
				q.Sort = s
			}
			continue
		case "match":
			if v := strings.ToLower(l.value); v == "exact" || v == "smart" {
				q.Match = v
			}
			continue
		case "lang", "language":
			if v := NormalizeLang(l.value); v != "" {
				q.Lang = v
			}
			continue
		case "scope":
			if v := strings.ToLower(l.value); v == "all" || v == "names" || v == "text" {
				q.Scope = v
			}
			continue
		}
		t := QTerm{Text: l.value, Neg: l.neg, Phrase: l.quoted, Title: l.key == "title" || l.key == "intitle"}
		v := l.value
		if !l.quoted {
			if strings.HasPrefix(v, "=") && len(v) > 1 {
				t.Exact = true
				v = v[1:]
			}
			if strings.HasSuffix(v, "*") && len(v) > 1 {
				t.Prefix = true
				v = strings.TrimRight(v, "*")
			}
		}
		for _, w := range Tokenize(v) {
			if !w.Extra {
				t.Words = append(t.Words, w.Text)
			}
		}
		if len(t.Words) == 0 {
			continue
		}
		if len(t.Words) == 2 && !l.quoted {
			if c := RoadCode(t.Words[0], t.Words[1]); c != "" { // I-25, N-95
				t.Words = []string{c}
			}
		}
		if len(t.Words) > 1 && !l.quoted {
			// "x-ray" or "U.S.A/Canada" typed as one piece: treat as separate words.
			for _, w := range t.Words {
				q.Terms = append(q.Terms, QTerm{Text: w, Words: []string{w}, Neg: t.Neg, Exact: t.Exact, Title: t.Title})
			}
		} else {
			q.Terms = append(q.Terms, t)
		}
		if !t.Neg {
			switch {
			case l.quoted:
				text = append(text, `"`+l.value+`"`)
			default:
				text = append(text, v)
			}
		}
	}
	q.Text = strings.Join(text, " ")
	return q
}
