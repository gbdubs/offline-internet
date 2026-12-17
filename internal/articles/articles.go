// Package articles turns a folder of short Markdown articles into a ZIM
// archive that Ark installs like any other collection, so the articles are
// read in the reader, found by search and cited by the assistant.
package articles

import (
	"errors"
	"fmt"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

// Article is one Markdown file: front matter, then a body.
type Article struct {
	Slug, Title, Section, Summary string
	Body                          string // Markdown
}

// Collection describes what a folder of articles becomes.
type Collection struct {
	Name        string   // the archive's name, such as "ark_en_without-power"
	Title       string   // shown as the collection's title
	Description string   // under 80 characters
	Intro       string   // a paragraph at the top of the main page
	Sections    []string // in the order the main page lists them
	Start       string   // an article to point to first, or ""
	Printable   bool     // include cut list, drawing and print styles and a reader print control
}

// WithoutPower is the collection of articles in catalog/without-power.
var WithoutPower = Collection{
	Name:        "ark_en_without-power",
	Title:       "Without power: how-to articles",
	Description: "Practical answers for getting through a power outage",
	Intro: "Short, practical answers for doing everyday things when the power is out: getting in and out, staying warm or cool, " +
		"water, food, news, light, backup power, health needs and what to do when the power returns. Each article lists the public sources it draws on.",
	Sections: []string{"Start here", "Doors, gates and home devices", "Staying warm", "Staying cool", "Water, toilets and washing", "Food and cooking",
		"News, phones and staying in touch", "Light", "Backup power and generators", "Health and medical needs", "Money, fuel and getting around",
		"Family, pets and long outages", "Before an outage", "When the power comes back"},
	Start: "first-hour",
}

// Construction is the collection in catalog/construction.
var Construction = Collection{
	Name:        "ark_en_construction",
	Title:       "Construction guides and FAQs",
	Description: "Six small projects, workshop skills and answers for beginners",
	Intro:       "Choose a project or look up a problem. Each plan includes its own drawing, cut list and checks. These original designs have been reviewed on paper only and need field testing. Source links are optional further reading online.",
	Sections:    []string{"Projects", "Skills", "Frequently asked questions"},
	Start:       "choose-a-project",
	Printable:   true,
}

// PetCare is the collection in catalog/pet-care.
var PetCare = Collection{
	Name:        "ark_en_pet-care",
	Title:       "Pet care for dogs and cats",
	Description: "Emergency first aid, poisoning, safe foods and feeding for dogs and cats",
	Intro:       "Start with the warning signs below if your pet is sick or injured. These guides were drafted with AI assistance and have not been reviewed by a veterinarian. Seek veterinary care for emergencies. The guides work offline. Source links may need internet.",
	Sections:    []string{"First aid", "Signs of illness", "Poisoning", "Food and water", "Emergency planning"},
	Start:       "emergency",
	Printable:   true,
}

// Load reads every .md file in dir.
func Load(dir string) ([]Article, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, err
	}
	var out []Article
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		a, err := parse(strings.TrimSuffix(filepath.Base(f), ".md"), string(b))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Base(f), err)
		}
		out = append(out, a)
	}
	return out, nil
}

var slugRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func parse(slug, text string) (Article, error) {
	a := Article{Slug: slug}
	if !slugRE.MatchString(slug) {
		return a, errors.New("file names must be lowercase words joined by hyphens")
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	rest, ok := strings.CutPrefix(text, "---\n")
	if !ok {
		return a, errors.New("no front matter")
	}
	head, body, ok := strings.Cut(rest, "\n---\n")
	if !ok {
		return a, errors.New("front matter isn't closed with ---")
	}
	for _, line := range strings.Split(head, "\n") {
		k, v, _ := strings.Cut(line, ":")
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "title":
			a.Title = v
		case "section":
			a.Section = v
		case "summary":
			a.Summary = v
		}
	}
	a.Body = strings.TrimSpace(body)
	if a.Title == "" || a.Section == "" || a.Summary == "" || a.Body == "" {
		return a, errors.New("title, section, summary and a body are all needed")
	}
	return a, nil
}

// Check finds problems that would make an article misleading or broken:
// links to articles that don't exist, a missing sources list, or Markdown the
// renderer doesn't support.
func Check(arts []Article, c Collection) []string {
	var probs []string
	slugs := map[string]bool{}
	for _, a := range arts {
		slugs[a.Slug] = true
	}
	for _, a := range arts {
		if !slices.Contains(c.Sections, a.Section) {
			probs = append(probs, fmt.Sprintf("%s: unknown section %q", a.Slug, a.Section))
		}
		_, bad := render(a.Body, slugs)
		for _, b := range bad {
			probs = append(probs, a.Slug+": "+b)
		}
		if !strings.Contains(a.Body, "\n## Sources") || !strings.Contains(a.Body[strings.Index(a.Body, "## Sources"):], "](http") {
			probs = append(probs, a.Slug+": no sources")
		}
	}
	if c.Start != "" && !slugs[c.Start] {
		probs = append(probs, "the start article "+c.Start+" is missing")
	}
	return probs
}

