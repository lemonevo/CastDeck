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
	usn       string
	serverID  string
	httpPort  int
	blocked   []string
	logger    *slog.Logger
	services  []ServiceEntry
	mu        sync.RWMutex
	localNets []localIPv4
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

// shouldJoinIface reports whether the SSDP announcer should join the multicast
// group on iface: it must be up, non-loopback, multicast-capable, and not in the
// user's block list.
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
	return true
}

// openMulticastListeners joins the SSDP multicast group on every eligible
// interface and returns one socket per interface.
//
// A single net.ListenMulticastUDP(nil, ...) only joins the group on the interface
// the default multicast route points at. On multi-homed hosts (wired + WiFi + VPN
// + docker bridges) clients on the other subnet then never receive our M-SEARCH
// replies, so phones on WiFi cannot discover a wired-primary server. Joining per
// interface makes discovery work on every local subnet.
func (a *Announcer) openMulticastListeners(mcastAddr *net.UDPAddr) []*net.UDPConn {
	blockedSet := make(map[string]struct{}, len(a.blocked))
	for _, name := range a.blocked {
		blockedSet[name] = struct{}{}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		if c, e := net.ListenMulticastUDP("udp4", nil, mcastAddr); e == nil {
			_ = c.SetReadBuffer(64 * 1024)
			return []*net.UDPConn{c}
		}
		return nil
	}

	var conns []*net.UDPConn
	for i := range ifaces {
		iface := ifaces[i]
		if !shouldJoinIface(iface, blockedSet) {
			continue
		}
		if !ifaceHasIPv4(iface) {
			continue
		}
		ifc := iface // capture for address-of
		c, err := net.ListenMulticastUDP("udp4", &ifc, mcastAddr)
		if err != nil {
			a.logger.Warn("ssdp join failed on interface", "iface", iface.Name, "err", err)
			continue
		}
		_ = c.SetReadBuffer(64 * 1024)
		conns = append(conns, c)
	}
	return conns
}

func ifaceHasIPv4(iface net.Interface) bool {
	addrs, err := iface.Addrs()
	if err != nil {
		return false
	}
	for _, addr := range addrs {
		if ipNet, ok := addr.(*net.IPNet); ok && ipNet.IP.To4() != nil {
			return true
		}
	}
	return false
}

// Start joins the SSDP multicast group on every active interface, answers
// M-SEARCH requests, and broadcasts periodic NOTIFYs.
func (a *Announcer) Start(ctx context.Context) error {
	a.refreshLocalNets()

	mcastAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", MulticastAddr, MulticastPort))
	if err != nil {
		return err
	}

	conns := a.openMulticastListeners(mcastAddr)
	if len(conns) == 0 {
		return fmt.Errorf("ssdp: could not join multicast group %s:%d on any interface", MulticastAddr, MulticastPort)
	}
	defer func() {
		for _, c := range conns {
			_ = c.Close()
		}
	}()

	a.logger.Info("ssdp announcer listening", "addr", mcastAddr.String(), "http_port", a.httpPort, "interfaces", len(conns))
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
	for _, conn := range conns {
		wg.Add(1)
		go func(c *net.UDPConn) {
			defer wg.Done()
			a.readLoop(ctx, c)
		}(conn)
	}
	wg.Wait()
	a.broadcastAll(mcastAddr, "ssdp:byebye")
	return nil
}

// readLoop answers M-SEARCH requests arriving on a single interface's socket
// until the context is canceled.
func (a *Announcer) readLoop(ctx context.Context, conn *net.UDPConn) {
	buf := make([]byte, 2048)
	for {
		if ctx.Err() != nil {
			return
		}
		_ = conn.SetReadDeadline(time.Now().Add(1 * time.Second))
		n, remoteAddr, err := conn.ReadFromUDP(buf)
		if err != nil {
			if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
				continue
			}
			if ctx.Err() != nil {
				return
			}
			a.logger.Warn("ssdp read error", "err", err)
			continue
		}
		a.handleDatagram(conn, buf[:n], remoteAddr)
	}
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
			v4 := ipNet.IP.To4()
			if v4 == nil || v4.IsLoopback() {
				continue
			}
			nets = append(nets, localIPv4{ip: v4, mask: ipNet.Mask})
		}
	}
	if len(nets) == 0 {
		for _, ipStr := range config.ActiveIPv4Addresses(a.blocked) {
			if ip := net.ParseIP(ipStr).To4(); ip != nil {
				nets = append(nets, localIPv4{ip: ip, mask: net.CIDRMask(24, 32)})
			}
		}
	}
	a.mu.Lock()
	a.localNets = nets
	a.mu.Unlock()
}

func (a *Announcer) selectLocalIPFor(remoteIP net.IP) string {
	a.mu.RLock()
	defer a.mu.RUnlock()
	v4 := remoteIP.To4()
	if v4 != nil {
		for _, ln := range a.localNets {
			if ln.ip.Mask(ln.mask).Equal(v4.Mask(ln.mask)) {
				return ln.ip.String()
			}
		}
	}
	if len(a.localNets) > 0 {
		return a.localNets[0].ip.String()
	}
	return ""
}
