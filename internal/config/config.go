package config

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
)

const (
	AppDirName      = "CastDeck"
	SettingsFile    = "castdeck_setting.json"
	DefaultLanguage = "auto"

	// RuntimeLogFile is where the main process writes its runtime log. The web
	// settings page reads this same file (see internal/server) so the "Runtime
	// Logs" panel shows real output.
	RuntimeLogFile = "castdeck.log"
)

// Settings mirrors CastDeck's castdeck_setting.json schema while preserving
// unknown plugin keys in Extra so Python/Go configs stay 100% compatible.
type Settings struct {
	USN                  string   `json:"USN,omitempty"`
	CheckUpdate          int      `json:"CheckUpdate"`
	StartAtLogin         int      `json:"StartAtLogin"`
	MenubarIcon          int      `json:"MenubarIcon"`
	ApplicationPort      int      `json:"ApplicationPort"`
	DLNAFriendlyName     string   `json:"DLNA_FriendlyName,omitempty"`
	MacastRenderer       string   `json:"Macast_Renderer,omitempty"`
	MacastProtocol       string   `json:"Macast_Protocol,omitempty"`
	BlockedInterfaces    []string `json:"Blocked_Interfaces,omitempty"`
	AdditionalInterfaces []string `json:"Additional_Interfaces,omitempty"`
	Language             string   `json:"Language,omitempty"`
	ExtraProtocols       []string `json:"Extra_Protocols,omitempty"`
	InstalledPlugins     []string `json:"Installed_Plugins,omitempty"`
	PluginRepoURL        string   `json:"Plugin_Repo_URL,omitempty"`
	RemoteControl        int      `json:"RemoteControl"`
	RemoteControlPin     string   `json:"RemoteControlPin,omitempty"`
	PlayerSize           int      `json:"PlayerSize"`
	PlayerPosition       int      `json:"PlayerPosition"`
	PlayerHW             int      `json:"PlayerHW"`
	PlayerOntop          int      `json:"PlayerOntop"`
	PlayerDefaultVolume  int      `json:"PlayerDefaultVolume"`
	RTXVideoVSR          int      `json:"RTXVideoVSR"`
	RTXVideoHDR          int      `json:"RTXVideoHDR"`

	Extra map[string]any `json:"-"`
}

// clone returns a shallow copy with an independent Extra map so the result can
// be read or mutated without affecting the original. Settings contains no locks
// (synchronization lives in Store), so a value copy is safe.
func (s *Settings) clone() *Settings {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Extra = make(map[string]any, len(s.Extra))
	for k, v := range s.Extra {
		cp.Extra[k] = v
	}
	return &cp
}

// Store is a concurrency-safe holder for the shared Settings. A single Store is
// shared by the main goroutine, HTTP handlers, and renderer/protocol goroutines;
// all reads go through Get (which returns an independent snapshot) and all writes
// go through Update/Set, so the Settings struct itself is never mutated while
// another goroutine reads it.
type Store struct {
	mu  sync.RWMutex
	cur *Settings
}

// NewStore wraps an initial Settings (defaulting when nil) in a Store.
func NewStore(s *Settings) *Store {
	if s == nil {
		s = DefaultSettings()
	}
	return &Store{cur: s}
}

// Get returns an independent snapshot safe to read without holding any lock.
func (st *Store) Get() *Settings {
	if st == nil {
		return DefaultSettings()
	}
	st.mu.RLock()
	defer st.mu.RUnlock()
	return st.cur.clone()
}

// Update applies fn to a copy of the current settings, installs it, and returns
// the new snapshot. Callers that need to persist should pass the result to Save.
func (st *Store) Update(fn func(*Settings)) *Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	cp := st.cur.clone()
	fn(cp)
	st.cur = cp
	return cp.clone()
}

// Set replaces the current settings wholesale.
func (st *Store) Set(s *Settings) {
	if st == nil || s == nil {
		return
	}
	st.mu.Lock()
	st.cur = s.clone()
	st.mu.Unlock()
}

// NetworkInterface describes a local non-loopback IPv4 interface.
type NetworkInterface struct {
	Name      string   `json:"name"`
	Addresses []string `json:"addresses"`
	Blocked   bool     `json:"blocked"`
}

// DefaultSettings returns a fresh Settings struct with safe defaults.
func DefaultSettings() *Settings {
	host, _ := os.Hostname()
	if host == "" {
		host = "Host"
	}
	return &Settings{
		USN:                 generateUUIDv4(),
		CheckUpdate:         1,
		ApplicationPort:     0,
		DLNAFriendlyName:    fmt.Sprintf("CastDeck (%s)", host),
		MacastRenderer:      "MPV",
		MacastProtocol:      "DLNA",
		Language:            DefaultLanguage,
		PlayerHW:            1,
		PlayerOntop:         1,
		PlayerDefaultVolume: 80,
		Extra:               map[string]any{},
	}
}

