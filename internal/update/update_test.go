package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestReleaseSignature(t *testing.T) {
	dir := t.TempDir()
	keyPath := filepath.Join(dir, "keys", "release.key")
	pub, err := Keygen(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(keyPath); fi.Mode().Perm() != 0o600 {
		t.Errorf("key mode %v", fi.Mode())
	}
	if _, err := Keygen(keyPath); err == nil {
		t.Error("must not overwrite an existing key")
	}
	raw, _ := os.ReadFile(keyPath)
	priv, _ := base64.StdEncoding.DecodeString(string(raw[:len(raw)-1]))
	body := []byte(`{"schema":1,"version":"1.2.3"}`)
	sig := []byte(base64.StdEncoding.EncodeToString(ed25519.Sign(priv, body)))
	m, err := Verify(body, sig, pub)
	if err != nil || m.Version != "1.2.3" {
		t.Fatalf("%v %+v", err, m)
	}
	if _, err := Verify([]byte(`{"schema":1,"version":"9.9.9"}`), sig, pub); err == nil {
		t.Error("tampered manifest accepted")
	}
	other, _ := Keygen(filepath.Join(dir, "other.key"))
	if _, err := Verify(body, sig, other); err == nil {
		t.Error("wrong key accepted")
	}
}

func TestBuildReleaseSigningKey(t *testing.T) {
	dir := t.TempDir()
	key := filepath.Join(dir, "ark.key")
	pub, err := Keygen(key)
	if err != nil {
		t.Fatal(err)
	}
	other, err := Keygen(filepath.Join(dir, "other.key"))
	if err != nil {
		t.Fatal(err)
	}
	original := PublicKey
	t.Cleanup(func() { PublicKey = original })
	PublicKey = other
	app, out := filepath.Join(dir, "Ark.app"), filepath.Join(dir, "release")
	if err := BuildRelease(app, key, out, "1.2.3", ""); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("wrong key: %v", err)
	}
	if _, err := os.Stat(out); !os.IsNotExist(err) {
		t.Fatal("wrong key produced output")
	}
	if runtime.GOOS != "darwin" {
		return // Packaging uses macOS ditto.
	}
	PublicKey = pub
	if err := os.Mkdir(app, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(app, "sample"), []byte("Ark"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := BuildRelease(app, key, out, "1.2.3", ""); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(filepath.Join(out, ManifestName))
	if err != nil {
		t.Fatal(err)
	}
	sig, err := os.ReadFile(filepath.Join(out, ManifestName+".sig"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := Verify(body, sig, pub)
	if err != nil || m.Version != "1.2.3" {
		t.Fatalf("published manifest: %+v %v", m, err)
	}
	for _, a := range []Artifact{m.App, m.Catalog} {
		if actual, err := describe(filepath.Join(out, a.File)); err != nil || actual != a {
			t.Fatalf("published artifact: %+v %v", actual, err)
		}
	}
}
