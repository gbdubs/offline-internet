package kiwix

import (
	"bytes"
	"encoding/json"
	"io"
	"strings"

	"golang.org/x/net/html"
)

func decodeJSON(r io.Reader, v any) error { return json.NewDecoder(r).Decode(v) }

var skipTags = map[string]bool{
	"script": true, "style": true, "noscript": true, "nav": true, "footer": true,
	"header": true, "svg": true, "button": true, "form": true, "iframe": true, "template": true,
}

// skipClasses mark page furniture, not the article.
var skipClasses = []string{"mw-editsection", "navbox", "reference", "reflist", "metadata", "noprint", "mw-references-wrap"}

var blockTags = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "br": true, "tr": true,
	"table": true, "ul": true, "ol": true, "dl": true, "dd": true, "dt": true, "blockquote": true,
	"pre": true, "figure": true, "figcaption": true, "hr": true, "main": true, "details": true,
}

// HTMLToText extracts readable text from an article page, keeping headings
// and list structure so a language model can follow it.
func HTMLToText(b []byte) (title, text string) {
	doc, err := html.Parse(bytes.NewReader(b))
	if err != nil {
		return "", string(b)
	}
	var sb strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			tag := n.Data
			if tag == "title" && title == "" && n.FirstChild != nil {
				title = strings.TrimSpace(n.FirstChild.Data)
				return
			}
			if skipTags[tag] || hasClass(n, skipClasses...) {
				return
			}
			switch {
			case len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6':
				sb.WriteString("\n\n" + strings.Repeat("#", int(tag[1]-'0')) + " ")
			case tag == "li":
				sb.WriteString("\n- ")
			case tag == "td" || tag == "th":
				sb.WriteString(" | ")
			case blockTags[tag]:
				sb.WriteString("\n")
			}
		}
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if n.Type == html.ElementNode && (blockTags[n.Data] || n.Data[0] == 'h' && len(n.Data) == 2) {
			sb.WriteString("\n")
		}
	}
	walk(doc)
	return title, tidy(sb.String())
}

func hasClass(n *html.Node, classes ...string) bool {
	for _, a := range n.Attr {
		if a.Key == "class" {
			for _, c := range strings.Fields(a.Val) {
				for _, want := range classes {
					if c == want {
						return true
					}
				}
			}
		}
	}
	return false
}

func tidy(s string) string {
	lines := strings.Split(s, "\n")
	var out []string
	blank := 0
	for _, l := range lines {
		l = strings.Join(strings.Fields(l), " ")
		if l == "" || l == "-" || l == "|" {
			blank++
			if blank == 1 && len(out) > 0 {
				out = append(out, "")
			}
			continue
		}
		blank = 0
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// HeadingID finds the id of the heading a section names, so a link can open
// the page there. Section is as rag.Split writes it: the headings above a
// passage, outermost first and without the title, joined by " > ". It
// prefers the heading at that exact place and otherwise takes the first
// heading with the innermost name. It returns "" when there is none.
func HeadingID(b []byte, section string) string {
	if section == "" {
		return ""
	}
	doc, err := html.Parse(bytes.NewReader(b))
	if err != nil {
		return ""
	}
	parts := strings.Split(section, " > ")
	last := parts[len(parts)-1]
	var heads []string // heads[i] is the current heading of level i+1
	exact, named := "", ""
	var walk func(n *html.Node) bool
	walk = func(n *html.Node) bool {
		if n.Type == html.ElementNode {
			if skipTags[n.Data] || hasClass(n, skipClasses...) {
				return false
			}
			if level := headingLevel(n.Data); level > 0 {
				text := headingText(n)
				for len(heads) < level {
					heads = append(heads, "")
				}
				heads = heads[:level]
				heads[level-1] = text
				if text == last {
					id := nodeID(n)
					if id != "" && named == "" {
						named = id
					}
					var path []string
					for _, h := range heads[min(1, len(heads)):] {
						if h != "" {
							path = append(path, h)
						}
					}
					if id != "" && strings.Join(path, " > ") == section {
						exact = id
						return true
					}
				}
				return false
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if walk(c) {
				return true
			}
		}
		return false
	}
	walk(doc)
	if exact != "" {
		return exact
	}
	return named
}

func headingLevel(tag string) int {
	if len(tag) == 2 && tag[0] == 'h' && tag[1] >= '1' && tag[1] <= '6' {
		return int(tag[1] - '0')
	}
	return 0
}

// headingText is a heading's words as HTMLToText writes them.
func headingText(n *html.Node) string {
	var sb strings.Builder
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode && (skipTags[n.Data] || hasClass(n, skipClasses...)) {
			return
		}
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return strings.Join(strings.Fields(sb.String()), " ")
}

// nodeID is an element's id, or else the first id inside it, as older pages
// put it on a span within the heading.
func nodeID(n *html.Node) string {
	for _, a := range n.Attr {
		if a.Key == "id" && a.Val != "" {
			return a.Val
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if id := nodeID(c); id != "" {
			return id
		}
	}
	return ""
}
