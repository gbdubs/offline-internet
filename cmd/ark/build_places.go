package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"time"

	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/places"
)

// An app build can reuse finished sets even if their raw sources aren't
// available. The standalone places and lands commands still rebuild on demand.
type mapSet struct {
	path, title string
}

func (s mapSet) valid() bool {
	fi, err := os.Lstat(s.path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
		return false
	}
	if filepath.Ext(s.path) == lands.Ext {
		set, err := lands.Open(s.path)
		return err == nil && set.Title == s.title && set.Len() != 0
	}
	count := 0
	title, err := places.Read(s.path, func(places.Point) { count++ })
	return err == nil && title == s.title && count != 0
}

func (s mapSet) fresh() bool {
	fi, err := os.Lstat(s.path)
	if err != nil {
		return false
	}
	age := time.Since(fi.ModTime())
	return age >= 0 && age < 30*24*time.Hour && s.valid()
}

func buildPlaces(ctx context.Context, root, dest string) error {
	dir := filepath.Join(root, "places")
	var refresh []string
	var sets []mapSet
	for _, s := range places.Sets {
		file := mapSet{filepath.Join(dir, s.ID+places.Ext), s.Title}
		sets = append(sets, file)
		force := s.ID == places.DrinkingWaterSet && os.Getenv("ARK_REFRESH_DRINKING_WATER") == "1"
		if force || !file.fresh() {
			refresh = append(refresh, s.ID)
		}
	}
	log.Printf("places: reusing %d of %d sets from %s", len(sets)-len(refresh), len(sets), dir)
	// An empty selection means "all" to Distill.
	if len(refresh) > 0 {
		log.Printf("places: refreshing %v", refresh)
		if err := places.Distill(ctx, dir, filepath.Join(root, "places-raw"), refresh); err != nil {
			log.Printf("places: %v. Using last good copies where available", err)
		}
	}
	land := mapSet{filepath.Join(dir, "places-lands"+lands.Ext), "Public lands"}
	if land.fresh() {
		log.Printf("lands: reusing %s", land.path)
	} else if err := lands.Distill(ctx, land.path, filepath.Join(root, "lands-raw")); err != nil {
		log.Printf("lands: %v. Using last good copy if available", err)
	}

	// Only package known, readable sets. A shared cache can also contain
	// obsolete files or incomplete output from other checkouts.
	for _, s := range append(sets, land) {
		if !s.valid() {
			log.Printf("places: skipping missing or invalid %s", s.path)
			continue
		}
		data, err := os.ReadFile(s.path)
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dest, filepath.Base(s.path)), data, 0644); err != nil {
			return fmt.Errorf("packaging %s: %w", s.path, err)
		}
	}
	return nil
}
