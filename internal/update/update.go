// Package update publishes and installs signed Ark releases.
//
// A release is a small manifest naming the app archive and curated catalog by
// size and SHA-256. The manifest is signed with Ed25519; the public key is built
// into Ark, so a mirror or a compromised host can't push modified software.
package update

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/clone"
	"github.com/gbdubs/offline-internet/internal/download"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
)

// PublicKey is the base64 release-signing key, set at build time.
var PublicKey string

// BaseURL is where the latest release's files are published.
var BaseURL = "https://github.com/gbdubs/offline-internet/releases/latest/download"

const ManifestName = "ark-release.json"

var ErrNotConfigured = errors.New("this build has no release key, so it can't update itself")

type Artifact struct {
	File   string `json:"file"`
	Size   int64  `json:"size"`
	SHA256 string `json:"sha256"`
}

type Manifest struct {
	Schema    int      `json:"schema"`
	Version   string   `json:"version"`
	Published string   `json:"published"`
	Notes     string   `json:"notes,omitempty"`
	App       Artifact `json:"app"`
	Catalog   Artifact `json:"catalog"`
}

// VerifySignature checks that data was signed with the release key.
func VerifySignature(data, signature []byte, publicKey string) error {
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || len(key) != ed25519.PublicKeySize {
		return errors.New("invalid release key")
	}
	sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(signature)))
	if err != nil || !ed25519.Verify(key, data, sig) {
		return errors.New("the release signature is not valid")
	}
	return nil
}

// Sign signs data with the private key in keyPath, as Keygen wrote it.
func Sign(keyPath string, data []byte) (string, error) {
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return "", err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return "", errors.New("invalid signing key")
	}
	return base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(key), data)) + "\n", nil
}

func Verify(manifest, signature []byte, publicKey string) (*Manifest, error) {
	if err := VerifySignature(manifest, signature, publicKey); err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(manifest, &m); err != nil {
		return nil, err
	}
	if m.Schema != 1 || m.Version == "" {
		return nil, errors.New("unsupported release format")
	}
	return &m, nil
}

// Check downloads and verifies the latest manifest.
func Check(ctx context.Context) (*Manifest, error) {
	if PublicKey == "" {
		return nil, ErrNotConfigured
	}
	b, err := download.GetSmall(ctx, BaseURL+"/"+ManifestName)
	if err != nil {
		return nil, err
	}
	sig, err := download.GetSmall(ctx, BaseURL+"/"+ManifestName+".sig")
	if err != nil {
		return nil, err
	}
	return Verify(b, sig, PublicKey)
}

func fetch(ctx context.Context, lib *library.Library, a Artifact, job *jobs.Job) (string, error) {
	if a.File == "" || filepath.Base(a.File) != a.File {
		return "", fmt.Errorf("bad file name %q", a.File)
	}
	dest := filepath.Join(lib.DownloadsDir(), a.File)
	_, err := download.Fetch(ctx, download.Request{URLs: []string{BaseURL + "/" + a.File}, Dest: dest, Size: a.Size, SHA256: a.SHA256,
		Progress: func(p download.Progress) {
			if job != nil {
				job.Update(p.Done, p.Total, p.Phase)
			}
		}})
	return dest, err
}

// InstallCatalog adopts the release's curated source list.
func InstallCatalog(ctx context.Context, lib *library.Library, m *Manifest) error {
	path, err := fetch(ctx, lib, m.Catalog, nil)
	if err != nil {
		return err
	}
	defer os.Remove(path)
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if _, err := catalog.Parse(b); err != nil {
		return err
	}
	return library.WriteFileAtomic(lib.Path("catalog.json"), b)
}

