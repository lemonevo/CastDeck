package config

import (
	"net"
	"path/filepath"
	"sync"
	"testing"
)

func TestSaveAndLoadPreservesUnknownPluginKeys(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, SettingsFile)

	cfg := DefaultSettings()
	cfg.DLNAFriendlyName = "Living Room Go"
	cfg.Language = "zh_CN"
	cfg.RemoteControl = 1
	cfg.Extra["AirPlay_Port"] = 7200.0
	cfg.Extra["AirPlay_VideoSink"] = "osxvideosink"

	if err := Save(path, cfg); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if loaded.DLNAFriendlyName != "Living Room Go" {
		t.Fatalf("unexpected friendly name: %q", loaded.DLNAFriendlyName)
	}
	if loaded.Language != "zh_CN" {
		t.Fatalf("unexpected language: %q", loaded.Language)
	}
	if loaded.Extra["AirPlay_VideoSink"] != "osxvideosink" {
		t.Fatalf("unknown plugin key was not preserved: %#v", loaded.Extra)
	}
	if len(loaded.RemoteControlPin) != 6 {
		t.Fatalf("expected 6-digit PIN when RemoteControl=1, got %q", loaded.RemoteControlPin)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	cfg := DefaultSettings()
	cfg.Language = "fr_FR"
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid Language error")
	}

	cfg = DefaultSettings()
	cfg.ApplicationPort = 70000
	if err := cfg.Validate(); err == nil {
		t.Fatal("expected invalid ApplicationPort error")
	}
}

func TestStoreSnapshotIsolation(t *testing.T) {
	st := NewStore(DefaultSettings())
	st.Update(func(c *Settings) { c.Language = "en_US" })

	// A snapshot must not observe later writes, and mutating it must not affect
	// the store (the whole point of snapshot reads).
	snap := st.Get()
	if snap.Language != "en_US" {
		t.Fatalf("expected en_US snapshot, got %q", snap.Language)
	}
	snap.Language = "zh_CN"
	snap.Extra["x"] = 1
	if got := st.Get().Language; got != "en_US" {
		t.Fatalf("mutating a snapshot leaked into the store: %q", got)
	}
	if _, ok := st.Get().Extra["x"]; ok {
		t.Fatal("mutating snapshot Extra leaked into the store")
	}
}

func TestStoreConcurrentAccess(t *testing.T) {
	st := NewStore(DefaultSettings())
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(2)
		go func(n int) {
			defer wg.Done()
			st.Update(func(c *Settings) { c.PlayerDefaultVolume = n })
		}(i)
		go func() {
			defer wg.Done()
			for j := 0; j < 50; j++ {
				_ = st.Get().EnabledProtocols()
			}
		}()
	}
	wg.Wait()
}

func TestIsVirtualInterfaceAndLANIPv4(t *testing.T) {
	virtualCases := []struct {
		name string
		want bool
	}{
		{"en0", false},
		{"enp2s0", false},
		{"wlp3s0", false},
		{"wlan0", false},
		{"docker0", true},
		{"br-298403a6301c", true},
		{"virbr0", true},
		{"ztktismfw4", true},
		{"utun4", true},
		{"tailscale0", true},
		{"awdl0", true},
		{"bridge100", true},
	}
	for _, c := range virtualCases {
		if got := IsVirtualInterface(c.name); got != c.want {
			t.Fatalf("IsVirtualInterface(%q) = %v, want %v", c.name, got, c.want)
		}
	}

	ipCases := []struct {
		ip   string
		want bool
	}{
		{"192.168.31.122", true},
		{"10.0.0.15", true},
		{"172.16.1.10", true},
		{"127.0.0.1", false},
		{"169.254.1.1", false},
		{"100.64.0.1", false},
		{"198.18.0.1", false},
		{"8.8.8.8", false},
	}
	for _, c := range ipCases {
		if got := IsLANIPv4(net.ParseIP(c.ip)); got != c.want {
			t.Fatalf("IsLANIPv4(%s) = %v, want %v", c.ip, got, c.want)
		}
	}
}
