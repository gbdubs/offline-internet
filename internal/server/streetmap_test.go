package server

import (
	"os"
	"slices"
	"testing"

	"github.com/gbdubs/offline-internet/internal/kiwix"
	"github.com/gbdubs/offline-internet/internal/zim"
)

func TestStreetViewer(t *testing.T) {
	books := []streetBook{
		{kiwix.Book{Name: "local"}, 14},
		{kiwix.Book{Name: "major"}, zim.MajorStreetZoom},
	}
	files := map[string]string{
		"local/content/config.json":    `{"boundingBox":[[-112,35],[-108,39]],"style":"local"}`,
		"major/content/config.json":    `{"boundingBox":[[-110,20],[-65,49]]}`,
		"local/tiles/14/8001/8000.pbf": "detail",
		"major/tiles/11/1000/1000.pbf": "overview",
	}
	var requests []string
	fetch := func(b streetBook, path string) ([]byte, error) {
		key := b.Name + "/" + path
		requests = append(requests, key)
		if data, ok := files[key]; ok {
			return []byte(data), nil
		}
		return nil, os.ErrNotExist
	}
	cfg := streetConfig(books, fetch)
	if string(cfg["boundingBox"]) != "[[-112,20],[-65,49]]" || string(cfg["style"]) != `"local"` {
		t.Fatalf("combined config: %s", cfg)
	}
	files["major/content/config.json"] = "{}"
	if cfg = streetConfig(books, fetch); cfg == nil || cfg["boundingBox"] != nil {
		t.Fatalf("world config: %s", cfg)
	}
	for _, tc := range []struct {
		path string
		ok   bool
		want string
		keys []string
	}{
		{"tiles/14/8001/8000.pbf", true, "detail", []string{"local/tiles/14/8001/8000.pbf"}},
		{"tiles/11/1000/1000.pbf", true, "overview", []string{"local/tiles/11/1000/1000.pbf", "major/tiles/11/1000/1000.pbf"}},
		// The parent has no vector features, so its child should be empty.
		{"tiles/14/8007/8002.pbf", true, "", []string{"local/tiles/14/8007/8002.pbf", "major/tiles/11/1000/1000.pbf"}},
		{"tiles/14/8008/8002.pbf", false, "", []string{"local/tiles/14/8008/8002.pbf", "major/tiles/11/1001/1000.pbf"}},
		{"tiles/14/8001/8000.json", false, "", nil},
	} {
		requests = nil
		data, ok := streetTile(books, tc.path, fetch)
		if ok != tc.ok || string(data) != tc.want || !slices.Equal(requests, tc.keys) {
			t.Errorf("%s: got %q, %v via %v", tc.path, data, ok, requests)
		}
	}
}
