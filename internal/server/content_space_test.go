package server

import (
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestCatalogIndexBytes(t *testing.T) {
	const size int64 = 2 << 30
	snap, err := catalog.LoadSnapshot([]byte(`{"entries":[{"n":"example","z":2147483648,"a":900000}]}`))
	if err != nil {
		t.Fatal(err)
	}
	archive := &catalog.Item{Kind: catalog.KindZIM, Size: size, Sources: []catalog.Source{{Kiwix: "example"}}}
	if got, want := catalogIndexBytes(archive, snap, true), int64(900000*256+8<<20); got != want {
		t.Fatalf("archive estimate = %d, want %d", got, want)
	}
	mixed := &catalog.Item{Kind: catalog.KindZIM, Sources: []catalog.Source{{Name: "maps_example.zim", Size: size}, {Size: size}}}
	if got, want := catalogIndexBytes(mixed, snap, true), size/64+size/100+16<<20; got != want {
		t.Fatalf("multi-file estimate = %d, want %d", got, want)
	}
	model := &catalog.Item{Kind: catalog.KindModel, Sources: []catalog.Source{{Size: size}}}
	if got := catalogIndexBytes(model, snap, true); got != 0 {
		t.Fatalf("model reserves %d index bytes", got)
	}
	if err := checkContentSpace([]*catalog.Item{archive}, snap, true, nil, size); err == nil {
		t.Fatal("download fits, but its index does not")
	}
	if err := checkContentSpace([]*catalog.Item{archive, archive}, snap, true, nil, size+catalogIndexBytes(archive, snap, true)); err != nil {
		t.Fatal(err)
	}
}

func TestContentSpaceReservesQueuedIndexes(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	s.Jobs = jobs.NewManager(0)
	archive := s.catalog().Item("wikipedia-top1m")
	s.Jobs.Submit("install", archive.ID, archive.Title, nil)
	free := archive.Size + (4 << 30)
	space := s.contentSpace(free)
	index := catalogIndexBytes(archive, s.snapshot(), true)
	if got := space["indexReserve"].(int64); got != index || index == 0 {
		t.Fatalf("queued index reserve = %d, want %d", got, index)
	}
	if got, want := space["availableForContent"].(int64), free-archive.Size-index-findex.DriveMargin; got != want {
		t.Fatalf("available = %d, want %d", got, want)
	}
	if got := s.contentSpace(archive.Size + index)["availableForContent"].(int64); got != 0 {
		t.Fatalf("available with no room for the drive margin = %d, want 0", got)
	}
}

func TestRemainingIndexBytes(t *testing.T) {
	partial := findex.ItemUsage{Bytes: 40, Archives: 1, Deep: true}
	if got := remainingIndexBytes(100, 2, partial, true); got != 60 {
		t.Fatalf("partial reserve = %d, want 60", got)
	}
	complete := findex.ItemUsage{Bytes: 75, Archives: 2, Deep: true}
	if got := remainingIndexBytes(100, 2, complete, true); got != 0 {
		t.Fatalf("completed indexes still reserve %d bytes", got)
	}
}
