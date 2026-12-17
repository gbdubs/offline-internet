package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSetupDriveApp(t *testing.T) {
	volume, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	nested := filepath.Join(volume, "Ark", "Ark.app")
	root := filepath.Join(volume, "Ark.app")
	makeApp := func(app string) {
		t.Helper()
		resources := filepath.Join(app, "Contents", "Resources")
		if err := os.MkdirAll(resources, 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(resources, "ark-server"), nil, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if got := setupDriveApp(volume); got != "" {
		t.Fatalf("found Ark on an empty drive: %q", got)
	}
	makeApp(nested)
	if got := setupDriveApp(volume); got != nested {
		t.Fatalf("setup copy: got %q, want %q", got, nested)
	}
	other := filepath.Join(t.TempDir(), "Ark.app")
	makeApp(other)
	if err := os.Symlink(other, root); err != nil {
		t.Fatal(err)
	}
	if got := setupDriveApp(volume); got != nested {
		t.Fatalf("followed an app symlink off the drive: %q", got)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	makeApp(root)
	if got := setupDriveApp(volume); got != root {
		t.Fatalf("drive-root copy: got %q, want %q", got, root)
	}
}

func TestSetupDriveRejectsNonVolume(t *testing.T) {
	h := newTestServer(t)
	for _, body := range []string{
		`{"action":"prepare","dest":"/Applications"}`,
		`{"action":"open","dest":"/Volumes/Example/../Example"}`,
	} {
		w := speechRequest(h, "POST", "/api/setup/drive", body, "127.0.0.1:5000")
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "choose a connected removable drive") {
			t.Fatalf("%s: got %d %s", body, w.Code, w.Body.String())
		}
	}
}
