package server

import (
	"net/http/httptest"
	"slices"
	"strings"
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
	if err := checkContentSpace([]*catalog.Item{archive}, snap, true, nil, size, 0); err == nil {
		t.Fatal("download fits, but its index does not")
	}
	if err := checkContentSpace([]*catalog.Item{archive, archive}, snap, true, nil, size+catalogIndexBytes(archive, snap, true), 0); err != nil {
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
	estimate := catalogSpace(archive, s.snapshot(), true, s.driveMedia().AllocationBlockSize)
	index := estimate.IndexBytes
	if got := space["overheadReserve"].(int64); got != estimate.OverheadBytes {
		t.Fatalf("queued overhead = %d, want %d", got, estimate.OverheadBytes)
	}
	if got := space["indexReserve"].(int64); got != index || index == 0 {
		t.Fatalf("queued index reserve = %d, want %d", got, index)
	}
	if got, want := space["availableForContent"].(int64), free-archive.Size-index-estimate.OverheadBytes-findex.DriveMargin; got != want {
		t.Fatalf("available = %d, want %d", got, want)
	}
	if got := s.contentSpace(archive.Size + index)["availableForContent"].(int64); got != 0 {
		t.Fatalf("available with no room for the drive margin = %d, want 0", got)
	}
}

func TestInstallStreetMapPair(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(lib)
	if err != nil {
		t.Fatal(err)
	}
	s.Jobs = jobs.NewManager(0)
	cat, snap := s.catalog(), s.snapshot()
	full, major := cat.Item("maps-usa"), cat.Item("major-maps-usa")
	if full == nil || major == nil || major.MajorOf != full.ID || major.Group == full.Group {
		t.Fatal("expected independent street map editions")
	}
	// Keep this queue test independent of space for a nationwide map.
	full.Size, major.Size = 1<<20, 1<<20
	full.Sources = []catalog.Source{{Kiwix: "maps_test", Size: full.Size}}
	major.Sources = full.Sources
	if cat.TotalSize([]string{full.ID, major.ID}) != full.Size {
		t.Fatal("counted the shared source twice")
	}
	indexes := catalogIndexBytes(full, snap, true) + catalogIndexBytes(major, snap, true)
	need := full.Size + indexes
	for _, items := range [][]*catalog.Item{{major, full}, {full, major}} {
		if err := checkContentSpace(items, snap, true, nil, need, 0); err != nil {
			t.Fatal(err)
		}
		if err := checkContentSpace(items, snap, true, nil, need-1, 0); err == nil {
			t.Fatal("missing index reserve for second map")
		}
	}
	req := httptest.NewRequest("POST", "/api/install", strings.NewReader(`{"ids":["major-maps-usa","maps-usa"],"regional":["maps-usa"],"zones":[{"type":"circle","points":[[40,-105]],"km":10}]}`))
	if _, err := s.apiInstall(httptest.NewRecorder(), req); err != nil {
		t.Fatal(err)
	}
	space := s.contentSpace(need)
	pending := space["pending"].([]string)
	if !slices.Contains(pending, major.ID) || !slices.Contains(pending, full.ID) || space["indexReserve"] != indexes {
		t.Fatalf("expected both editions and indexes: %v", space)
	}
	want := full.Size
	if !library.HasBundledRuntime() {
		for _, it := range cat.RequiredItems() {
			want += it.Size
		}
	}
	if space["promised"] != want {
		t.Fatalf("promised %v bytes, want %d", space["promised"], want)
	}
	if j := s.Jobs.Submit("install", major.ID, major.Title, nil); j.Key != full.ID || !slices.Contains(j.Also, major.ID) {
		t.Fatal("overview did not share the queued download")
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

func TestCatalogAllocationOverhead(t *testing.T) {
	snap, err := catalog.LoadSnapshot([]byte(`{"entries":[{"n":"example","z":4097}]}`))
	if err != nil {
		t.Fatal(err)
	}
	it := &catalog.Item{Kind: catalog.KindZIM, Size: 8193, Sources: []catalog.Source{{Kiwix: "example"}, {Size: 4096}}}
	for _, block := range []int64{4096, 131072} {
		space := catalogSpace(it, snap, true, block)
		// Each index uses 8 MiB plus 40 bytes. Both need one extra block.
		want := 2*(block-40) + (block - 4096) + (2*block-4097)%block
		if space.OverheadBytes != want {
			t.Fatalf("overhead for %d-byte blocks = %d, want %d", block, space.OverheadBytes, want)
		}
		needed := it.Size + space.IndexBytes + want
		if err := checkContentSpace([]*catalog.Item{it}, snap, true, nil, needed-1, block); err == nil {
			t.Fatal("accepted a download without room for filesystem overhead")
		}
		if err := checkContentSpace([]*catalog.Item{it}, snap, true, nil, needed, block); err != nil {
			t.Fatal(err)
		}
	}
	if got := catalogSpace(it, snap, true, 0).OverheadBytes; got != 0 {
		t.Fatalf("assumed %d bytes of overhead without a block size", got)
	}
}
