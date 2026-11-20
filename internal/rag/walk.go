package rag

import (
	"cmp"
	"context"
	"slices"
	"strings"

	"github.com/gbdubs/offline-internet/internal/zim"
)

// Page is one article of an archive, or one PDF document held inside it.
type Page struct {
	URL, Title string
	HTML       []byte
	PDF        []byte
}

// wholeBooks reports whether an archive keeps its real text outside the pages
// it lists as articles. Project Gutenberg archives list a short summary page
// for each book and hold the book itself as one unlisted page.
func wholeBooks(a *zim.Archive) bool {
	return strings.HasPrefix(strings.ToLower(a.Metadata("Name")), "gutenberg")
}

// Walk calls fn with every article and PDF document of an archive after the
// first skip, in the order they are stored so that each compressed cluster
// is read once. It stops early if fn returns false or ctx ends.
func Walk(ctx context.Context, a *zim.Archive, skip int, fn func(Page) bool) error {
	return walk(ctx, a, skip, 1, fn)
}

// walk is Walk reading only every step-th page. With step 0 it reads none,
// and calls fn with an empty Page for each instead: a count.
func walk(ctx context.Context, a *zim.Archive, skip, step int, fn func(Page) bool) error {
	front := map[uint32]struct{}{}
	books := wholeBooks(a)
	if !books {
		for _, v := range a.FrontArticles() {
			front[v] = struct{}{}
		}
	}
	type ref struct {
		cluster, blob uint32
		url, title    string
		pdf           bool
	}
	var refs []ref
	err := a.Scan(func(e *zim.Entry) bool {
		if e.IsRedirect || (e.Namespace != 'C' && e.Namespace != 'A') {
			return true
		}
		if strings.HasPrefix(e.Mime, "application/pdf") {
			refs = append(refs, ref{e.Cluster, e.Blob, e.URL, e.Name(), true})
			return ctx.Err() == nil
		}
		if !strings.HasPrefix(e.Mime, "text/html") {
			return true
		}
		if strings.HasPrefix(e.URL, "_mw_/") || strings.HasPrefix(e.URL, "_assets_/") || strings.HasPrefix(e.URL, "vendors/") {
			return true
		}
		if books && (strings.Contains(e.URL, "/") || strings.HasSuffix(e.URL, ".html")) {
			return true // summary pages, the home page and its copies
		}
		if len(front) > 0 {
			if _, ok := front[e.Index]; !ok {
				return true
			}
		}
		refs = append(refs, ref{e.Cluster, e.Blob, e.URL, e.Name(), false})
		return ctx.Err() == nil
	})
	if err != nil {
		return err
	}
	slices.SortFunc(refs, func(x, y ref) int {
		if x.cluster != y.cluster {
			return cmp.Compare(x.cluster, y.cluster)
		}
		if x.blob != y.blob {
			return cmp.Compare(x.blob, y.blob)
		}
		return cmp.Compare(x.url, y.url)
	})
	if skip >= len(refs) {
		return nil
	}
	var cl *zim.Cluster
	at := ^uint32(0)
	if step == 0 {
		for range refs[skip:] {
			if !fn(Page{}) {
				break
			}
		}
		return nil
	}
	for i, r := range refs[skip:] {
		if i%step != 0 {
			continue
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if r.cluster != at {
			at = r.cluster
			raw, err := a.RawCluster(r.cluster)
			if err != nil {
				cl = nil
				continue
			}
			if cl, err = zim.DecodeCluster(raw); err != nil {
				cl = nil // one damaged cluster shouldn't stop the walk
				continue
			}
		}
		if cl == nil {
			continue
		}
		page, err := zim.Blob(cl, r.blob)
		if err != nil {
			continue
		}
		p := Page{URL: r.url, Title: r.title}
		if r.pdf {
			p.PDF = page
		} else {
			p.HTML = page
		}
		if !fn(p) {
			return nil
		}
	}
	return nil
}
