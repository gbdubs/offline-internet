package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gbdubs/offline-internet/internal/lands"
	"github.com/gbdubs/offline-internet/internal/places"
)

func TestBuildPlacesReusesFinishedSets(t *testing.T) {
	t.Setenv("ARK_REFRESH_DRINKING_WATER", "")
	root, dest := t.TempDir(), t.TempDir()
	dir := filepath.Join(root, "places")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, s := range places.Sets {
		if err := places.Write(filepath.Join(dir, s.ID+places.Ext), s.Title, []places.Point{{Name: "Cached", Lat: 40, Lon: -105}}); err != nil {
			t.Fatal(err)
		}
	}
	land := filepath.Join(dir, "places-lands.lands")
	if err := lands.Write(land, "Public lands", []lands.Area{{Name: "Forest"}}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "obsolete.places"), []byte("unused"), 0644); err != nil {
		t.Fatal(err)
	}

	// No raw cache is needed, and an unexpected download must not reach the network.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := buildPlaces(ctx, root, dest); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"places-raw", "lands-raw"} {
		if _, err := os.Stat(filepath.Join(root, sub)); !os.IsNotExist(err) {
			t.Fatalf("warm build started %s refresh: %v", sub, err)
		}
	}
	files, err := os.ReadDir(dest)
	if err != nil || len(files) != len(places.Sets)+1 {
		t.Fatalf("packaged %d sets: %v", len(files), err)
	}
	for _, f := range files {
		got, err := os.ReadFile(filepath.Join(dest, f.Name()))
		want, readErr := os.ReadFile(filepath.Join(dir, f.Name()))
		if err != nil || readErr != nil || !bytes.Equal(got, want) || f.Name() == "obsolete.places" {
			t.Fatalf("unexpected output %s", f.Name())
		}
	}

	// Public springs are built from checked-in data, so even this refresh is offline.
	springs := filepath.Join(dir, places.PublicSpringsSet+places.Ext)
	old := time.Now().Add(-31 * 24 * time.Hour)
	if err := os.Chtimes(springs, old, old); err != nil {
		t.Fatal(err)
	}
	if err := buildPlaces(ctx, root, dest); err != nil {
		t.Fatal(err)
	}
	n := 0
	if _, err := places.Read(filepath.Join(dest, filepath.Base(springs)), func(places.Point) { n++ }); err != nil || n < 2 {
		t.Fatalf("stale springs not rebuilt: %d points, %v", n, err)
	}
	if _, err := os.Stat(filepath.Join(root, "lands-raw")); !os.IsNotExist(err) {
		t.Fatal("refreshing one place set also rebuilt land outlines")
	}

	// When the land refresh is offline, retain a readable older copy.
	if err := os.Chtimes(land, old, old); err != nil {
		t.Fatal(err)
	}
	retry := t.TempDir()
	if err := buildPlaces(ctx, root, retry); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "lands-raw")); err != nil {
		t.Fatalf("no attempt to refresh stale land outlines: %v", err)
	}
	if set, err := lands.Open(filepath.Join(retry, filepath.Base(land))); err != nil || set.Len() != 1 {
		t.Fatalf("lost last good land outlines: %v", err)
	}
}

func TestMapSetRejectsInvalidCache(t *testing.T) {
	file := mapSet{filepath.Join(t.TempDir(), "places-peaks.places"), "Peaks"}
	if file.fresh() {
		t.Fatal("accepted missing set")
	}
	if err := os.WriteFile(file.path, []byte("broken"), 0644); err != nil {
		t.Fatal(err)
	}
	if file.fresh() {
		t.Fatal("accepted corrupt set")
	}
	if err := places.Write(file.path, "Other", []places.Point{{Name: "Wrong set", Lat: 12, Lon: 34}}); err != nil {
		t.Fatal(err)
	}
	if file.fresh() {
		t.Fatal("accepted wrong set")
	}
}
