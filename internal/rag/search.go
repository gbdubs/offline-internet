package rag

import (
	"context"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"
)

// Article is a page that might hold the answer: a keyword search result.
type Article struct {
	Link   string // as the reader opens it
	Title  string
	Source string // the collection it is in
}

// Hit is a passage chosen for a question.
type Hit struct {
	Article
	Section  string
	Text     string
	Position int     // which passage of the article
	Page     int     // for a document with pages, the page it is on
	Score    float64 // the reranker's, higher is better
	Anchor   string  // the id of its section's heading in the page, if known
}

// Href is the link that opens the hit: its article at its section, or its
// page of a document.
func (h Hit) Href() string {
	if h.Page > 0 {
		return h.Link + "#page=" + strconv.Itoa(h.Page)
	}
	if h.Anchor != "" {
		return h.Link + "#" + url.PathEscape(h.Anchor)
	}
	return h.Link
}

// Reranker scores how well each document answers a question; *Helper is one.
type Reranker interface {
	Rerank(ctx context.Context, question string, docs []string) ([]float64, error)
}

// Located names a passage: an article and which passage of its Split.
type Located struct {
	Article
	Position int
	// Hash is PassageHash of the passage when it was indexed, or 0 if
	// unknown. An article can change after it is indexed; the hash finds
	// the passage where it is now, or shows that it is gone.
	Hash uint64
}

// locate returns where in ps the passage is now, or -1.
func (l Located) locate(ps []Passage) int {
	if l.Hash == 0 {
		if l.Position < len(ps) {
			return l.Position
		}
		return -1
	}
	if l.Position < len(ps) && PassageHash(ps[l.Position].Section, ps[l.Position].Text) == l.Hash {
		return l.Position
	}
	for n, p := range ps {
		if PassageHash(p.Section, p.Text) == l.Hash {
			return n
		}
	}
	return -1
}

// Retriever picks the passages of the library that best answer a question.
// Candidates come from two places: the articles keyword search found, cut
// into passages, and passages whose meaning is near the question's in the
// passage indexes. A reranking model then reads each candidate beside the
// question and orders them.
type Retriever struct {
	Rerank Reranker
	// Passages returns an article or document cut into passages, and its
	// title.
	Passages func(ctx context.Context, link string) (title string, ps []Passage, err error)
	// Near returns passages near the question in the passage indexes. It may
	// be nil, and may return nothing while no index is built.
	Near func(ctx context.Context, question string, k int) []Located
}

// Limits on the work one question may cause.
const (
	maxArticles   = 12 // keyword results cut into passages
	poolPassages  = 40 // of those passages, the most promising by shared words
	nearPassages  = 40 // from the passage indexes
	rerankAtMost  = 60 // candidates the reranking model reads
	perArticle    = 3  // passages returned from one article
	passageBudget = 1600
)

type candidate struct {
	Hit
	rank float64 // reciprocal rank fusion score before reranking
}

// Search returns up to k passages for the question, best first.
func (r *Retriever) Search(ctx context.Context, question string, articles []Article, k int) ([]Hit, error) {
	if len(articles) > maxArticles {
		articles = articles[:maxArticles]
	}
	// Cut the keyword results into passages.
	texts := make([][]Passage, len(articles))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 6)
	for i, a := range articles {
		wg.Add(1)
		go func(i int, a Article) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			if title, ps, err := r.Passages(ctx, a.Link); err == nil {
				texts[i] = ps
				if articles[i].Title == "" {
					articles[i].Title = title
				}
			}
		}(i, a)
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var pool []candidate
	for i, ps := range texts {
		for n, p := range ps {
			pool = append(pool, candidate{Hit: Hit{Article: articles[i], Section: p.Section, Text: p.Text, Position: n, Page: p.Page}})
		}
	}
	pool = sharedWords(question, pool, poolPassages)

	// Add passages near the question in meaning.
	var near []candidate
	if r.Near != nil {
		type doc struct {
			title string
			ps    []Passage
		}
		cache := map[string]doc{}
		for i, a := range articles { // already cut above
			cache[a.Link] = doc{a.Title, texts[i]}
		}
		for _, a := range r.Near(ctx, question, nearPassages) {
			d, ok := cache[a.Link]
			if !ok {
				d.title, d.ps, _ = r.Passages(ctx, a.Link)
				cache[a.Link] = d
			}
			if a.Title == "" {
				a.Title = d.title
			}
			if n := a.locate(d.ps); n >= 0 {
				near = append(near, candidate{Hit: Hit{Article: a.Article, Section: d.ps[n].Section, Text: d.ps[n].Text, Position: n, Page: d.ps[n].Page}})
			}
		}
	}
	cands := fuse(pool, near)
	if len(cands) > rerankAtMost {
		cands = cands[:rerankAtMost]
	}
	if len(cands) == 0 {
		return nil, nil
	}
	docs := make([]string, len(cands))
	for i, c := range cands {
		docs[i] = PassageText(c.Title, c.Section, c.Text)
	}
	scores, err := r.Rerank.Rerank(ctx, question, docs)
	if err != nil {
		return nil, err
	}
	for i := range cands {
		cands[i].Score = scores[i]
	}
	sort.SliceStable(cands, func(i, j int) bool { return cands[i].Score > cands[j].Score })
	var out []Hit
	per := map[string]int{}
	for _, c := range cands {
		if per[c.Link] >= perArticle {
			continue
		}
		per[c.Link]++
		out = append(out, c.Hit)
		if len(out) == k {
			break
		}
	}
	return out, nil
}

