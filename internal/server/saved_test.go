package server

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

func TestVisitedLinksAPI(t *testing.T) {
	handler := newTestServer(t)
	post := func(path, body string) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/api/saved/history"+path, strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:8888", "localhost"
		r.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatalf("%s %d: %s", path, w.Code, w.Body)
		}
		return strings.TrimSpace(w.Body.String())
	}
	post("", `{"link":"/kiwix/content/garden_2026-10/pear"}`)
	post("", `{"link":"/files/docs/planting.pdf"}`)
	const links = `{"links":["/kiwix/content/garden_2026-11/pear#Planting","/kiwix/content/garden_2026-11/apple","/files/docs/planting.pdf","https://example.com"]}`
	got := post("/visited", links)
	if got != `["/files/docs/planting.pdf","/kiwix/content/garden_2026-11/pear#Planting"]` {
		t.Fatal(got)
	}
	post("/clear", `{"all":true}`)
	if got := post("/visited", links); got != `[]` {
		t.Fatal(got)
	}
}

func TestHistoryAPI(t *testing.T) {
	handler := newTestServer(t)
	call := func(path, body string, want int) string {
		t.Helper()
		method := "GET"
		if body != "" {
			method = "POST"
		}
		r := httptest.NewRequest(method, "/api/saved/history"+path, strings.NewReader(body))
		r.RemoteAddr, r.Host = "127.0.0.1:8888", "localhost"
		r.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %d: %s", path, w.Code, w.Body)
		}
		return w.Body.String()
	}
	for _, link := range []string{"a", "b", "c"} {
		call("", `{"link":"/files/`+link+`","title":"sample `+link+`"}`, 200)
	}
	call("/settings", `{"limitMB":0}`, 400)
	call("/settings", `{"limitMB":2}`, 200)
	for _, bad := range []string{`{}`, `{"minutes":0}`, `{"minutes":-1}`, `{"minutes":999999999}`, `{"all":true,"minutes":10}`} {
		call("/clear", bad, 400)
	}
	var page struct {
		LimitMB, UsedBytes int
		Keep, More         bool
		Items              []userdata.Visit
	}
	if err := json.Unmarshal([]byte(call("?limit=1&offset=1&q=sample", "", 200)), &page); err != nil {
		t.Fatal(err)
	}
	if page.LimitMB != 2 || page.UsedBytes == 0 || !page.Keep || !page.More || len(page.Items) != 1 || page.Items[0].Title != "sample b" {
		t.Fatalf("%+v", page)
	}
	call("/remove", `{"ids":["`+page.Items[0].ID+`"]}`, 200)
	if got := call("", "", 200); strings.Contains(got, "sample b") || !strings.Contains(got, "sample c") {
		t.Fatal(got)
	}
	call("/clear", `{"minutes":1}`, 200)
	if got := call("", "", 200); strings.Contains(got, "sample") {
		t.Fatal(got)
	}
	call("", `{"link":"/files/d","title":"example"}`, 200)
	call("/clear", `{"all":true}`, 200)
	if got := call("", "", 200); strings.Contains(got, "example") || !strings.Contains(got, `"limitMB":2`) {
		t.Fatal(got)
	}
}

func TestSavedIconUsesCurrentArchive(t *testing.T) {
	s := &Server{}
	book := kiwix.Book{Name: "garden_2026-10", Icon: "/kiwix/icon/garden"}
	link, icon, ok := s.currentLink("/kiwix/content/garden/pear", map[string]kiwix.Book{"garden": book})
	if !ok || link != "/kiwix/content/garden_2026-10/pear" || icon != book.Icon {
		t.Fatal(link, icon, ok)
	}
}

func TestSavedFileAddress(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := &Server{Lib: lib}
	if err := os.MkdirAll(lib.Path("content", "docs"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lib.Path("content", "docs", "First Aid.pdf"), nil, 0644); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{"/files/docs/First Aid.pdf", "/files/docs/First%20Aid.pdf#page=7"} {
		if got, _, ok := s.currentLink(link, nil); !ok || got != link {
			t.Errorf("could not reopen %q", link)
		}
	}
	if _, _, ok := s.currentLink("/files/%2e%2e/content/docs/First%20Aid.pdf", nil); ok {
		t.Fatal("accepted a path outside content")
	}
}

func TestSettingsBookmark(t *testing.T) {
	h := newTestServer(t)
	for _, method := range []string{"POST", "GET"} {
		r := httptest.NewRequest(method, "/api/saved/bookmarks", strings.NewReader(`{"link":"ark://settings","title":"Settings"}`))
		r.RemoteAddr, r.Host = "127.0.0.1:8888", "localhost"
		r.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"link":"ark://settings"`) || method == "GET" && !strings.Contains(w.Body.String(), `"available":true`) {
			t.Fatalf("%s: %d %s", method, w.Code, w.Body)
		}
	}
	for _, page := range arkPages {
		if page.link == "#/settings" && page.title == "Settings" {
			return
		}
	}
	t.Fatal("Settings missing from built-in search")
}
