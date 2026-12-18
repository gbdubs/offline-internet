package server

import (
	"errors"
	"strings"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
)

type itemSpace struct {
	IndexBytes    int64 `json:"indexBytes"`
	OverheadBytes int64 `json:"overheadBytes"`
}

func allocationOverhead(size, block int64) int64 {
	if block <= 0 || size <= 0 {
		return 0
	}
	return (block - size%block) % block
}

// Count each source and estimated archive index separately. The volume's
// reported free space already accounts for formatting and existing files.
func catalogSpace(it *catalog.Item, snap *catalog.Snapshot, deep bool, block int64) itemSpace {
	var space itemSpace
	if it == nil {
		return space
	}
	for _, src := range it.Sources {
		if it.Kind == catalog.KindTool && src.Platform != "" && src.Platform != "darwin-arm64" {
			continue // same platform as catalog.Resolve
		}
		size := src.Size
		var articles int64
		if src.Kiwix != "" {
			if e := snap.Lookup(src.Kiwix, src.Flavour); e != nil {
				size, articles = e.Size, e.Articles
			}
		}
		space.OverheadBytes += allocationOverhead(size, block)
		if it.Kind == catalog.KindZIM || it.Kind == catalog.KindPlaces {
			streets := deep && (strings.HasPrefix(src.Kiwix, "maps_") || strings.HasPrefix(src.Name, "maps_"))
			index := findex.EstimateBytes(size, articles, streets)
			space.IndexBytes += index
			space.OverheadBytes += allocationOverhead(index, block)
		}
	}
	return space
}

func catalogIndexBytes(it *catalog.Item, snap *catalog.Snapshot, deep bool) int64 {
	return catalogSpace(it, snap, deep, 0).IndexBytes
}

func remainingIndexBytes(estimate int64, archives int, indexed findex.ItemUsage, deep bool) int64 {
	if archives == 0 || indexed.Archives >= archives && (!deep || indexed.Deep) {
		return 0
	}
	unfinished := int64(max(0, archives-indexed.Archives))
	if deep && !indexed.Deep {
		// The next pass writes a replacement alongside the names index.
		unfinished = max(unfinished, 1)
	}
	return max(estimate-indexed.Bytes, estimate/int64(archives)*unfinished)
}

func (s *Server) contentSpace(free int64) map[string]any {
	space := s.downloadSpace(free)
	cat, snap := s.catalog(), s.snapshot()
	deep := !s.Lib.Settings().NoDeepIndex
	indexed := s.Find.Usage()
	block := s.driveMedia().AllocationBlockSize
	var used, reserve, overhead int64
	for _, idx := range indexed {
		used += idx.Bytes
	}
	pending, _ := space["pending"].([]string)
	queued := make(map[string]bool, len(pending))
	for _, id := range pending {
		if !queued[id] {
			item := catalogSpace(cat.Item(id), snap, deep, block)
			reserve += item.IndexBytes
			overhead += item.OverheadBytes
			queued[id] = true
		}
	}
	type archiveEstimate struct {
		count int
		bytes int64
	}
	installed := map[string]archiveEstimate{}
	for _, archive := range s.indexArchives() {
		if queued[archive.ItemID] {
			continue // the incoming index is already reserved
		}
		v := installed[archive.ItemID]
		v.count++
		if in := s.Lib.Get(archive.ItemID); in != nil {
			for _, f := range in.Files {
				if s.Lib.Path(f.Path) == archive.Path {
					v.bytes += findex.EstimateBytes(f.Size, 0, deep && strings.HasPrefix(archive.Book, "maps_"))
					break
				}
			}
		}
		installed[archive.ItemID] = v
	}
	for id, v := range installed {
		in := s.Lib.Get(id)
		it := usageCatalogItem(in, cat)
		estimate := v.bytes
		if in != nil && !in.MajorStreets && len(in.Regions) == 0 && it != nil && (it.Updated == in.Version || it.Updated == "") {
			estimate = max(estimate, catalogIndexBytes(it, snap, deep))
		}
		reserve += remainingIndexBytes(estimate, v.count, indexed[id], deep)
	}
	space["indexBytes"] = used
	space["indexReserve"] = reserve
	space["overheadReserve"] = overhead
	space["availableForContent"] = max(int64(0), space["available"].(int64)-reserve-overhead-findex.DriveMargin)
	return space
}

func checkContentSpace(items []*catalog.Item, snap *catalog.Snapshot, deep bool, pending []string, available, block int64) error {
	seen := make(map[string]bool, len(items)+len(pending))
	for _, id := range pending {
		seen[id] = true
	}
	sources := map[string]bool{}
	var need int64
	for _, it := range items {
		if !seen[it.ID] {
			item := catalogSpace(it, snap, deep, block)
			source := it.ID
			if it.MajorOf != "" {
				source = it.MajorOf
			}
			if !sources[source] {
				need += it.Size
				sources[source] = true
			}
			need += item.IndexBytes + item.OverheadBytes
			seen[it.ID] = true
		}
	}
	if need > available {
		return errors.New("not enough free space for the selected content and search indexes")
	}
	return nil
}
