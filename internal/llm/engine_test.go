package llm

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/library"
)

func TestModelsOpenFirstGGUFShard(t *testing.T) {
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	item := &catalog.Item{ID: "split", Kind: catalog.KindModel, Model: &catalog.ModelInfo{Vision: true}}
	first := "model-00001-of-00002.gguf"
	second := "model-00002-of-00002.gguf"
	for _, order := range [][]string{{first, second}, {second, first}} {
		files := []library.File{
			{Path: order[0], Role: "weights"},
			{Path: "mmproj.gguf", Role: "mmproj"},
			{Path: order[1], Role: "weights"},
		}
		if err := lib.Put(&library.Installed{ID: item.ID, Item: item, Files: files}); err != nil {
			t.Fatal(err)
		}
		models := (&Engine{Lib: lib}).Models()
		if len(models) != 1 || models[0].Weights != lib.Path(first) || models[0].MMProj != lib.Path("mmproj.gguf") {
			t.Fatalf("unexpected models for order %v: %+v", order, models)
		}
	}
}

func TestVersionAtLeast(t *testing.T) {
	cases := []struct {
		have, want string
		ok         bool
	}{
		{"13.3", "13.3", true}, {"13.3.1", "13.3", true}, {"13.2.9", "13.3", false},
		{"12.7", "13.3", false}, {"14", "13.3", true}, {"27.0.1", "13.3", true}, {"13", "13.3", false},
	}
	for _, c := range cases {
		if got := VersionAtLeast(c.have, c.want); got != c.ok {
			t.Errorf("VersionAtLeast(%s, %s) = %v", c.have, c.want, got)
		}
	}
}

func TestUnsupportedMessage(t *testing.T) {
	if m := unsupportedMessage("12.7", "13.3"); !strings.HasPrefix(m, "Ask needs macOS 13.3") || !strings.Contains(m, "12.7") {
		t.Errorf("message %q", m)
	}
	for _, have := range []string{"13.3", "26.1", ""} {
		if m := unsupportedMessage(have, "13.3"); m != "" {
			t.Errorf("%q should be allowed, got %q", have, m)
		}
	}
}

func TestStatusReportsAssistantRequirements(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("ARK_RUNTIME", dir)
	lib, err := library.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	engine := &Engine{Lib: lib}
	if got := engine.Status().MinMacOS; got != defaultMinMacOS {
		t.Fatalf("minimum without a manifest = %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), []byte(`{"llamaMinMacOS":"15.1"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if got := engine.Status().MinMacOS; got != "15.1" {
		t.Errorf("minimum with a manifest = %q", got)
	}
}
