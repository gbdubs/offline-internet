// Package shelf builds one ZIM from a selection of Project Gutenberg books.
// The classic shelves are text only. Ranked selections also keep illustrations
// from Gutenberg's zipped HTML editions where the size budget permits.
package shelf

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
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

type readFunc func(n int, total int64)

var (
	get = func(ctx context.Context, url string, read readFunc) ([]byte, error) {
		return download.CachedBody(ctx, url, 64<<20, func() ([]byte, error) {
			return download.GetWithProgress(ctx, url, 10*time.Minute, 64<<20, read)
		})
	}
	retryWait = 2 * time.Second
)

// Progress separates real network traffic (including retries) from the
// estimated fraction of the shelf, where each book has equal weight.
type Progress struct {
	Books, Total int
	Fraction     float64
	Received     int64
}

// Build downloads the shelf's books and writes the archive to out, reporting
// progress as books arrive. Full text requires every book. Other shelves can
// skip up to one book in ten.
func Build(ctx context.Context, out string, s *catalog.Shelf, date time.Time, progress func(Progress)) error {
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	pictures := "no"
	if s.Ranked && slices.ContainsFunc(s.Books, func(b catalog.ShelfBook) bool { return !b.TextOnly }) {
		pictures = "yes"
	}
	book := zim.Book{Main: "index", Items: []zim.Item{{Path: "shelf.css", Mime: "text/css", Data: []byte(style)}}, Metadata: map[string]string{
		"Name": s.Name, "Title": s.Title, "Description": s.Description, "Language": "eng",
		"Creator": "Project Gutenberg", "Publisher": "Ark", "Date": date.Format("2006-01-02"),
		"Tags": "_category:gutenberg;gutenberg;_pictures:" + pictures + ";_videos:no;_details:yes",
	}}
	var cache *textCache
	if s.FullText {
		var err error
		cache, err = openCache(out + ".books.part")
		if err != nil {
			return err
		}
		defer cache.close()
	}
	err := zim.WriteStream(out, book, func(add func(zim.Item) error) error {
		paths := make([]string, len(s.Books))
		used := map[string]bool{"index": true, "authors": true, "shelf.css": true}
		var missing []string
		// Four requests at a time, both to be gentle on the mirror and
		// to bound memory independently of the size of the selection.
		const parallel = 4
		var received int64
		for start := 0; start < len(s.Books); start += parallel {
			batch := s.Books[start:min(start+parallel, len(s.Books))]
			var data [parallel][]byte
			var errs [parallel]error
			var wg sync.WaitGroup
			cached := 0
			if cache != nil {
				for j, b := range batch {
					data[j], errs[j] = cache.read(b.ID)
					if errs[j] != nil {
						return errs[j]
					}
					if data[j] == nil {
						break
					}
					cached++
				}
			}
			// Publish each book independently, but keep writing the archive in
			// catalog order. Retries can add traffic without undoing progress.
			var mu sync.Mutex
			var fractions [parallel]float64
			var last time.Time
			report := func(j, n int, fraction float64) {
				if progress == nil {
					return
				}
				mu.Lock()
				defer mu.Unlock()
				received += int64(n)
				fractions[j] = max(fractions[j], fraction)
				if fraction < 1 && time.Since(last) < 250*time.Millisecond {
					return
				}
				last = time.Now()
				p := Progress{Books: start, Total: len(s.Books), Received: received}
				sum := float64(start)
				for _, f := range fractions {
					sum += f
					if f == 1 {
						p.Books++
					}
				}
				p.Fraction = sum / float64(p.Total)
				progress(p)
			}
			for j := range cached {
				report(j, 0, 1)
			}
			for j := cached; j < len(batch); j++ {
				b := batch[j]
				wg.Go(func() {
					data[j], errs[j] = fetch(ctx, b.ID, s.Ranked && !b.TextOnly, func(n int, fraction float64) {
						report(j, n, fraction)
					})
					if ctx.Err() == nil && (errs[j] == nil || !s.FullText) {
						report(j, 0, 1)
					}
				})
			}
			wg.Wait()
			for j, b := range batch {
				if err := ctx.Err(); err != nil {
					return err
				}
				i := start + j
				p := fmt.Sprintf("%d/pg%d-images.html", b.ID, b.ID)
				if !s.Ranked && !s.FullText {
					p = slug(b.Title) + "-" + slug(surname(b.Author))
					if used[p] {
						p += fmt.Sprintf("-%d", b.ID)
					}
					used[p] = true
				}
				var images []zim.Item
				if errs[j] == nil && s.Ranked && !b.TextOnly {
					data[j], images, errs[j] = unzip(data[j], p)
				}
				if errs[j] != nil {
					if s.FullText {
						return fmt.Errorf("couldn't download %s (%d) from Project Gutenberg. Retry to resume: %w", b.Title, b.ID, errs[j])
					}
					missing = append(missing, fmt.Sprintf("%s (%d): %v", b.Title, b.ID, errs[j]))
				} else {
					if cache != nil && j >= cached {
						if err := cache.append(b.ID, data[j]); err != nil {
							return err
						}
					}
					for _, img := range images {
						if err := add(img); err != nil {
							return err
						}
					}
					paths[i] = p
					if err := add(bookPage(s, b, p, data[j], len(images) > 0)); err != nil {
						return err
					}
				}
			}
		}
		if len(missing)*10 > len(s.Books) {
			return fmt.Errorf("couldn't download %d of %d books from Project Gutenberg; try again later. First: %s", len(missing), len(s.Books), missing[0])
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if len(s.Books) == 0 {
			return fmt.Errorf("no books could be downloaded")
		}
		for _, m := range missing {
			log.Printf("shelf %s: skipped %s", s.ID, m)
		}
		if err := add(zim.Item{Path: "index", Title: s.Title, Mime: "text/html", Data: []byte(doc(s.Title, s.Description, "", indexPage(s, paths), "")), Front: true}); err != nil {
			return err
		}
		return add(zim.Item{Path: "authors", Title: s.Title + ": authors", Mime: "text/html", Data: []byte(doc(s.Title+": authors", s.Description, "", authorsPage(s, paths), ""))})
	})
	if err == nil && cache != nil {
		os.Remove(cache.file.Name())
	}
	return err
}

func bookPage(s *catalog.Shelf, b catalog.ShelfBook, p string, data []byte, pictures bool) zim.Item {
	root := ""
	if s.Ranked || s.FullText {
		root = "../"
	}
	css, body := clean(data, pictures)
	page := fmt.Sprintf(`<nav class="crumbs"><a href="%sindex">%s</a> › <a href="%sindex#%s">%s</a> · <a href="%sauthors#%s">%s</a></nav>
<div class="book">%s</div>`, root, esc(s.Title), root, slug(b.Section), esc(b.Section), root, slug(b.Author), esc(b.Author), body)
	title := b.Title + " — " + b.Author
	return zim.Item{Path: p, Title: title, Mime: "text/html", Data: []byte(doc(title, about(b), css, page, root)), Front: true}
}

func fetch(ctx context.Context, id int, illustrated bool, report func(int, float64)) ([]byte, error) {
	var last error
	for try := 0; try < 2; try++ {
		for _, m := range Mirrors {
			if illustrated {
				m = strings.TrimSuffix(m, "-images.html") + "-h.zip"
			}
			var received int64
			b, err := get(ctx, fmt.Sprintf(m, id), func(n int, total int64) {
				received += int64(n)
				var fraction float64
				if total > 0 {
					fraction = min(0.99, float64(received)/float64(total))
				}
				report(n, fraction)
			})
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

var imageTypes = map[string]string{
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif",
	".png": "image/png", ".webp": "image/webp",
}

// The ZIP contains pgNN-images.html with relative links into images/.
// Namespace each book separately so identical filenames don't collide.
func unzip(data []byte, page string) ([]byte, []zim.Item, error) {
	z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, nil, err
	}
	var html []byte
	var images []zim.Item
	remaining := int64(128 << 20)
	for _, f := range z.File {
		if !fs.ValidPath(f.Name) || f.FileInfo().IsDir() {
			continue
		}
		mime := imageTypes[strings.ToLower(path.Ext(f.Name))]
		main := f.Name == path.Base(page)
		if !main && mime == "" {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, nil, err
		}
		b, err := io.ReadAll(io.LimitReader(r, remaining+1))
		r.Close()
		if err != nil {
			return nil, nil, err
		}
		remaining -= int64(len(b))
		if remaining < 0 {
			return nil, nil, fmt.Errorf("oversize Gutenberg edition")
		}
		if main {
			html = b
		} else {
			images = append(images, zim.Item{Path: path.Join(path.Dir(page), f.Name), Mime: mime, Data: b})
		}
	}
	if len(html) == 0 {
		return nil, nil, fmt.Errorf("missing %s", path.Base(page))
	}
	return html, images, nil
}

func about(b catalog.ShelfBook) string {
	if b.Year > 0 {
		return fmt.Sprintf("%s, %d", b.Author, b.Year)
	}
	return b.Author
}

var (
	styleRE        = regexp.MustCompile(`(?is)<style[^>]*>(.*?)</style>`)
	bodyStartRE    = regexp.MustCompile(`(?i)<body\b`)
	bodyRE         = regexp.MustCompile(`(?is)<body[^>]*>(.*)</body>`)
	scriptRE       = regexp.MustCompile(`(?is)<script\b.*?</script>`)
	imgRE          = regexp.MustCompile(`(?is)<img\b[^>]*>`)
	illustrationRE = regexp.MustCompile(`(?is)<svg\b.*?</svg>|<picture\b.*?</picture>`)
	imageURLRE     = regexp.MustCompile(`(?i)url\(\s*["']?(?:\./)?(?:images/|data:image/)[^)]*\)`)
	linkRE         = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	// A link to a picture's full-size file, which isn't in the archive.
	picRE = regexp.MustCompile(`(?is)<a\b[^>]*\bhref="images/[^"]*"[^>]*>(.*?)</a>`)
)

// Clean takes a Gutenberg HTML edition and returns its styles and the
// contents of its body, without pictures or scripts.
func Clean(page []byte) (css, body string) {
	return clean(page, false)
}

func clean(page []byte, pictures bool) (css, body string) {
	s := string(page)
	head, rest := s, s
	if loc := bodyStartRE.FindStringIndex(s); loc != nil {
		head, rest = s[:loc[0]], s[loc[0]:]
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
	css = strings.Join(styles, "\n")
	if !pictures {
		css = imageURLRE.ReplaceAllString(css, "none")
		body = illustrationRE.ReplaceAllString(body, "")
		body = picRE.ReplaceAllString(body, "$1")
		body = imgRE.ReplaceAllString(body, "")
	}
	body = linkRE.ReplaceAllString(body, "")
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
	b.WriteString(`<p class="credit">These texts come from <a href="https://www.gutenberg.org/" class="ext">Project Gutenberg</a>. Each keeps Project Gutenberg's notes and license.</p></main>`)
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
	name = strings.TrimSuffix(strings.TrimSuffix(name, ", Jr."), " Jr.")
	// The RDF catalog already lists the family name first.
	if last, _, ok := strings.Cut(name, ", "); ok {
		return last
	}
	f := strings.Fields(name)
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

func doc(title, desc, css, body, root string) string {
	if css != "" {
		css = "<style>" + css + "</style>"
	}
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title><meta name="description" content="%s">%s<link rel="stylesheet" href="%sshelf.css"></head>
<body>%s</body></html>
`, esc(title), esc(desc), css, root, body)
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
