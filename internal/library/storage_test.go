package library

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

func TestBundleEligibility(t *testing.T) {
	d := sysinfo.Disk{FSType: "FAT32", Total: 8 << 30, Free: 6 << 30, MaxFileSize: 1<<32 - 1}
	if CanBundle(d) != (runtime.GOOS == "darwin") {
		t.Fatal("wrong FAT32 capability")
	}
	root := t.TempDir()
	if err := WriteFileAtomic(filepath.Join(root, DataDirName, "settings.json"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if CanBundle(d) {
		if n, err := BundleReserve(root, d); err != nil || n != ImageOverhead(d)+2 {
			t.Fatalf("migration reserve: %d %v", n, err)
		}
	}
	d.ReadOnly = true
	if CanBundle(d) {
		t.Fatal("cannot create an image on a read-only drive")
	}
	d.ReadOnly = false
	d.Total = 2 << 30
	if CanBundle(d) {
		t.Fatal("small drives should keep the plain layout")
	}
	d.Total = 8 << 30
	d.FSType = "exFAT"
	if CanBundle(d) {
		t.Fatal("exFAT should keep the plain layout")
	}
}

func TestStorageInspectionAndErrors(t *testing.T) {
	root := t.TempDir()
	l, err := OpenExisting(root)
	if err != nil || l.UsesImage() || l.Dir != filepath.Join(root, DataDirName) {
		t.Fatalf("plain library: %+v %v", l, err)
	}
	if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
		t.Fatalf("inspection changed the drive: %v %v", entries, err)
	}
	if err := os.WriteFile(filepath.Join(root, bundleName), []byte("damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := Open(root); err == nil {
		t.Fatal("opening a damaged image should not silently start a new library")
	}
}

func TestVolumeLost(t *testing.T) {
	root := t.TempDir()
	mount := t.TempDir()
	fi, err := os.Stat(mount)
	if err != nil {
		t.Fatal(err)
	}
	l := &Library{Root: root, Dir: filepath.Join(mount, DataDirName), volume: fi, unmount: func() error { return nil }}
	if _, err := l.Disk(); err != nil {
		t.Fatal(err)
	}
	l.Dir = filepath.Join(t.TempDir(), DataDirName)
	if _, err := l.Disk(); err == nil {
		t.Fatal("detached image must not report free space on the host")
	}
}
