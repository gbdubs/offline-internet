package library

import (
	"bytes"
	"context"
	"crypto/md5"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// Problem kinds.
const (
	ProblemMissing    = "missing"
	ProblemSize       = "wrong-size"
	ProblemChecksum   = "damaged"
	ProblemUnreadable = "unreadable"
)

type Problem struct {
	ItemID string `json:"itemId"`
	Title  string `json:"title"`
	Path   string `json:"path"`
	Kind   string `json:"kind"`
}

type HealthReport struct {
	CheckedAt time.Time `json:"checkedAt"`
	Full      bool      `json:"full"`
	Items     int       `json:"items"`
	Bytes     int64     `json:"bytes"`
	Problems  []Problem `json:"problems"`
}

func title(in *Installed) string {
	if in.Item != nil && in.Item.Title != "" {
		return in.Item.Title
	}
	return in.ID
}

// QuickCheck confirms every file exists at the right size. It takes moments
// and runs at startup.
func (l *Library) QuickCheck() HealthReport {
	r := HealthReport{CheckedAt: time.Now(), Problems: []Problem{}}
	for _, in := range checkable(l) {
		r.Items++
		for _, f := range in.Files {
			r.Bytes += f.Size
			if kind := statProblem(l.Path(f.Path), f.Size); kind != "" {
				r.Problems = append(r.Problems, Problem{in.ID, title(in), f.Path, kind})
			}
		}
	}
	return r
}

// checkable leaves out helper programs: they are covered by the app's code
// signature, and signing them changes their size after download.
func checkable(l *Library) []*Installed {
	var out []*Installed
	for _, in := range l.List() {
		if in.Item == nil || !in.Item.Required {
			out = append(out, in)
		}
	}
	return out
}

func statProblem(path string, size int64) string {
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return ProblemMissing
	case err != nil:
		return ProblemUnreadable
	case fi.Size() != size:
		return ProblemSize
	}
	return ""
}

// FullCheck reads every byte and compares it with the recorded checksum. Files
// without one get it recorded now, so later damage is detectable. Items verified
// since `since` are skipped, which lets an interrupted check continue.
func (l *Library) FullCheck(ctx context.Context, since time.Time, progress func(done, total int64, current string)) (HealthReport, error) {
	r := HealthReport{CheckedAt: time.Now(), Full: true, Problems: []Problem{}}
	items := checkable(l)
	var total, done int64
	for _, in := range items {
		total += in.Size
	}
	buf := make([]byte, 4<<20)
	for _, in := range items {
		r.Items++
		r.Bytes += in.Size
		if in.VerifiedAt.After(since) {
			done += in.Size
			continue
		}
		cp := *in
		cp.Files = append([]File(nil), in.Files...)
		clean, changed := true, false
		for i, f := range cp.Files {
			path := l.Path(f.Path)
			kind := statProblem(path, f.Size)
			if kind == "" {
				sum, selfOK, err := hashWith(ctx, path, buf, func(n int64) { progress(done+n, total, title(in)) })
				switch {
				case ctx.Err() != nil:
					return r, ctx.Err()
				case err != nil:
					kind = ProblemUnreadable
				case !selfOK:
					kind = ProblemChecksum
				case f.SHA256 == "":
					cp.Files[i].SHA256, changed = sum, true
				case !strings.EqualFold(sum, f.SHA256):
					kind = ProblemChecksum
				}
			}
			if kind != "" {
				clean = false
				r.Problems = append(r.Problems, Problem{in.ID, title(in), f.Path, kind})
			}
			done += f.Size
			progress(done, total, title(in))
		}
		if clean {
			cp.VerifiedAt = time.Now()
			changed = true
		}
		if changed {
			if err := l.Put(&cp); err != nil {
				return r, err
			}
		}
	}
	return r, nil
}

const zimMagic = 0x044D495A

// hashWith returns a file's SHA-256. ZIM archives also embed an MD5 of their
// contents, so selfOK can expose damage even when no checksum was recorded.
func hashWith(ctx context.Context, path string, buf []byte, progress func(int64)) (sum string, selfOK bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", false, err
	}
	defer f.Close()
	h := sha256.New()
	inner, stored := md5.New(), make([]byte, 0, md5.Size)
	var n, checksumAt int64 = 0, -1
	last := time.Time{}
	for {
		if ctx.Err() != nil {
			return "", false, ctx.Err()
		}
		k, rerr := f.Read(buf)
		chunk := buf[:k]
		h.Write(chunk)
		if n == 0 && k >= 80 && strings.HasSuffix(path, ".zim") && binary.LittleEndian.Uint32(chunk) == zimMagic {
			checksumAt = int64(binary.LittleEndian.Uint64(chunk[72:80]))
		}
		if checksumAt >= 0 {
			body := min(int64(k), max(checksumAt-n, 0))
			inner.Write(chunk[:body])
			if rest := chunk[body:]; len(stored) < md5.Size {
				stored = append(stored, rest[:min(len(rest), md5.Size-len(stored))]...)
			}
		}
		n += int64(k)
		if time.Since(last) > 400*time.Millisecond {
			progress(n)
			last = time.Now()
		}
		if rerr == io.EOF {
			selfOK = checksumAt < 0 || bytes.Equal(inner.Sum(nil), stored)
			return hex.EncodeToString(h.Sum(nil)), selfOK, nil
		}
		if rerr != nil {
			return "", false, rerr
		}
	}
}

func (l *Library) SaveHealth(r HealthReport) error {
	b, err := json.MarshalIndent(r, "", " ")
	if err != nil {
		return err
	}
	return WriteFileAtomic(l.Path("health.json"), b)
}

func (l *Library) LoadHealth() *HealthReport {
	b, err := os.ReadFile(l.Path("health.json"))
	if err != nil {
		return nil
	}
	var r HealthReport
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

// PartialBytes is the disk space held by unfinished downloads. exFAT reserves a
// file's full size as soon as it is created; APFS only counts what's written.
func (l *Library) PartialBytes() int64 {
	var total int64
	for _, dir := range []string{l.Path("content"), l.DownloadsDir()} {
		filepath.Walk(dir, func(p string, fi os.FileInfo, err error) error {
			if err != nil || fi.IsDir() || !strings.HasSuffix(p, ".part") || strings.HasPrefix(fi.Name(), "._") {
				return nil
			}
			if st, ok := fi.Sys().(*syscall.Stat_t); ok {
				total += st.Blocks * 512
			} else {
				total += fi.Size()
			}
			return nil
		})
	}
	return total
}
