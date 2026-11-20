package update

import (
	"crypto/ed25519"
	"encoding/base64"
	"os"
	"path/filepath"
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
