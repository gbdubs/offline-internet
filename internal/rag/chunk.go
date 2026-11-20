// Package rag finds the passages of the library that answer a question:
// it splits articles into passages, turns passages into vectors with a
// small embedding model, and searches and reranks them.
package rag

import (
	"strings"
)

// Passage is a short run of an article, small enough to hand to a language
// model whole: a few paragraphs under one heading.
type Passage struct {
	Section string // the headings above it, outermost first, joined by " > "
	Text    string
	Line    int // 1-based line of the article text where it starts
	Page    int // for a document with pages, the page it is on
}

// SplitOptions sets passage sizes in bytes of text.
type SplitOptions struct {
	Target int // a passage is closed once it reaches this
	Max    int // a single paragraph longer than this is cut at sentences
	Min    int // shorter leftovers are dropped
}

// DefaultSplit is about 250 tokens of English a passage.
var DefaultSplit = SplitOptions{Target: 1000, Max: 1500, Min: 60}

// Split cuts article text, as kiwix.HTMLToText writes it ("## Heading" lines,
// one paragraph a line), into passages that never cross a heading.
func Split(text string, opt SplitOptions) []Passage {
	if opt.Target == 0 {
		opt = DefaultSplit
	}
	var out []Passage
	var heads []string // heads[i] is the current heading of level i+1
	var cur []string
	size, start := 0, 0
	section := func() string {
		var parts []string
		for _, h := range heads[min(1, len(heads)):] { // level 1 is the title
			if h != "" {
				parts = append(parts, h)
			}
		}
		return strings.Join(parts, " > ")
	}
	flush := func() {
		if size >= opt.Min {
			out = append(out, Passage{Section: section(), Text: strings.Join(cur, "\n"), Line: start})
		}
		cur, size = cur[:0], 0
	}
	add := func(s string, line int) {
		if size > 0 && size+len(s) > opt.Max {
			flush()
		}
		if size == 0 {
			start = line
		}
		cur = append(cur, s)
		size += len(s) + 1
		if size >= opt.Target {
			flush()
		}
	}
	for i, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if level, title := heading(line); level > 0 {
			flush()
			for len(heads) < level {
				heads = append(heads, "")
			}
			heads = heads[:level]
			heads[level-1] = title
			continue
		}
		if len(line) <= opt.Max {
			add(line, i+1)
			continue
		}
		for _, piece := range cutSentences(line, opt.Target) {
			add(piece, i+1)
		}
	}
	flush()
	return out
}

func heading(line string) (int, string) {
	n := 0
	for n < len(line) && line[n] == '#' {
		n++
	}
	if n == 0 || n > 6 || n >= len(line) || line[n] != ' ' {
		return 0, ""
	}
	return n, strings.TrimSpace(line[n:])
}

// cutSentences breaks a long paragraph into pieces of about target bytes,
// at sentence ends where it can and at spaces where it must.
func cutSentences(s string, target int) []string {
	var out []string
	for len(s) > target+target/2 {
		cut := -1
		for i := target; i < len(s) && i < target+target/2; i++ {
			if (s[i] == '.' || s[i] == '?' || s[i] == '!' || s[i] == ';') && i+1 < len(s) && s[i+1] == ' ' {
				cut = i + 1
				break
			}
		}
		if cut < 0 {
			cut = strings.LastIndexByte(s[:target+target/2], ' ')
			if cut < target/2 {
				cut = target // no spaces: cut anywhere, on a rune boundary
				for cut < len(s) && s[cut]&0xC0 == 0x80 {
					cut++
				}
			}
		}
		out = append(out, strings.TrimSpace(s[:cut]))
		s = strings.TrimSpace(s[cut:])
	}
	if s != "" {
		out = append(out, s)
	}
	return out
}

// PageMark begins each page of a document's text: a form feed, then
// "[page N]" on a line of its own. The pdftext helper writes it.
const pageMark = "\f[page "

// SplitPages cuts a paged document's text into passages that never cross a
// page. Printed lines are joined back into paragraphs first: a blank line, or
// a short line that ends a sentence, ends a paragraph.
func SplitPages(text string, opt SplitOptions) []Passage {
	if opt.Target == 0 {
		opt = DefaultSplit
	}
	var out []Passage
	for _, chunk := range strings.Split(text, pageMark)[1:] {
		end := strings.IndexByte(chunk, ']')
		if end < 0 {
			continue
		}
		page := 0
		for _, c := range chunk[:end] {
			if c < '0' || c > '9' {
				page = -1
				break
			}
			page = page*10 + int(c-'0')
		}
		if page <= 0 {
			continue
		}
		var paras, cur []string
		for _, line := range strings.Split(chunk[end+1:], "\n") {
			line = strings.TrimLeft(strings.Join(strings.Fields(line), " "), "# ") // no headings here
			if line == "" {
				if len(cur) > 0 {
					paras, cur = append(paras, strings.Join(cur, " ")), nil
				}
				continue
			}
			cur = append(cur, line)
			if last := line[len(line)-1]; len(line) < 40 && (last == '.' || last == ':' || last == '?' || last == '!') {
				paras, cur = append(paras, strings.Join(cur, " ")), nil
			}
		}
		if len(cur) > 0 {
			paras = append(paras, strings.Join(cur, " "))
		}
		for _, p := range Split(strings.Join(paras, "\n"), opt) {
			p.Page, p.Section, p.Line = page, "page "+strings.TrimSpace(chunk[:end]), 0
			out = append(out, p)
		}
	}
	return out
}
