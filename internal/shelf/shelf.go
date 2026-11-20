// Package shelf builds a text-only archive from a hand-picked set of Project
// Gutenberg books (catalog/shelves.json). Each book's HTML edition is
// downloaded from a Gutenberg mirror, its pictures are removed, and the books
// are written into one ZIM that Ark installs like any other collection.
package shelf

import (
	"context"
	"fmt"
	"html"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Mirrors are tried in order for each book. %[1]d is the ebook number.
// www.gutenberg.org asks programs to use a mirror, so it comes last.
var Mirrors = []string{
	"https://gutenberg.pglaf.org/cache/epub/%[1]d/pg%[1]d-images.html",
	"https://www.gutenberg.org/cache/epub/%[1]d/pg%[1]d-images.html",
}

var (
	get       = download.GetSmall
	retryWait = 2 * time.Second
)

// Build downloads the shelf's books and writes the archive to out, reporting
// progress as books arrive. A few missing books are skipped; more than one
// in ten is an error.
func Build(ctx context.Context, out string, s *catalog.Shelf, date time.Time, progress func(done, total int)) error {
	pages := make([][]byte, len(s.Books))
	var mu sync.Mutex
	var wg sync.WaitGroup
	var missing []string
	done := 0
	sem := make(chan struct{}, 4) // gentle on the mirror
	for i, b := range s.Books {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
			case <-ctx.Done():
				return
			}
			defer func() { <-sem }()
			page, err := fetch(ctx, b.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				missing = append(missing, fmt.Sprintf("%s (%d): %v", b.Title, b.ID, err))
			} else {
				pages[i] = page
			}
			done++
			if progress != nil {
				progress(done, len(s.Books))
			}
		}()
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(missing)*10 > len(s.Books) {
		slices.Sort(missing)
		return fmt.Errorf("couldn't download %d of %d books from Project Gutenberg; try again later. First: %s", len(missing), len(s.Books), missing[0])
	}
	for _, m := range missing {
		log.Printf("shelf %s: skipped %s", s.ID, m)
	}
	book, err := Assemble(s, pages, date)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	return zim.Write(out, book)
}

