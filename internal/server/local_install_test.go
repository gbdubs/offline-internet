package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestLocalInstallWhileDownloadsBusy(t *testing.T) {
	root := t.TempDir()
	lib, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(root, "cache")
	t.Setenv("ARK_DOWNLOAD_CACHE", cache)
	download.ConfigureCache()
	defer func() {
		t.Setenv("ARK_DOWNLOAD_CACHE", "")
		download.ConfigureCache()
	}()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.ServeContent(w, r, "book", time.Time{}, strings.NewReader("good"))
	}))
	defer srv.Close()

	seed := func(id, want, contents string) *catalog.Item {
		sum := fmt.Sprintf("%x", sha256.Sum256([]byte(want)))
		dir := filepath.Join(cache, "sha256", sum[:2])
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, sum), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
		return &catalog.Item{ID: id, Title: id, Kind: catalog.KindFile, Category: "test", Sources: []catalog.Source{{
			Name: id + ".txt", URL: srv.URL, Size: int64(len(want)), SHA256: sum,
		}}}
	}
	bad := seed("bad", "good", "oops")
	good := seed("cached", "local", "local")
	partial := &catalog.Item{Sources: []catalog.Source{good.Sources[0], {URL: srv.URL + "/missing"}}}
	if install.Local(partial) || !install.Local(&catalog.Item{Sources: []catalog.Source{{Bundled: "articles.zim"}}}) {
		t.Fatal("wrong queue for a partial or bundled install")
	}

	s := &Server{Jobs: jobs.NewManagerWithLocal(downloadSlots), Inst: &install.Installer{Lib: lib}}
	blocked, release := context.WithCancel(t.Context())
	defer release()
	started := make(chan struct{}, downloadSlots)
	finished := make(chan string, 4)
	s.Jobs.OnFinish = func(j *jobs.Job) {
		if j.Kind == "install" {
			finished <- j.ID
		}
	}
	for i := range downloadSlots {
		s.Jobs.Submit("block", fmt.Sprint(i), "", func(ctx context.Context, j *jobs.Job) error {
			started <- struct{}{}
			<-blocked.Done()
			return nil
		})
	}
	for range downloadSlots {
		<-started
	}
	submit := func(it *catalog.Item) *jobs.Job {
		return s.SubmitInstall(it, it.Title, func(ctx context.Context, j *jobs.Job) error {
			return s.Inst.Install(ctx, it, j)
		})
	}
	check := func(want *jobs.Job) {
		t.Helper()
		select {
		case id := <-finished:
			got, _ := s.Jobs.Get(id)
			if id != want.ID || got.State != jobs.Done {
				t.Fatalf("want %s done, got %+v", want.ID, got)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("install stuck: %+v", s.Jobs.List())
		}
	}
	fallback := submit(bad)
	check(submit(good))
	if got, _ := s.Jobs.Get(fallback.ID); got.State != jobs.Queued || got.Local || hits.Load() != 0 || lib.Get("cached") == nil {
		t.Fatalf("fallback %+v; requests %d", got, hits.Load())
	}
	if submit(bad) != fallback {
		t.Fatal("duplicate job after fallback")
	}
	release()
	check(fallback)
	if hits.Load() == 0 || lib.Get("bad") == nil {
		t.Fatal("failed to repair from network")
	}
}
