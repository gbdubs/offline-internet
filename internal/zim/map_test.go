package zim

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/gbdubs/offline-internet/internal/regions"
)

func TestTrimMap(t *testing.T) {
	dir := t.TempDir()
	src, dest := filepath.Join(dir, "source.zim"), filepath.Join(dir, "region.zim")
	err := Write(src, Book{Main: "index.html", Metadata: map[string]string{"Title": "Test"}, Items: []Item{
		{Path: "index.html", Mime: "text/html", Data: []byte("viewer"), Front: true},
		{Path: "content/config.json", Mime: "application/json", Data: []byte(`{"zimName":"sample","boundingBox":[[-1,-1],[1,1]]}`)},
		{Path: "planet", Mime: "application/json", Data: []byte(`{"maxzoom":14,"tiles":["./tiles/{z}/{x}/{y}.pbf"]}`)},
		{Path: "tiles/11/1024/1024.pbf", Mime: "application/octet-stream", Data: []byte("main")},
		{Path: "tiles/11/1100/1024.pbf", Mime: "application/octet-stream", Data: []byte("distant")},
		{Path: "tiles/12/2048/2048.pbf", Mime: "application/octet-stream", Data: []byte("minor")},
		{Path: "tiles/0/0/0.pbf", Mime: "application/octet-stream", Data: []byte("world")},
		{Path: "tiles/14/8192/8192.pbf", Mime: "application/octet-stream", Data: []byte("near")},
		{Path: "tiles/14/9000/8192.pbf", Mime: "application/octet-stream", Data: []byte("far")},
		{Path: "search/near", Mime: "text/html", Data: []byte("#lat=-0.01&amp;lon=0.01&amp;zoom=15"), Front: true},
		{Path: "search/far", Mime: "text/html", Data: []byte("#lat=-0.02&lon=0.02&zoom=15"), Front: true},
	}})
	if err != nil {
		t.Fatal(err)
	}
	area, err := regions.New([]regions.Zone{{Type: "polygon", Points: [][2]float64{{-.015, .005}, {-.015, .015}, {-.005, .015}, {-.005, .005}}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := TrimMap(t.Context(), src, dest, area, false, nil); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := TrimMap(canceled, src, dest, area, false, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	outside, _ := regions.New([]regions.Zone{{Type: "circle", KM: 10, Points: [][2]float64{{40, -105}}}})
	if err := TrimMap(t.Context(), src, dest, outside, false, nil); err == nil {
		t.Fatal("accepted empty coverage")
	}
	a, err := Open(dest)
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	if a.MapZoom() != 14 {
		t.Fatal("changed full detail")
	}
	for _, filter := range []*regions.Filter{nil, area} {
		path := filepath.Join(t.TempDir(), "major.zim")
		if err := TrimMap(t.Context(), src, path, filter, true, nil); err != nil {
			t.Fatal(err)
		}
		m, err := Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer m.Close()
		if m.MapZoom() != 11 {
			t.Fatal("missing major streets marker")
		}
		for url, keep := range map[string]bool{
			"tiles/11/1024/1024.pbf": true, "tiles/0/0/0.pbf": true, "tiles/11/1100/1024.pbf": filter == nil,
			"tiles/12/2048/2048.pbf": false, "tiles/14/8192/8192.pbf": false,
			"search/near": true, "search/far": filter == nil,
		} {
			if _, err := m.Find('C', url); (err == nil) != keep {
				t.Errorf("%s keep=%v: %v", url, keep, err)
			}
		}
		read := func(url string) string {
			e, err := m.Find('C', url)
			if err != nil {
				t.Fatal(err)
			}
			data, err := m.Content(e)
			if err != nil {
				t.Fatal(err)
			}
			return string(data)
		}
		if got := read("planet"); got != `{"maxzoom":11,"tiles":["./tiles/{z}/{x}/{y}.pbf"]}` {
			t.Errorf("planet: %s", got)
		}
		if filter == nil && read("content/config.json") != `{"zimName":"sample","boundingBox":[[-1,-1],[1,1]]}` {
			t.Fatal("changed source bounds")
		}
	}
	for _, p := range []string{"search/far", "tiles/14/9000/8192.pbf"} {
		if _, err := a.Find('C', p); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("unexpected %s: %v", p, err)
		}
	}
	for p, want := range map[string]string{
		"index.html": "viewer", "content/config.json": `{"boundingBox":[[0.005,-0.015],[0.015,-0.005]],"zimName":"sample"}`,
		"tiles/0/0/0.pbf": "world", "tiles/14/8192/8192.pbf": "near", "search/near": "#lat=-0.01&amp;lon=0.01&amp;zoom=15",
	} {
		e, err := a.Find('C', p)
		if err != nil {
			t.Fatal(err)
		}
		got, err := a.Content(e)
		if err != nil || string(got) != want {
			t.Errorf("%s: %s, %v", p, got, err)
		}
	}
}
