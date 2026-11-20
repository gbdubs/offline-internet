package server

import (
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

// The Music screen is offered once recordings are installed, and only
// recordings count: other documents and archives don't.
func TestMusicTracks(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if n := musicTracks(lib); n != 0 {
		t.Fatalf("empty library has %d tracks", n)
	}
	put := func(id, kind, cat string, files ...string) {
		rec := &library.Installed{ID: id, Item: &catalog.Item{ID: id, Kind: kind, Category: cat}}
		for _, f := range files {
			rec.Files = append(rec.Files, library.File{Path: f, Size: 1})
		}
		if err := lib.Put(rec); err != nil {
			t.Fatal(err)
		}
	}
	put("music-a", catalog.KindFile, "music", "content/docs/music/A - One (1920).mp3", "content/docs/music/A - Two (1921).mp3")
	put("music-b", catalog.KindFile, "music", "content/docs/music/B - Three (1922).mp3")
	put("docs-x", catalog.KindFile, "survival", "content/docs/survival/Manual.pdf")
	put("zim-x", catalog.KindZIM, "books", "content/zim/x.zim")
	if n := musicTracks(lib); n != 3 {
		t.Fatalf("got %d tracks, want 3", n)
	}
}
