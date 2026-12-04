package ssdp

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	MulticastAddr = "239.255.255.250"
	MulticastPort = 1900
	NotifyPeriod  = 30 * time.Second
)

// ServiceEntry describes one UPnP SSDP advertisement record.
type ServiceEntry struct {
	USN          string
	ST           string
	LocationTmpl string // contains "%s" placeholder for local IPv4
	Server       string
	CacheControl string
}

// Message represents a parsed SSDP request or notification header block.
type Message struct {
	Method  string
	Target  string
	Headers map[string]string
}

// Announcer handles UPnP SSDP multicast M-SEARCH replies and periodic NOTIFYs.
type Announcer struct {
	usn      string
	serverID string
	httpPort int
	blocked  []string
	logger   *slog.Logger
	services []ServiceEntry

	mu        sync.RWMutex
	localNets []localIPv4

	// dedup avoids answering the same M-SEARCH more than once when it is
	// delivered on several interfaces, and dampens repeated broadcasts.
	dedupMu sync.Mutex
	dedup   map[string]time.Time
}

type localIPv4 struct {
	ip   net.IP
	mask net.IPMask
}

// NewAnnouncer creates an SSDP announcer advertising standard DLNA MediaRenderer services.
func NewAnnouncer(usn, serverID string, httpPort int, blocked []string, logger *slog.Logger) *Announcer {
	if logger == nil {
		logger = slog.Default()
	}
	if strings.TrimSpace(serverID) == "" {
		serverID = "CastDeck/1.0 UPnP/1.0"
	}
	a := &Announcer{
		usn:      usn,
		serverID: serverID,
		httpPort: httpPort,
		blocked:  blocked,
		logger:   logger,
		dedup:    make(map[string]time.Time),
	}
	a.services = DefaultRendererServices(usn, httpPort, serverID)
	return a
}

// DefaultRendererServices returns the standard UPnP MediaRenderer 1.0 service records.
func DefaultRendererServices(usn string, httpPort int, serverID string) []ServiceEntry {
	loc := fmt.Sprintf("http://%%s:%d/description.xml", httpPort)
	base := "uuid:" + usn
	targets := []struct {
		usn string
		st  string
	}{
		{base + "::upnp:rootdevice", "upnp:rootdevice"},
		{base, base},
		{base + "::urn:schemas-upnp-org:device:MediaRenderer:1", "urn:schemas-upnp-org:device:MediaRenderer:1"},
		{base + "::urn:schemas-upnp-org:service:AVTransport:1", "urn:schemas-upnp-org:service:AVTransport:1"},
		{base + "::urn:schemas-upnp-org:service:RenderingControl:1", "urn:schemas-upnp-org:service:RenderingControl:1"},
		{base + "::urn:schemas-upnp-org:service:ConnectionManager:1", "urn:schemas-upnp-org:service:ConnectionManager:1"},
	}
	entries := make([]ServiceEntry, 0, len(targets))
	for _, t := range targets {
		entries = append(entries, ServiceEntry{
			USN:          t.usn,
			ST:           t.st,
			LocationTmpl: loc,
			Server:       serverID,
			CacheControl: "max-age=1800",
		})
	}
	return entries
}

