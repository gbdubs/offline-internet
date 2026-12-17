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
