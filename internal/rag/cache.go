package rag

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Cache shares one ZIM's index across libraries. It never holds standalone
// documents, extracted text or the model. Parts are immutable and addressed
// by digest. Publishing the manifest last also makes partial builds reusable.
type Cache struct {
	dir, book string
	meta      Meta
	// A Build appends parts. Only copy the new ones at each checkpoint.
	sums     []string
	passages int
}

type snapshot struct {
	Manifest
	Sums []string `json:"sha256"`
}

func validDigest(s string) bool {
	b, err := hex.DecodeString(s)
	return err == nil && len(b) == sha256.Size
}

func NewCache(root string, m Meta, archiveSHA, modelSHA string, wording Wording, pdf bool) *Cache {
	if root == "" || !validDigest(archiveSHA) || !validDigest(modelSHA) ||
		!strings.HasSuffix(m.Archive, ".zim") || filepath.Base(m.Archive) != m.Archive || m.ArchiveSize <= 0 {
		return nil
	}
	key, _ := json.Marshal([]any{m, strings.ToLower(archiveSHA), strings.ToLower(modelSHA), wording, pdf})
	return &Cache{dir: filepath.Join(root, fmt.Sprintf("%x", sha256.Sum256(key))), book: strings.TrimSuffix(m.Archive, ".zim"), meta: m}
}

func (c *Cache) read() snapshot {
	var s snapshot
	b, err := os.ReadFile(filepath.Join(c.dir, "index"))
	if err != nil || len(b) <= sha256.Size {
		return snapshot{}
	}
	body := b[sha256.Size:]
	sum := sha256.Sum256(body)
	if !bytes.Equal(sum[:], b[:sha256.Size]) || json.Unmarshal(body, &s) != nil ||
		!same(s.Meta, c.meta) || len(s.Sums) != s.Parts || s.Docs < 0 || s.Passages < 0 {
		return snapshot{}
	}
	return s
}

func cacheWrite(path string, b []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".cache-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(b)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Restore only appends to matching local parts. A missing drive, damaged
// entry or divergent local build leaves the local manifest untouched.
func (c *Cache) Restore(ctx context.Context, dir string) bool {
	return c.restore(ctx, dir, c.read())
}

func (c *Cache) restore(ctx context.Context, dir string, s snapshot) bool {
	if s.Meta.Schema == 0 {
		return false
	}
	old := ReadManifest(dir, c.book)
	if old.Complete || (old.Parts > 0 && !same(old.Meta, c.meta)) ||
		s.Docs < old.Docs || (!s.Complete && s.Docs == old.Docs) || s.Parts < old.Parts {
		return false
	}
	if os.MkdirAll(dir, 0755) != nil {
		return false
	}
	for i, sum := range s.Sums {
		if ctx.Err() != nil || !validDigest(sum) {
			return false
		}
		dest := partPath(dir, c.book, i)
		src := filepath.Join(c.dir, sum+".rag")
		if i < old.Parts {
			src = dest
		}
		b, err := os.ReadFile(src)
		if err != nil || fmt.Sprintf("%x", sha256.Sum256(b)) != sum {
			return false
		}
		if i >= old.Parts && cacheWrite(dest, b) != nil {
			return false
		}
	}
	if ctx.Err() != nil || writeManifest(dir, c.book, s.Manifest) != nil {
		return false
	}
	c.sums, c.passages = s.Sums, s.Passages
	return true
}

// Save checks each new part before sharing it, including when seeding the
// cache from an older installation. Use one Cache per local build.
func (c *Cache) Save(dir string) error {
	m := ReadManifest(dir, c.book)
	if !same(m.Meta, c.meta) || m.Parts < len(c.sums) || m.Docs < 0 || m.Passages < 0 {
		return errors.New("incompatible passage index")
	}
	if !m.Complete && m.Parts == 0 {
		return nil
	}
	// The drive can be unplugged during a long build. Never recreate its
	// mount point, only the cache directory and this entry.
	if err := os.Mkdir(filepath.Dir(c.dir), 0700); err != nil && !os.IsExist(err) {
		return err
	}
	if err := os.Mkdir(c.dir, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	for i := len(c.sums); i < m.Parts; i++ {
		path := partPath(dir, c.book, i)
		x, err := OpenIndex(path)
		if err != nil {
			return err
		}
		x.Close()
		if !same(x.Meta, c.meta) {
			return errors.New("incompatible passage index part")
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		sum := fmt.Sprintf("%x", sha256.Sum256(b))
		if err := cacheWrite(filepath.Join(c.dir, sum+".rag"), b); err != nil {
			return err
		}
		c.sums = append(c.sums, sum)
		c.passages += x.Meta.Passages
	}
	if m.Passages != c.passages {
		return errors.New("passage count does not match index parts")
	}
	// A second library may have got further while this one was building.
	lock, err := os.OpenFile(filepath.Join(c.dir, "lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	if old := c.read(); !m.Complete && (old.Complete || old.Docs > m.Docs) {
		return nil
	}
	body, err := json.Marshal(snapshot{m, c.sums})
	if err != nil {
		return err
	}
	sum := sha256.Sum256(body)
	return cacheWrite(filepath.Join(c.dir, "index"), append(sum[:], body...))
}
