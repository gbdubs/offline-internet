package library

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"

	"github.com/gbdubs/offline-internet/internal/sysinfo"
)

// On FAT32 the Mac mounts this sparse bundle locally. Only the mount point
// lives on the Mac. Every band of the image lives beside Ark.app on the USB.
const bundleName = "Ark Library.sparsebundle"
const compactMarker = ".ark-compact"

// ImageOverhead allows for the journal and filesystem metadata during setup.
func ImageOverhead(d sysinfo.Disk) int64 { return max(512<<20, d.Total/1024) }

// Sparse bands can remain allocated after deleting files. macOS can
// reclaim them while the image is offline, before the next writable open.
func (l *Library) ReclaimSpace() {
	if l.UsesImage() {
		if f, err := os.OpenFile(filepath.Join(l.Root, compactMarker), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600); err == nil {
			f.Close()
		}
	}
}

func HasBundle(root string) bool {
	_, err := os.Lstat(filepath.Join(root, bundleName))
	return err == nil
}

// CanBundle is also used by copy previews. A smaller volume can't fit a
// single large file even in an image, so leave its space for ordinary files.
func CanBundle(d sysinfo.Disk) bool {
	return runtime.GOOS == "darwin" && d.FSType == "FAT32" && d.Total > 4<<30 && !d.ReadOnly
}

// BundleReserve estimates the cost of formatting a new image and retaining
// the original folder as a backup. Check actual free space again once mounted.
func BundleReserve(root string, d sysinfo.Disk) (int64, error) {
	if !CanBundle(d) || HasBundle(root) {
		return 0, nil
	}
	n := ImageOverhead(d)
	dir := filepath.Join(root, DataDirName)
	if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return n, nil
	}
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if !info.IsDir() {
			n += info.Size()
		}
		return nil
	})
	return n, err
}

func (l *Library) UsesImage() bool { return l.unmount != nil }

// Disk preserves the physical drive's identity and caps each budget at both
// filesystems' available space. Only library data gets the inner file limit.
func (l *Library) Disk() (sysinfo.Disk, error) {
	d, err := sysinfo.DiskAt(l.Root)
	if !l.UsesImage() || err != nil {
		return d, err
	}
	mount := filepath.Dir(l.Dir)
	info, err := os.Stat(mount)
	if err != nil || !os.SameFile(info, l.volume) {
		return sysinfo.Disk{}, errors.New("reconnect the drive and reopen Ark to mount its library")
	}
	inner, err := sysinfo.DiskAt(mount)
	if err != nil {
		return sysinfo.Disk{}, err
	}
	d.Free = min(d.Free, inner.Free)
	d.ReadOnly = d.ReadOnly || inner.ReadOnly
	d.MaxFileSize = inner.MaxFileSize
	return d, nil
}

// Close flushes an attached library before the caller signals copy completion.
func (l *Library) Close() error {
	if l.unmount != nil {
		return l.unmount()
	}
	return nil
}

// OpenExisting is for inspections, including peer discovery and copy plans.
// It must never create an image or convert a library on somebody else's drive.
func OpenExisting(root string) (*Library, error) { return open(root, false) }

func (l *Library) openStorage(create bool) error {
	path := filepath.Join(l.Root, bundleName)
	fi, err := os.Lstat(path)
	if err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s isn't a library image", path)
		}
		d, err := sysinfo.DiskAt(l.Root)
		if err != nil {
			return err
		}
		return l.mountBundle(path, !create || d.ReadOnly)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if !create {
		return nil
	}
	// A CLI root can contain more than one directory yet to be created.
	dir := l.Root
	d, err := sysinfo.DiskAt(dir)
	for errors.Is(err, os.ErrNotExist) && filepath.Dir(dir) != dir {
		dir = filepath.Dir(dir)
		d, err = sysinfo.DiskAt(dir)
	}
	if err != nil {
		return err
	}
	if !CanBundle(d) {
		return nil
	}
	need, err := BundleReserve(l.Root, d)
	if err != nil {
		return err
	}
	if d.Free < need {
		l.notice = fmt.Sprintf("To enable large files on FAT32, free another %d MiB and reopen Ark. Ark keeps a backup of the existing ark folder.", (need-d.Free+(1<<20)-1)>>20)
		return nil
	}
	if l.RunningElsewhere() {
		return errors.New("close the other Ark before setting up large files")
	}
	if err := os.MkdirAll(l.Root, 0755); err != nil {
		return err
	}
	if err := l.createBundle(path, d.Total); err != nil {
		return fmt.Errorf("setting up large files on FAT32: %w", err)
	}
	return l.mountBundle(path, false)
}
