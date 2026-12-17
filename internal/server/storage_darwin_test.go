package server

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/gbdubs/offline-internet/internal/library"
	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

func TestLibraryImageMedia(t *testing.T) {
	if os.Getenv("ARK_TEST_FAT32") == "" {
		t.Skip("set ARK_TEST_FAT32 to exercise disk images")
	}
	root := t.TempDir()
	_, _, _, drive := sysinfo.VolumeDetails(root)
	// Use a distinct allocation unit to catch estimates based on the host drive.
	path := filepath.Join(root, "Ark Library.sparsebundle")
	if out, err := exec.Command("/usr/bin/hdiutil", "create", "-size", "128m", "-layout", "NONE",
		"-type", "SPARSEBUNDLE", "-fs", "HFS+J", "-fsargs", "-b 16384", path).CombinedOutput(); err != nil {
		t.Fatalf("creating image: %s (%v)", out, err)
	}
	lib, err := library.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := lib.Close(); err != nil {
			t.Error(err)
		}
	}()
	s := &Server{Lib: lib}
	got := s.driveMedia()
	if got.MediaType != drive.MediaType || got.AllocationBlockSize != 16384 {
		t.Fatalf("expected drive type %q and 16 KiB image blocks, got %+v", drive.MediaType, got)
	}
}