// DefaultConfigDir returns the OS-specific CastDeck configuration directory.
func DefaultConfigDir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, AppDirName), nil
}

// Load reads settings from path, falling back to defaults when missing.
func Load(path string) (*Settings, error) {
	cfg := DefaultSettings()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("parse settings %s: %w", path, err)
	}
	var all map[string]any
	if err := json.Unmarshal(raw, &all); err == nil {
		cfg.Extra = extractUnknownKeys(all)
	}
	cfg.normalize()
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return cfg, nil
}

// ToMap merges known Settings fields with unknown plugin keys in Extra.
func (s *Settings) ToMap() (map[string]any, error) {
	merged := map[string]any{}
	for k, v := range s.Extra {
		merged[k] = v
	}
	knownBytes, err := json.Marshal(s)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(knownBytes, &merged); err != nil {
		return nil, err
	}
	return merged, nil
}

// Save writes settings atomically to path while retaining unknown plugin keys.
func Save(path string, cfg *Settings) error {
	if err := cfg.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	merged, err := cfg.ToMap()
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	if err := enc.Encode(merged); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (s *Settings) normalize() {
	if strings.TrimSpace(s.USN) == "" {
		s.USN = generateUUIDv4()
	}
	if strings.TrimSpace(s.Language) == "" {
		s.Language = DefaultLanguage
	}
	if strings.TrimSpace(s.MacastRenderer) == "" {
		s.MacastRenderer = "MPV"
	}
	if strings.TrimSpace(s.MacastProtocol) == "" {
		s.MacastProtocol = "DLNA"
	}
	if s.RemoteControl == 1 && strings.TrimSpace(s.RemoteControlPin) == "" {
		s.RemoteControlPin = generateSixDigitPIN()
	}
	if s.Extra == nil {
		s.Extra = map[string]any{}
	}
}

// Validate enforces value bounds matching Python's validate_settings().
func (s *Settings) Validate() error {
	if s.ApplicationPort < 0 || s.ApplicationPort > 65535 {
		return errors.New("invalid ApplicationPort")
	}
	if s.PlayerDefaultVolume < 0 || s.PlayerDefaultVolume > 100 {
		return errors.New("invalid PlayerDefaultVolume")
	}
	if s.RemoteControl != 0 && s.RemoteControl != 1 {
		return errors.New("invalid RemoteControl")
	}
	switch s.Language {
	case "", "auto", "zh_CN", "en_US":
	default:
		return errors.New("invalid Language")
	}
	return nil
}

// EnsureRemotePin returns the active 6-digit PIN, generating one if needed.
func (s *Settings) EnsureRemotePin() string {
	if strings.TrimSpace(s.RemoteControlPin) == "" {
		s.RemoteControlPin = generateSixDigitPIN()
	}
	return s.RemoteControlPin
}

// ListNetworkInterfaces enumerates active non-loopback IPv4 interfaces.
func ListNetworkInterfaces(blocked []string) ([]NetworkInterface, error) {
	ifaces, err := net.Interfaces()
	if err != nil {
		return nil, err
	}
	results := make([]NetworkInterface, 0, len(ifaces))
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		var ipv4s []string
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() {
				continue
			}
			ipv4s = append(ipv4s, v4.String())
		}
		if len(ipv4s) > 0 {
			sort.Strings(ipv4s)
			results = append(results, NetworkInterface{
				Name:      iface.Name,
				Addresses: ipv4s,
				Blocked:   slices.Contains(blocked, iface.Name),
			})
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Name < results[j].Name })
	return results, nil
}

