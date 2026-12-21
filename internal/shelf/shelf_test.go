package shelf

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/zim"
)

const sample = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><style>.poem{margin-left:2em}</style>
<link href="images/cover.jpg" rel="icon"><title>Poems | Project Gutenberg</title>
<style>.stanza{margin:1em 0}</style><script>alert(1)</script></head>
<body class="x"><section id="pg-header">Header</section>
<h1>POEMS</h1><div class="figcenter"><a href="images/i_001.jpg"><img src="images/i_001.jpg" alt="Portrait"></a><p class="caption">Portrait</p></div>
<div class="poem"><div class="stanza"><span class="i0">Line one,</span></div></div>
<script>track()</script></body></html>`

func TestClean(t *testing.T) {
	css, body := Clean([]byte(sample))
	if !strings.Contains(css, ".poem{margin-left:2em}") || !strings.Contains(css, ".stanza{margin:1em 0}") {
		t.Errorf("styles not kept: %q", css)
	}
	for _, gone := range []string{"<img", "<script", "images/", "<link", "<body", "</html>"} {
		if strings.Contains(body, gone) {
			t.Errorf("body still has %q:\n%s", gone, body)
		}
	}
	for _, kept := range []string{`<section id="pg-header">Header</section>`, `<p class="caption">Portrait</p>`, `<span class="i0">Line one,</span>`} {
		if !strings.Contains(body, kept) {
			t.Errorf("body lost %q:\n%s", kept, body)
		}
	}
}

func TestCleanIllustrations(t *testing.T) {
	page := []byte(`<head><style>.frame{background:url(images/frame.png)}</style></head>
