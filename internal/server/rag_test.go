package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
	"github.com/gbdubs/offline-internet/internal/zim"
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

func TestPassageIndexIncludesCollectionsByDefault(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	if err := os.MkdirAll(lib.ContentDir(catalog.KindZIM), 0o755); err != nil {
		t.Fatal(err)
	}
	const file = "content/zim/guide.zim"
	if err := os.WriteFile(lib.Path(file), []byte("placeholder"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := lib.Put(&library.Installed{ID: "guide", Item: &catalog.Item{Kind: catalog.KindZIM}, Files: []library.File{{Path: file}}}); err != nil {
		t.Fatal(err)
	}
	sources := s.passageSources()
	if len(sources) != 1 || !s.Passages.BuildLocally(sources[0]) {
		t.Fatalf("fresh library should index the guide automatically: %+v", sources)
	}
	remove := func() error {
		_, err := s.apiPassagesRemove(nil, httptest.NewRequest("POST", "/api/passages/remove", strings.NewReader(`{"id":"guide"}`)))
		return err
	}
	if remove() == nil {
		t.Fatal("allowed removal of an automatically indexed collection")
	}
	for _, on := range []bool{false, true} {
		body := `{"select":{"guide":` + strconv.FormatBool(on) + `}}`
		if _, err := s.apiPassagesSettings(nil, httptest.NewRequest("POST", "/api/passages/settings", strings.NewReader(body))); err != nil {
			t.Fatal(err)
		}
		reopened, err := library.Open(lib.Root)
		if err != nil {
			t.Fatal(err)
		}
		if s.Passages.BuildLocally(sources[0]) != on || reopened.Settings().PassageIncluded("guide") != on {
			t.Fatalf("guide selection did not persist as %v", on)
		}
		if !s.Passages.BuildLocally(rag.Source{Item: "added-later"}) {
			t.Fatal("changing one collection excluded new collections")
		}
		if !on && remove() != nil {
			t.Fatal("could not remove an excluded index")
		}
	}
}

func TestLegacyPassageSelectionsDoNotLimitAutomaticIndexing(t *testing.T) {
	var settings library.Settings
	if err := json.Unmarshal([]byte(`{"passageIndex":"off","passageItems":["guide"]}`), &settings); err != nil {
		t.Fatal(err)
	}
	if settings.PassageIndex != passagesOff || !settings.PassageIncluded("guide") || !settings.PassageIncluded(documentsBook) {
		t.Fatal("upgrading should preserve pause and include previously unselected collections")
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

func TestAssistantSearchLeavesOutCopiesAndTranslations(t *testing.T) {
	hit := func(link, title, text string) rag.Hit {
		return rag.Hit{Article: rag.Article{Link: "/kiwix/content/" + link, Title: title}, Text: text}
	}
	hits := []rag.Hit{
		hit("guides/Drying", "Drying herbs", "Hang the bunches in a dry, airy place out of the sun until the leaves crumble."),
		hit("guides2/Drying", "Drying herbs", "Hang the bunches in a  dry, airy place out of the sun until the leaves crumble."), // the same page in a second book
		hit("guides/Drying/es", "Drying herbs/es", "Cuelgue los manojos en un lugar seco y aireado, lejos del sol, hasta que las hojas se desmenucen."),
		hit("site/www.example.org/de/node/7", "Herbs", "Store the dried leaves in a jar with a tight lid, away from light and heat."), // a translated address serving the same text
		hit("site/www.example.org/herbs", "Herbs", "Store the dried leaves in a jar with a tight lid, away from light and heat."),
		hit("guides/Drying", "Drying herbs", "Leaves are dry enough for storage when they crumble and the stems snap."), // a second passage of the first page
	}
	got := distinctHits(hits, "how do I dry herbs so they keep", false, 8)
	if len(got) != 3 || got[0].Link != hits[0].Link || got[1].Link != hits[4].Link || got[2].Text != hits[5].Text {
		t.Fatalf("got %+v", got)
	}
	// Whichever copy ranks first, the same one is returned.
	hits[0], hits[1] = hits[1], hits[0]
	if again := distinctHits(hits, "how do I dry herbs so they keep", false, 8); len(again) != 3 || again[0].Link != got[0].Link {
		t.Fatalf("got %+v", again)
	}
	if got := distinctHits(hits, "how do I dry herbs so they keep", false, 2); len(got) != 2 {
		t.Fatalf("limit: got %+v", got)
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

type testPassageModel struct{}

func (testPassageModel) Available() bool { return true }
func (testPassageModel) Model() string   { return "test.gguf" }
func (testPassageModel) Embed(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = make([]float32, 768)
	}
	return out, nil
}

func TestPassageStartupAndReminder(t *testing.T) {
	for _, mode := range []string{"landed", "floating"} {
		t.Run(mode, func(t *testing.T) {
			lib, err := library.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			s, err := New(lib)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Shutdown()
			s.modeOnce.Do(func() { s.floating = mode == "floating" })
			path := lib.Path("content", "zim", "guide.zim")
			if err := os.MkdirAll(lib.ContentDir(catalog.KindZIM), 0755); err != nil {
				t.Fatal(err)
			}
			if err := zim.Write(path, zim.Book{Main: "A", Metadata: map[string]string{"Name": "guide", "Title": "Guide", "Language": "eng"}, Items: []zim.Item{
				{Path: "A", Title: "A", Mime: "text/html", Front: true, Data: []byte("<html><body><p>A paragraph of text long enough for Ark to include in the index of this collection.</p></body></html>")},
			}}); err != nil {
				t.Fatal(err)
			}
			if err := lib.Put(&library.Installed{ID: "guide", Item: &catalog.Item{Kind: catalog.KindZIM, Title: "Guide"}, Files: []library.File{{Path: "content/zim/guide.zim", Size: fileSize(path)}}}); err != nil {
				t.Fatal(err)
			}
			s.Passages.Embed = testPassageModel{}
			s.Passages.Prebuilt = nil
			s.Passages.Cache = nil
			s.Reranker.Binary = func() string { return os.Args[0] }
			s.Reranker.Weights = func() string { return "test.gguf" }
			disk := sysinfo.Disk{Free: 10 << 30}
			s.Passages.Start(t.Context())
			wait := func(what string, ready func(rag.Status) bool) {
				t.Helper()
				for until := time.Now().Add(5 * time.Second); time.Now().Before(until); time.Sleep(10 * time.Millisecond) {
					if ready(s.Passages.Status()) {
						return
					}
				}
				t.Fatalf("timed out waiting for %s: %+v", what, s.Passages.Status())
			}
			post := func(body string) {
				t.Helper()
				if _, err := s.apiPassagesSettings(nil, httptest.NewRequest("POST", "/api/passages/settings", strings.NewReader(body))); err != nil {
					t.Fatal(err)
				}
			}
			if mode == "floating" {
				wait("discovery", func(st rag.Status) bool { return st.Chosen == 1 })
				now := time.Now()
				if s.Passages.Enabled() || s.passagePrompt(disk, now) != "start" || len(s.passageActivity(now)) != 0 {
					t.Fatal("external drive should offer Start before doing any work")
				}
				if s.passagePrompt(sysinfo.Disk{}, now) != "" {
					t.Fatal("offered an index without room")
				}
				post(`{"remind":"day"}`)
				if s.passagePrompt(disk, now.Add(23*time.Hour)) != "" || s.passagePrompt(disk, now.Add(25*time.Hour)) != "start" || s.Passages.Enabled() {
					t.Fatal("a snooze should only delay the reminder")
				}
				post(`{"paused":true}`)
				post(`{"remind":"week"}`)
				if s.passagePrompt(disk, now.Add(6*24*time.Hour)) != "" || s.passagePrompt(disk, now.Add(8*24*time.Hour)) != "resume" || s.Passages.Enabled() {
					t.Fatal("expected a reminder after a week without automatic resume")
				}
				post(`{"remind":"never"}`)
				reopened, err := library.OpenExisting(lib.Root)
				if err != nil {
					t.Fatal(err)
				}
				if reopened.Settings().PassageReminder != -1 || s.passagePrompt(disk, now.AddDate(1, 0, 0)) != "" {
					t.Fatal("dismissal did not persist")
				}
				post(`{"paused":false}`)
			}
			wait("background indexing", func(st rag.Status) bool { return st.Complete == 1 && st.Passages == 1 && st.Building == "" })
			if !s.Passages.Enabled() || s.passagePrompt(disk, time.Now()) != "" {
				t.Fatal("unexpected prompt after starting")
			}
		})
	}
}