// Build writes the archive.
func Build(arts []Article, c Collection, out string, date time.Time) error {
	if probs := Check(arts, c); len(probs) > 0 {
		return fmt.Errorf("articles have problems:\n  %s", strings.Join(probs, "\n  "))
	}
	slices.SortFunc(arts, func(a, b Article) int { return strings.Compare(a.Title, b.Title) })
	slugs := map[string]bool{}
	for _, a := range arts {
		slugs[a.Slug] = true
	}
	css, printSlot := style, ""
	if c.Printable {
		css += projectStyle
		printSlot = `<span data-ark-print></span>`
	}
	items := []zim.Item{{Path: "style.css", Mime: "text/css", Data: []byte(css)}}
	for _, a := range arts {
		body, _ := render(a.Body, slugs)
		page := fmt.Sprintf(`<nav class="crumbs"><a href="index">%s</a> › <a href="index#%s">%s</a>%s</nav>
<main><h1>%s</h1>
%s</main>`, esc(c.Title), anchor(a.Section), esc(a.Section), printSlot, esc(a.Title), body)
		items = append(items, zim.Item{Path: a.Slug, Title: a.Title, Mime: "text/html", Data: []byte(doc(a.Title, a.Summary, page)), Front: true})
	}
	items = append(items, zim.Item{Path: "index", Title: c.Title, Mime: "text/html", Data: []byte(doc(c.Title, c.Description, indexPage(arts, c))), Front: true})
	return zim.Write(out, zim.Book{Main: "index", Items: items, Metadata: map[string]string{
		"Name": c.Name, "Title": c.Title, "Description": c.Description, "Language": "eng",
		"Creator": "Ark", "Publisher": "Ark", "Date": date.Format("2006-01-02"),
		"Tags": "_category:other;_pictures:no;_videos:no;_details:yes",
	}})
}

func indexPage(arts []Article, c Collection) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<main class=\"home\"><h1>%s</h1>\n<p class=\"lead\">%s</p>\n", esc(c.Title), esc(c.Intro))
	if i := slices.IndexFunc(arts, func(a Article) bool { return a.Slug == c.Start }); i >= 0 {
		fmt.Fprintf(&b, "<p class=\"start\"><a href=\"%s\">%s</a><br>%s</p>\n", arts[i].Slug, esc(arts[i].Title), esc(arts[i].Summary))
	}
	b.WriteString("<nav class=\"toc\">")
	for _, s := range c.Sections {
		if slices.ContainsFunc(arts, func(a Article) bool { return a.Section == s && a.Slug != c.Start }) {
			fmt.Fprintf(&b, "<a href=\"#%s\">%s</a> ", anchor(s), esc(s))
		}
	}
	b.WriteString("</nav>\n")
	for _, s := range c.Sections {
		var list []Article
		for _, a := range arts {
			if a.Section == s && a.Slug != c.Start {
				list = append(list, a)
			}
		}
		if len(list) == 0 {
			continue
		}
		fmt.Fprintf(&b, "<h2 id=\"%s\">%s</h2>\n<ul class=\"list\">\n", anchor(s), esc(s))
		for _, a := range list {
			fmt.Fprintf(&b, "<li><a href=\"%s\">%s</a><span>%s</span></li>\n", a.Slug, esc(a.Title), esc(a.Summary))
		}
		b.WriteString("</ul>\n")
	}
	b.WriteString("</main>")
	return b.String()
}

