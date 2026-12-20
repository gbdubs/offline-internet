// Package moby builds an archive from Moby Thesaurus II, compiled by software
// engineer Grady Ward. Project Gutenberg publishes it (ebook 3202) as a
// public-domain list with one line per headword, followed by its synonyms and
// related terms. Each headword becomes a page whose words link to their own
// pages, and the pages are written into one ZIM that Ark installs like any
// other collection.
package moby

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Name and Title describe the archive.
const (
	Name   = "ark_en_moby-thesaurus"
	Title  = "Moby Thesaurus"
	desc   = "30,000 words with 2.5 million synonyms and related terms"
	author = "Grady Ward"
)

// Mirrors are tried in order for the zip that holds the list.
// www.gutenberg.org asks programs to use a mirror, so it comes last.
var Mirrors = []string{
	"https://gutenberg.pglaf.org/3/2/0/3202/files.zip",
	"https://www.gutenberg.org/files/3202/files.zip",
}

var (
	get = func(ctx context.Context, u string) ([]byte, error) {
		return download.CachedBody(ctx, u, 64<<20, func() ([]byte, error) {
			return download.GetWithin(ctx, u, 5*time.Minute, 64<<20)
		})
	}
	retryWait = 2 * time.Second
)

const (
	listFile = "mthesaur.txt"
	maxList  = 64 << 20 // far more than the 25 MB list, so a bad zip can't fill memory
)

// minWords is fewer than the real list's 30,000 headwords, to catch a changed format.
var minWords = 20000

// Entry is one headword and the words listed under it.
type Entry struct {
	Word     string
	Synonyms []string
}

// Build downloads the list and writes the archive to out.
func Build(ctx context.Context, out string, date time.Time, progress func(done, total int)) error {
	if progress != nil {
		progress(0, 2)
	}
	zipped, err := fetch(ctx)
	if err != nil {
		return err
	}
	if progress != nil {
		progress(1, 2)
	}
	list, err := unzip(zipped)
	if err != nil {
		return err
	}
	entries, err := Parse(list)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := zim.Write(out, Assemble(entries, date)); err != nil {
		return err
	}
	if progress != nil {
		progress(2, 2)
	}
	return nil
}

