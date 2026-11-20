// Package sysinfo reports memory, disks and network addresses.
package sysinfo

import (
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Disk struct {
	Path     string `json:"path"`
	Name     string `json:"name"`
	Total    int64  `json:"total"`
	Free     int64  `json:"free"`
	FSType   string `json:"fsType"`
	ReadOnly bool   `json:"readOnly"`
	// MaxFileSize is set when the filesystem limits file sizes (FAT32: 4 GiB).
	MaxFileSize int64 `json:"maxFileSize,omitempty"`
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

// TetherLink is a private network link to a phone connected by cable.
type TetherLink struct {
	Name string
	IP   string
}

var phonePortRE = regexp.MustCompile(`(?i)iphone|ipad|android|pixel|galaxy|rndis|ncm|tether`)

// findTetherLinks picks phone links from `networksetup -listallhardwareports`
// output. Wi-Fi is always excluded, even when joined to a phone's hotspot.
func findTetherLinks(hardwarePorts string, addrs map[string][]string) []TetherLink {
	var out []TetherLink
	port := ""
	for _, line := range strings.Split(hardwarePorts, "\n") {
		if v, ok := strings.CutPrefix(line, "Hardware Port: "); ok {
			port = strings.TrimSpace(v)
		}
		dev, ok := strings.CutPrefix(line, "Device: ")
		if !ok {
			continue
		}
		dev = strings.TrimSpace(dev)
		lower := strings.ToLower(port)
		if strings.Contains(lower, "wi-fi") || strings.Contains(lower, "airport") || strings.Contains(lower, "bluetooth") || strings.Contains(lower, "thunderbolt") {
			continue
		}
		for _, ip := range addrs[dev] {
			if phonePortRE.MatchString(port) || strings.HasPrefix(ip, "172.20.10.") || strings.HasPrefix(ip, "192.168.42.") {
				out = append(out, TetherLink{port, ip})
			}
		}
	}
	return out
}

// TetherLinks lists phones currently connected by a tethering cable.
func TetherLinks() []TetherLink {
	ports, err := exec.Command("/usr/sbin/networksetup", "-listallhardwareports").Output()
	if err != nil {
		return nil
	}
	addrs := map[string][]string{}
	ifaces, _ := net.Interfaces()
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		list, _ := iface.Addrs()
		for _, a := range list {
			if ipn, ok := a.(*net.IPNet); ok {
				if ip := ipn.IP.To4(); ip != nil && ip.IsPrivate() {
					addrs[iface.Name] = append(addrs[iface.Name], ip.String())
				}
			}
		}
	}
	return findTetherLinks(string(ports), addrs)
}