func doc(title, desc, body string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title><meta name="description" content="%s"><link rel="stylesheet" href="style.css"></head>
<body>%s</body></html>
`, esc(title), esc(desc), body)
}

func esc(s string) string { return html.EscapeString(s) }

func anchor(s string) string {
	return strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(s), "-"), "-")
}

var (
	olRE   = regexp.MustCompile(`^\d+\.\s+`)
	linkRE = regexp.MustCompile(`\[([^\]]+)\]\(([^)\s]+)\)`)
	boldRE = regexp.MustCompile(`\*\*([^*]+)\*\*`)
	itRE   = regexp.MustCompile(`\*([^*\s][^*]*)\*`)
)

// render turns the small Markdown subset articles use into HTML, and reports
// what it couldn't: links to unknown articles and unsupported syntax.
func render(md string, slugs map[string]bool) (string, []string) {
	var b strings.Builder
	var bad []string
	var para []string
	list := ""  // "ul" or "ol" while in a list
	quote := "" // a callout being gathered
	flushPara := func() {
		if len(para) > 0 {
			b.WriteString("<p>" + inline(strings.Join(para, " "), slugs, &bad) + "</p>\n")
			para = nil
		}
	}
	flushList := func() {
		if list != "" {
			b.WriteString("</" + list + ">\n")
			list = ""
		}
	}
	flushQuote := func() {
		if quote == "" {
			return
		}
		cls := "note"
		switch {
		case strings.HasPrefix(quote, "**Danger"):
			cls = "note danger"
		case strings.HasPrefix(quote, "**Warning"):
			cls = "note warning"
		}
		b.WriteString(`<p class="` + cls + `">` + inline(quote, slugs, &bad) + "</p>\n")
		quote = ""
	}
	flush := func() { flushPara(); flushList(); flushQuote() }
	startList := func(kind string) {
		flushPara()
		flushQuote()
		if list != kind {
			flushList()
			b.WriteString("<" + kind + ">\n")
			list = kind
		}
	}
	lines := strings.Split(md, "\n")
	for i := 0; i < len(lines); i++ {
		raw := lines[i]
		line := strings.TrimRight(raw, " \t")
		t := strings.TrimSpace(line)
		switch {
		case t == "":
			flush()
		case strings.HasPrefix(t, "### "):
			flush()
			b.WriteString("<h3>" + inline(t[4:], slugs, &bad) + "</h3>\n")
		case strings.HasPrefix(t, "## "):
			flush()
			fmt.Fprintf(&b, "<h2 id=\"%s\">%s</h2>\n", anchor(t[3:]), inline(t[3:], slugs, &bad))
		case strings.HasPrefix(t, "#"):
			flush()
			bad = append(bad, "unsupported heading: "+t)
			b.WriteString("<h2>" + inline(strings.TrimLeft(t, "# "), slugs, &bad) + "</h2>\n")
		case strings.HasPrefix(t, ">"):
			flushPara()
			flushList()
			q := strings.TrimSpace(strings.TrimPrefix(t, ">"))
			if quote != "" {
				quote += " "
			}
			quote += q
		case strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* "):
			if line != t {
				bad = append(bad, "nested list: "+t)
			}
			startList("ul")
			b.WriteString("<li>" + inline(t[2:], slugs, &bad) + "</li>\n")
		case olRE.MatchString(t):
			startList("ol")
			b.WriteString("<li>" + inline(olRE.ReplaceAllString(t, ""), slugs, &bad) + "</li>\n")
		case t == "```text":
			flush()
			start := i + 1
			i++
			for i < len(lines) && strings.TrimSpace(lines[i]) != "```" {
				i++
			}
			if i == len(lines) {
				bad = append(bad, "unclosed drawing")
			}
			b.WriteString("<pre>" + esc(strings.Join(lines[start:i], "\n")) + "</pre>\n")
		case strings.HasPrefix(t, "|"):
			flush()
			start := i
			for i+1 < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i+1]), "|") {
				i++
			}
			table, err := renderTable(lines[start : i+1])
			if err != nil {
				bad = append(bad, err.Error()+": "+t)
			}
			b.WriteString(table)
		case strings.HasPrefix(t, "```") || strings.HasPrefix(t, "<") || strings.HasPrefix(t, "!["):
			flush()
			bad = append(bad, "unsupported syntax: "+t)
			para = append(para, t)
		default:
			if list != "" { // a line continuing a list item
				flushList()
			}
			flushQuote()
			para = append(para, t)
		}
	}
	flush()
	return b.String(), bad
}

// Cut lists use plain text cells, outer pipes and a row of --- below the header.
func renderTable(lines []string) (string, error) {
	if len(lines) < 3 {
		return "", errors.New("unsupported or incomplete table")
	}
	var b strings.Builder
	b.WriteString("<table><thead>")
	columns := 0
	for i, line := range lines {
		row := strings.TrimSpace(line)
		if len(row) < 2 || !strings.HasSuffix(row, "|") {
			return "", errors.New("missing closing pipe")
		}
		cells := strings.Split(row[1:len(row)-1], "|")
		if i == 0 {
			columns = len(cells)
		}
		if len(cells) != columns {
			return "", errors.New("uneven table")
		}
		if i == 1 {
			for _, cell := range cells {
				if strings.TrimSpace(cell) != "---" {
					return "", errors.New("missing table separator")
				}
			}
			b.WriteString("</thead><tbody>")
			continue
		}
		tag := "td"
		if i == 0 {
			tag = "th"
		}
		b.WriteString("<tr>")
		for _, cell := range cells {
			fmt.Fprintf(&b, "<%s>%s</%s>", tag, esc(strings.TrimSpace(cell)), tag)
		}
		b.WriteString("</tr>")
	}
	b.WriteString("</tbody></table>\n")
	return b.String(), nil
}

