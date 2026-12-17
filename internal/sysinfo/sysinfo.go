// Package sysinfo reports memory and disks.
package sysinfo

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type Disk struct {
	Media
	Path     string `json:"path"`
	Name     string `json:"name"`
	Total    int64  `json:"total"`
	Free     int64  `json:"free"`
	FSType   string `json:"fsType"`
	ReadOnly bool   `json:"readOnly"`
	// MaxFileSize is set when the filesystem limits file sizes (FAT32: 4 GiB).
	MaxFileSize int64 `json:"maxFileSize,omitempty"`
}

// Media describes the hardware and the filesystem's allocation unit when known.
type Media struct {
	MediaType           string `json:"mediaType,omitempty"`
	AllocationBlockSize int64  `json:"allocationBlockSize,omitempty"`
}

func VolumeAt(path string) (mount string, internal, ok bool) {
	mount, internal, ok, _ = VolumeDetails(path)
	return
}

const fat32Max = 4<<30 - 1

func finishDisk(d *Disk) {
	switch strings.ToLower(d.FSType) {
	case "msdos", "vfat", "fat32", "fat":
		d.MaxFileSize = fat32Max
		d.FSType = "FAT32"
	case "exfat":
		d.FSType = "exFAT"
	case "apfs":
		d.FSType = "APFS"
	case "hfs":
		d.FSType = "Mac OS Extended"
	case "ntfs":
		d.FSType = "NTFS"
		d.ReadOnly = true // macOS mounts NTFS read-only
	}
}

// Volumes lists mounted external drives plus the home folder.
func Volumes() []Disk {
	var out []Disk
	entries, _ := os.ReadDir("/Volumes")
	for _, e := range entries {
		p := filepath.Join("/Volumes", e.Name())
		if real, err := filepath.EvalSymlinks(p); err == nil && real == "/" {
			continue // the boot volume's alias
		}
		if d, err := DiskAt(p); err == nil {
			d.Name = e.Name()
			out = append(out, d)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	if home, err := os.UserHomeDir(); err == nil {
		if d, err := DiskAt(home); err == nil {
			d.Name = "This Mac (home folder)"
			out = append(out, d)
		}
	}
	return out
}

// DriveCounters are a physical drive's lifetime totals since it was attached.
type DriveCounters struct {
	BytesWritten int64
	WriteNanos   int64 // time spent on writes, summed across queued operations
}
