package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/library"
)

func newTestServer(t *testing.T) http.Handler {
	t.Helper()
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	return s.Handler()
}

func TestAddressWaitsForLibrary(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Lib: lib, Kiwix: kiwix.New(lib)}
	// A placeholder archive and no runtime make startup fail deterministically.
	// A link should see that failure instead of a successful empty listing.
	if err := os.MkdirAll(lib.ContentDir(catalog.KindZIM), 0o755); err != nil {
		t.Fatal(err)
	}
	const path = "content/zim/sample.zim"
	if err := os.WriteFile(lib.Path(path), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := lib.Put(&library.Installed{ID: "sample", Item: &catalog.Item{Kind: catalog.KindZIM}, Files: []library.File{{Path: path}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.apiLibrary(nil, httptest.NewRequest("GET", "/api/library?wait=1", nil)); err == nil || !strings.Contains(err.Error(), "Kiwix") {
		t.Fatalf("expected the startup error, got %v", err)
	}
}

func TestStatusHasContent(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()

	h := s.Handler()
	check := func(want bool) {
		t.Helper()
		w := speechRequest(h, "GET", "/api/status", "", "127.0.0.1:5000")
		if w.Code != http.StatusOK {
			t.Fatalf("status returned %d: %s", w.Code, w.Body)
		}
		var status struct {
			HasContent *bool `json:"hasContent"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &status); err != nil {
			t.Fatal(err)
		}
		if status.HasContent == nil || *status.HasContent != want {
			t.Fatalf("expected hasContent=%t: %s", want, w.Body)
		}
	}
	check(false)
	for _, tc := range []struct {
		id   string
		want bool
	}{{"tool-kiwix", false}, {"howto-without-power", true}} {
		if err := lib.Put(&library.Installed{ID: tc.id, Item: s.catalog().Item(tc.id)}); err != nil {
			t.Fatal(err)
		}
		check(tc.want)
	}
}

func do(h http.Handler, method, path, remote, host string, header bool) int {
	req := httptest.NewRequest(method, path, strings.NewReader(`{"ids":[]}`))
	req.RemoteAddr = remote
	req.Host = host
	if header {
		req.Header.Set("X-Ark", "1")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w.Code
}

func TestSpaceForNewDownloads(t *testing.T) {
	const gb = int64(1e9)
	cases := []struct{ free, held, promised, want int64 }{
		{29 * gb, 34 * gb, 60 * gb, 3 * gb}, // exFAT: running downloads already reserved their space
		{63 * gb, 1 * gb, 60 * gb, 4 * gb},  // APFS: space is used only as data arrives
		{63 * gb, 0, 0, 63 * gb},            // nothing in progress
		{1 * gb, 0, 5 * gb, 0},              // already overcommitted
	}
	for _, c := range cases {
		if got := spaceForNew(c.free, c.held, c.promised); got != c.want {
			t.Errorf("%+v: got %d", c, got)
		}
	}
}

func TestClassifyFloating(t *testing.T) {
	cases := []struct {
		root            string
		internal, known bool
		floating        bool
	}{
		{"/Users/a/Ark", true, true, false},
		{"/Volumes/USB", false, true, true},
		{"/Volumes/Second Internal SSD", true, true, false},
		{"/Volumes/USB", false, false, true},
		{"/Users/a/Ark", false, false, false},
	}
	for _, c := range cases {
		if got := classifyFloating(c.root, "", c.internal, c.known); got != c.floating {
			t.Errorf("%+v: got %v", c, got)
		}
	}
}

func TestGuard(t *testing.T) {
	h := newTestServer(t)
	local, remote := "127.0.0.1:5000", "192.168.1.20:5000"
	cases := []struct {
		name         string
		method, path string
		remote, host string
		header       bool
		want         int
	}{
		{"local read", "GET", "/api/jobs", local, "127.0.0.1:7878", false, 200},
		{"local change", "POST", "/api/jobs/clear", local, "127.0.0.1:7878", true, 200},
		{"cross-site post without header", "POST", "/api/jobs/clear", local, "127.0.0.1:7878", false, 403},
		{"dns rebinding", "GET", "/api/jobs", local, "evil.example:7878", false, 403},
		{"IPv6 loopback", "GET", "/api/jobs", "[::1]:5000", "[::1]:7878", false, 200},
		{"remote page", "GET", "/", remote, "192.168.1.5:7878", false, 403},
		{"remote read with local host", "GET", "/api/jobs", remote, "localhost", false, 403},
		{"remote HEAD", "HEAD", "/api/library", remote, "localhost", false, 403},
		{"remote translation", "POST", "/api/translate", remote, "localhost", true, 403},
		{"remote install", "POST", "/api/install", remote, "localhost", true, 403},
		{"unknown peer", "GET", "/api/status", "", "localhost", false, 403},
		{"files outside docs are hidden", "GET", "/files/state.json", local, "localhost", false, 404},
	}
	for _, c := range cases {
		if got := do(h, c.method, c.path, c.remote, c.host, c.header); got != c.want {
			t.Errorf("%s: got %d want %d", c.name, got, c.want)
		}
	}
}

func TestAskSearchEntry(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Lib: lib}
	for _, entry := range s.indexBuiltins() {
		if entry.Stored.Link != "#/ask" {
			continue
		}
		if entry.Stored.Title != "Ask" {
			t.Errorf("Ask search title = %q, want Ask", entry.Stored.Title)
		}
		for _, keyword := range []string{"assistant", "ai"} {
			if !strings.Contains(" "+entry.Extra+" ", " "+keyword+" ") {
				t.Errorf("Ask search keywords %q are missing %q", entry.Extra, keyword)
			}
		}
		return
	}
	t.Fatal("Ask is missing from built-in search entries")
}

func TestPhoneRoutesRemoved(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := library.WriteFileAtomic(lib.Path("content", "apps", "old.apk"), []byte("installer")); err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	h := s.Handler()
	for _, path := range []string{"/api/phone", "/phone/file/book.zim", "/android/Kiwix-Android.apk", "/files/apps/old.apk"} {
		if code := do(h, "GET", path, "127.0.0.1:5000", "localhost", false); code != http.StatusNotFound {
			t.Errorf("GET %s: %d", path, code)
		}
	}
	if code := do(h, "POST", "/api/phone", "127.0.0.1:5000", "localhost", true); code != http.StatusNotFound {
		t.Errorf("POST /api/phone: %d", code)
	}
	for _, entry := range s.indexBuiltins() {
		if entry.Stored.Link == "#/phone" {
			t.Error("search still offers the Phone screen")
		}
	}
}

func TestBooksWithoutFullTextAreSearchedByArk(t *testing.T) {
	books := []kiwix.Book{
		{Name: "wikipedia_en", ItemID: "wikipedia", Tags: "wikipedia;_category:wikipedia;_ftindex:yes;_pictures:no"},
		{Name: "ark_en_without-power", ItemID: "howto-without-power", Tags: "_category:other;_pictures:no;_videos:no;_details:yes;_ftindex:no"},
		{Name: "other_en", ItemID: "other", Tags: ""},
	}
	got := withoutFullText(books, nil)
	if len(got) != 2 || !got["ark_en_without-power|howto-without-power"] || !got["other_en|other"] {
		t.Fatalf("%v", got)
	}
	if got := withoutFullText(books, []string{"wikipedia_en", "ark_en_without-power"}); len(got) != 1 || !got["ark_en_without-power|howto-without-power"] {
		t.Fatalf("only among the books asked for: %v", got)
	}
}

func TestLeadImage(t *testing.T) {
	page := `<img src="./I/icon.png" width="16"><table class="infobox"><img alt="Plaza" src="./I/Santa_Fe_Plaza.jpg.webp" decoding="async" width="220" height="147"></table>`
	m := leadImageRE.FindStringSubmatch(page)
	if m == nil || resolveLink("/kiwix/content/wikipedia_en/Santa_Fe,_New_Mexico", m[1]) != "/kiwix/content/wikipedia_en/I/Santa_Fe_Plaza.jpg.webp" {
		t.Fatalf("%q", m)
	}
	if resolveLink("/kiwix/content/wikipedia_en/A/Santa_Fe", "../I/x.jpg") != "/kiwix/content/wikipedia_en/I/x.jpg" || resolveLink("/kiwix/content/w/A", "https://example.com/x.jpg") != "" {
		t.Fatal("links stay inside the archive")
	}
}

func TestChatAttachment(t *testing.T) {
	h := newTestServer(t)
	post := func(remote, name, body string) (int, map[string]any) {
		req := httptest.NewRequest("POST", "/api/chat/attachment?name="+url.QueryEscape(name), strings.NewReader(body))
		req.RemoteAddr, req.Host = remote, "localhost"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var out map[string]any
		json.Unmarshal(w.Body.Bytes(), &out)
		return w.Code, out
	}
	code, out := post("127.0.0.1:5000", "../trip notes.md", "# Trip\n\nBring water.")
	if code != 200 || out["name"] != "trip notes.md" || out["text"] != "# Trip\n\nBring water." || out["truncated"] != false {
		t.Fatalf("%d %v", code, out)
	}
	if code, _ := post("192.168.1.20:5000", "a.txt", "remote"); code != 403 {
		t.Errorf("remote attachment: %d", code)
	}
	if code, out := post("127.0.0.1:5000", "a.bin", "\x00\x01"); code != 400 || !strings.HasPrefix(out["error"].(string), "a.bin: ") {
		t.Errorf("binary: %d %v", code, out)
	}
}

func TestDrinkingWaterEndpointsWithoutSet(t *testing.T) {
	h := newTestServer(t)
	get := func(path string) map[string]json.RawMessage {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:12345", "127.0.0.1"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		var body map[string]json.RawMessage
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &body) != nil {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		return body
	}
	search := get("/api/find/map?q=refill+water+near+me&lat=40&lon=-105&zoom=14")
	if string(search["drinkingWater"]) != `"install"` || string(search["pins"]) != "[]" {
		t.Fatalf("missing collection: %s", search)
	}
	view := get("/api/places/view?bbox=39,-106,41,-104&zoom=14")
	if string(view["drinkingWater"]) != "false" {
		t.Fatalf("missing layer collection: %s", view)
	}
}

func TestRegionalInstallValidation(t *testing.T) {
	h := newTestServer(t)
	const zone = `"zones":[{"type":"circle","points":[[40,-105]],"km":10}]`
	for _, body := range []string{
		`{"ids":["terrain-us"],"majorStreets":"terrain-us"}`,
		`{"ids":[],"majorStreets":"maps-usa"}`,
		`{"ids":["maps-usa"],"regional":["maps-usa"]}`,
		`{"ids":["osm-wiki"],"regional":["osm-wiki"],` + zone + `}`,
		`{"ids":[],"regional":["terrain-us"],` + zone + `}`,
	} {
		req := httptest.NewRequest("POST", "/api/install", strings.NewReader(body))
		req.RemoteAddr, req.Host = "127.0.0.1:5000", "localhost"
		req.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		want := "region"
		if strings.Contains(body, "majorStreets") {
			want = "major streets"
		}
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), want) {
			t.Errorf("%s: %d %s", body, w.Code, w.Body.String())
		}
	}
}

func TestMemoryWarningBeforeModelLaunch(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARK_RUNTIME", t.TempDir())
	if err := os.MkdirAll(lib.RuntimeDir()+"/llama", 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lib.RuntimeDir()+"/llama/llama-server", nil, 0600); err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	for id, size := range map[string]int64{"big": 1 << 50, "small": 1 << 30} {
		item := &catalog.Item{ID: id, Title: id, Kind: catalog.KindModel, Model: &catalog.ModelInfo{}}
		if err := lib.Put(&library.Installed{ID: id, Item: item, Files: []library.File{{Path: id, Size: size}}}); err != nil {
			t.Fatal(err)
		}
	}
	h := s.Handler()
	for path, body := range map[string]string{
		"/api/chat":                         `{"model":"big","messages":[{"role":"user","text":"Hello"}]}`,
		"/api/translate":                    `{"model":"big","text":"Hello","to":"French"}`,
		"/api/workshop/projects/example/pi": `{"model":"big"}`,
	} {
		w := speechRequest(h, "POST", path, body, "127.0.0.1:5000")
		got := w.Body.String()
		if w.Code != 200 || !strings.Contains(got, `"memory":{"model":"big"`) || !strings.Contains(got, `"smaller":"small"`) || strings.Contains(got, "Loading the model into memory") {
			t.Errorf("%s: %d %s", path, w.Code, got)
		}
	}
}