func inline(s string, slugs map[string]bool, bad *[]string) string {
	var b strings.Builder
	last := 0
	for _, m := range linkRE.FindAllStringSubmatchIndex(s, -1) {
		b.WriteString(emphasis(esc(s[last:m[0]])))
		text, target := s[m[2]:m[3]], s[m[4]:m[5]]
		switch {
		case strings.HasPrefix(target, "https://") || strings.HasPrefix(target, "http://"):
			fmt.Fprintf(&b, `<a href="%s" class="ext">%s</a>`, esc(target), emphasis(esc(text)))
		case slugs[target]:
			fmt.Fprintf(&b, `<a href="%s">%s</a>`, target, emphasis(esc(text)))
		default:
			*bad = append(*bad, "link to unknown article: "+target)
			b.WriteString(emphasis(esc(text)))
		}
		last = m[1]
	}
	b.WriteString(emphasis(esc(s[last:])))
	return b.String()
}

func emphasis(s string) string {
	s = boldRE.ReplaceAllString(s, "<strong>$1</strong>")
	return itRE.ReplaceAllString(s, "<em>$1</em>")
}

const style = `:root{--ink:#22201c;--muted:#6b665d;--bg:#fbfaf7;--line:#e4e0d6;--accent:#1f5fa8;--warn:#fff4d6;--warnline:#e0b234;--danger:#fde8e4;--dangerline:#c8402a}
@media (prefers-color-scheme:dark){:root{--ink:#ece8df;--muted:#a8a296;--bg:#1d1c1a;--line:#3a3833;--accent:#8ab8ff;--warn:#3a3220;--warnline:#c79a2a;--danger:#3d2420;--dangerline:#e0705a}}
html{background:var(--bg);color:var(--ink)}
body{font:17px/1.6 -apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;max-width:46rem;margin:0 auto;padding:1.2rem 1.2rem 3rem}
h1{font-size:1.75rem;line-height:1.25;margin:.4rem 0 1rem}
h2{font-size:1.2rem;margin:2rem 0 .5rem;padding-top:.4rem;border-top:1px solid var(--line)}
h3{font-size:1.05rem;margin:1.4rem 0 .4rem}
a{color:var(--accent)}
li{margin:.3rem 0}
.crumbs{font-size:.85rem;color:var(--muted)}.crumbs a{color:var(--muted)}
.note{padding:.7rem .9rem;border-left:4px solid var(--line);background:rgba(127,127,127,.08);border-radius:4px}
.note.warning{background:var(--warn);border-color:var(--warnline)}
.note.danger{background:var(--danger);border-color:var(--dangerline)}
#sources+ul{font-size:.88rem;color:var(--muted)}
a.ext{word-break:break-word}
.lead{font-size:1.05rem;color:var(--muted)}
.start{font-size:1.1rem;padding:.8rem 1rem;border:1px solid var(--line);border-radius:8px}
.start a{font-weight:600}
.toc{display:flex;flex-wrap:wrap;gap:.3rem .9rem;font-size:.92rem;margin:1rem 0}
.list{list-style:none;padding:0}.list li{margin:.65rem 0}.list span{display:block;font-size:.9rem;color:var(--muted)}`

const projectStyle = `
.crumbs button{font:inherit;color:var(--accent);background:none;border:1px solid var(--line);border-radius:6px;padding:.2rem .6rem;cursor:pointer}
[data-ark-print]{display:block;margin:.5rem 0}
pre{overflow:auto;font:clamp(12px,2.5vw,16px)/1.2 Menlo,monospace;padding:.9em;background:rgba(127,127,127,.06);border:1px solid var(--line);border-radius:6px}
table{width:100%;border-collapse:collapse;font-size:.95em;line-height:1.4}
th,td{text-align:left;padding:.4em;border:1px solid var(--line)}
th{background:rgba(127,127,127,.08)}
@media print{
 html:root{filter:none!important;--bg:white;--ink:black;--muted:#333;--line:#999;--accent:black;--warn:white;--danger:white}
 body{padding:0;max-width:none;font-size:11pt;line-height:1.35}
 .crumbs,.toc{display:none}
 h1,h2,h3{break-after:avoid;margin:.8em 0 .3em}
 h1{font-size:17pt}h2{font-size:13pt}h3{font-size:12pt}
 pre{overflow:visible;font-size:10pt;border:0;padding:.3em}
 table,pre,li,.note,#sources+ul{break-inside:avoid}
}`