<body><picture><source srcset="images/a.png"><img src="images/b.jpg"></picture>
<svg><image href="images/c.png"/></svg><p>Caption</p></body>`)
	css, body := Clean(page)
	if css != ".frame{background:none}" || body != "<p>Caption</p>" {
		t.Fatalf("text only: %q, %q", css, body)
	}
	css, body = clean(page, true)
	if !strings.Contains(css, "images/frame.png") || !strings.Contains(body, "<picture>") {
		t.Fatal("stripped an illustrated edition")
	}
}

func testShelf(n int) *catalog.Shelf {
	s := &catalog.Shelf{ID: "t", Name: "ark_en_test", Title: "Test shelf", Description: "Books", Intro: "Some books.", Sections: []string{"Old", "New"}}
	for i := 1; i <= n; i++ {
		sec := "Old"
		if i%2 == 0 {
			sec = "New"
		}
		s.Books = append(s.Books, catalog.ShelfBook{ID: i, Title: fmt.Sprintf("Book %d", i), Author: fmt.Sprintf("Ann Writer%d", i%3), Year: 1800 + i, Section: sec})
	}
	s.Books = append(s.Books, catalog.ShelfBook{ID: 99, Title: "Book 1", Author: "Ann Writer1", Section: "Old"}) // same title and author
	return s
}

func fakeGet(fail func(id int) bool) func(ctx context.Context, url string, read readFunc) ([]byte, error) {
	return func(ctx context.Context, url string, read readFunc) ([]byte, error) {
		var id int
		fmt.Sscanf(url[strings.LastIndex(url, "/pg")+3:], "%d", &id)
		if fail(id) {
			return nil, fmt.Errorf("HTTP 404")
		}
		return []byte(strings.Replace(sample, "POEMS", fmt.Sprintf("BOOK %d", id), 1)), nil
	}
}

func TestBuild(t *testing.T) {
	old, mirrors, wait := get, Mirrors, retryWait
	defer func() { get, Mirrors, retryWait = old, mirrors, wait }()
	Mirrors, retryWait = []string{"https://mirror.test/%[1]d/pg%[1]d-images.html"}, 0
	get = fakeGet(func(id int) bool { return id == 3 })
	s := testShelf(20)
	out := filepath.Join(t.TempDir(), "zim", "shelf.zim")
	calls := 0
	if err := Build(context.Background(), out, s, time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC), func(p Progress) { calls++ }); err != nil {
		t.Fatal(err)
	}
	if calls != len(s.Books) {
		t.Errorf("progress called %d times, want %d", calls, len(s.Books))
	}
	a, err := zim.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if got := a.Metadata("Name"); got != "ark_en_test" {
		t.Errorf("Name = %q", got)
	}
	read := func(p string) string {
		e, err := a.Find('C', p)
		if err != nil {
			t.Fatalf("%s: %v", p, err)
		}
		b, err := a.Content(e)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	book := read("book-2-writer2")
	for _, want := range []string{"BOOK 2", `href="shelf.css"`, ".poem{margin-left:2em}", `<a href="index#new">New</a>`, `<a href="authors#ann-writer2">Ann Writer2</a>`} {
		if !strings.Contains(book, want) {
			t.Errorf("book page missing %q", want)
		}
	}
	if strings.Contains(book, "<img") {
		t.Error("book page kept a picture")
	}
	read("book-1-writer1-99") // the repeated title gets its own page
	index := read("index")
	if strings.Contains(index, "Book 3<") || !strings.Contains(index, `<a href="book-4-writer1">Book 4</a><span>Ann Writer1, 1804</span>`) {
		t.Errorf("index lists the wrong books:\n%s", index)
	}
	if strings.Index(index, `id="old"`) > strings.Index(index, `id="new"`) {
		t.Error("sections are out of order")
	}
	if !strings.Contains(read("authors"), `<li id="ann-writer0"><b>Ann Writer0</b>`) {
		t.Error("authors page is missing an author")
	}
	if len(a.FrontArticles()) != len(s.Books)-1+1 { // every book but the missing one, plus the main page
		t.Errorf("%d front articles", len(a.FrontArticles()))
	}
}

func TestBuildFailsWhenManyBooksAreMissing(t *testing.T) {
	old, mirrors, wait := get, Mirrors, retryWait
	defer func() { get, Mirrors, retryWait = old, mirrors, wait }()
	Mirrors, retryWait = []string{"https://mirror.test/%[1]d/pg%[1]d-images.html"}, 0
	get = fakeGet(func(id int) bool { return id <= 5 })
	err := Build(context.Background(), filepath.Join(t.TempDir(), "x.zim"), testShelf(20), time.Now(), nil)
	if err == nil || !strings.Contains(err.Error(), "couldn't download 5 of 21") {
		t.Errorf("err = %v", err)
	}
}

func TestShelvesAreValid(t *testing.T) {
	shelves, err := catalog.LoadShelves()
	if err != nil {
		t.Fatal(err)
	}
	if len(shelves) == 0 {
		t.Fatal("no shelves")
	}
	for id, s := range shelves {
		if s.Name == "" || s.Title == "" || s.Description == "" || len(s.Description) > 80 || s.Intro == "" {
			t.Errorf("%s: needs a name, title, intro and a description under 80 characters", id)
		}
		seen := map[int]bool{}
		for _, b := range s.Books {
			if b.ID <= 0 || b.Title == "" || b.Author == "" || !containsStr(s.Sections, b.Section) {
				t.Errorf("%s: book %d (%s) needs an ID, title, author and a listed section", id, b.ID, b.Title)
			}
			if seen[b.ID] {
				t.Errorf("%s: book %d is listed twice", id, b.ID)
			}
			seen[b.ID] = true
		}
	}
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func TestRankedShelf(t *testing.T) {
	old := get
	defer func() { get = old }()
	get = func(_ context.Context, url string, read readFunc) ([]byte, error) {
		if strings.HasSuffix(url, "pg1-images.html") {
			return []byte(sample), nil
		}
		var id int
		if _, err := fmt.Sscanf(filepath.Base(url), "pg%d-h.zip", &id); err != nil {
			return nil, err
		}
		var data bytes.Buffer
		z := zip.NewWriter(&data)
		for name, body := range map[string]string{fmt.Sprintf("pg%d-images.html", id): sample, "images/i_001.jpg": fmt.Sprint(id), "../other.jpg": "ignored"} {
			f, err := z.Create(name)
			if err != nil {
				return nil, err
			}
			if _, err = f.Write([]byte(body)); err != nil {
				return nil, err
			}
		}
		err := z.Close()
		return data.Bytes(), err
	}
	s := testShelf(3)
	s.Ranked = true
	s.Books[0].TextOnly = true
	out := filepath.Join(t.TempDir(), "books.zim")
	if err := Build(context.Background(), out, s, time.Now(), nil); err != nil {
		t.Fatal(err)
	}
	a, err := zim.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	for path, want := range map[string]string{
		"index": `href="2/pg2-images.html"`, "1/pg1-images.html": `href="../shelf.css"`,
		"2/pg2-images.html": `src="images/i_001.jpg"`, "2/images/i_001.jpg": "2", "3/images/i_001.jpg": "3",
	} {
		e, err := a.Find('C', path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		data, err := a.Content(e)
		if err != nil || !strings.Contains(string(data), want) || (path == "1/pg1-images.html" && bytes.Contains(data, []byte("<img"))) {
			t.Errorf("%s: got %s, %v", path, data, err)
		}
	}
	if _, err := a.Find('C', "other.jpg"); err == nil {
		t.Error("unexpected image outside book")
	}
	if got := len(a.FrontArticles()); got != len(s.Books)+1 {
		t.Errorf("got %d front articles", got)
	}
}

func TestFullTextResumesAndRequiresEveryBook(t *testing.T) {
	old, wait := get, retryWait
	defer func() { get, retryWait = old, wait }()
	retryWait = 0
	s := testShelf(12)
	s.FullText = true
	out := filepath.Join(t.TempDir(), "texts.zim")
	run := func(fail func(int) bool) error {
		fetchHTML := fakeGet(fail)
		get = func(ctx context.Context, url string, read readFunc) ([]byte, error) {
			if !strings.HasSuffix(url, "-images.html") {
				t.Errorf("wanted standalone HTML, got %s", url)
			}
			return fetchHTML(ctx, url, read)
		}
		return Build(context.Background(), out, s, time.Now(), nil)
	}
	if err := run(func(n int) bool { return n == 6 }); err == nil || !strings.Contains(err.Error(), "Book 6") {
		t.Fatalf("wanted missing book error, got %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("published an incomplete archive")
	}
	// A torn record after the fifth book must not spoil the completed prefix.
	part := out + ".books.part"
	f, err := os.OpenFile(part, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Write([]byte{6, 0, 0}); err != nil {
		t.Fatal(err)
	}
	f.Close()
	if err := run(func(n int) bool { return n <= 5 }); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(part); !os.IsNotExist(err) {
		t.Fatal("completed download kept its cache")
	}
	a, err := zim.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if len(a.FrontArticles()) != len(s.Books)+1 || !strings.Contains(a.Metadata("Tags"), "_pictures:no") {
		t.Fatal("wrong book count or metadata")
	}
	for _, b := range s.Books {
		e, err := a.Find('C', fmt.Sprintf("%d/pg%d-images.html", b.ID, b.ID))
		if err != nil {
			t.Fatal(err)
		}
		data, err := a.Content(e)
		if err != nil || bytes.Contains(data, []byte("<img")) || !bytes.Contains(data, []byte(fmt.Sprintf("BOOK %d", b.ID))) {
			t.Fatalf("bad text for book %d: %v", b.ID, err)
		}
	}
}

func TestProgressWhileBookIsStillDownloading(t *testing.T) {
	t.Setenv("ARK_DOWNLOAD_CACHE", filepath.Join(t.TempDir(), "cache"))
	download.ConfigureCache()
	defer func() {
		t.Setenv("ARK_DOWNLOAD_CACHE", "")
		download.ConfigureCache()
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	firstRead, release := make(chan struct{}), make(chan struct{})
	half := len(sample) / 2
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprint(len(sample)))
		if r.URL.Path == "/1" {
			fmt.Fprint(w, sample[:half])
			w.(http.Flusher).Flush()
			select {
			case <-release:
				fmt.Fprint(w, sample[half:])
			case <-r.Context().Done():
			}
			return
		}
		select {
		case <-firstRead:
			fmt.Fprint(w, sample)
		case <-r.Context().Done():
		}
	}))
	defer srv.Close()
	old := Mirrors
	defer func() { Mirrors = old }()
	Mirrors = []string{srv.URL + "/%d"}
	before := download.ReadTotals().NetBytes
	var last Progress
	partial, advanced := false, false
	err := Build(ctx, filepath.Join(t.TempDir(), "shelf.zim"), testShelf(3), time.Now(), func(p Progress) {
		if p.Fraction < last.Fraction || p.Received < last.Received {
			t.Errorf("progress went backwards: %+v after %+v", p, last)
		}
		last = p
		if !partial && p.Books == 0 && p.Fraction > 0 {
			partial = true
			if download.ReadTotals().NetBytes-before != p.Received {
				t.Error("network meter did not advance with the first read")
			}
			close(firstRead)
		}
		if !advanced && p.Books == 3 && p.Fraction > 0.75 && p.Fraction < 1 {
			advanced = true
			close(release)
		}
	})
	if err != nil || !partial || !advanced || last.Books != 4 || last.Fraction != 1 {
		t.Fatalf("partial %v, advanced %v, last %+v: %v", partial, advanced, last, err)
	}
	if got := download.ReadTotals().NetBytes - before; got != 4*int64(len(sample)) || last.Received != got {
		t.Fatalf("network bytes %d, progress %+v", got, last)
	}
	srv.Close()
	before = download.ReadTotals().NetBytes
	err = Build(ctx, filepath.Join(t.TempDir(), "cached.zim"), testShelf(3), time.Now(), func(p Progress) { last = p })
	if err != nil || last.Books != 4 || last.Received != 0 || download.ReadTotals().NetBytes != before {
		t.Fatalf("cache hit counted as network traffic: %+v, %v", last, err)
	}
}