func fetch(ctx context.Context, id int) ([]byte, error) {
	var last error
	for try := 0; try < 2; try++ {
		for _, m := range Mirrors {
			b, err := get(ctx, fmt.Sprintf(m, id))
			if err == nil && len(b) > 0 {
				return b, nil
			}
			if err == nil {
				err = fmt.Errorf("empty file")
			}
			last = err
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
		}
		select {
		case <-time.After(retryWait):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	return nil, last
}

// Assemble turns downloaded pages (nil for a book that couldn't be fetched)
// into an archive: a main page listing the books by section, an index by
// author, and one page per book.
func Assemble(s *catalog.Shelf, pages [][]byte, date time.Time) (zim.Book, error) {
	items := []zim.Item{{Path: "shelf.css", Mime: "text/css", Data: []byte(style)}}
	paths := make([]string, len(s.Books))
	used := map[string]bool{"index": true, "authors": true, "shelf.css": true}
	for i, b := range s.Books {
		if pages[i] == nil {
			continue
		}
		p := slug(b.Title) + "-" + slug(surname(b.Author))
		if used[p] {
			p += fmt.Sprintf("-%d", b.ID)
		}
		used[p] = true
		paths[i] = p
		css, body := Clean(pages[i])
		page := fmt.Sprintf(`<nav class="crumbs"><a href="index">%s</a> › <a href="index#%s">%s</a> · <a href="authors#%s">%s</a></nav>
<div class="book">%s</div>`, esc(s.Title), slug(b.Section), esc(b.Section), slug(b.Author), esc(b.Author), body)
		title := b.Title + " — " + b.Author
		items = append(items, zim.Item{Path: p, Title: title, Mime: "text/html", Data: []byte(doc(title, about(b), css, page)), Front: true})
	}
	if !slices.ContainsFunc(paths, func(p string) bool { return p != "" }) {
		return zim.Book{}, fmt.Errorf("no books could be downloaded")
	}
	items = append(items,
		zim.Item{Path: "index", Title: s.Title, Mime: "text/html", Data: []byte(doc(s.Title, s.Description, "", indexPage(s, paths))), Front: true},
		zim.Item{Path: "authors", Title: s.Title + ": authors", Mime: "text/html", Data: []byte(doc(s.Title+": authors", s.Description, "", authorsPage(s, paths)))},
	)
	return zim.Book{Main: "index", Items: items, Metadata: map[string]string{
		"Name": s.Name, "Title": s.Title, "Description": s.Description, "Language": "eng",
		"Creator": "Project Gutenberg", "Publisher": "Ark", "Date": date.Format("2006-01-02"),
		"Tags": "_category:gutenberg;gutenberg;_pictures:no;_videos:no;_details:yes",
	}}, nil
}

func about(b catalog.ShelfBook) string {
	if b.Year > 0 {
		return fmt.Sprintf("%s, %d", b.Author, b.Year)
	}
	return b.Author
}

var (
	styleRE  = regexp.MustCompile(`(?is)<style[^>]*>(.*?)</style>`)
	bodyRE   = regexp.MustCompile(`(?is)<body[^>]*>(.*)</body>`)
	scriptRE = regexp.MustCompile(`(?is)<script\b.*?</script>`)
	imgRE    = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	linkRE   = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	// A link to a picture's full-size file, which isn't in the archive.
	picRE = regexp.MustCompile(`(?is)<a\b[^>]*\bhref="images/[^"]*"[^>]*>(.*?)</a>`)
)

// Clean takes a Gutenberg HTML edition and returns its styles and the
// contents of its body, without pictures or scripts.
func Clean(page []byte) (css, body string) {
	s := string(page)
	head, rest := s, s
	if i := strings.Index(strings.ToLower(s), "<body"); i >= 0 {
		head, rest = s[:i], s[i:]
	}
	var styles []string
	for _, m := range styleRE.FindAllStringSubmatch(head, -1) {
		styles = append(styles, m[1])
	}
	if m := bodyRE.FindStringSubmatch(rest); m != nil {
		body = m[1]
	} else {
		body = rest
	}
	body = scriptRE.ReplaceAllString(body, "")
	body = picRE.ReplaceAllString(body, "$1")
	body = imgRE.ReplaceAllString(body, "")
	body = linkRE.ReplaceAllString(body, "")
	css = strings.Join(styles, "\n")
	return css, strings.TrimSpace(body)
}

func indexPage(s *catalog.Shelf, paths []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<main class=\"home\"><h1>%s</h1>\n<p class=\"lead\">%s</p>\n", esc(s.Title), esc(s.Intro))
	b.WriteString(`<nav class="toc">`)
	for _, sec := range s.Sections {
		fmt.Fprintf(&b, `<a href="#%s">%s</a> `, slug(sec), esc(sec))
	}
	b.WriteString(`<a href="authors">By author</a></nav>` + "\n")
	for _, sec := range s.Sections {
		var idx []int
		for i, bk := range s.Books {
			if bk.Section == sec && paths[i] != "" {
				idx = append(idx, i)
			}
		}
		if len(idx) == 0 {
			continue
		}
		slices.SortStableFunc(idx, func(x, y int) int { return s.Books[x].Year - s.Books[y].Year })
		fmt.Fprintf(&b, "<h2 id=\"%s\">%s</h2>\n<ul class=\"list\">\n", slug(sec), esc(sec))
		for _, i := range idx {
			fmt.Fprintf(&b, "<li><a href=\"%s\">%s</a><span>%s</span></li>\n", paths[i], esc(s.Books[i].Title), esc(about(s.Books[i])))
		}
		b.WriteString("</ul>\n")
	}
	b.WriteString(`<p class="credit">These texts come from <a href="https://www.gutenberg.org/" class="ext">Project Gutenberg</a>, without their pictures. Each keeps Project Gutenberg's notes and license.</p></main>`)
	return b.String()
}

func authorsPage(s *catalog.Shelf, paths []string) string {
	byAuthor := map[string][]int{}
	var authors []string
	for i, bk := range s.Books {
		if paths[i] == "" {
			continue
		}
		if byAuthor[bk.Author] == nil {
			authors = append(authors, bk.Author)
		}
		byAuthor[bk.Author] = append(byAuthor[bk.Author], i)
	}
	slices.SortFunc(authors, func(a, b string) int {
		return strings.Compare(strings.ToLower(surname(a)+" "+a), strings.ToLower(surname(b)+" "+b))
	})
	var b strings.Builder
	fmt.Fprintf(&b, "<nav class=\"crumbs\"><a href=\"index\">%s</a></nav>\n<main><h1>Authors</h1>\n<ul class=\"list\">\n", esc(s.Title))
	for _, a := range authors {
		fmt.Fprintf(&b, "<li id=\"%s\"><b>%s</b>", slug(a), esc(a))
		for _, i := range byAuthor[a] {
			fmt.Fprintf(&b, "<span><a href=\"%s\">%s</a></span>", paths[i], esc(s.Books[i].Title))
		}
		b.WriteString("</li>\n")
	}
	b.WriteString("</ul></main>")
	return b.String()
}

// surname is the last word of a name, ignoring suffixes like "Jr.".
func surname(name string) string {
	f := strings.Fields(strings.TrimSuffix(strings.TrimSuffix(name, ", Jr."), " Jr."))
	if len(f) == 0 {
		return name
	}
	return f[len(f)-1]
}

var nonWord = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	return strings.Trim(nonWord.ReplaceAllString(strings.ToLower(s), "-"), "-")
}

