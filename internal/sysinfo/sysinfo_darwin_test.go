package sysinfo

import "testing"

func TestParseDriveCounters(t *testing.T) {
	out := []byte(`+-o IOBlockStorageDriver  <class IOBlockStorageDriver>
  |   "Statistics" = {"Bytes (Read)"=5,"Total Time (Write)"=11,"Bytes (Write)"=22}
    |   "BSD Name" = "disk0"
      |   "BSD Name" = "disk0s1"
+-o IOBlockStorageDriver  <class IOBlockStorageDriver>
  |   "Statistics" = {"Operations (Write)"=1,"Total Time (Write)"=333,"Bytes (Write)"=444}
    |   "BSD Name" = "disk7"
      |   "Statistics" = {"Bytes (Write)"=999}
`)
	c, ok := parseDriveCounters(out, "disk7")
	if !ok || c.BytesWritten != 444 || c.WriteNanos != 333 {
		t.Errorf("%v %+v", ok, c)
	}
	if _, ok := parseDriveCounters(out, "disk9"); ok {
		t.Error("found a drive that isn't there")
	}
}

func TestParseMedia(t *testing.T) {
	const usb = `<key>BusProtocol</key><string>USB</string>`
	const ssd = `<key>SolidState</key>
		<true/>`
	const allocation = `<key>DeviceBlockSize</key><integer>512</integer>
		<key>VolumeAllocationBlockSize</key>
		<integer>131072</integer>`
	for _, tc := range []struct {
		plist string
		want  Media
	}{
		{usb + ssd + allocation, Media{"USB SSD", 131072}},
		{usb + "<key>SolidState</key><false/>", Media{"USB drive", 0}},
		{ssd, Media{"SSD", 0}},
		{allocation, Media{"", 131072}},
		{"<key>VolumeAllocationBlockSize</key><integer>-1</integer>", Media{}},
		{"", Media{}},
	} {
		if got := parseMedia([]byte(tc.plist)); got != tc.want {
			t.Errorf("parseMedia(%q) = %+v, want %+v", tc.plist, got, tc.want)
		}
	}
}

func TestParseVMStat(t *testing.T) {
	const sample = `Mach Virtual Memory Statistics: (page size of 16384 bytes)
Pages free:                                  32.
Pages active:                                55.
Pages inactive:                             200.
Pages speculative:                           10.
File-backed pages:                          150.
Anonymous pages:                            115.
`
	if got, ok := parseVMStat([]byte(sample)); !ok || got != (32+150)*16384 {
		t.Fatalf("available = %d, ok = %v", got, ok)
	}
	for _, s := range []string{"", "Pages free: 1.\nFile-backed pages: 2.", "Mach Virtual Memory Statistics: (page size of 4096 bytes)\nPages free: 10."} {
		if _, ok := parseVMStat([]byte(s)); ok {
			t.Errorf("accepted incomplete output %q", s)
		}
	}
}