func fetch(ctx context.Context) ([]byte, error) {
	var last error
	for try := 0; try < 2; try++ {
		for _, m := range Mirrors {
			b, err := get(ctx, m)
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
	return nil, fmt.Errorf("couldn't download the Moby Thesaurus from Project Gutenberg; try again later: %w", last)
}

// unzip returns the thesaurus list from Gutenberg's zip.
func unzip(zipped []byte) ([]byte, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, fmt.Errorf("the Moby Thesaurus download isn't a zip: %w", err)
	}
	for _, f := range zr.File {
		if path.Base(f.Name) != listFile {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil, err
		}
		defer r.Close()
		b, err := io.ReadAll(io.LimitReader(r, maxList+1))
		if err != nil {
			return nil, err
		}
		if len(b) > maxList {
			return nil, fmt.Errorf("%s is too large", listFile)
		}
		return b, nil
	}
	return nil, fmt.Errorf("%s isn't in the Moby Thesaurus download", listFile)
}

// Parse reads the list: one headword per line, then its words, separated by
// commas. A headword that appears twice keeps its first line.
func Parse(list []byte) ([]Entry, error) {
	var entries []Entry
	seen := map[string]bool{}
	for _, line := range strings.Split(string(list), "\n") {
		var words []string
		for _, w := range strings.Split(line, ",") {
			if w = strings.TrimSpace(w); w != "" {
				words = append(words, w)
			}
		}
		if len(words) == 0 || seen[words[0]] {
			continue
		}
		seen[words[0]] = true
		entries = append(entries, Entry{Word: words[0], Synonyms: words[1:]})
	}
	if len(entries) < minWords {
		return nil, fmt.Errorf("the Moby Thesaurus list has %d headwords, not the expected 30,000; its format may have changed", len(entries))
	}
	return entries, nil
}

// pagePath is a word's path in the archive. Words are letters, digits,
// spaces and hyphens, so this needs no escaping in links. The pages that
// aren't words start with an underscore, so no word can share their paths.
func pagePath(word string) string { return strings.ReplaceAll(word, " ", "_") }

// letterOf is the letter page a headword is listed on.
func letterOf(word string) string {
	if c := strings.ToLower(word)[0]; c >= 'a' && c <= 'z' {
		return string(c)
	}
	return "other"
}

func esc(s string) string { return html.EscapeString(s) }

// Assemble turns entries into an archive: a main page with the letters, one
// page per letter listing its headwords, and one page per headword.
func Assemble(entries []Entry, date time.Time) zim.Book {
	slices.SortStableFunc(entries, func(a, b Entry) int {
		if c := strings.Compare(strings.ToLower(a.Word), strings.ToLower(b.Word)); c != 0 {
			return c
		}
		return strings.Compare(a.Word, b.Word)
	})
	known := map[string]string{} // a word, or its lower case, to its page
	for _, e := range entries {
		known[e.Word] = pagePath(e.Word)
	}
	for _, e := range entries {
		if l := strings.ToLower(e.Word); known[l] == "" {
			known[l] = pagePath(e.Word)
		}
	}
	items := []zim.Item{{Path: "_moby.css", Mime: "text/css", Data: []byte(style)}}
	letters := map[string][]string{}
	var order []string
	for _, e := range entries {
		l := letterOf(e.Word)
		if letters[l] == nil {
			order = append(order, l)
		}
		letters[l] = append(letters[l], e.Word)

		var b strings.Builder
		fmt.Fprintf(&b, `<nav class="crumbs"><a href="_index">%s</a> › <a href="_letter-%s">%s</a></nav>`+"\n<main><h1>%s</h1>\n", Title, l, letterName(l), esc(e.Word))
		if n := len(e.Synonyms); n == 1 {
			b.WriteString("<p class=\"count\">1 synonym or related term</p>\n")
		} else {
			fmt.Fprintf(&b, "<p class=\"count\">%d synonyms and related terms</p>\n", n)
		}
		b.WriteString(`<p class="words">`)
		for i, s := range e.Synonyms {
			if i > 0 {
				b.WriteString(", ")
			}
			p := known[s]
			if p == "" {
				p = known[strings.ToLower(s)]
			}
			if p == "" {
				b.WriteString(esc(s))
			} else {
				fmt.Fprintf(&b, `<a href="%s">%s</a>`, p, esc(s))
			}
		}
		b.WriteString("</p></main>")
		items = append(items, zim.Item{Path: pagePath(e.Word), Title: e.Word, Mime: "text/html", Data: []byte(doc(e.Word, "Synonyms and related terms for "+e.Word, b.String())), Front: true})
	}
	var home strings.Builder
	fmt.Fprintf(&home, "<main class=\"home\"><h1>%s</h1>\n<p class=\"lead\">%s. Look a word up with search, or browse by its first letter. Every word in a list that has its own page is a link, so you can follow related words.</p>\n<nav class=\"toc\">", Title, esc(desc))
	for _, l := range order {
		fmt.Fprintf(&home, `<a href="_letter-%s">%s</a> `, l, letterName(l))
		var b strings.Builder
		fmt.Fprintf(&b, `<nav class="crumbs"><a href="_index">%s</a></nav>`+"\n<main><h1>%s</h1>\n<p class=\"words\">", Title, letterName(l))
		for i, w := range letters[l] {
			if i > 0 {
				b.WriteString(" · ")
			}
			fmt.Fprintf(&b, `<a href="%s">%s</a>`, pagePath(w), esc(w))
		}
		b.WriteString("</p></main>")
		items = append(items, zim.Item{Path: "_letter-" + l, Title: Title + ": " + letterName(l), Mime: "text/html", Data: []byte(doc(Title+": "+letterName(l), desc, b.String()))})
	}
	fmt.Fprintf(&home, `</nav>`+"\n"+`<p class="credit">Software engineer %s compiled Moby Thesaurus II and placed it in the public domain. Grady Berry Ward develops Ark. The thesaurus comes from <a href="https://www.gutenberg.org/ebooks/3202" class="ext">Project Gutenberg</a>. It lists related words without saying how they differ, so check a word's meaning in a dictionary.</p></main>`, esc(author))
	items = append(items, zim.Item{Path: "_index", Title: Title, Mime: "text/html", Data: []byte(doc(Title, desc, home.String())), Front: true})
	return zim.Book{Main: "_index", Items: items, Metadata: map[string]string{
		"Name": Name, "Title": Title, "Description": desc, "Language": "eng",
		"Creator": author + " (Moby Thesaurus II author)", "Publisher": "Ark", "Date": date.Format("2006-01-02"),
		"Tags": "_category:gutenberg;gutenberg;_pictures:no;_videos:no;_details:yes",
	}}
}

func letterName(l string) string {
	if l == "other" {
		return "Other"
	}
	return strings.ToUpper(l)
}

func doc(title, desc, body string) string {
	return fmt.Sprintf(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s</title><meta name="description" content="%s"><link rel="stylesheet" href="_moby.css"></head>
<body>%s</body></html>
`, esc(title), esc(desc), body)
}

const style = `:root{--ink:#22201c;--muted:#6b665d;--bg:#fbfaf7;--line:#e4e0d6;--accent:#1f5fa8}
@media (prefers-color-scheme:dark){:root{--ink:#ece8df;--muted:#a8a296;--bg:#1d1c1a;--line:#3a3833;--accent:#8ab8ff}}
html{background:var(--bg);color:var(--ink)}
body{font:18px/1.7 Charter,"Iowan Old Style",Georgia,serif;max-width:42rem;margin:0 auto;padding:1.2rem 1.2rem 3rem;background:var(--bg);color:var(--ink)}
a:link,a:visited{color:var(--accent)}
h1{font-size:1.9rem;line-height:1.25;margin:.4rem 0 .4rem}
.crumbs{font:14px/1.4 -apple-system,BlinkMacSystemFont,"Segoe UI",Helvetica,Arial,sans-serif;color:var(--muted);margin-bottom:1rem}.crumbs a:link,.crumbs a:visited{color:var(--muted)}
.count,.lead{color:var(--muted)}
.words{margin-top:1rem}
.toc{display:flex;flex-wrap:wrap;gap:.3rem .9rem;font:16px/1.5 -apple-system,BlinkMacSystemFont,sans-serif;margin:1rem 0}
.credit{margin-top:2.5rem;font-size:.88rem;color:var(--muted)}`
