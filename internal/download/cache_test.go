package download

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func testCache(t *testing.T) string {
	t.Helper()
	old := cacheRoot
	t.Cleanup(func() { cacheRoot = old })
	root := t.TempDir()
	t.Setenv("ARK_DOWNLOAD_CACHE", filepath.Join(root, "cache"))
	ConfigureCache()
	return root
}

func TestCacheBeforeProbeAndRepair(t *testing.T) {
	dir := testCache(t)
	data, sum := payload(1200000)
	var hits atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.ServeContent(w, r, "data", time.Time{}, bytes.NewReader(data))
	}))
	defer s.Close()
	req := Request{URLs: []string{s.URL}, Size: int64(len(data)), SHA256: strings.ToUpper(sum)}
	fetch := func(name string) {
		t.Helper()
		req.Dest = filepath.Join(dir, name)
		got, err := Fetch(t.Context(), req)
		if err != nil || got != sum {
			t.Fatalf("Fetch %s: %q, %v", name, got, err)
		}
		if b, err := os.ReadFile(req.Dest); err != nil || !bytes.Equal(data, b) {
			t.Fatal("incorrect content", err)
		}
	}
	fetch("first")
	hits.Store(0)
	req.URLs = []string{s.URL + "/other-mirror"}
	before := ReadTotals()
	fetch("other")
	if hits.Load() != 0 || ReadTotals().NetBytes != before.NetBytes {
		t.Fatal("cache hit contacted the server")
	}
	path := cachePath("", "", sum)
	if err := os.WriteFile(path, make([]byte, len(data)), 0600); err != nil {
		t.Fatal(err)
	}
	fetch("repair")
	if hits.Swap(0) == 0 {
		t.Fatal("damaged cache accepted")
	}
	fetch("repaired")
	if hits.Load() != 0 {
		t.Fatal("cache was not repaired")
	}
}

func TestCacheUnpinnedVersionAndExpiry(t *testing.T) {
	dir := testCache(t)
	data, _ := payload(4096)
	s, _ := rangeServer(data, 0)
	defer s.Close()
	req := Request{URLs: []string{s.URL}, Version: "v1", Dest: filepath.Join(dir, "first")}
	if _, err := Fetch(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	s.Close()
	req.Dest = filepath.Join(dir, "second")
	if _, err := Fetch(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(req.Dest); err != nil || !bytes.Equal(b, data) {
		t.Fatal("incorrect unpinned content", err)
	}
	req.Dest = filepath.Join(dir, "third")
	req.Version = "v2"
	if _, err := Fetch(t.Context(), req); err == nil {
		t.Fatal("wrong revision reused")
	}
	req.Version = "v1"
	old := time.Now().Add(-8 * 24 * time.Hour)
	if err := os.Chtimes(cachePath(s.URL, req.Version, ""), old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(t.Context(), req); err != nil {
		t.Fatal("unchanged version expired", err)
	}
	remember(t.Context(), cachePath(s.URL, "", ""), req)
	req.Dest = filepath.Join(dir, "fourth")
	req.Version = ""
	path := cachePath(s.URL, "", "")
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(t.Context(), req); err == nil {
		t.Fatal("expired file reused")
	}
}

func TestCacheBodiesAndCancellation(t *testing.T) {
	dir := testCache(t)
	calls := 0
	get := func() ([]byte, error) { calls++; return []byte("tile"), nil }
	for range 2 {
		if b, err := CachedBody(t.Context(), "tile", 10, get); err != nil || string(b) != "tile" {
			t.Fatal("read", err)
		}
	}
	if calls != 1 {
		t.Fatalf("fetched %d times", calls)
	}
	data, sum := payload(2 << 20)
	dest := filepath.Join(dir, "canceled")
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	if copyCache(ctx, bytes.NewReader(data), dest, sum, int64(len(data)), false, func(Progress) { cancel() }) {
		t.Fatal("published a canceled copy")
	}
	if _, err := os.Stat(dest); !os.IsNotExist(err) {
		t.Fatal("partial cache hit left a destination")
	}
	cacheRoot = filepath.Join(dir, "unmounted", "cache")
	if _, err := CachedBody(t.Context(), "tile", 10, get); err != nil || calls != 2 {
		t.Fatal("missing cache prevented download")
	}
	if _, err := os.Stat(filepath.Dir(cacheRoot)); !os.IsNotExist(err) {
		t.Fatal("created missing mount")
	}
}

func TestPassageCacheFollowsDownloadCache(t *testing.T) {
	root := testCache(t)
	if got := PassageCacheDir(); got != filepath.Join(root, "cache", "passages") {
		t.Fatalf("unexpected passage cache %q", got)
	}
	for _, path := range []string{"", filepath.Join(root, "absent", "downloads")} {
		t.Setenv("ARK_DOWNLOAD_CACHE", path)
		ConfigureCache()
		if PassageCacheDir() != "" {
			t.Fatal("cache enabled without a drive")
		}
	}
}
