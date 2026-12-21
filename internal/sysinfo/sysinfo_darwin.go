package sysinfo

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"time"

	"golang.org/x/sys/unix"
)

func MemoryBytes() int64 {
	n, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return int64(n)
}

var internalKeyRE = regexp.MustCompile(`<key>Internal</key>\s*<(true|false)/>`)

// parseInternal reads the Internal flag from `diskutil info -plist` output.
func parseInternal(plist []byte) (internal, ok bool) {
	m := internalKeyRE.FindSubmatch(plist)
	if m == nil {
		return false, false
	}
	return string(m[1]) == "true", true
}

var (
	ssdRE        = regexp.MustCompile(`<key>SolidState</key>\s*<true/>`)
	usbRE        = regexp.MustCompile(`<key>BusProtocol</key>\s*<string>USB</string>`)
	allocationRE = regexp.MustCompile(`<key>VolumeAllocationBlockSize</key>\s*<integer>(\d+)</integer>`)
)

func parseMedia(plist []byte) Media {
	var m Media
	usb, ssd := usbRE.Match(plist), ssdRE.Match(plist)
	switch {
	case usb && ssd:
		m.MediaType = "USB SSD"
	case usb:
		m.MediaType = "USB drive"
	case ssd:
		m.MediaType = "SSD"
	}
	if match := allocationRE.FindSubmatch(plist); match != nil {
		if size, err := strconv.ParseInt(string(match[1]), 10, 64); err == nil {
			m.AllocationBlockSize = size
		}
	}
	return m
}

// VolumeDetails describes the volume holding path. ok is false if macOS can't say
// whether the volume is internal.
func VolumeDetails(path string) (mount string, internal, ok bool, media Media) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return "", false, false, Media{}
	}
	mount = unix.ByteSliceToString(st.Mntonname[:])
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", mount).Output()
	if err != nil {
		return mount, false, false, Media{}
	}
	internal, ok = parseInternal(out)
	return mount, internal, ok, parseMedia(out)
}

var (
	parentDiskRE = regexp.MustCompile(`<key>ParentWholeDisk</key>\s*<string>(disk\d+)`)
	physStoreRE  = regexp.MustCompile(`<key>APFSPhysicalStore</key>\s*<string>(disk\d+)`)
	driveNameRE  = regexp.MustCompile(`"BSD Name" = "(disk\d+)"`)
	statsRE      = regexp.MustCompile(`"Statistics" = \{[^}]*"Bytes \(Write\)"[^}]*\}`)
	bytesWriteRE = regexp.MustCompile(`"Bytes \(Write\)"=(\d+)`)
	timeWriteRE  = regexp.MustCompile(`"Total Time \(Write\)"=(\d+)`)
)

// PhysicalDrive names the device holding path, e.g. "disk7". APFS volumes are
// traced to the physical disk underneath their container.
func PhysicalDrive(path string) string {
	mount, _, _ := VolumeAt(path)
	if mount == "" {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "-plist", mount).Output()
	if err != nil {
		return ""
	}
	if m := physStoreRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	if m := parentDiskRE.FindSubmatch(out); m != nil {
		return string(m[1])
	}
	return ""
}

// parseDriveCounters reads `ioreg -r -c IOBlockStorageDriver -l -w0` output.
func parseDriveCounters(out []byte, drive string) (DriveCounters, bool) {
	for _, section := range bytes.Split(out, []byte("+-o IOBlockStorageDriver")) {
		name := driveNameRE.FindSubmatch(section)
		stats := statsRE.Find(section)
		if name == nil || stats == nil || string(name[1]) != drive {
			continue
		}
		var c DriveCounters
		if m := bytesWriteRE.FindSubmatch(stats); m != nil {
			c.BytesWritten, _ = strconv.ParseInt(string(m[1]), 10, 64)
		}
		if m := timeWriteRE.FindSubmatch(stats); m != nil {
			c.WriteNanos, _ = strconv.ParseInt(string(m[1]), 10, 64)
		}
		return c, true
	}
	return DriveCounters{}, false
}

// ReadDriveCounters returns what the drive itself reports having written, which
// unlike a program's own count excludes data still buffered in memory.
func ReadDriveCounters(drive string) (DriveCounters, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOBlockStorageDriver", "-l", "-w0").Output()
	if err != nil {
		return DriveCounters{}, false
	}
	return parseDriveCounters(out, drive)
}

// MacOSVersion returns the product version, e.g. "13.6.1".
func MacOSVersion() string {
	v, err := unix.Sysctl("kern.osproductversion")
	if err != nil {
		return ""
	}
	return v
}

func DiskAt(path string) (Disk, error) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return Disk{}, err
	}
	d := Disk{
		Path:     path,
		Total:    int64(st.Blocks) * int64(st.Bsize),
		Free:     int64(st.Bavail) * int64(st.Bsize),
		FSType:   unix.ByteSliceToString(st.Fstypename[:]),
		ReadOnly: st.Flags&unix.MNT_RDONLY != 0,
	}
	finishDisk(&d)
	return d, nil
}

// AvailableMemory estimates what macOS can supply without swapping. Count
// reclaimable file cache as well as free pages. Inactive pages overlap the
// file cache and can also contain app memory, so don't add them again.
func AvailableMemory() (int64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return 0, false
	}
	return parseVMStat(out)
}

func parseVMStat(out []byte) (int64, bool) {
	var size, free, files int64
	free, files = -1, -1
	for _, line := range bytes.Split(out, []byte("\n")) {
		key, value, _ := bytes.Cut(line, []byte(":"))
		switch string(key) {
		case "Mach Virtual Memory Statistics":
			fmt.Sscanf(string(value), " (page size of %d bytes)", &size)
		case "Pages free", "File-backed pages":
			n, err := strconv.ParseInt(string(bytes.TrimSuffix(bytes.TrimSpace(value), []byte("."))), 10, 64)
			if err != nil {
				return 0, false
			}
			if string(key) == "Pages free" {
				free = n
			} else {
				files = n
			}
		}
	}
	if size <= 0 || free < 0 || files < 0 {
		return 0, false
	}
	return (free + files) * size, true
}
