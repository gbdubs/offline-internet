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
			if skipTags[tag] || hasClass(n, "mw-editsection", "navbox", "reference", "reflist", "metadata", "noprint", "mw-references-wrap") {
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