// ParseMessage parses an SSDP datagram header into method, target, and lowercase headers.
func ParseMessage(data []byte) (Message, bool) {
	raw := string(data)
	if idx := strings.Index(raw, "\r\n\r\n"); idx >= 0 {
		raw = raw[:idx]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Message{}, false
	}
	lines := strings.Split(raw, "\r\n")
	if len(lines) == 0 {
		return Message{}, false
	}
	parts := strings.Fields(lines[0])
	if len(parts) < 2 {
		return Message{}, false
	}
	headers := make(map[string]string, len(lines)-1)
	for _, line := range lines[1:] {
		if strings.TrimSpace(line) == "" {
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		headers[strings.ToLower(strings.TrimSpace(k))] = strings.TrimSpace(v)
	}
	return Message{
		Method:  strings.ToUpper(parts[0]),
		Target:  parts[1],
		Headers: headers,
	}, true
}

// BuildSearchResponse formats a unicast HTTP/1.1 200 OK M-SEARCH reply for localIP.
func BuildSearchResponse(entry ServiceEntry, localIP string, now time.Time) []byte {
	var b strings.Builder
	b.WriteString("HTTP/1.1 200 OK\r\n")
	b.WriteString("CACHE-CONTROL: " + entry.CacheControl + "\r\n")
	b.WriteString("DATE: " + now.UTC().Format(time.RFC1123) + "\r\n")
	b.WriteString("EXT:\r\n")
	b.WriteString("LOCATION: " + fmt.Sprintf(entry.LocationTmpl, localIP) + "\r\n")
	b.WriteString("SERVER: " + entry.Server + "\r\n")
	b.WriteString("ST: " + entry.ST + "\r\n")
	b.WriteString("USN: " + entry.USN + "\r\n")
	b.WriteString("\r\n")
	return []byte(b.String())
}

// BuildNotifyMessage formats a multicast NOTIFY (ssdp:alive or ssdp:byebye) datagram.
func BuildNotifyMessage(entry ServiceEntry, localIP string, nts string) []byte {
	var b strings.Builder
	b.WriteString("NOTIFY * HTTP/1.1\r\n")
	b.WriteString(fmt.Sprintf("HOST: %s:%d\r\n", MulticastAddr, MulticastPort))
	b.WriteString("CACHE-CONTROL: " + entry.CacheControl + "\r\n")
	b.WriteString("LOCATION: " + fmt.Sprintf(entry.LocationTmpl, localIP) + "\r\n")
	b.WriteString("NT: " + entry.ST + "\r\n")
	b.WriteString("NTS: " + nts + "\r\n")
	b.WriteString("SERVER: " + entry.Server + "\r\n")
	b.WriteString("USN: " + entry.USN + "\r\n")
	b.WriteString("\r\n")
	return []byte(b.String())
}

// isRealLAN reports whether ip belongs to a real LAN subnet that a nearby phone
// could reach. Container / libvirt / overlay / link-local ranges are excluded so
// we never advertise (or reply with) an address the phone cannot open.
func isRealLAN(ip net.IP) bool {
	v4 := ip.To4()
	if v4 == nil {
		return false
	}
	if v4.IsLoopback() || v4.IsLinkLocalUnicast() || v4.IsUnspecified() {
		return false
	}
	switch {
	case v4[0] == 10: // 10.0.0.0/8
		return false
	case v4[0] == 172 && v4[1] >= 16 && v4[1] <= 31: // 172.16.0.0/12
		return false
	case v4[0] == 192 && v4[1] == 168 && v4[2] == 122: // libvirt default virbr0
		return false
	}
	return true
}

// shouldJoinIface reports whether the SSDP announcer should include iface: it must
// be up, non-loopback, multicast-capable, not in the block list, and carry at
// least one real-LAN IPv4 address.
func shouldJoinIface(iface net.Interface, blocked map[string]struct{}) bool {
	if iface.Flags&net.FlagUp == 0 {
		return false
	}
	if iface.Flags&net.FlagLoopback != 0 {
		return false
	}
	if iface.Flags&net.FlagMulticast == 0 {
		return false
	}
	if _, isBlocked := blocked[iface.Name]; isBlocked {
		return false
	}
	return ifaceHasRealLAN(iface)
}

func ifaceHasRealLAN(iface net.Interface) bool {
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && isRealLAN(ipNet.IP) {
			return true
		}
	}
	return false
}

// Start joins the SSDP multicast group, answers M-SEARCH requests, and broadcasts
// periodic NOTIFYs.
func (a *Announcer) Start(ctx context.Context) error {
	a.refreshLocalNets()

	mcastAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", MulticastAddr, MulticastPort))
	if err != nil {
		return err
	}

	// A single socket joined on the default interface is enough to RECEIVE
	// M-SEARCH from the whole LAN (all our interfaces share one subnet), and it
	// avoids answering the same search N times when joined on many interfaces.
	conn, err := net.ListenMulticastUDP("udp4", nil, mcastAddr)
	if err != nil {
		return fmt.Errorf("listen multicast udp %s:%d: %w", MulticastAddr, MulticastPort, err)
	}
	defer conn.Close()
	_ = conn.SetReadBuffer(64 * 1024)

	a.logger.Info("ssdp announcer listening", "addr", mcastAddr.String(), "http_port", a.httpPort)
	a.broadcastAll(mcastAddr, "ssdp:alive")

	ticker := time.NewTicker(NotifyPeriod)
	defer ticker.Stop()

	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				a.refreshLocalNets()
				a.broadcastAll(mcastAddr, "ssdp:alive")
			}
		}
	}()

	buf := make([]byte, 2048)
	for {
		if ctx.Err() != nil {
			a.broadcastAll(mcastAddr, "ssdp:byebye")
			return nil
		}
		_ = conn.SetReadDeadline(time.Now().Add(1 * time.Second))
		n, remoteAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			if ctx.Err() != nil {
				a.broadcastAll(mcastAddr, "ssdp:byebye")
				return nil
			}
			a.logger.Warn("ssdp read error", "err", err)
			continue
		}
		a.handleDatagram(conn, buf[:n], remoteAddr)
	}
}

