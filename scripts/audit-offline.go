//go:build ignore

// Report explicit remote asset references without fetching anything.
// Run with go run scripts/audit-offline.go [-pages 2000] path/to/*.zim
package main

import (
	"bytes"
	"flag"
	"fmt"
	"math/rand"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/gbdubs/offline-internet/internal/zim"
	"golang.org/x/net/html"
)

var css = regexp.MustCompile(`(?i)(?:url\(\s*|@import\s+)['"]?((?:https?:)?//[^\s'")]+)`)

func main() {
	limit := flag.Int("pages", 2000, "HTML sample size per archive (0 for all)")
	flag.Parse()
	if *limit < 0 || flag.NArg() == 0 {
		flag.Usage()
		os.Exit(2)
	}
	failed := false
	for _, p := range flag.Args() {
		if err := scan(p, *limit); err != nil {
			fmt.Fprintln(os.Stderr, p, err)
			failed = true
		}
	}
	if failed {
		os.Exit(1)
	}
}

func scan(p string, limit int) error {
	a, err := zim.Open(p)
	if err != nil {
		return err
	}
	defer a.Close()
	// Reservoir sampling gives each page the same chance even in Wikipedia.
	rng := rand.New(rand.NewSource(1))
	var pages, styles []zim.Entry
	total := 0
	err = a.Scan(func(e *zim.Entry) bool {
		if e.IsRedirect || e.Namespace != 'C' {
			return true
		}
		switch e.Mime {
		case "text/html":
			total++
			if limit == 0 || len(pages) < limit {
				pages = append(pages, *e)
			} else if i := rng.Intn(total); i < limit {
				pages[i] = *e
			}
		case "text/css":
			styles = append(styles, *e)
		}
		return true
	})
	if err != nil {
		return err
	}
	entries := append(pages, styles...)
	sort.Slice(entries, func(i, j int) bool { return entries[i].Cluster < entries[j].Cluster })
	name := filepath.Base(p)
	hits := map[string]int{}
	for _, e := range entries {
		b, err := a.Content(&e)
		if err != nil {
			return fmt.Errorf("%s: %w", e.URL, err)
		}
		check := func(kind, v string) {
			u, err := url.Parse(strings.TrimSpace(v))
			if err != nil || u.Host == "" {
				return
			}
			key := kind + " " + u.Host
			if hits[key] == 0 {
				fmt.Fprintln(os.Stderr, name, e.URL, key)
			}
			hits[key]++
		}
		if e.Mime == "text/css" {
			scanCSS(b, check)
		} else {
			scanHTML(b, check)
		}
	}
	fmt.Printf("%s %d/%d HTML %d CSS %v\n", name, len(pages), total, len(styles), hits)
	return nil
}

func scanCSS(b []byte, check func(string, string)) {
	for _, m := range css.FindAllSubmatch(b, -1) {
		check("css", string(m[1]))
	}
}

func scanHTML(b []byte, check func(string, string)) {
	t := html.NewTokenizer(bytes.NewReader(b))
	style := false
	for {
		switch t.Next() {
		case html.ErrorToken:
			return
		case html.EndTagToken:
			style = false
		case html.TextToken:
			if style {
				scanCSS(t.Text(), check)
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			el := t.Token()
			style = el.Data == "style"
			assetLink := el.Data == "image" || el.Data == "use"
			if el.Data == "link" {
				for _, a := range el.Attr {
					if a.Key == "rel" {
						for _, rel := range strings.Fields(strings.ToLower(a.Val)) {
							if slices.Contains([]string{"stylesheet", "preload", "modulepreload", "icon", "manifest", "prefetch", "dns-prefetch", "preconnect"}, rel) {
								assetLink = true
							}
						}
					}
				}
			}
			for _, a := range el.Attr {
				switch a.Key {
				case "style":
					scanCSS([]byte(a.Val), check)
				case "srcset", "imagesrcset":
					for _, candidate := range strings.Split(a.Val, ",") {
						if f := strings.Fields(candidate); len(f) > 0 {
							check(a.Key, f[0])
						}
					}
				case "src", "poster", "background":
					check(el.Data+"."+a.Key, a.Val)
				case "data":
					if el.Data == "object" {
						check("object.data", a.Val)
					}
				case "href", "xlink:href":
					if assetLink {
						check(el.Data+"."+a.Key, a.Val)
					}
				}
			}
		}
	}
}