// PassageText is a passage as the models read it: under its article's title
// and headings.
func PassageText(title, section, text string) string {
	head := title
	if section != "" {
		head += " > " + section
	}
	if len(text) > passageBudget {
		text = text[:passageBudget]
		text = strings.ToValidUTF8(text, "")
	}
	return head + "\n" + text
}

// fuse merges ranked lists by reciprocal rank, so that a passage both lists
// like comes first and neither list can crowd out the other.
func fuse(lists ...[]candidate) []candidate {
	type key struct {
		link string
		n    int
	}
	at := map[key]int{}
	var out []candidate
	for _, l := range lists {
		for rank, c := range l {
			k := key{c.Link, c.Position}
			i, ok := at[k]
			if !ok {
				i = len(out)
				at[k] = i
				out = append(out, c)
			}
			out[i].rank += 1 / float64(60+rank+1)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].rank > out[j].rank })
	return out
}

var questionStop = map[string]bool{}

func init() {
	for _, w := range strings.Fields("a an the of to in on for and or is are was were be been do does did i my me we our you your it its this that with at by from as how what when where why which who can could should would will if not no so than then there their they them he she his her have has had about into out up down over under after before again more most some any each just only very too also") {
		questionStop[w] = true
	}
}

// Keywords reduces a question to the words worth searching for, since
// keyword search matches words and common ones only add noise.
func Keywords(question string) string {
	var out []string
	seen := map[string]bool{}
	for _, w := range strings.FieldsFunc(question, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' && r != '-'
	}) {
		l := strings.ToLower(w)
		if len(w) < 2 || questionStop[l] || seen[l] {
			continue
		}
		seen[l] = true
		out = append(out, w)
		if len(out) == 24 {
			break
		}
	}
	if len(out) == 0 {
		return strings.TrimSpace(question)
	}
	return strings.Join(out, " ")
}

func words(s string) []string {
	return strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
}

// sharedWords keeps the n passages sharing the most words with the question,
// counting rare words for more. It keeps the reranking model's work bounded
// when keyword search returns long articles.
func sharedWords(question string, pool []candidate, n int) []candidate {
	if len(pool) <= n {
		return pool
	}
	want := map[string]bool{}
	for _, w := range words(question) {
		if len(w) > 2 && !questionStop[w] {
			want[w] = true
		}
	}
	if len(want) == 0 {
		return pool[:n]
	}
	has := make([]map[string]bool, len(pool))
	df := map[string]int{}
	for i, c := range pool {
		has[i] = map[string]bool{}
		for _, w := range words(c.Title + " " + c.Section + " " + c.Text) {
			if want[w] && !has[i][w] {
				has[i][w] = true
				df[w]++
			}
		}
	}
	score := make([]float64, len(pool))
	for i := range pool {
		for w := range has[i] {
			score[i] += math.Log(1 + float64(len(pool))/float64(1+df[w]))
		}
	}
	order := make([]int, len(pool))
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(a, b int) bool { return score[order[a]] > score[order[b]] })
	out := make([]candidate, n)
	for i := range out {
		out[i] = pool[order[i]]
	}
	return out
}
