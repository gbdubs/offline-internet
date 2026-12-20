package install

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/places"
	"github.com/gbdubs/offline-internet/internal/regions"
	"github.com/gbdubs/offline-internet/internal/zim"
)

func TestInstallRegionalMap(t *testing.T) {
	for _, major := range []bool{false, true} {
		t.Run(fmt.Sprintf("major=%v", major), func(t *testing.T) { testInstallRegionalMap(t, major, false) })
	}
	t.Run("regional detail and nationwide overview", func(t *testing.T) { testInstallRegionalMap(t, false, true) })
}

func testInstallRegionalMap(t *testing.T, major, pair bool) {
	dir := t.TempDir()
	const name = "maps_test_2026-06.zim"
	if err := zim.Write(filepath.Join(dir, name), zim.Book{Main: "index.html", Items: []zim.Item{
		{Path: "index.html", Mime: "text/html", Data: []byte("test")},
		{Path: "content/config.json", Mime: "application/json", Data: []byte("{}")},
		{Path: "planet", Mime: "application/json", Data: []byte(`{"maxzoom":14}`)},
		{Path: "tiles/11/1024/1024.pbf", Mime: "application/octet-stream", Data: []byte("major")},
		{Path: "tiles/11/1100/1024.pbf", Mime: "application/octet-stream", Data: []byte("far")},
		{Path: "tiles/14/8192/8192.pbf", Mime: "application/octet-stream", Data: []byte("keep")},
		{Path: "tiles/14/8199/8192.pbf", Mime: "application/octet-stream", Data: []byte("drop")},
	}}); err != nil {
		t.Fatal(err)
	}
	var transfers atomic.Int32
	sum, err := download.HashFile(t.Context(), filepath.Join(dir, name), nil)
	if err != nil {
		t.Fatal(err)
	}
	if major {
		t.Setenv("ARK_DOWNLOAD_CACHE", filepath.Join(dir, "cache"))
		download.ConfigureCache()
		t.Cleanup(func() {
			t.Setenv("ARK_DOWNLOAD_CACHE", "")
			download.ConfigureCache()
		})
	}
	files := http.FileServer(http.Dir(dir))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if major && r.URL.Path == "/"+name+".meta4" {
			fmt.Fprintf(w, `<metalink><file><hash type="sha-256">%s</hash><url>http://%s/%s</url></file></metalink>`, sum, r.Host, name)
			return
		}
		if r.Method == "GET" && r.URL.Path == "/"+name && r.Header.Get("Range") != "bytes=0-0" {
			transfers.Add(1)
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()
	snap, err := catalog.LoadSnapshot([]byte(fmt.Sprintf(`{"entries":[{"n":"maps_test","u":"%s/%s"}]}`, srv.URL, name)))
	if err != nil {
		t.Fatal(err)
	}
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := Installer{Lib: lib, Snapshot: func(context.Context) *catalog.Snapshot { return snap }}
	it := &catalog.Item{ID: "maps-test", Category: "maps", Kind: catalog.KindZIM, Sources: []catalog.Source{{Kiwix: "maps_test"}}}
	zones := []regions.Zone{{Type: "circle", Points: [][2]float64{{-.01, .01}}, KM: 1}}
	if major {
		it.MajorOf = it.ID
		it.ID = "major-" + it.ID
	}
	if pair {
		overview := *it
		overview.ID, overview.MajorOf = "major-"+it.ID, it.ID
		if err := in.InstallMapPair(t.Context(), &jobs.Job{}, it, &overview, zones, nil); err != nil {
			t.Fatal(err)
		}
		if transfers.Load() != 1 {
			t.Fatalf("source transfers = %d, want 1", transfers.Load())
		}
		broad, local := lib.Get(overview.ID), lib.Get(it.ID)
		if broad == nil || local == nil || !broad.MajorStreets || len(broad.Regions) != 0 ||
			filepath.Base(broad.Files[0].Path) == filepath.Base(local.Files[0].Path) {
			t.Fatalf("overview: %+v, local: %+v", broad, local)
		}
		a, err := zim.Open(lib.Path(broad.Files[0].Path))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := a.Find('C', "tiles/11/1100/1024.pbf"); err != nil || a.MapZoom() != 11 {
			t.Fatalf("missing distant overview tile: %v", err)
		}
		a.Close()
		if err := lib.Remove(overview.ID); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(lib.Path(local.Files[0].Path)); err != nil {
			t.Fatal(err)
		}
	} else if err := in.InstallSelection(t.Context(), it, &jobs.Job{}, zones); err != nil {
		t.Fatal(err)
	}
	// An ordinary repair or update must use the same filter.
	if err := in.Install(t.Context(), it, &jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	rec := lib.Get(it.ID)
	if rec.MajorStreets != major || len(rec.Regions) != 1 || len(rec.Files) != 1 || rec.Size == 0 || rec.Files[0].SHA256 == "" || rec.Version != "2026-06" {
		t.Fatalf("installed: %+v", rec)
	}
	a, err := zim.Open(lib.Path(rec.Files[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if (a.MapZoom() == 11) != major {
		t.Fatal("repair changed street detail")
	}
	if _, err := a.Find('C', "tiles/14/8192/8192.pbf"); !major && err != nil {
		t.Fatalf("missing neighborhood tile: %v", err)
	}
	if _, err := a.Find('C', "tiles/14/8199/8192.pbf"); !os.IsNotExist(err) {
		t.Fatalf("unwanted tile: %v", err)
	}
	if major {
		srv.Close()
		in.Internet = func(context.Context) (context.Context, context.CancelFunc, error) {
			t.Fatal("cached regional install contacted the network")
			return nil, nil, nil
		}
		full := *it
		full.ID, full.MajorOf = it.MajorOf, ""
		if rec.MapSourceSHA256 != sum || in.CachedDetail(&full) == nil {
			t.Fatal("full source unavailable after trimming")
		}
		if err := in.InstallCachedDetail(t.Context(), &jobs.Job{}, &full, zones); err != nil {
			t.Fatal(err)
		}
		detail := lib.Get(full.ID)
		if detail == nil || detail.MajorStreets || detail.Version != rec.Version || len(detail.Regions) != 1 || detail.Files[0].Path == rec.Files[0].Path {
			t.Fatalf("incorrect detail record: %+v", detail)
		}
		if got, err := download.HashFile(t.Context(), download.CachedFile(sum), nil); err != nil || got != sum {
			t.Fatal("lost the full source", err)
		}
	}
	if files, err := os.ReadDir(lib.DownloadsDir()); err != nil || len(files) != 0 {
		t.Fatalf("temporary files: %v, %v", files, err)
	}
}

func TestTrimPlacesAndLands(t *testing.T) {
	dir := t.TempDir()
	area, err := regions.New([]regions.Zone{{Type: "circle", Points: [][2]float64{{40, -105}}, KM: 1}})
	if err != nil {
		t.Fatal(err)
	}
	src, dest := filepath.Join(dir, "all.places"), filepath.Join(dir, "local.places")
	if err := places.Write(src, "Peaks", []places.Point{{Name: "near", Lat: 40, Lon: -105}, {Name: "far", Lat: 39, Lon: -105}}); err != nil {
		t.Fatal(err)
	}
	if err := trimPlaces(src, dest, area); err != nil {
		t.Fatal(err)
	}
	var kept []places.Point
	title, err := places.Read(dest, func(p places.Point) { kept = append(kept, p) })
	if err != nil || title != "Peaks" || len(kept) != 1 || kept[0].Name != "near" {
		t.Fatalf("points: %v %v %v", title, kept, err)
	}
	src, dest = filepath.Join(dir, "all.lands"), filepath.Join(dir, "local.lands")
	units := []lands.Area{{Name: "near", Access: lands.AccessRestricted}, {Name: "far"}}
	for i := range units {
		x := -105.0 + float64(i)*10
		for level := range units[i].Rings {
			units[i].Rings[level] = []lands.Ring{{{x - 1, 39}, {x + 1, 39}, {x + 1, 41}, {x - 1, 41}, {x - 1, 39}}}
		}
	}
	if err := lands.Write(src, "Parks", units); err != nil {
		t.Fatal(err)
	}
	if err := trimPlaces(src, dest, area); err != nil {
		t.Fatal(err)
	}
	set, err := lands.Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	if set.Len() != 1 || set.All()[0].Access != lands.AccessText(lands.AccessRestricted) || len(set.At(-105.5, 40)) != 1 {
		t.Fatalf("units: %v", set.All())
	}
	for level := range units[0].Rings {
		if len(set.Outline(0, level, nil)) != 1 {
			t.Errorf("missing level %d", level)
		}
	}
}
