package download

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ConfigureCache is called once at startup. Never create a mount point when
// the external drive is absent. An explicitly empty override disables reuse.
func ConfigureCache() {
	var ok bool
	cacheRoot, ok = os.LookupEnv("ARK_DOWNLOAD_CACHE")
	if !ok {
		base := os.Getenv("ARK_BUILD_CACHE")
		if base == "" {
			base = "/Volumes/euclid/ark-build-cache"
		}
		cacheRoot = filepath.Join(base, "downloads")
	}
}

var cacheRoot string

// Pinned objects are ordinary files shared across mirrors. For changing
// sources, key by URL and version. Append the local
// digest to the data so a concurrent reader always gets the matching pair.
func cachePath(url, version, sum string) string {
	if cacheRoot == "" {
		return ""
	}
	kind := "sha256"
	if sum == "" {
		kind = "url"
		sum = fmt.Sprintf("%x", sha256.Sum256([]byte(url+"\x00"+version)))
	} else if b, err := hex.DecodeString(sum); err != nil || len(b) != sha256.Size {
		return ""
	}
	sum = strings.ToLower(sum)
	return filepath.Join(cacheRoot, kind, sum[:2], sum)
}

// ErrCacheMiss lets a cache-only caller defer a transfer to a network worker.
var ErrCacheMiss = errors.New("download cache unavailable or invalid")

// Cached checks whether a direct source looks reusable without reading the
// whole file. Fetch still verifies its contents before publishing a copy.
func Cached(url, sum string, size int64) bool {
	f, n, _ := openCache(cachePath(url, "", sum), sum, "")
	if f == nil {
		return false
	}
	f.Close()
	return sum == "" || size == 0 || n == size
}

// CachedFile locates a pinned source for in-place reading. The caller
// must verify the digest before consuming it.
func CachedFile(sum string) string {
	if sum != "" {
		path := cachePath("", "", sum)
		if fi, err := os.Stat(path); err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
			return path
		}
	}
	return ""
}

// copyCache streams a download to or from the cache, verifying on the fly.
// Neither a failed write nor an interrupted read publishes a partial file.
func copyCache(ctx context.Context, src io.Reader, dest, sum string, size int64, save bool, progress func(Progress)) bool {
	dir := filepath.Dir(dest)
	if save {
		if fi, err := os.Stat(filepath.Dir(cacheRoot)); err != nil || !fi.IsDir() {
			return false
		}
		if os.MkdirAll(dir, 0755) != nil {
			return false
		}
	}
	f, err := os.CreateTemp(dir, ".copy-*")
	if err != nil {
		return false
	}
	defer os.Remove(f.Name())
	defer func() {
		if f != nil {
			f.Close()
		}
	}()
	// A restored library may travel to a Mac with another owner.
	if !save && f.Chmod(0644) != nil {
		return false
	}
	h := sha256.New()
	out := io.MultiWriter(f, h)
	buf := make([]byte, min(size, 1<<20))
	var done int64
	var last time.Time
	for done < size {
		if ctx.Err() != nil {
			return false
		}
		b := buf[:min(int64(len(buf)), size-done)]
		if _, err := io.ReadFull(src, b); err != nil {
			return false
		}
		if _, err := out.Write(b); err != nil {
			return false
		}
		done += int64(len(b))
		if !save {
			CountWritten(int64(len(b)))
		}
		if progress != nil && (done == size || time.Since(last) > 500*time.Millisecond) {
			progress(Progress{Done: done, Total: size, Phase: "copying"})
			last = time.Now()
		}
	}
	if sum == "" && save {
		if _, err := f.Write(h.Sum(nil)); err != nil {
			return false
		}
	} else if !strings.EqualFold(hex.EncodeToString(h.Sum(nil)), sum) {
		return false
	}
	name := f.Name()
	err = f.Close()
	f = nil
	return err == nil && ctx.Err() == nil && os.Rename(name, dest) == nil
}

func openCache(path, sum, version string) (*os.File, int64, string) {
	if path == "" {
		return nil, 0, ""
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, ""
	}
	fi, err := f.Stat()
	if err == nil && fi.Mode().IsRegular() && fi.Size() > 0 {
		if sum != "" {
			return f, fi.Size(), sum
		}
		if n := fi.Size() - sha256.Size; n > 0 && (version != "" || time.Since(fi.ModTime()) < 7*24*time.Hour) {
			var digest [sha256.Size]byte
			if _, err := f.ReadAt(digest[:], n); err == nil {
				return f, n, hex.EncodeToString(digest[:])
			}
		}
	}
	f.Close()
	return nil, 0, ""
}

func restore(ctx context.Context, path string, req Request) bool {
	f, n, sum := openCache(path, req.SHA256, req.Version)
	if f == nil {
		return false
	}
	defer f.Close()
	return (req.Size == 0 || req.Size == n) && copyCache(ctx, f, req.Dest, sum, n, false, req.Progress)
}

func remember(ctx context.Context, path string, req Request) {
	if path == "" {
		return
	}
	f, err := os.Open(req.Dest)
	if err != nil {
		return
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > 0 {
		copyCache(ctx, f, path, req.SHA256, fi.Size(), true, req.Progress)
	}
}

// CachedBody is for bounded library inputs such as books and terrain tiles.
// Catalogs, manifests and update checks always use the network.
func CachedBody(ctx context.Context, url string, limit int64, fetch func() ([]byte, error)) ([]byte, error) {
	path := cachePath(url, "", "")
	if path == "" {
		return fetch()
	}
	if f, n, sum := openCache(path, "", ""); f != nil {
		defer f.Close()
		if n <= limit && ctx.Err() == nil {
			b := make([]byte, n)
			if _, err := io.ReadFull(f, b); err == nil && fmt.Sprintf("%x", sha256.Sum256(b)) == sum {
				return b, nil
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	b, err := fetch()
	if err == nil && len(b) > 0 && int64(len(b)) <= limit {
		copyCache(ctx, bytes.NewReader(b), path, "", int64(len(b)), true, nil)
	}
	return b, err
}

// PassageCacheDir shares the download cache's location and opt-out. Only
// create subdirectories when its parent (often an external drive) exists.
func PassageCacheDir() string {
	if cacheRoot == "" {
		return ""
	}
	if fi, err := os.Stat(filepath.Dir(cacheRoot)); err != nil || !fi.IsDir() {
		return ""
	}
	if err := os.Mkdir(cacheRoot, 0755); err != nil && !os.IsExist(err) {
		return ""
	}
	return filepath.Join(cacheRoot, "passages")
}
