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
