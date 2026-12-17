package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/docsearch"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestInstallAndOpenWebCollection(t *testing.T) {
	const html = `<!doctype html><script src="game.js"></script><h1>Games</h1>`
	const js = `document.title = "Games";`
	var archive bytes.Buffer
	gz := gzip.NewWriter(&archive)
	tarball := tar.NewWriter(gz)
	for name, contents := range map[string]string{"index.html": html, "game.js": js} {
		if err := tarball.WriteHeader(&tar.Header{Name: "test-revision/" + name, Mode: 0o644, Size: int64(len(contents))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tarball.Write([]byte(contents)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tarball.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	download := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.ServeContent(w, r, "test.tar.gz", time.Time{}, bytes.NewReader(archive.Bytes()))
	}))
	defer download.Close()

	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	item := &catalog.Item{ID: "test-games", Title: "Test Games", Kind: catalog.KindWeb, Category: "learning", Sources: []catalog.Source{{
		URL: download.URL + "/test.tar.gz", Name: "test.tar.gz", Unpack: "tar.gz", Size: int64(archive.Len()),
		SHA256: fmt.Sprintf("%x", sha256.Sum256(archive.Bytes())),
	}}}
	if err := s.Inst.Install(context.Background(), item, &jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	download.Close()

	handler := s.Handler()
	get := func(path string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr, req.Host = "127.0.0.1:5000", "localhost"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}
	var listing struct{ Docs []docsearch.Doc }
	if response := get("/api/library"); response.Code != http.StatusOK {
		t.Fatalf("GET library: %d %s", response.Code, response.Body)
	} else if err := json.Unmarshal(response.Body.Bytes(), &listing); err != nil {
		t.Fatal(err)
	}
	const link = "/files/web/test-games/"
	if len(listing.Docs) != 1 || listing.Docs[0].Link != link || listing.Docs[0].Size != int64(len(html)+len(js)) {
		t.Fatalf("library should list one launch page for the collection: %+v", listing.Docs)
	}
	response := get(link)
	if response.Code != http.StatusOK || !strings.HasPrefix(response.Body.String(), html) ||
		!strings.Contains(response.Body.String(), `<script src="/collection-visits.js" defer></script>`) {
		t.Fatalf("GET launch page: %d %s", response.Code, response.Body)
	}
	policy := response.Header().Get("Content-Security-Policy")
	if !strings.HasPrefix(policy, "sandbox allow-scripts;") || !strings.Contains(policy, "default-src 'none'") {
		t.Fatalf("launch page policy: %q", policy)
	}
	if response := get("/collection-visits.js"); response.Code != http.StatusOK {
		t.Fatalf("GET collection visit script: %d %s", response.Code, response.Body)
	}
	if response := get(link + "game.js"); response.Code != http.StatusOK || response.Body.String() != js {
		t.Fatalf("GET game script: %d %s", response.Code, response.Body)
	}
	if err := lib.Remove(item.ID); err != nil {
		t.Fatal(err)
	}
	if response := get(link); response.Code != http.StatusNotFound {
		t.Fatalf("GET removed collection: %d", response.Code)
	}
}