// InstallApp replaces Ark.app beside the library. The running copy keeps
// working until Ark restarts; the previous app is removed on the next launch.
func InstallApp(ctx context.Context, lib *library.Library, m *Manifest, job *jobs.Job) error {
	if !OwnsApp(lib) {
		return errors.New("this Ark isn't running from the app beside its library")
	}
	zip, err := fetch(ctx, lib, m.App, job)
	if err != nil {
		return err
	}
	defer os.Remove(zip)
	job.SetMessage("Checking the new version…")
	unpack := filepath.Join(lib.Root, ".Ark.app.unpack")
	os.RemoveAll(unpack)
	defer os.RemoveAll(unpack)
	if out, err := exec.CommandContext(ctx, "/usr/bin/ditto", "-x", "-k", zip, unpack).CombinedOutput(); err != nil {
		return fmt.Errorf("unpacking failed: %s", strings.TrimSpace(string(out)))
	}
	app := filepath.Join(unpack, clone.AppName)
	if out, err := exec.CommandContext(ctx, "/usr/bin/codesign", "--verify", "--deep", "--strict", app).CombinedOutput(); err != nil {
		return fmt.Errorf("the new app failed its signature check: %s", strings.TrimSpace(string(out)))
	}
	return clone.SwapApp(lib.Root, app)
}

// OwnsApp reports whether the running app sits beside this library.
func OwnsApp(lib *library.Library) bool {
	app := library.AppBundle()
	if app == "" {
		return false
	}
	a, err1 := filepath.EvalSymlinks(app)
	b, err2 := filepath.EvalSymlinks(filepath.Join(lib.Root, clone.AppName))
	return err1 == nil && err2 == nil && a == b
}

// Keygen creates a signing key pair; the private key is written with owner-only access.
func Keygen(path string) (publicKey string, err error) {
	if _, err := os.Stat(path); err == nil {
		return "", fmt.Errorf("%s already exists", path)
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return "", err
	}
	if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(priv)+"\n"), 0o600); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(pub), nil
}

func describe(path string) (Artifact, error) {
	f, err := os.Open(path)
	if err != nil {
		return Artifact{}, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	return Artifact{File: filepath.Base(path), Size: n, SHA256: hex.EncodeToString(h.Sum(nil))}, err
}

// BuildRelease writes every file to upload for a release into outDir.
func BuildRelease(appPath, keyPath, outDir, version, notes string) error {
	raw, err := os.ReadFile(keyPath)
	if err != nil {
		return err
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != ed25519.PrivateKeySize {
		return errors.New("invalid signing key")
	}
	if PublicKey != "" {
		// Check the seed as well as the public half of the stored key before
		// packaging. A release must be usable by the app that produced it.
		derived := ed25519.NewKeyFromSeed(key[:ed25519.SeedSize])
		if !derived.Equal(ed25519.PrivateKey(key)) || base64.StdEncoding.EncodeToString(derived[ed25519.SeedSize:]) != PublicKey {
			return errors.New("signing key does not match Ark's embedded public key")
		}
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	zip := filepath.Join(outDir, "Ark-"+version+".zip")
	os.Remove(zip)
	if out, err := exec.Command("/usr/bin/ditto", "-c", "-k", "--sequesterRsrc", "--keepParent", appPath, zip).CombinedOutput(); err != nil {
		return fmt.Errorf("zip failed: %s", out)
	}
	cat := filepath.Join(outDir, "catalog-"+version+".json")
	if err := os.WriteFile(cat, catalog.Embedded(), 0o644); err != nil {
		return err
	}
	m := Manifest{Schema: 1, Version: version, Published: time.Now().UTC().Format(time.RFC3339), Notes: notes}
	if m.App, err = describe(zip); err != nil {
		return err
	}
	if m.Catalog, err = describe(cat); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(outDir, ManifestName), b, 0o644); err != nil {
		return err
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(key), b))
	if PublicKey != "" {
		if _, err := Verify(b, []byte(sig), PublicKey); err != nil {
			return err
		}
	}
	return os.WriteFile(filepath.Join(outDir, ManifestName+".sig"), []byte(sig+"\n"), 0o644)
}
