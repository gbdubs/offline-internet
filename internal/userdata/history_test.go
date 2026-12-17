package userdata

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestHistoryByteBudget(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	check := func(mb int) {
		t.Helper()
		used, limit := s.HistorySize()
		if err := s.Flush(); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "history.json")
		file, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if int(file.Size()) != used || limit != mb {
			t.Fatalf("reported %d bytes, %d MB limit, file %d bytes, want %d MB limit", used, limit, file.Size(), mb)
		}
		total := file.Size()
		if backup, err := os.Stat(path + ".bak"); err == nil {
			total += backup.Size()
		}
		if total > int64(mb)*1e6 {
			t.Fatalf("history uses %d bytes", total)
		}
	}
	for i := range 5100 {
		s.Visit(fmt.Sprintf("/files/%d", i), "a", "")
	}
	if len(s.History("", 6000)) != 5100 {
		t.Fatal("old visit count cap is still active")
	}
	check(10)
	s.ClearHistory()
	s.Visit("/files/a", strings.Repeat("&", 60000), "") // 360 KB after JSON escaping
	s.SetPlace("/files/a", Place{Section: strings.Repeat("界", 120000)})
	s.Visit("/files/b", strings.Repeat("b", 360000), "")
	check(10)
	if err := s.SetHistoryLimit(1); err != nil {
		t.Fatal(err)
	}
	check(1)
	s = Open(dir)
	if visits := s.History("", 10); len(visits) != 1 || visits[0].Link != "/files/b" {
		t.Fatal("didn't evict oldest visit first")
	}
	if _, ok := s.Place("/files/a"); !ok {
		t.Fatal("newer position should still fit")
	}
	s.Visit("/files/b", strings.Repeat("b", 700000), "")
	if _, ok := s.Place("/files/a"); ok {
		t.Fatal("refresh should evict oldest position")
	}
	check(1)
	s.SetPlace("/files/b", Place{Fraction: .2, Section: "a\nb"})
	s.SetPlace("/files/b", Place{Fraction: .4, Section: strings.Repeat("c", 400000)})
	if len(s.History("", 10)) != 0 {
		t.Fatal("updating a position must respect budget")
	}
	check(1)
	if err := s.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	check(1)
}

func TestHistoryDeletion(t *testing.T) {
	dir := t.TempDir()
	s := Open(dir)
	for _, link := range []string{"/files/a", "/files/b", "/files/a"} {
		s.Visit(link, link, "")
		s.SetPlace(link, Place{Fraction: .5})
	}
	visits := s.History("", 10)
	if err := s.RemoveVisits([]string{visits[1].ID, visits[2].ID}); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if got := s.History("", 10); len(got) != 1 || got[0].ID != visits[0].ID || got[0].Fraction != .5 {
		t.Fatalf("remaining: %+v", got)
	}
	if _, ok := s.Place("/files/b"); ok {
		t.Fatal("removed link still has a place")
	}
	s.Visit("/files/c", "recent", "")
	s.SetPlace("/files/c", Place{Page: 2})
	if err := s.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := s.ClearHistorySince(s.History("", 1)[0].At); err != nil {
		t.Fatal(err)
	}
	s = Open(dir)
	if got := s.History("", 10); len(got) != 1 || got[0].Link != "/files/a" || got[0].Fraction != .5 {
		t.Fatalf("older history: %+v", got)
	}
	if _, ok := s.Place("/files/c"); ok {
		t.Fatal("recent place retained")
	}
	if err := s.ClearHistory(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "history.json.bak")); !os.IsNotExist(err) {
		t.Fatal("stale recovery file after clearing", err)
	}
}

func TestLegacyHistory(t *testing.T) {
	dir := t.TempDir()
	data, err := json.Marshal(map[string]any{"visits": []Visit{{ID: "v", Link: "/files/a", At: time.Now()}}, "places": map[string]Place{"/files/a": {Fraction: .7}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "history.json"), data, 0600); err != nil {
		t.Fatal(err)
	}
	s := Open(dir)
	if _, limit := s.HistorySize(); limit != 10 {
		t.Fatal(limit)
	}
	if got := s.History("", 10); len(got) != 1 || got[0].Fraction != .7 {
		t.Fatal(got)
	}
}
