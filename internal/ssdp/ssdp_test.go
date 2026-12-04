package ssdp

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestParseMessageAndSearchResponse(t *testing.T) {
	raw := "M-SEARCH * HTTP/1.1\r\n" +
		"HOST: 239.255.255.250:1900\r\n" +
		"MAN: \"ssdp:discover\"\r\n" +
		"MX: 3\r\n" +
		"ST: urn:schemas-upnp-org:device:MediaRenderer:1\r\n\r\n"

	msg, ok := ParseMessage([]byte(raw))
	if !ok {
		t.Fatal("expected valid SSDP message")
	}
	if msg.Method != "M-SEARCH" || msg.Target != "*" {
		t.Fatalf("unexpected method/target: %+v", msg)
	}
	if msg.Headers["st"] != "urn:schemas-upnp-org:device:MediaRenderer:1" {
		t.Fatalf("unexpected ST header: %q", msg.Headers["st"])
	}

	services := DefaultRendererServices("test-usn-123", 1068, "CastDeck/1.0")
	if len(services) != 6 {
		t.Fatalf("expected 6 UPnP services, got %d", len(services))
	}
	resp := string(BuildSearchResponse(services[0], "192.168.1.50", time.Unix(1700000000, 0)))
	wantLoc := "LOCATION: http" + "://192.168.1.50:1068/description.xml\r\n"
	if !strings.Contains(resp, wantLoc) {
		t.Fatalf("missing LOCATION in response:\n%s", resp)
	}
	if !strings.Contains(resp, "USN: uuid:test-usn-123::upnp:rootdevice\r\n") {
		t.Fatalf("missing USN in response:\n%s", resp)
	}
}

func TestSelectLocalIPMatchesSubnet(t *testing.T) {
	a := NewAnnouncer("u1", "srv", 1068, nil, nil)
	a.localNets = []localIPv4{
		{ip: net.ParseIP("192.168.1.10").To4(), mask: net.CIDRMask(24, 32)},
		{ip: net.ParseIP("10.0.0.5").To4(), mask: net.CIDRMask(24, 32)},
	}
	if got := a.selectLocalIPFromNets(net.ParseIP("10.0.0.99")); got != "10.0.0.5" {
		t.Fatalf("expected 10.0.0.5, got %q", got)
	}
	if got := a.selectLocalIPFromNets(net.ParseIP("192.168.1.42")); got != "192.168.1.10" {
		t.Fatalf("expected 192.168.1.10, got %q", got)
	}
}

func TestShouldJoinIface(t *testing.T) {
	blocked := map[string]struct{}{"docker0": {}}
	cases := []struct {
		name string
		ifc  net.Interface
		want bool
	}{
		{"up multicast", net.Interface{Name: "wlp3s0", Flags: net.FlagUp | net.FlagMulticast}, true},
		{"down", net.Interface{Name: "enp2s0", Flags: net.FlagMulticast}, false},
		{"loopback", net.Interface{Name: "lo", Flags: net.FlagUp | net.FlagLoopback | net.FlagMulticast}, false},
		{"no multicast", net.Interface{Name: "tun0", Flags: net.FlagUp}, false},
		{"blocked", net.Interface{Name: "docker0", Flags: net.FlagUp | net.FlagMulticast}, false},
	}
	for _, c := range cases {
		if got := shouldJoinIface(c.ifc, blocked); got != c.want {
			t.Fatalf("%s: shouldJoinIface=%v want %v", c.name, got, c.want)
		}
	}
}

func TestIsRealLAN(t *testing.T) {
	cases := []struct {
		ip   string
		want bool
	}{
		{"192.168.31.122", true},
		{"192.168.31.79", true},
		{"10.59.118.44", false},  // ZeroTier / private overlay
		{"172.17.0.1", false},    // docker0
		{"172.18.0.1", false},    // docker bridge
		{"192.168.122.1", false}, // libvirt virbr0
		{"127.0.0.1", false},     // loopback
		{"169.254.1.1", false},   // link-local
	}
	for _, c := range cases {
		if got := isRealLAN(net.ParseIP(c.ip)); got != c.want {
			t.Fatalf("isRealLAN(%s)=%v want %v", c.ip, got, c.want)
		}
	}
}
