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

	"castdeck/internal/config"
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

	// dedup dampens repeated M-SEARCH bursts from the same client within 1s.
	dedupMu sync.Mutex
	dedup   map[string]time.Time
}

type localIPv4 struct {
	iface net.Interface
	ip    net.IP
	mask  net.IPMask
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

type mcastListener struct {
	conn    *net.UDPConn
	boundIP string
	iface   string
}

// Start joins the SSDP multicast group on each real LAN interface (avoiding
// VPN/Clash TUN default routes on Windows/macOS), answers M-SEARCH requests,
// and broadcasts periodic NOTIFYs.
func (a *Announcer) Start(ctx context.Context) error {
	a.refreshLocalNets()

	mcastAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", MulticastAddr, MulticastPort))
	if err != nil {
		return err
	}

	listeners := a.openMulticastListeners(mcastAddr)
	if len(listeners) == 0 {
		return fmt.Errorf("listen multicast udp %s:%d: no usable interface", MulticastAddr, MulticastPort)
	}
	defer func() {
		for _, l := range listeners {
			_ = l.conn.Close()
		}
	}()

	names := make([]string, 0, len(listeners))
	for _, l := range listeners {
		names = append(names, l.iface)
	}
	a.logger.Info("ssdp announcer listening", "addr", mcastAddr.String(), "http_port", a.httpPort, "interfaces", names)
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

	var wg sync.WaitGroup
	for _, l := range listeners {
		wg.Add(1)
		go func(l mcastListener) {
			defer wg.Done()
			buf := make([]byte, 2048)
			for {
				if ctx.Err() != nil {
					return
				}
				_ = l.conn.SetReadDeadline(time.Now().Add(1 * time.Second))
				n, remoteAddr, err := l.conn.ReadFromUDP(buf)
				if err != nil {
					if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
						continue
					}
					if ctx.Err() != nil {
						return
					}
					a.logger.Warn("ssdp read error", "iface", l.iface, "err", err)
					continue
				}
				a.handleDatagram(l.conn, buf[:n], remoteAddr, l.boundIP)
			}
		}(l)
	}

	<-ctx.Done()
	a.broadcastAll(mcastAddr, "ssdp:byebye")
	for _, l := range listeners {
		_ = l.conn.Close()
	}
	wg.Wait()
	return nil
}

func (a *Announcer) openMulticastListeners(mcastAddr *net.UDPAddr) []mcastListener {
	a.mu.RLock()
	nets := append([]localIPv4(nil), a.localNets...)
	a.mu.RUnlock()

	seenIface := make(map[string]struct{}, len(nets))
	var listeners []mcastListener
	for _, ln := range nets {
		if ln.iface.Flags&net.FlagMulticast == 0 {
			continue
		}
		if _, dup := seenIface[ln.iface.Name]; dup {
			continue
		}
		ifc := ln.iface
		conn, err := net.ListenMulticastUDP("udp4", &ifc, mcastAddr)
		if err != nil {
			a.logger.Warn("ssdp join multicast failed", "iface", ifc.Name, "err", err)
			continue
		}
		_ = conn.SetReadBuffer(64 * 1024)
		seenIface[ifc.Name] = struct{}{}
		listeners = append(listeners, mcastListener{
			conn:    conn,
			boundIP: ln.ip.String(),
			iface:   ifc.Name,
		})
	}
	if len(listeners) == 0 {
		if conn, err := net.ListenMulticastUDP("udp4", nil, mcastAddr); err == nil {
			_ = conn.SetReadBuffer(64 * 1024)
			listeners = append(listeners, mcastListener{
				conn:  conn,
				iface: "default",
			})
		}
	}
	return listeners
}

// isDuplicate reports whether an identical M-SEARCH from remote was already
// handled within the last second.
func (a *Announcer) isDuplicate(data []byte, remote *net.UDPAddr) bool {
	key := remote.String() + "|" + string(data)
	now := time.Now()
	a.dedupMu.Lock()
	defer a.dedupMu.Unlock()
	if a.dedup == nil {
		a.dedup = make(map[string]time.Time)
	}
	if t, ok := a.dedup[key]; ok && now.Sub(t) < time.Second {
		return true
	}
	for k, t := range a.dedup {
		if now.Sub(t) > 2*time.Second {
			delete(a.dedup, k)
		}
	}
	a.dedup[key] = now
	return false
}

func (a *Announcer) handleDatagram(conn *net.UDPConn, data []byte, remote *net.UDPAddr, boundIP string) {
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
	localIP := boundIP
	if localIP == "" {
		localIP = a.selectLocalIPFor(remote.IP)
	}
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
		if _, isBlocked := blockedSet[iface.Name]; isBlocked || config.IsVirtualInterface(iface.Name) {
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
			if !config.IsLANIPv4(ipNet.IP) {
				continue
			}
			nets = append(nets, localIPv4{iface: iface, ip: ipNet.IP.To4(), mask: ipNet.Mask})
		}
	}
	a.mu.Lock()
	a.localNets = nets
	a.mu.Unlock()
}

// routeProbePort is a discard port (9) used only for source-route probing.
const routeProbePort = 9

// routeSrcFor returns the local IP the kernel would use to reach remote.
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

func (a *Announcer) hasLocalIP(ipStr string) bool {
	a.mu.RLock()
	defer a.mu.RUnlock()
	for _, ln := range a.localNets {
		if ln.ip.String() == ipStr {
			return true
		}
	}
	return false
}

func (a *Announcer) selectLocalIPFor(remoteIP net.IP) string {
	v4 := remoteIP.To4()
	if v4 == nil {
		return ""
	}
	// Prefer the address the kernel routes back to the client, provided it
	// belongs to a known non-virtual LAN interface.
	if src := routeSrcFor(v4); src != "" && config.IsLANIPv4(net.ParseIP(src)) && a.hasLocalIP(src) {
		return src
	}
	return a.selectLocalIPFromNets(v4)
}

// selectLocalIPFromNets returns a local address sharing a subnet with remoteIP,
// falling back to the first known LAN address.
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
