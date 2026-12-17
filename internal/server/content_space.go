package server

import (
	"errors"
	"strings"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/findex"
)

// Search indexes on disk cover ZIM archives and place files. Other catalog
// items have no per-archive index. Optional passage indexes have their own
// estimate and space check when the user enables them.
func catalogIndexBytes(it *catalog.Item, snap *catalog.Snapshot, deep bool) int64 {
	if it == nil || (it.Kind != catalog.KindZIM && it.Kind != catalog.KindPlaces) {
		return 0
	}
	var bytes int64
	for _, src := range it.Sources {
		size := src.Size
		var articles int64
		if src.Kiwix != "" {
			if e := snap.Lookup(src.Kiwix, src.Flavour); e != nil {
				size, articles = e.Size, e.Articles
			}
		}
		streets := deep && (strings.HasPrefix(src.Kiwix, "maps_") || strings.HasPrefix(src.Name, "maps_"))
		bytes += findex.EstimateBytes(size, articles, streets)
	}
	return bytes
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
	var used, reserve int64
	for _, idx := range indexed {
		used += idx.Bytes
	}
	pending, _ := space["pending"].([]string)
	queued := make(map[string]bool, len(pending))
	for _, id := range pending {
		if !queued[id] {
			reserve += catalogIndexBytes(cat.Item(id), snap, deep)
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
		if in != nil && it != nil && (it.Updated == in.Version || it.Updated == "") {
			estimate = max(estimate, catalogIndexBytes(it, snap, deep))
		}
		reserve += remainingIndexBytes(estimate, v.count, indexed[id], deep)
	}
	space["indexBytes"] = used
	space["indexReserve"] = reserve
	space["availableForContent"] = max(int64(0), space["available"].(int64)-reserve-findex.DriveMargin)
	return space
}

func checkContentSpace(items []*catalog.Item, snap *catalog.Snapshot, deep bool, pending []string, available int64) error {
	seen := make(map[string]bool, len(items)+len(pending))
	for _, id := range pending {
		seen[id] = true
	}
	var need int64
	for _, it := range items {
		if !seen[it.ID] {
			need += it.Size + catalogIndexBytes(it, snap, deep)
			seen[it.ID] = true
		}
	}
	if need > available {
		return errors.New("not enough free space for the selected content and search indexes")
	}
	return nil
}
