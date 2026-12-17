package moby

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/zim"
)

const sample = "happy,glad,cheerful,Joy,sad,wistful\r\n" +
	"glad,happy,pleased\n" +
	"joy,happy,delight\n" +
	"sad,unhappy,,down in the dumps\n" +
	"\n" +
	"a cappella,unaccompanied\n" +
	"glad,duplicate line\n" +
	"3-D,solid\n" +
	"index,list\n" +
	"letter-a,moby\n"

func smallList(t *testing.T) {
	t.Helper()
	old := minWords
	minWords = 1
	t.Cleanup(func() { minWords = old })
}

func TestParse(t *testing.T) {
	smallList(t)
	es, err := Parse([]byte(sample))
	if err != nil {
		t.Fatal(err)
	}
	if len(es) != 8 {
		t.Fatalf("%d entries: %+v", len(es), es)
	}
	if es[0].Word != "happy" || len(es[0].Synonyms) != 5 || es[0].Synonyms[4] != "wistful" {
		t.Errorf("first entry %+v", es[0])
	}
	if es[3].Word != "sad" || strings.Join(es[3].Synonyms, "|") != "unhappy|down in the dumps" {
		t.Errorf("empty words are dropped: %+v", es[3])
	}
	for _, e := range es {
		if e.Word == "glad" && e.Synonyms[0] != "happy" {
			t.Errorf("a repeated headword keeps its first line: %+v", e)
		}
	}
}

func TestParseRefusesAChangedFormat(t *testing.T) {
	if _, err := Parse([]byte("<html>Not found</html>")); err == nil {
		t.Fatal("a page that isn't the list is an error")
	}
}

func TestAssemble(t *testing.T) {
	smallList(t)
	es, _ := Parse([]byte(sample))
	book := Assemble(es, time.Date(2026, 11, 20, 0, 0, 0, 0, time.UTC))
	pages := map[string]zim.Item{}
	for _, it := range book.Items {
		pages[it.Path] = it
	}
	happy := string(pages["happy"].Data)
	for _, want := range []string{
		`<h1>happy</h1>`, `5 synonyms and related terms`,
		`<a href="glad">glad</a>`,
		`<a href="joy">Joy</a>`, // a word is linked to the page of its lower-case form
		`cheerful,`,             // a word without a page is plain text
	} {
		if !strings.Contains(happy, want) {
			t.Errorf("happy page lacks %q:\n%s", want, happy)
		}
	}
	if strings.Contains(happy, `href="cheerful"`) {
		t.Error("cheerful has no page, so it isn't a link")
	}
	if p := pages["a_cappella"]; p.Title != "a cappella" || !p.Front || !strings.Contains(string(pages["_index"].Data), `href="_letter-a"`) {
		t.Errorf("words with spaces: %+v", p)
	}
	if !strings.Contains(string(pages["_letter-a"].Data), `<a href="a_cappella">a cappella</a>`) || pages["_letter-other"].Path == "" {
		t.Error("letter pages list their words; digits go on Other")
	}
	if !strings.Contains(string(pages["joy"].Data), "synonyms and related terms") || !strings.Contains(string(pages["glad"].Data), "<h1>glad</h1>") {
		t.Error("every headword has a page")
	}
	if p := string(pages["index"].Data); !strings.Contains(p, "<h1>index</h1>") || !strings.Contains(string(pages["_index"].Data), "Moby Thesaurus") || !strings.Contains(string(pages["letter-a"].Data), "<h1>letter-a</h1>") {
		t.Error("a word called index or letter-a doesn't clash with the pages around the words")
	}
	if book.Main != "_index" || book.Metadata["Name"] != Name {
		t.Errorf("book %q %v", book.Main, book.Metadata)
	}
	credit := string(pages["_index"].Data)
	if !strings.Contains(credit, "Grady Ward compiled Moby Thesaurus II") || !strings.Contains(credit, "Grady Berry Ward develops Ark") {
		t.Error("thesaurus credit should distinguish its author from Ark's developer")
	}
	if got := book.Metadata["Creator"]; got != "Grady Ward (Moby Thesaurus II author)" {
		t.Errorf("Creator = %q", got)
	}
}

func zipOf(t *testing.T, name, content string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(name)
	w.Write([]byte(content))
	zw.Close()
	return buf.Bytes()
}

// Build downloads the zip, falls back to a second mirror, and writes an archive.
func TestBuild(t *testing.T) {
	smallList(t)
	retryWait = time.Millisecond
	oldGet := get
	defer func() { get = oldGet }()
	defer func(m []string) { Mirrors = m }(Mirrors)
	good := zipOf(t, "files/mthesaur.txt", sample)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		w.Write(good)
	}))
	defer srv.Close()
	get = func(ctx context.Context, u string) ([]byte, error) {
		resp, err := http.Get(u)
		if err != nil {
			return nil, err
		}
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			return nil, context.DeadlineExceeded
		}
		var b bytes.Buffer
		b.ReadFrom(resp.Body)
		return b.Bytes(), nil
	}
	Mirrors = []string{srv.URL + "/bad", srv.URL + "/ok"}
	out := filepath.Join(t.TempDir(), "sub", Name+".zim")
	var last int
	if err := Build(context.Background(), out, time.Now(), func(done, total int) { last = done * 100 / total }); err != nil {
		t.Fatal(err)
	}
	if last != 100 {
		t.Errorf("progress ended at %d%%", last)
	}
	a, err := zim.Open(out)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	e, err := a.Find('C', "happy")
	if err != nil || e == nil {
		t.Fatalf("happy: %v %v", e, err)
	}
	if b, _ := a.Content(e); !strings.Contains(string(b), `<a href="glad">glad</a>`) {
		t.Errorf("page: %s", b)
	}

	Mirrors = []string{srv.URL + "/bad"}
	if err := Build(context.Background(), out, time.Now(), nil); err == nil {
		t.Error("no mirror working is an error")
	}
}

func TestUnzipNeedsTheList(t *testing.T) {
	if _, err := unzip(zipOf(t, "files/roget13a.txt", "x")); err == nil {
		t.Error("a zip without the list is an error")
	}
	if _, err := unzip([]byte("not a zip")); err == nil {
		t.Error("not a zip is an error")
	}
	if b, err := unzip(zipOf(t, "files/mthesaur.txt", "a,b")); err != nil || string(b) != "a,b" {
		t.Errorf("%q %v", b, err)
	}
}
