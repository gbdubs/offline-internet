package articles

import (
	"bytes"
	"crypto/md5"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

func TestRender(t *testing.T) {
	html, bad := render(`Pull the **red** cord.

> **Danger:** Never run a generator *indoors*.

## Steps
1. Close the door.
2. See [the other article](other) or [CDC](https://www.cdc.gov/x?a=1&b=2).

- one <script>
- two

| a | b |
Link to [nowhere](missing).`, map[string]bool{"other": true})
	for _, want := range []string{"<p>Pull the <strong>red</strong> cord.</p>", `<p class="note danger"><strong>Danger:</strong> Never run a generator <em>indoors</em>.</p>`,
		`<h2 id="steps">Steps</h2>`, "<ol>\n<li>Close the door.</li>", `<a href="other">the other article</a>`, `href="https://www.cdc.gov/x?a=1&amp;b=2"`,
		"<li>one &lt;script&gt;</li>", "<li>two</li>\n</ul>"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %q in:\n%s", want, html)
		}
	}
	if len(bad) != 2 || !strings.Contains(bad[0], "unsupported") || !strings.Contains(bad[1], "missing") {
		t.Errorf("problems: %q", bad)
	}
}

func TestBuildMakesAReadableArchive(t *testing.T) {
	dir := t.TempDir()
	write := func(slug, section, body string) {
		os.WriteFile(filepath.Join(dir, slug+".md"), []byte("---\ntitle: Title of "+slug+"\nsection: "+section+"\nsummary: About "+slug+".\n---\n"+body+"\n\n## Sources\n- [Page, CDC](https://www.cdc.gov/)\n"), 0o644)
	}
	write("first-hour", "Start here", "Do [this](garage-door).")
	write("garage-door", "Doors, gates and home devices", "Pull the cord.")
	arts, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "x.zim")
	if err := Build(arts, WithoutPower, out, time.Date(2026, 11, 19, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(out)
	if sum := md5.Sum(b[:len(b)-16]); !bytes.Equal(sum[:], b[len(b)-16:]) {
		t.Fatal("checksum")
	}
	a, err := zim.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Metadata("Title") != WithoutPower.Title || a.Metadata("Date") != "2026-11-19" {
		t.Fatalf("metadata: %q %q", a.Metadata("Title"), a.Metadata("Date"))
	}
	e, err := a.Find('C', "garage-door")
	if err != nil {
		t.Fatal(err)
	}
	page, err := a.Content(e)
	if err != nil || !strings.Contains(string(page), "<h1>Title of garage-door</h1>") || e.Title != "Title of garage-door" || e.Mime != "text/html" {
		t.Fatalf("%v %+v %s", err, e, page)
	}
	m, err := a.Find('W', "mainPage")
	if err != nil || !m.IsRedirect {
		t.Fatalf("main page: %v %+v", err, m)
	}
	if main, err := a.Resolve(m); err != nil || main.URL != "index" {
		t.Fatalf("main page goes to %+v %v", main, err)
	}
	idx, _ := a.Find('C', "index")
	home, _ := a.Content(idx)
	if !strings.Contains(string(home), `<p class="start"><a href="first-hour">`) || !strings.Contains(string(home), `<a href="garage-door">Title of garage-door</a>`) {
		t.Fatalf("index: %s", home)
	}
	if n := len(a.FrontArticles()); n != 3 {
		t.Fatalf("front articles: %d", n)
	}

	write("broken", "Nowhere", "See [x](no-such-article).")
	arts, _ = Load(dir)
	if err := Build(arts, WithoutPower, out, time.Now()); err == nil || !strings.Contains(err.Error(), "no-such-article") || !strings.Contains(err.Error(), "unknown section") {
		t.Fatalf("problems are reported: %v", err)
	}
}

// Exercise the same archives and front-article lists that ship in Ark.app.
func TestShippedArticles(t *testing.T) {
	for _, tc := range []struct {
		dir        string
		collection Collection
		min        int
	}{
		{"without-power", WithoutPower, 100},
		{"construction", Construction, 20},
		{"pet-care", PetCare, 23},
	} {
		t.Run(tc.dir, func(t *testing.T) {
			c := tc.collection
			arts, err := Load(filepath.Join("../../catalog", tc.dir))
			if err != nil || len(arts) < tc.min {
				t.Fatalf("loading %d articles: %v", len(arts), err)
			}
			out := filepath.Join(t.TempDir(), c.Name+".zim")
			if err := Build(arts, c, out, time.Now()); err != nil {
				t.Fatal(err)
			}
			book, err := zim.Open(out)
			if err != nil {
				t.Fatal(err)
			}
			defer book.Close()
			if book.Metadata("Name") != "ark_en_"+tc.dir || book.Metadata("Title") != c.Title || len(book.FrontArticles()) != len(arts)+1 {
				t.Fatal("wrong collection metadata or front article count")
			}
			read := func(slug string) string {
				t.Helper()
				e, err := book.Find('C', slug)
				if err != nil {
					t.Fatal(err)
				}
				page, err := book.Content(e)
				if err != nil {
					t.Fatal(err)
				}
				return string(page)
			}
			index := read("index")
			for _, art := range arts {
				if !strings.Contains(index, `href="`+art.Slug+`"`) {
					t.Errorf("missing link to %s", art.Slug)
				}
			}
			if c.Printable && !strings.Contains(read("style.css"), "@media print") {
				t.Error("missing print styles")
			}
			if tc.dir != "construction" {
				return
			}
			chooser := read(c.Start)
			for _, slug := range []string{"window-screen", "storage-crate", "drying-rack", "work-surface", "weather-cover", "handwashing-stand"} {
				if strings.Count(chooser, `href="`+slug+`"`) < 3 {
					t.Errorf("%s missing from a project chooser list", slug)
				}
				page := read(slug)
				for _, want := range []string{"<pre>", "<table>", "<th>mm</th>", "<th>in</th>", "data-ark-print", "Troubleshooting", "Final inspection", "field testing"} {
					if !strings.Contains(page, want) {
						t.Errorf("%s missing %q", slug, want)
					}
				}
			}
		})
	}
}

func TestDrawingAndCutList(t *testing.T) {
	md := "```text\n  |<--- 30 --->| & **wood**\n```\n" +
		"| Part | Qty |\n| --- | --- |\n| <script> | 2 |\n\nCheck fit."
	page, bad := render(md, nil)
	if len(bad) != 0 {
		t.Fatal(bad)
	}
	for _, want := range []string{
		"<pre>  |&lt;--- 30 ---&gt;| &amp; **wood**</pre>",
		"<table><thead><tr><th>Part</th><th>Qty</th></tr></thead>",
		"<tbody><tr><td>&lt;script&gt;</td><td>2</td></tr></tbody></table>",
		"<p>Check fit.</p>",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("missing %q in %s", want, page)
		}
	}
	for _, broken := range []string{
		"```text\nmissing end",
		"| a |\n| --- |",
		"| a |\n| b |\n| c |",
		"| a |\n| --- |\n| c | 2 |",
		"| a |\n| --- |\n| c",
	} {
		if _, bad := render(broken, nil); len(bad) == 0 {
			t.Errorf("accepted %q", broken)
		}
	}
}