// isDuplicate reports whether an identical M-SEARCH from remote was already
// handled within the last second (the OS may deliver one multicast packet once
// per joined interface, and clients sometimes send several copies).
func (a *Announcer) isDuplicate(data []byte, remote *net.UDPAddr) bool {
	key := remote.String() + "|" + string(data)
	now := time.Now()
	a.dedupMu.Lock()
	defer a.dedupMu.Unlock()
	if t, ok := a.dedup[key]; ok && now.Sub(t) < time.Second {
		return true
	}
	// opportunistic cleanup to bound the map
	for k, t := range a.dedup {
		if now.Sub(t) > 2*time.Second {
			delete(a.dedup, k)
		}
	}
	a.dedup[key] = now
	return false
}

func (a *Announcer) handleDatagram(conn *net.UDPConn, data []byte, remote *net.UDPAddr) {
	msg, ok := ParseMessage(data)
	if !ok || msg.Method != "M-SEARCH" || msg.Target != "*" {
		return
	}
	st := msg.Headers["st"]
	if st == "" {
		return
	}
	if mxRaw := msg.Headers["mx"]; mxRaw != "" {
		mx, err := strconv.Atoi(mxRaw)
		if err != nil || mx < 0 || mx > 120 {
			return
		}
	}
	if a.isDuplicate(data, remote) {
		return
	}
	localIP := a.selectLocalIPFor(remote.IP)
	if localIP == "" {
		return
	}
	now := time.Now()
	for _, entry := range a.services {
		if st == "ssdp:all" || entry.ST == st {
			resp := BuildSearchResponse(entry, localIP, now)
			_, _ = conn.WriteToUDP(resp, remote)
		}
	}
}

func (a *Announcer) broadcastAll(mcastAddr *net.UDPAddr, nts string) {
	a.mu.RLock()
	nets := append([]localIPv4(nil), a.localNets...)
	a.mu.RUnlock()

	for _, ln := range nets {
		localUDP := &net.UDPAddr{IP: ln.ip, Port: 0}
		sender, err := net.ListenUDP("udp4", localUDP)
		if err != nil {
			continue
		}
		ipStr := ln.ip.String()
		for _, entry := range a.services {
			pkt := BuildNotifyMessage(entry, ipStr, nts)
			_, _ = sender.WriteToUDP(pkt, mcastAddr)
		}
		_ = sender.Close()
	}
}

func (a *Announcer) refreshLocalNets() {
	ifaces, err := net.Interfaces()
	if err != nil {
		return
	}
	blockedSet := make(map[string]struct{}, len(a.blocked))
	for _, name := range a.blocked {
		blockedSet[name] = struct{}{}
	}
	var nets []localIPv4
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		if _, isBlocked := blockedSet[iface.Name]; isBlocked {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipNet, ok := addr.(*net.IPNet)
			if !ok || ipNet.IP == nil {
				continue
			}
			if !isRealLAN(ipNet.IP) {
				continue
			}
			nets = append(nets, localIPv4{ip: ipNet.IP.To4(), mask: ipNet.Mask})
		}
	}
	a.mu.Lock()
	a.localNets = nets
	a.mu.Unlock()
}

// routeProbePort is a discard port (9) used only for source-route probing.
const routeProbePort = 9

// routeSrcFor returns the local IP the kernel would use to reach remote. This is
// the address that is actually reachable from the client, which matters on a
// multi-homed host: a phone on WiFi must get the WiFi IP, not the wired one.
func routeSrcFor(remote net.IP) string {
	c, err := net.DialUDP("udp4", nil, &net.UDPAddr{IP: remote, Port: routeProbePort})
	if err != nil {
		return ""
	}
	defer c.Close()
	if la, ok := c.LocalAddr().(*net.UDPAddr); ok {
		return la.IP.String()
	}
	return ""
}

func (a *Announcer) selectLocalIPFor(remoteIP net.IP) string {
	v4 := remoteIP.To4()
	if v4 == nil {
		return ""
	}
	// Prefer the address the kernel routes back to the client (reachable on the
	// interface the client is actually on).
	if src := routeSrcFor(v4); src != "" && isRealLAN(net.ParseIP(src)) {
		return src
	}
	return a.selectLocalIPFromNets(v4)
}

// selectLocalIPFromNets returns a local address sharing a subnet with remoteIP,
// falling back to the first known real-LAN address.
func (a *Announcer) selectLocalIPFromNets(remoteIP net.IP) string {
	v4 := remoteIP.To4()
	if v4 == nil {
		return ""
	}
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, ln := range a.localNets {
		if ln.ip.Mask(ln.mask).Equal(v4.Mask(ln.mask)) {
			return ln.ip.String()
		}
	}
	if len(a.localNets) > 0 {
		return a.localNets[0].ip.String()
	}
	return ""
}
