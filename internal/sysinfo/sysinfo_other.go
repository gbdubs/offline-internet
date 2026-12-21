//go:build !darwin

package sysinfo

import (
	"fmt"
	"os"
	"strings"

	"golang.org/x/sys/unix"
)

func MemoryBytes() int64 {
	var si unix.Sysinfo_t
	if err := unix.Sysinfo(&si); err != nil {
		return 0
	}
	return int64(si.Totalram) * int64(si.Unit)
}

func MacOSVersion() string { return "" }

// PhysicalDrive and ReadDriveCounters need macOS; callers fall back to Ark's own counts.
func PhysicalDrive(path string) string { return "" }

func ReadDriveCounters(drive string) (DriveCounters, bool) { return DriveCounters{}, false }

// VolumeDetails can't tell internal from external drives on this platform.
func VolumeDetails(path string) (string, bool, bool, Media) { return "", false, false, Media{} }

func DiskAt(path string) (Disk, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Disk{}, err
	}
	d := Disk{Path: path, Total: int64(st.Blocks) * int64(st.Bsize), Free: int64(st.Bavail) * int64(st.Bsize)}
	switch st.Type {
	case 0x4d44:
		d.FSType = "msdos"
	case 0x2011BAB0:
		d.FSType = "exfat"
	}
	finishDisk(&d)
	return d, nil
}

// AvailableMemory includes the cache Linux estimates it can reclaim.
func AvailableMemory() (int64, bool) {
	b, err := os.ReadFile("/proc/meminfo")
	if err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			var kb int64
			if n, err := fmt.Sscanf(line, "MemAvailable: %d kB", &kb); n == 1 && err == nil && kb >= 0 {
				return kb << 10, true
			}
		}
	}
	return 0, false
}