func esc(s string) string { return html.EscapeString(s) }

func doc(title, desc, css, body string) string {
	if css != "" {
		css = "<style>" + css + "</style>"
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title><meta name="description" content="%s">%s<link rel="stylesheet" href="shelf.css"></head>
<body>%s</body></html>
`, esc(title), esc(desc), css, body)
}

// style comes after each book's own styles, so it wins where they disagree.
const style = `:root{--ink:#22201c;--muted:#6b665d;--bg:#fbfaf7;--line:#e4e0d6;--accent:#1f5fa8}
@media (prefers-color-scheme:dark){:root{--ink:#ece8df;--muted:#a8a296;--bg:#1d1c1a;--line:#3a3833;--accent:#8ab8ff}}
html{background:var(--bg);color:var(--ink)}
body{font:18px/1.6 Charter,"Iowan Old Style",Georgia,serif;max-width:42rem;margin:0 auto;padding:1.2rem 1.2rem 3rem;background:var(--bg);color:var(--ink)}
a:link,a:visited,a:hover{background-color:transparent;color:var(--accent)}
h1,h2,h3,h4{line-height:1.25}
hr{border:0;border-top:1px solid var(--line)}
table{border-color:var(--line)}
.crumbs{font:14px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;color:var(--muted);margin-bottom:1rem}.crumbs a:link,.crumbs a:visited{color:var(--muted)}
#pg-header,#pg-footer{font-size:.85rem;color:var(--muted)}
#pg-header #pg-header-authlist,#pg-footer li{color:var(--muted)}
.home h1{font-size:1.9rem;margin:.4rem 0 1rem}
.home h2{font-size:1.2rem;margin:2rem 0 .5rem;padding-top:.4rem;border-top:1px solid var(--line)}
.lead{font-size:1.05rem;color:var(--muted)}
.toc{display:flex;flex-wrap:wrap;gap:.3rem .9rem;font:15px/1.5 -apple-system,BlinkMacSystemFont,sans-serif;margin:1rem 0}
.list{list-style:none;padding:0}.list li{margin:.6rem 0}.list span{display:block;font-size:.88rem;color:var(--muted)}
.credit{margin-top:2.5rem;font-size:.88rem;color:var(--muted)}`
