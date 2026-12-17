package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/rag"
)

func TestPassageSettings(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	call := func(method, path, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.RemoteAddr = "127.0.0.1:5000"
		req.Host = "127.0.0.1:7878"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	// A new library has no passage models: the assistant keeps to keyword
	// search and nothing is indexed.
	code, out := call("GET", "/api/passages", "")
	if code != http.StatusOK || out["models"] != false {
		t.Fatalf("GET /api/passages = %d %v, want no models and the default setting", code, out)
	}
	if (&agentLibrary{s: s}).FindsPassages() {
		t.Error("claims to find passages without the models")
	}
	if code, _ := call("GET", "/api/passages/search?q=water", ""); code == http.StatusOK {
		t.Error("passage search answered without the models")
	}
	if hits, err := (&agentLibrary{s: s}).findPassages(t.Context(), "how do I purify water", nil, 5); err != nil || hits != nil {
		t.Errorf("findPassages without models = %v, %v; want nothing, so search falls back to articles", hits, err)
	}
	if code, out := call("GET", "/api/passages", ""); code != http.StatusOK || out["paused"] != false {
		t.Fatalf("GET /api/passages = %d %v", code, out)
	}
	if code, _ := call("POST", "/api/passages/settings", `{"select":{"no-such-item":true}}`); code == http.StatusOK {
		t.Error("chose a collection that is not in the library")
	}
	if code, _ := call("POST", "/api/passages/settings", `{"paused":true}`); code != http.StatusOK || lib.Settings().PassageIndex != "off" {
		t.Errorf("pausing: status %d, setting %q", code, lib.Settings().PassageIndex)
	}
	if _, out := call("GET", "/api/passages", ""); out["paused"] != true {
		t.Errorf("GET after pausing shows %v", out["paused"])
	}
	if code, _ := call("POST", "/api/passages/settings", `{"paused":false}`); code != http.StatusOK || lib.Settings().PassageIndex != "" {
		t.Errorf("resuming: status %d, setting %q", code, lib.Settings().PassageIndex)
	}
}

func TestStopOnThePassageIndexPausesIt(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/jobs/passages/cancel", strings.NewReader("{}"))
	req.RemoteAddr, req.Host = "127.0.0.1:5000", "127.0.0.1:7878"
	req.Header.Set("X-Ark", "1")
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK || lib.Settings().PassageIndex != "off" {
		t.Errorf("Stop: status %d, setting %q; want it paused", w.Code, lib.Settings().PassageIndex)
	}
	if got := s.passageActivity(time.Now()); len(got) != 0 {
		t.Errorf("a paused passage index is shown as background work: %+v", got)
	}
	for n, want := range map[int]string{7: "7", 1234: "1,234", 15528488: "15,528,488"} {
		if got := commas(n); got != want {
			t.Errorf("commas(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestBookOf(t *testing.T) {
	for link, want := range map[string]string{
		"/kiwix/content/zimgit-water_en_2024-08/files/Water (1).pdf": "zimgit-water_en_2024-08",
		"/kiwix/content/wikipedia_en_top1m/A/Water":                  "wikipedia_en_top1m",
		"/files/docs/medical/First Aid.pdf":                          "",
	} {
		if got := bookOf(link); got != want {
			t.Errorf("bookOf(%q) = %q, want %q", link, got, want)
		}
	}
}

func TestReaderPassagesAreDistinct(t *testing.T) {
	hit := func(link, title, text string) rag.Hit {
		return rag.Hit{Article: rag.Article{Link: "/kiwix/content/" + link, Title: title}, Text: text}
	}
	first := hit("book/A", "A", "A useful fact.")
	first.Anchor = "part"
	second := hit("manual/guide.pdf", "Guide", "Another fact.")
	second.Page = 7
	hits := []rag.Hit{first, hit("other/A", "A", "A different paragraph."), hit("copy/B", "B", "A   USEFUL fact."), hit("site/page/es", "Spanish", "Traducción."), second}
	got := readerHits(hits, "water storage")
	if len(got) != 2 || got[0].Link != first.Href() || got[1].Link != second.Href() || got[0].Passage != first.Text {
		t.Fatalf("got %+v", got)
	}
	if got := readerHits(hits[3:], "¿Cuál es la mejor manera de almacenar el agua para mi casa y mis hijos?"); len(got) != 2 {
		t.Fatalf("lost a translation on a Spanish query: %+v", got)
	}
}

func TestReaderPassagesShortQuery(t *testing.T) {
	// A two-word query may not reveal the language. Don't throw away every
	// match just because the heuristic defaults to English.
	hits := []rag.Hit{{Article: rag.Article{Link: "/kiwix/content/site/page/es", Title: "Agua"}, Text: "Agua potable."}}
	if got := readerHits(hits, "agua potable"); len(got) != 1 {
		t.Fatalf("lost the sole match: %+v", got)
	}
}
