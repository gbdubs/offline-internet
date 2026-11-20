package sysinfo

import "testing"

func TestFindTetherLinksExcludesWiFi(t *testing.T) {
	ports := `Hardware Port: Wi-Fi
Device: en0
Ethernet Address: aa

Hardware Port: iPhone USB
Device: en7

Hardware Port: Thunderbolt Bridge
Device: bridge0

Hardware Port: USB 10/100/1000 LAN
Device: en8

Hardware Port: USB Gadget
Device: en9
`
	got := findTetherLinks(ports, map[string][]string{
		"en0": {"172.20.10.4"}, "en7": {"172.20.10.2"}, "bridge0": {"192.168.2.1"}, "en8": {"10.0.0.5"}, "en9": {"192.168.42.129"},
	})
	if len(got) != 2 || got[0].IP != "172.20.10.2" || got[1].IP != "192.168.42.129" {
		t.Errorf("%+v", got)
	}
}
