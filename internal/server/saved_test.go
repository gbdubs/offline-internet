package server

import (
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/userdata"
)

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
