package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/rag"
	"github.com/gbdubs/offline-internet/web"
)

func TestOfflineMode(t *testing.T) {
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
	request := func(path, body string, want int) string {
		t.Helper()
		method := "POST"
		if body == "" {
			method = "GET"
		}
		w := speechRequest(h, method, path, body, "127.0.0.1:5000")
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d: %.200s", path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	request("/api/updates/settings", `{"autoCheck":true,"autoUpdate":true}`, 200)
	request("/api/offline", "{}", 400)
	ctx, stop, err := s.internetContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	// Use an idle queue to test queued downloads without making a request.
	s.Jobs = jobs.NewManager(0)
	download := s.Jobs.Submit("install", "maps-usa", "Maps", nil)
	local := s.Jobs.Submit("install", "howto-without-power", "Articles", nil)
	request("/api/offline", `{"offline":true}`, 200)
	if !errors.Is(ctx.Err(), context.Canceled) {
		t.Fatal("existing transfer still running")
	}
	if j, _ := s.Jobs.Get(download.ID); j.State != jobs.Canceled {
		t.Fatal(j)
	}
	if j, _ := s.Jobs.Get(local.ID); j.State != jobs.Queued {
		t.Fatal(j)
	}
	if w := speechRequest(h, "POST", "/api/offline", `{"offline":false}`, "192.168.1.6:1337"); w.Code != 403 {
		t.Fatal(w.Code)
	}
	for _, path := range []string{"/api/status", "/api/catalog", "/api/updates", "/api/offline"} {
		if !strings.Contains(request(path, "", 200), `"offline":true`) {
			t.Fatal(path)
		}
	}
	reopened, err := library.Open(lib.Root)
	if err != nil || !reopened.Settings().Offline {
		t.Fatal("offline mode did not persist", err)
	}
	for path, body := range map[string]string{
		"/api/catalog/refresh":                "{}",
		"/api/install":                        `{"ids":["howto-without-power","maps-usa"]}`,
		"/api/updates/check":                  "{}",
		"/api/updates/apply":                  `{"app":true}`,
		"/api/updates/settings":               "{}",
		"/api/map/coverage":                   `{"action":"refresh"}`,
		"/api/downloads/resume":               "{}",
		"/api/jobs/" + download.ID + "/retry": "{}",
		"/api/workshop/projects/example/pi":   `{"internet":true}`,
	} {
		request(path, body, 403)
	}
	request("/api/map/coverage", `{"action":"install","ids":["W105_N35"]}`, 403)
	request("/api/map/coverage", `{"ids":["W105_N35"]}`, 200)
	request("/api/links/resolve", `{"urls":["https://example.org/"]}`, 200)
	request("/api/health", "", 200)
	request("/api/library", "", 200)
	if err := s.Inst.Install(t.Context(), s.catalog().Item("maps-usa"), nil); !errors.Is(err, errOffline) {
		t.Fatal(err)
	}
	request("/api/offline", `{"offline":false}`, 200)
	if st := lib.Settings(); st.Offline || !st.AutoCheck || !st.AutoUpdate {
		t.Fatal(st)
	}
	fresh, cancel, err := s.internetContext(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if fresh.Err() != nil || ctx.Err() == nil {
		t.Fatal("old transfer revived or new transfers blocked")
	}
}

func TestOfflineModeStopsPassageDownload(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer remote.Close()
	t.Setenv("ARK_PASSAGES_URL", remote.URL)
	t.Setenv("ARK_PASSAGES_KEY", "test")
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.prebuiltPassages(ctx, rag.Source{Archive: "book"}, rag.Meta{}, nil)
	}()
	wait := func(ch chan struct{}) {
		t.Helper()
		select {
		case <-ch:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
	}
	wait(started)
	if err := s.setOffline(true); err != nil {
		t.Fatal(err)
	}
	wait(stopped)
	wait(done)
	// Even a fresh lookup should immediately fall back to local indexing.
	s.publishedAt = time.Time{}
	if path, err := s.prebuiltPassages(ctx, rag.Source{Archive: "book"}, rag.Meta{}, nil); err != nil || path != "" || !s.publishedAt.IsZero() {
		t.Fatal(path, err, s.publishedAt)
	}
}

func TestLocalAssetPolicy(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Shutdown()
	w := speechRequest(s.Handler(), "GET", "/", "", "127.0.0.1:5000")
	if w.Code != 200 || w.Header().Get("Content-Security-Policy") != web.LocalAssets || w.Header().Get("X-DNS-Prefetch-Control") != "off" {
		t.Fatal(w.Code, w.Header())
	}
	id := "papergames"
	if err := lib.Put(&library.Installed{ID: id, Item: s.catalog().Item(id)}); err != nil {
		t.Fatal(err)
	}
	p := lib.Path("content", "web", id, "chess.html")
	if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
		t.Fatal(err)
	}
	page := `<head></head><script src="sw-register.js"></script><script src="app.js"></script>`
	if err := os.WriteFile(p, []byte(page), 0644); err != nil {
		t.Fatal(err)
	}
	w = speechRequest(s.Handler(), "GET", "/files/web/papergames/chess.html", "", "127.0.0.1:5000")
	html := w.Body.String()
	if w.Code != 200 || !strings.Contains(w.Header().Get("Content-Security-Policy"), "sandbox allow-scripts") || strings.Contains(html, "sw-register") || !strings.Contains(html, "app.js") || !strings.Contains(html, "#mode-online") {
		t.Fatal(w.Code, html)
	}
	if strings.Contains(html, "--ark-visited-light") {
		t.Fatal("PaperGames overrides the visited color on buttons")
	}
	if b, err := os.ReadFile(p); err != nil || string(b) != page {
		t.Fatal("original file changed")
	}
}
