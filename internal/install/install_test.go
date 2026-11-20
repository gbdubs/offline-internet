package install

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/shelf"
	"github.com/gbdubs/offline-internet/internal/terrain"
	"github.com/gbdubs/offline-internet/internal/zim"
)

// Adding the elevation source downloads its tiles and builds one file.
func TestInstallTerrain(t *testing.T) {
	var flat bytes.Buffer
	img := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+3] = 0x85, 0xe8, 255 // 0x85e8 - 32768: 1,512 m everywhere
	}
	png.Encode(&flat, img)
	served := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { served++; w.Write(flat.Bytes()) }))
	defer srv.Close()
	old := terrain.TileURL
	terrain.TileURL = srv.URL + "/%d/%d/%d.png"
	defer func() { terrain.TileURL = old }()
	terrain.Sets["test"] = []terrain.Region{{Name: "Test", West: -105.5, South: 39.9, East: -105.3, North: 40.1, Zoom: 9}}
	defer delete(terrain.Sets, "test")

	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	it := &catalog.Item{ID: "terrain-test", Title: "Elevation", Kind: catalog.KindTerrain, Sources: []catalog.Source{{Terrain: "test", Name: "terrain-test.dem", Size: 1 << 20}}}
	job := &jobs.Job{}
	if err := (&Installer{Lib: lib}).Install(context.Background(), it, job); err != nil {
		t.Fatal(err)
	}
	rec := lib.Get(it.ID)
	if rec == nil || len(rec.Files) != 1 || rec.Files[0].Path != "content/terrain/terrain-test.dem" || rec.Files[0].Size == 0 || rec.Version == "" {
		t.Fatalf("installed: %+v", rec)
	}
	if served != terrain.Count(terrain.Sets["test"]) || job.Done != job.Total {
		t.Fatalf("%d tiles fetched; progress %d of %d", served, job.Done, job.Total)
	}
	d, err := terrain.Open(lib.Path(rec.Files[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	if h, ok := d.At(40, -105.4); !ok || h != 1512 {
		t.Fatalf("height %v %v", h, ok)
	}
	if _, err := (&Installer{Lib: lib}).resolve(context.Background(), it, catalog.Source{Terrain: "nowhere", Name: "x.dem"}); err == nil {
		t.Fatal("an unknown area is an error")
	}
}

// Adding a shelf downloads each of its books and builds one archive.
func TestInstallShelf(t *testing.T) {
	var served atomic.Int64 // books are fetched in parallel
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		served.Add(1)
		w.Write([]byte(`<html><head><style>.poem{}</style></head><body><h1>A book</h1><img src="images/a.jpg"></body></html>`))
	}))
	defer srv.Close()
	old := shelf.Mirrors
	shelf.Mirrors = []string{srv.URL + "/%[1]d/pg%[1]d-images.html"}
	defer func() { shelf.Mirrors = old }()
	shelves, err := catalog.LoadShelves()
	if err != nil {
		t.Fatal(err)
	}
	s := shelves["poetry"]
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	it := &catalog.Item{ID: "classic-poetry", Title: "Poetry", Kind: catalog.KindZIM, Sources: []catalog.Source{{Shelf: "poetry", Name: s.Name + ".zim", Size: 1 << 20}}}
	job := &jobs.Job{}
	if err := (&Installer{Lib: lib}).Install(context.Background(), it, job); err != nil {
		t.Fatal(err)
	}
	rec := lib.Get(it.ID)
	if rec == nil || len(rec.Files) != 1 || rec.Files[0].Path != "content/zim/"+s.Name+".zim" || rec.Files[0].Size == 0 || rec.Version == "" {
		t.Fatalf("installed: %+v", rec)
	}
	if int(served.Load()) != len(s.Books) || job.Done != job.Total {
		t.Fatalf("%d of %d books fetched; progress %d of %d", served.Load(), len(s.Books), job.Done, job.Total)
	}
	a, err := zim.Open(lib.Path(rec.Files[0].Path))
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.Metadata("Name") != s.Name {
		t.Errorf("archive name %q", a.Metadata("Name"))
	}
	if _, err := (&Installer{Lib: lib}).resolve(context.Background(), it, catalog.Source{Shelf: "nowhere", Name: "x.zim"}); err == nil {
		t.Fatal("an unknown shelf is an error")
	}
}
