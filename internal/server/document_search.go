package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/gbdubs/offline-internet/internal/doctext"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

const documentLink = "#/documents?file="

type answeringChat struct{}

// Never publish private text to the shared library index. Cache extracted
// text per profile, dropping deleted and changed entries on the next scan.
type documentCache struct {
	mu      sync.Mutex
	entries map[string]cachedText
}
type cachedText struct {
	file userdata.Document
	text string
}

func extractedText(ctx context.Context, path string, b []byte) string {
	if len(b) > 64<<20 {
		return ""
	}
	if strings.EqualFold(filepath.Ext(path), ".json") {
		var doc userdata.Record
		if json.Unmarshal(b, &doc) == nil && doc.Blocks != nil && doc.Kind != "" {
			var out strings.Builder
			out.WriteString(doc.Name + "\n" + doc.Model + "\n" + doc.Spares + "\n")
			for _, block := range doc.Blocks {
				out.WriteString(strings.Join([]string{block.Title, block.Section, block.Text, block.License, block.Link}, "\n") + "\n")
				for _, row := range block.Cells {
					out.WriteString(strings.Join(row, "\t") + "\n")
				}
			}
			b = []byte(out.String())
		}
		// Omit encoded photos, IDs, transient generation state and model reasoning.
		var c struct {
			Chat []struct {
				Text, Role  string
				Files       []struct{ Name, Text string }
				Calc, Sheet *struct{ Title, Text string }
			}
		}
		if json.Unmarshal(b, &c) == nil && c.Chat != nil {
			var out strings.Builder
			for _, m := range c.Chat {
				out.WriteString(m.Role + " › " + m.Text + "\n")
				for _, f := range m.Files {
					out.WriteString(f.Name + "\n" + f.Text + "\n")
				}
				for _, v := range []*struct{ Title, Text string }{m.Calc, m.Sheet} {
					if v != nil {
						out.WriteString(v.Title + "\n" + v.Text + "\n")
					}
				}
			}
			b = []byte(out.String())
		}
	}
	text, _, _ := doctext.Extract(ctx, path, b)
	return text
}

func (p *personal) documentText(ctx context.Context, id string) (string, string, error) {
	path, data, err := p.saved.DocumentFile(id, true)
	if err != nil {
		return "", "", err
	}
	text := extractedText(ctx, path, data)
	if text == "" {
		return "", "", errors.New("no readable text. Open the original in Finder")
	}
	return filepath.Base(path), text, nil
}

func (s *Server) apiDocumentText(w http.ResponseWriter, r *http.Request) (any, error) {
	name, text, err := person(r).documentText(r.Context(), r.URL.Query().Get("id"))
	return map[string]string{"name": name, "text": text}, err
}

func (s *Server) apiDocumentSearch(w http.ResponseWriter, r *http.Request) (any, error) {
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	return person(r).search(ctx, findex.ParseQuery(r.URL.Query().Get("q")), false), nil
}

func (p *personal) search(ctx context.Context, q *findex.Query, ask bool) []findex.Result {
	out := []findex.Result{}
	if p == nil || q.Text == "" || q.Scope == "names" || len(q.Terms) > 64 || (len(q.In) > 0 && !findex.MatchStored(q.In, "documents", "documents", "Ark Documents")) || findex.MatchStored(q.Not, "documents", "documents", "Ark Documents") {
		return out
	}
	cache := &p.text
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if ctx.Err() != nil {
		return out
	}
	next := map[string]cachedText{}
	budget := 64 << 20
	skip, _ := ctx.Value(answeringChat{}).(string)
	err := p.saved.VisitDocuments(func(f userdata.Document, read func() ([]byte, error)) bool {
		if ctx.Err() != nil {
			return false
		}
		ext := strings.ToLower(filepath.Ext(f.Path))
		entry, ok := cache.entries[f.ID]
		cached := ok && entry.file == f
		if f.ID == skip || len(q.Types) > 0 && !(slices.Contains(q.Types, "pdf") && ext == ".pdf") || ext == ".pdf" && slices.Contains(q.NotTypes, "pdf") {
			if cached && len(entry.text) <= budget {
				next[f.ID] = entry
				budget -= len(entry.text)
			}
			return true
		}
		var text string
		switch ext {
		case ".txt", ".md", ".markdown", ".csv", ".tsv", ".json", ".geojson", ".gpx", ".xml", ".log", ".yaml", ".yml", ".html", ".htm", ".pdf", ".doc", ".docx", ".rtf", ".odt", ".wordml", ".webarchive", ".xlsx", ".xlsm", ".pptx":
			if cached {
				text = entry.text
			} else if f.Size <= 64<<20 {
				if b, err := read(); err == nil {
					text = extractedText(ctx, f.Path, b)
					// A truncated string may still hold the entire extracted document.
					text = strings.Clone(text)
					cached = true
				}
			}
			// Remember scans with no text layer, too.
			if cached && len(text) <= budget && ctx.Err() == nil {
				next[f.ID] = cachedText{f, text}
				budget -= len(text)
			}
		}
		score, snippet := documentMatch(q, f.Path, text, ask)
		if score > 0 && (!ask || text != "") {
			out = append(out, findex.Result{Title: f.Path, Link: documentLink + url.QueryEscape(f.ID), Source: "Ark Documents", Item: "documents", Kind: "document", Why: "text", Snippet: snippet, Size: int(f.Size), Score: float64(score)})
		}
		return true
	})
	if err == nil && !errors.Is(ctx.Err(), context.Canceled) {
		cache.entries = next
	}
	slices.SortStableFunc(out, func(a, b findex.Result) int { return int(b.Score - a.Score) })
	return out
}

