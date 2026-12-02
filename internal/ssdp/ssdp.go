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

// Start joins the SSDP multicast group, answers M-SEARCH requests, and broadcasts periodic NOTIFYs.
func (a *Announcer) Start(ctx context.Context) error {
	a.refreshLocalNets()

	mcastAddr, err := net.ResolveUDPAddr("udp4", fmt.Sprintf("%s:%d", MulticastAddr, MulticastPort))
	if err != nil {
		return err
	}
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