// IsVirtualInterface reports whether ifaceName belongs to a container, VM,
// VPN/overlay, or macOS peer-to-peer virtual interface that should be ignored
// for LAN discovery and network-change detection.
func IsVirtualInterface(ifaceName string) bool {
	name := strings.ToLower(strings.TrimSpace(ifaceName))
	if name == "" {
		return true
	}
	virtualPrefixes := []string{
		"docker", "br-", "veth", "virbr", "cni", "flannel", "podman",
		"zt", "utun", "tun", "tap", "tailscale", "wg",
		"meta", "mihomo", "clash", "wintun",
		"vmnet", "vboxnet", "awdl", "llw", "anpi", "bridge",
	}
	for _, prefix := range virtualPrefixes {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// IsLANIPv4 reports whether ip is a usable RFC1918 private LAN IPv4 address
// (10/8, 172.16/12, 192.168/16), excluding loopback, link-local, CGNAT
// (100.64/10), and proxy fake-IP (198.18/15) ranges.
func IsLANIPv4(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsLinkLocalMulticast() || v4.IsMulticast() || v4.IsUnspecified() {
		return false
	}
	switch {
	case v4[0] == 10:
		return true
	case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31:
		return true
	case v4[0] == 192 && v4[1] == 168:
		return true
	default:
		return false
	}
}

// ActiveIPv4Addresses returns all non-blocked local IPv4 addresses.
func ActiveIPv4Addresses(blocked []string) []string {
	ifaces, err := ListNetworkInterfaces(blocked)
	if err != nil {
		return nil
	}
	var ips []string
	for _, iface := range ifaces {
		if iface.Blocked {
			continue
		}
		ips = append(ips, iface.Addresses...)
	}
	sort.Strings(ips)
	return ips
}

// ActiveLANIPv4Addresses returns non-blocked, non-virtual RFC1918 LAN IPv4
// addresses, preventing container/VPN interface churn from triggering restarts.
func ActiveLANIPv4Addresses(blocked []string) []string {
	ifaces, err := ListNetworkInterfaces(blocked)
	if err != nil {
		return nil
	}
	var ips []string
	for _, iface := range ifaces {
		if iface.Blocked || IsVirtualInterface(iface.Name) {
			continue
		}
		for _, addr := range iface.Addresses {
			if IsLANIPv4(net.ParseIP(addr)) {
				ips = append(ips, addr)
			}
		}
	}
	sort.Strings(ips)
	return ips
}

// PlatformName returns the Python-compatible platform string for UI parity.
func PlatformName() string {
	switch runtime.GOOS {
	case "windows":
		return "win32"
	default:
		return runtime.GOOS
	}
}

func extractUnknownKeys(all map[string]any) map[string]any {
	known := map[string]struct{}{
		"USN": {}, "CheckUpdate": {}, "StartAtLogin": {}, "MenubarIcon": {},
		"ApplicationPort": {}, "DLNA_FriendlyName": {}, "Macast_Renderer": {},
		"Macast_Protocol": {}, "Blocked_Interfaces": {}, "Additional_Interfaces": {},
		"Language": {}, "Extra_Protocols": {}, "Installed_Plugins": {}, "Plugin_Repo_URL": {}, "RemoteControl": {},
		"RemoteControlPin": {}, "PlayerSize": {}, "PlayerPosition": {},
		"PlayerHW": {}, "PlayerOntop": {}, "PlayerDefaultVolume": {},
		"RTXVideoVSR": {}, "RTXVideoHDR": {},
	}
	extra := map[string]any{}
	for k, v := range all {
		if _, ok := known[k]; !ok {
			extra[k] = v
		}
	}
	return extra
}

func generateUUIDv4() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func generateSixDigitPIN() string {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "000000"
	}
	return fmt.Sprintf("%06d", n.Int64())
}

// EnabledProtocols returns the deduplicated list of currently enabled casting protocols.
func (s *Settings) EnabledProtocols() []string {
	var out []string
	if p := strings.TrimSpace(s.MacastProtocol); p != "" {
		out = append(out, p)
	}
	for _, extra := range s.ExtraProtocols {
		p := strings.TrimSpace(extra)
		if p != "" && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// IsProtocolEnabled reports whether a protocol title is currently enabled.
func (s *Settings) IsProtocolEnabled(title string) bool {
	target := strings.TrimSpace(title)
	if target == "" {
		return false
	}
	for _, p := range s.EnabledProtocols() {
		if strings.EqualFold(p, target) {
			return true
		}
	}
	return false
}

// SetProtocolEnabled toggles a protocol in the unified multi-select protocol set.
// Returns false if disabling would leave zero active protocols.
func (s *Settings) SetProtocolEnabled(title string, enable bool) bool {
	target := strings.TrimSpace(title)
	if target == "" {
		return false
	}
	if enable {
		if s.IsProtocolEnabled(target) {
			return true
		}
		if strings.TrimSpace(s.MacastProtocol) == "" {
			s.MacastProtocol = target
		} else {
			s.ExtraProtocols = append(s.ExtraProtocols, target)
		}
		return true
	}

	enabled := s.EnabledProtocols()
	if !s.IsProtocolEnabled(target) {
		return true
	}
	if len(enabled) <= 1 {
		return false
	}
	s.ExtraProtocols = slices.DeleteFunc(s.ExtraProtocols, func(x string) bool {
		return strings.EqualFold(strings.TrimSpace(x), target)
	})
	if strings.EqualFold(strings.TrimSpace(s.MacastProtocol), target) {
		if len(s.ExtraProtocols) > 0 {
			s.MacastProtocol = s.ExtraProtocols[0]
			s.ExtraProtocols = s.ExtraProtocols[1:]
		} else {
			s.MacastProtocol = "DLNA"
		}
	}
	return true
}