// A prefix starts at a word boundary. An exact word also ends at one.
func documentIndex(s, word string, exact, prefix bool) int {
	if !exact && !prefix {
		return strings.Index(s, word)
	}
	part := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for start := 0; start < len(s); {
		i := strings.Index(s[start:], word)
		if i < 0 {
			break
		}
		i += start
		left, _ := utf8.DecodeLastRuneInString(s[:i])
		right, _ := utf8.DecodeRuneInString(s[i+len(word):])
		if !part(left) && (prefix || !part(right)) {
			return i
		}
		start = i + 1
	}
	return -1
}

// Folding accents and ligatures changes byte offsets. Locate the original
// passage without keeping a second index of every character in the file.
func documentOffset(text string, pos int) int {
	start := 0
	for pos > 0 && start < len(text) {
		end := min(start+4096, len(text))
		for end < len(text) && !utf8.RuneStart(text[end]) {
			end--
		}
		size := len(findex.Fold(text[start:end]))
		if size <= pos {
			pos -= size
			start = end
			continue
		}
		for i, r := range text[start:end] {
			if r < utf8.RuneSelf {
				pos--
			} else {
				pos -= len(findex.Fold(string(r)))
			}
			if pos < 0 {
				return start + i
			}
		}
		start = end
	}
	return start
}

// Search requires each positive term. Ask also accepts partial overlap for
// natural-language questions, ranking exact title and phrase matches first.
func documentMatch(q *findex.Query, path, text string, ask bool) (int, string) {
	title, body := findex.Fold(path), findex.Fold(text)
	score, pos := 0, -1
	for _, term := range q.Terms {
		word := findex.Fold(term.Text)
		if term.Exact {
			word = strings.TrimPrefix(word, "=")
		}
		if term.Prefix {
			word = strings.TrimRight(word, "*")
		}
		if ask && !term.Phrase {
			word = strings.Trim(word, "?!.,:;")
		}
		exact := term.Exact || term.Phrase || q.Match == "exact"
		optional := ask && !exact && !term.Title && !term.Neg && !term.Prefix
		if word == "" || optional && findex.IsStop(findex.Stem(word)) {
			continue
		}
		name := documentIndex(title, word, exact, term.Prefix) >= 0
		at := -1
		if !term.Title {
			at = documentIndex(body, word, exact, term.Prefix)
		}
		if term.Neg {
			if name || at >= 0 {
				return 0, ""
			}
			continue
		}
		if !name && at < 0 {
			if optional {
				continue
			}
			return 0, ""
		}
		score += 4
		if name {
			score += 2
		}
		if term.Phrase {
			score += 3
		}
		if at >= 0 && pos < 0 {
			pos = at
		}
	}
	if score == 0 {
		return 0, ""
	}
	if pos > 0 && len(body) != len(text) {
		pos = documentOffset(text, pos)
	}
	start := max(0, pos-100)
	for start > 0 && start < len(text) && !utf8.RuneStart(text[start]) {
		start--
	}
	end := min(len(text), start+320)
	if ask {
		end = min(len(text), start+1300)
	}
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	return score, strings.Clone(strings.TrimSpace(text[start:end]))
}
