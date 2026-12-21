package llm

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestMemoryWarning(t *testing.T) {
	const gb = 1 << 30
	m := Model{ID: "medium", Title: "Medium", Size: 6 * gb, MinRAMGB: 16}
	models := []Model{
		{ID: "large", Weights: "l", Fits: true, Size: 10 * gb},
		{ID: "missing", Fits: true, Size: gb},
		{ID: "incompatible", Weights: "x", Size: gb},
		{ID: "small", Title: "Small", Weights: "s", Fits: true, Size: 3 * gb},
	}
	if w := memoryWarning(m, models, 16384, 16*gb, 10*gb, true); w != nil {
		t.Fatal(w)
	}
	// Enough for the model alone, but too little left for the desktop.
	w := memoryWarning(m, models, 16384, 16*gb, 8*gb, true)
	if w == nil || w.Model != m.ID || w.Smaller != "small" || w.SmallerTitle != "Small" || !strings.Contains(w.Message, "8.0 GB available") {
		t.Fatalf("missing warning or smaller model: %+v", w)
	}
	if w := memoryWarning(m, models[:3], 16384, 16*gb, 0, true); w == nil || w.Smaller != "" || strings.Contains(w.Message, "smaller") {
		t.Fatalf("unexpected alternative: %+v", w)
	}
	if w := memoryWarning(m, nil, 16384, 16*gb, 0, false); w != nil {
		t.Fatal("unavailable readings should not be treated as zero free memory")
	}
	if w := memoryWarning(m, nil, 16384, 8*gb, 0, false); w == nil || !strings.Contains(w.Message, "16 GB") {
		t.Fatal("missing minimum RAM warning")
	}
}

func TestCheckOnlyBeforeLaunch(t *testing.T) {
	// Use an oversized inventory entry and a non-executable placeholder.
	// A launch attempt must fail without ever running a model.
	e := translationEngine(t, func(http.ResponseWriter, *http.Request) { t.Error("unexpected inference") })
	t.Setenv("ARK_RUNTIME", t.TempDir())
	if err := os.MkdirAll(filepath.Dir(e.binary()), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.binary(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	item := &catalog.Item{ID: "test", Title: "Huge", Kind: catalog.KindModel, Model: &catalog.ModelInfo{}}
	if err := e.Lib.Put(&library.Installed{ID: item.ID, Item: item, Files: []library.File{{Path: "weights", Size: 1 << 50}}}); err != nil {
		t.Fatal(err)
	}
	choice := ModelChoice{Model: item.ID}
	emit := func(Event) { t.Error("unexpected loading event") }
	if _, _, err := e.ensure(t.Context(), choice, emit); err != nil {
		t.Fatal(err)
	}
	e.Stop()
	var warning *MemoryWarning
	for _, allow := range []bool{false, true, false} {
		choice.LoadAnyway = allow
		_, _, err := e.ensure(t.Context(), choice, emit)
		if allow && !errors.Is(err, os.ErrPermission) || !allow && !errors.As(err, &warning) {
			t.Fatalf("loadAnyway=%t: %v", allow, err)
		}
	}
}
