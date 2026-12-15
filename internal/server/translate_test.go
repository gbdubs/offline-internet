package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTranslateHandler(t *testing.T) {
	h := newTestServer(t)
	if code := do(h, "POST", "/api/translate", "127.0.0.1:1234", "localhost", false); code != 403 {
		t.Fatal(code)
	}
	for _, tc := range []struct {
		body string
		code int
		want string
	}{
		{`{}`, 400, "passage"},
		{`{"text":"hello","pdf":"/files/docs/test.pdf","page":1}`, 400, "passage"},
		{`{"pdf":"/files/docs/test.pdf","page":0}`, 400, "passage"},
		{`{"text":"` + strings.Repeat("a", 257<<10) + `"}`, 400, "passage"},
		{`{"text":"hello","to":"French"}`, 200, `"type":"error"`},
		{`{"pdf":"/files/docs/%2e%2e/elsewhere.pdf","page":2,"to":"French"}`, 200, "choose a PDF"},
		{`{"pdf":"https://example.com/file.pdf","page":1,"to":"French"}`, 200, "choose a PDF"},
	} {
		r := httptest.NewRequest("POST", "/api/translate", strings.NewReader(tc.body))
		r.RemoteAddr = "192.168.1.2:1234"
		r.Host = "192.168.1.1"
		r.Header.Set("X-Ark", "1")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("got %d %s, want %d %q", w.Code, w.Body.String(), tc.code, tc.want)
		}
		if w.Code == http.StatusOK && w.Header().Get("Cache-Control") != "no-store" {
			t.Error("translation cacheable")
		}
	}
}
