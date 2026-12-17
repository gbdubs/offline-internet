package clone

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gbdubs/offline-internet/catalog"
	"github.com/gbdubs/offline-internet/internal/install"
	"github.com/gbdubs/offline-internet/internal/jobs"
	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

// ARK_TEST_FAT32=1 go test ./internal/clone -run TestFAT32Drive -v
// Requires macOS disk images and about 10 GiB of free space. No USB needed.
func TestFAT32Drive(t *testing.T) {
	if os.Getenv("ARK_TEST_FAT32") == "" {
		t.Skip("set ARK_TEST_FAT32 to exercise disk images")
	}
	tmp := t.TempDir()
	run := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("/usr/bin/hdiutil", args...).CombinedOutput(); err != nil {
			t.Fatalf("hdiutil %v: %s (%v)", args, out, err)
		}
	}
	image, usb := filepath.Join(tmp, "usb.sparseimage"), filepath.Join(tmp, "usb")
	run("create", "-size", "8g", "-type", "SPARSE", "-fs", "MS-DOS FAT32", "-layout", "MBRSPUD", "-volname", "ARKTEST", image)
	run("attach", "-nobrowse", "-mountpoint", usb, image)
	defer run("detach", usb)
	d, err := sysinfo.DiskAt(usb)
	if err != nil || d.MaxFileSize != 1<<32-1 {
		t.Fatalf("test volume: %+v %v", d, err)
	}

	src, err := library.Open(filepath.Join(tmp, "src"))
	if err != nil {
		t.Fatal(err)
	}
	const rel = "content/models/test/large.gguf"
	const size = 1<<32 + 37
	if err := os.MkdirAll(filepath.Dir(src.Path(rel)), 0755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(src.Path(rel))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err = f.WriteAt([]byte("boundary"), 1<<32-3); err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(size); err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		t.Fatal(err)
	}
	if err = src.Put(&library.Installed{ID: "large", Item: &catalog.Item{ID: "large", Kind: catalog.KindModel}, Files: []library.File{{Path: rel, Size: size, SHA256: fmt.Sprintf("%x", h.Sum(nil))}}}); err != nil {
		t.Fatal(err)
	}

	root := TargetRoot(usb)
	if err := library.WriteFileAtomic(filepath.Join(root, "ark", "settings.json"), []byte(`{"offline":true}`)); err != nil {
		t.Fatal(err)
	}
	ids := []string{"large"}
	p, err := MakePlan(src, usb, ids)
	if err != nil || len(p.Blockers) > 0 || p.Bytes != size || library.HasBundle(root) {
		t.Fatalf("plan: %+v %v", p, err)
	}
	// Interrupt a copy, then make sure a fresh mount can use its checkpoint.
	partial, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer partial.Close()
	if notice := partial.Notice(); notice != "" {
		t.Fatalf("unexpected notice after successful FAT32 migration: %q", notice)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	op := itemOps(src, partial.Dir, src.Get("large"))[0]
	if err := copyVerified(ctx, op, func(int64) { cancel() }); !errors.Is(err, context.Canceled) {
		t.Fatalf("interrupt: %v", err)
	}
	offset := partSize(op.dst)
	if err := partial.Close(); err != nil {
		t.Fatal(err)
	}
	p, err = MakePlan(src, usb, ids)
	if err != nil || offset == 0 || p.Bytes != size-offset {
		t.Fatalf("resuming at %d: %+v %v", offset, p, err)
	}

	if err := Run(context.Background(), src, usb, ids, "Test", true, &jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	p, err = MakePlan(src, usb, ids)
	if err != nil || len(p.Blockers) > 0 || p.Bytes != 0 {
		t.Fatalf("re-plan: %+v %v", p, err)
	}
	dst, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer dst.Close()
	space, err := dst.Disk()
	if err != nil || space.MaxFileSize != 0 || space.Free >= size || !dst.Settings().Offline || dst.Get("large") == nil {
		t.Fatalf("reopen: %+v %v", space, err)
	}
	if _, err := os.Stat(filepath.Join(root, "ark", "settings.json")); err != nil {
		t.Fatal(err)
	}
	b, err := os.Open(dst.Path(rel))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	buf := make([]byte, 8)
	if _, err := b.ReadAt(buf, 1<<32-3); err != nil || string(buf) != "boundary" {
		t.Fatalf("read across 4 GiB: %q %v", buf, err)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if err := dst.Remove("large"); err != nil {
		t.Fatal(err)
	}
	if err := dst.Close(); err != nil {
		t.Fatal(err)
	}

	// Reclaim deleted bands, download the same bytes via the real range
	// downloader and land the result as one ordinary file on the Mac.
	reopened, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	space, err = reopened.Disk()
	if err != nil || space.Free < size {
		t.Fatalf("after deletion: %+v %v", space, err)
	}
	server := httptest.NewServer(http.FileServer(http.Dir(filepath.Dir(src.Path(rel)))))
	defer server.Close()
	it := &catalog.Item{ID: "test", Kind: catalog.KindModel, Sources: []catalog.Source{{Name: "large.gguf", URL: server.URL + "/large.gguf", Size: size, SHA256: fmt.Sprintf("%x", h.Sum(nil))}}}
	if err := (&install.Installer{Lib: reopened}).Install(context.Background(), it, &jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	landed, err := library.Open(filepath.Join(tmp, "landed"))
	if err != nil {
		t.Fatal(err)
	}
	if err := LandOne(context.Background(), reopened, landed, it.ID, &jobs.Job{}); err != nil {
		t.Fatal(err)
	}
	if len(landed.QuickCheck().Problems) > 0 || landed.Get(it.ID).Files[0].Path != rel {
		t.Fatal("landed file missing or wrong size")
	}
	if err := reopened.Close(); err != nil {
		t.Fatal(err)
	}
}
