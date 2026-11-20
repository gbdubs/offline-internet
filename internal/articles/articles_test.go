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

// The articles shipped with Ark must all build.
func TestShippedArticles(t *testing.T) {
	arts, err := Load("../../catalog/without-power")
	if err != nil {
		t.Fatal(err)
	}
	if len(arts) < 100 {
		t.Fatalf("only %d articles", len(arts))
	}
	for _, p := range Check(arts, WithoutPower) {
		t.Error(p)
	}
}
