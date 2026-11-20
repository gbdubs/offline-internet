package library

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBundledRuntimeDir(t *testing.T) {
	app := filepath.Join(t.TempDir(), "Ark.app")
	dir := filepath.Join(app, "Contents", "Resources", "runtime", "darwin-arm64")
	write := func(rel string) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte("x"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if got := bundledRuntimeDir("", "darwin-arm64"); got != "" {
		t.Errorf("no app: %q", got)
	}
	write("kiwix-serve")
	if got := bundledRuntimeDir(app, "darwin-arm64"); got != "" {
		t.Errorf("incomplete runtime accepted: %q", got)
	}
	write(filepath.Join("llama", "llama-server"))
	if got := bundledRuntimeDir(app, "darwin-arm64"); got != dir {
		t.Errorf("got %q want %q", got, dir)
	}
	if got := bundledRuntimeDir(app, "darwin-amd64"); got != "" {
		t.Errorf("other platform: %q", got)
	}
}
