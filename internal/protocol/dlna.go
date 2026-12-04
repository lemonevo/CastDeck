package protocol

import (
	"bytes"
	"context"
	"crypto/rand"
	"embed"
	"encoding/xml"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

//go:embed xml/AVTransport.xml xml/RenderingControl.xml xml/ConnectionManager.xml xml/SinkProtocolInfo.csv
var upnpAssets embed.FS

const (
	maxSOAPBodyBytes = 1024 * 1024
	nsAVTransport    = "urn:schemas-upnp-org:service:AVTransport:1"
	nsRenderingCtrl  = "urn:schemas-upnp-org:service:RenderingControl:1"
	nsConnManager    = "urn:schemas-upnp-org:service:ConnectionManager:1"
)

var (
	timeoutRegex  = regexp.MustCompile(`^Second-(\d+)$`)
	callbackRegex = regexp.MustCompile(`^<([^<>]+)>$`)
)

type subscriber struct {
	sid       string
	service   string
	callback  string
	expiresAt time.Time
	seq       int
}

// DLNAProtocol implements UPnP/DLNA MediaRenderer 1.0 SOAP actions & GENA events.
type DLNAProtocol struct {
	cfgStore *config.Store
	version  string
	store    *state.Store
	renderer renderer.Renderer
	logger   *slog.Logger

	sinkProtocolInfo string
	httpClient       *http.Client

	mu          sync.RWMutex
	subscribers map[string]*subscriber
	trackMeta   string
}

// NewDLNAProtocol creates a ready-to-register DLNA MediaRenderer protocol handler.
func NewDLNAProtocol(cfgStore *config.Store, version string, store *state.Store, r renderer.Renderer, logger *slog.Logger) *DLNAProtocol {
	if logger == nil {
		logger = slog.Default()
	}
	rawInfo, _ := upnpAssets.ReadFile("xml/SinkProtocolInfo.csv")
	p := &DLNAProtocol{
		cfgStore:         cfgStore,
		version:          version,
		store:            store,
		renderer:         r,
		logger:           logger,
		sinkProtocolInfo: strings.TrimSpace(string(rawInfo)),
		httpClient:       &http.Client{Timeout: 5 * time.Second},
		subscribers:      make(map[string]*subscriber),
	}
	store.Subscribe(func(snap state.Snapshot) {
		go p.notifySubscribers(snap)
	})
	return p
}

func (p *DLNAProtocol) Name() string                { return "DLNA" }
func (p *DLNAProtocol) Start(context.Context) error { return nil }
func (p *DLNAProtocol) Stop() error                 { return nil }

// RegisterRoutes mounts UPnP description, SCPD XMLs, SOAP actions, and GENA events.
func (p *DLNAProtocol) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/description.xml", p.handleDescription)
	mux.HandleFunc("/dlna/AVTransport.xml", p.serveEmbeddedXML("xml/AVTransport.xml"))
	mux.HandleFunc("/dlna/RenderingControl.xml", p.serveEmbeddedXML("xml/RenderingControl.xml"))
	mux.HandleFunc("/dlna/ConnectionManager.xml", p.serveEmbeddedXML("xml/ConnectionManager.xml"))

	mux.HandleFunc("/AVTransport/action", p.handleSOAPAction("AVTransport", nsAVTransport))
	mux.HandleFunc("/RenderingControl/action", p.handleSOAPAction("RenderingControl", nsRenderingCtrl))
	mux.HandleFunc("/ConnectionManager/action", p.handleSOAPAction("ConnectionManager", nsConnManager))

	mux.HandleFunc("/AVTransport/event", p.handleEvent("AVTransport"))
	mux.HandleFunc("/RenderingControl/event", p.handleEvent("RenderingControl"))
	mux.HandleFunc("/ConnectionManager/event", p.handleEvent("ConnectionManager"))
}

func (p *DLNAProtocol) serveEmbeddedXML(assetPath string) http.HandlerFunc {
	data, _ := upnpAssets.ReadFile(assetPath)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
		_, _ = w.Write(data)
	}
}

func (p *DLNAProtocol) handleDescription(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
	_, _ = w.Write(p.BuildDescriptionXML())
}

func isNVAEnabled(cfg *config.Settings) bool {
	if cfg == nil {
		return false
	}
	check := func(s string) bool {
		l := strings.ToLower(s)
		return strings.Contains(l, "bilibili") || strings.Contains(l, "nva") || strings.Contains(s, "哔哩哔哩")
	}
	if check(cfg.MacastProtocol) {
		return true
	}
	for _, ex := range cfg.ExtraProtocols {
		if check(ex) {
			return true
		}
	}
	return false
}

// BuildDescriptionXML renders the UPnP MediaRenderer device description document.
func (p *DLNAProtocol) BuildDescriptionXML() []byte {
	cfg := p.cfgStore.Get()
	friendly := html.EscapeString(cfg.DLNAFriendlyName)
	usn := html.EscapeString(cfg.USN)
	ver := html.EscapeString(p.version)
	manufacturer := "Macast contributors"
	modelDesc := "DLNA renderer with NVIDIA RTX Video support (Go)"
	modelName := "CastDeck"
	modelURL := ""
	headerExtra := ""
	serviceExtra := ""
	if isNVAEnabled(cfg) {
		// Present as a Bilibili TV ("我的小电视" / "云视听小电视") so the Bilibili
		// client recognises this receiver and offers the NVA (danmaku) casting
		// flow, mirroring the upstream Python NVA plugin's device description.
		friendly = html.EscapeString("我的小电视")
		manufacturer = "Bilibili Inc."
		modelDesc = html.EscapeString("云视听小电视")
		modelURL = "<modelURL>https://app.bilibili.com/</modelURL>"
		headerExtra = `
        <X_brandName>CastDeck</X_brandName>
        <hostVersion>25</hostVersion>
        <ottVersion>106400</ottVersion>
        <channelName>master</channelName>
        <capability>254</capability>`
		serviceExtra = `
            <service>
                <serviceType>urn:app-bilibili-com:service:NirvanaControl:3</serviceType>
                <serviceId>urn:app-bilibili-com:serviceId:NirvanaControl</serviceId>
                <controlURL>NirvanaControl/action</controlURL>
                <eventSubURL>NirvanaControl/event</eventSubURL>
                <SCPDURL>dlna/NirvanaControl.xml</SCPDURL>
            </service>`
	}
	return []byte(fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<root xmlns:dlna="urn:schemas-dlna-org:device-1-0" xmlns="urn:schemas-upnp-org:device-1-0">
    <specVersion>
        <major>1</major>
        <minor>0</minor>
    </specVersion>
    <device>
        <deviceType>urn:schemas-upnp-org:device:MediaRenderer:1</deviceType>
        <UDN>uuid:%s</UDN>
        <friendlyName>%s</friendlyName>
        <manufacturer>%s</manufacturer>
        <modelDescription>%s</modelDescription>
        <modelName>%s</modelName>%s
        <modelNumber>%s</modelNumber>
        <serialNumber>1024</serialNumber>
        <dlna:X_DLNADOC xmlns:dlna="urn:schemas-dlna-org:device-1-0">DMR-1.50</dlna:X_DLNADOC>%s
        <serviceList>
            <service>
                <serviceType>%s</serviceType>
                <serviceId>urn:upnp-org:serviceId:AVTransport</serviceId>
                <controlURL>AVTransport/action</controlURL>
                <eventSubURL>AVTransport/event</eventSubURL>
                <SCPDURL>dlna/AVTransport.xml</SCPDURL>
            </service>
            <service>
                <serviceType>%s</serviceType>
                <serviceId>urn:upnp-org:serviceId:RenderingControl</serviceId>
                <controlURL>RenderingControl/action</controlURL>
                <eventSubURL>RenderingControl/event</eventSubURL>
                <SCPDURL>dlna/RenderingControl.xml</SCPDURL>
            </service>
            <service>
                <serviceType>%s</serviceType>
                <serviceId>urn:upnp-org:serviceId:ConnectionManager</serviceId>
                <controlURL>ConnectionManager/action</controlURL>
                <eventSubURL>ConnectionManager/event</eventSubURL>
                <SCPDURL>dlna/ConnectionManager.xml</SCPDURL>
            </service>%s
        </serviceList>
    </device>
</root>`, usn, friendly, manufacturer, modelDesc, modelName, modelURL, ver, headerExtra, nsAVTransport, nsRenderingCtrl, nsConnManager, serviceExtra))
}

func (p *DLNAProtocol) handleSOAPAction(service, namespace string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, maxSOAPBodyBytes+1))
		if err != nil {
			http.Error(w, "Failed to read SOAP body", http.StatusBadRequest)
			return
		}
		if len(body) == 0 || len(body) > maxSOAPBodyBytes {
			http.Error(w, "Invalid SOAP request size", http.StatusRequestEntityTooLarge)
			return
		}
		action, params, err := ParseSOAPRequest(body)
		if err != nil {
			http.Error(w, "Invalid SOAP envelope", http.StatusBadRequest)
			return
		}
		fields, err := p.dispatchAction(service, action, params)
		if err != nil {
			p.logger.Warn("soap action failed", "service", service, "action", action, "err", err)
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/xml; charset=\"utf-8\"")
		w.Header().Set("EXT", "")
		_, _ = w.Write(BuildSOAPResponse(namespace, action, fields))
	}
}

// ParseSOAPRequest extracts the SOAP action local name and its flat child arguments.
func ParseSOAPRequest(raw []byte) (string, map[string]string, error) {
	dec := xml.NewDecoder(bytes.NewReader(raw))
	inBody := false
	action := ""
	params := map[string]string{}

	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			continue
		}
		if !inBody {
			if se.Name.Local == "Body" {
				inBody = true
			}
			continue
		}
		if action == "" {
			action = se.Name.Local
			for {
				inner, err := dec.Token()
				if err != nil {
					return "", nil, err
				}
				switch v := inner.(type) {
				case xml.StartElement:
					var text string
					if err := dec.DecodeElement(&text, &v); err != nil {
						return "", nil, err
					}
					params[v.Name.Local] = text
				case xml.EndElement:
					if v.Name.Local == action {
						return action, params, nil
					}
				}
			}
		}
	}
	if action == "" {
		return "", nil, fmt.Errorf("missing SOAP action")
	}
	return action, params, nil
}

// BuildSOAPResponse serializes a UPnP SOAP response envelope.
func BuildSOAPResponse(namespace, action string, fields [][2]string) []byte {
	var b strings.Builder
	b.WriteString(`<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/">`)
	b.WriteString(`<s:Body>`)
	b.WriteString(fmt.Sprintf(`<u:%sResponse xmlns:u="%s">`, action, namespace))
	for _, kv := range fields {
		b.WriteString(fmt.Sprintf(`<%s>%s</%s>`, kv[0], escapeXMLText(kv[1]), kv[0]))
	}
	b.WriteString(fmt.Sprintf(`</u:%sResponse></s:Body></s:Envelope>`, action))
	return []byte(b.String())
}

func (p *DLNAProtocol) dispatchAction(service, action string, params map[string]string) ([][2]string, error) {
	snap := p.store.Snapshot()
	switch service + "_" + action {
	case "AVTransport_SetAVTransportURI":
		uri := strings.TrimSpace(params["CurrentURI"])
		meta := params["CurrentURIMetaData"]
		title := extractDIDLTitle(meta)
		if title == "" {
			title = p.cfgStore.Get().DLNAFriendlyName
		}
		p.mu.Lock()
		p.trackMeta = meta
		p.mu.Unlock()
		if err := p.renderer.SetMediaURL(uri, "0"); err != nil {
			return nil, err
		}
		_ = p.renderer.SetMediaTitle(title)
		_ = p.renderer.Play()
		p.store.Update(func(s *state.Snapshot) {
			s.URL = uri
			s.Title = title
			s.Position = "00:00:00"
			s.TransportState = state.StatePlaying
			s.TransportStatus = "OK"
		})
		return nil, nil

	case "AVTransport_Play":
		if err := p.renderer.Play(); err != nil {
			return nil, err
		}
		p.store.Update(func(s *state.Snapshot) {
			s.TransportState = state.StatePlaying
			s.TransportStatus = "OK"
		})
		return nil, nil

	case "AVTransport_Pause":
		if err := p.renderer.Pause(); err != nil {
			return nil, err
		}
		p.store.Update(func(s *state.Snapshot) { s.TransportState = state.StatePausedPlayback })
		return nil, nil

	case "AVTransport_Stop":
		if err := p.renderer.StopPlayback(); err != nil {
			return nil, err
		}
		p.store.Update(func(s *state.Snapshot) { s.TransportState = state.StateStopped })
		return nil, nil

	case "AVTransport_Seek":
		target := strings.TrimSpace(params["Target"])
		if err := p.renderer.Seek(target); err != nil {
			return nil, err
		}
		p.store.Update(func(s *state.Snapshot) { s.Position = target })
		return nil, nil

	case "AVTransport_GetTransportInfo":
		return [][2]string{
			{"CurrentTransportState", string(snap.TransportState)},
			{"CurrentTransportStatus", snap.TransportStatus},
			{"CurrentSpeed", snap.Speed},
		}, nil

	case "AVTransport_GetPositionInfo":
		p.mu.RLock()
		meta := p.trackMeta
		p.mu.RUnlock()
		return [][2]string{
			{"Track", "1"},
			{"TrackDuration", snap.Duration},
			{"TrackMetaData", meta},
			{"TrackURI", snap.URL},
			{"RelTime", snap.Position},
			{"AbsTime", snap.Position},
			{"RelCount", "2147483647"},
			{"AbsCount", "2147483647"},
		}, nil

	case "AVTransport_GetMediaInfo":
		p.mu.RLock()
		meta := p.trackMeta
		p.mu.RUnlock()
		return [][2]string{
			{"NrTracks", "1"},
			{"MediaDuration", snap.Duration},
			{"CurrentURI", snap.URL},
			{"CurrentURIMetaData", meta},
			{"NextURI", ""},
			{"NextURIMetaData", ""},
			{"PlayMedium", "NETWORK"},
			{"RecordMedium", "NOT_IMPLEMENTED"},
			{"WriteStatus", "NOT_IMPLEMENTED"},
		}, nil

	case "AVTransport_GetDeviceCapabilities":
		return [][2]string{
			{"PlayMedia", "NETWORK"},
			{"RecMedia", "NOT_IMPLEMENTED"},
			{"RecQualityModes", "NOT_IMPLEMENTED"},
		}, nil

	case "AVTransport_GetTransportSettings":
		return [][2]string{
			{"PlayMode", "NORMAL"},
			{"RecQualityMode", "NOT_IMPLEMENTED"},
		}, nil

	case "AVTransport_GetCurrentTransportActions":
		return [][2]string{
			{"Actions", "Play,Stop,Pause,Seek"},
		}, nil

	case "RenderingControl_GetVolume":
		return [][2]string{{"CurrentVolume", strconv.Itoa(snap.Volume)}}, nil

	case "RenderingControl_SetVolume":
		vol, err := strconv.Atoi(strings.TrimSpace(params["DesiredVolume"]))
		if err != nil {
			return nil, fmt.Errorf("invalid DesiredVolume")
		}
		if err := p.renderer.SetVolume(vol); err != nil {
			return nil, err
		}
		return nil, nil

	case "RenderingControl_GetMute":
		val := "0"
		if snap.Mute {
			val = "1"
		}
		return [][2]string{{"CurrentMute", val}}, nil

	case "RenderingControl_SetMute":
		raw := strings.TrimSpace(params["DesiredMute"])
		muted := raw != "0" && !strings.EqualFold(raw, "false")
		if err := p.renderer.SetMute(muted); err != nil {
			return nil, err
		}
		return nil, nil

	case "ConnectionManager_GetProtocolInfo":
		return [][2]string{
			{"Source", ""},
			{"Sink", p.sinkProtocolInfo},
		}, nil

	case "ConnectionManager_GetCurrentConnectionIDs":
		return [][2]string{{"ConnectionIDs", "0"}}, nil

	case "ConnectionManager_GetCurrentConnectionInfo":
		return [][2]string{
			{"RcsID", "0"},
			{"AVTransportID", "0"},
			{"ProtocolInfo", ""},
			{"PeerConnectionManager", ""},
			{"PeerConnectionID", "-1"},
			{"Direction", "Input"},
			{"Status", "OK"},
		}, nil

	default:
		return nil, nil
	}
}

func (p *DLNAProtocol) handleEvent(service string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case "SUBSCRIBE":
			timeoutSec := 1800
			if rawTimeout := strings.TrimSpace(r.Header.Get("TIMEOUT")); rawTimeout != "" {
				m := timeoutRegex.FindStringSubmatch(rawTimeout)
				if m == nil {
					http.Error(w, "Invalid TIMEOUT", http.StatusPreconditionFailed)
					return
				}
				v, err := strconv.Atoi(m[1])
				if err != nil || v < 1 || v > 86400 {
					http.Error(w, "Invalid TIMEOUT", http.StatusPreconditionFailed)
					return
				}
				timeoutSec = v
			}

			if sid := strings.TrimSpace(r.Header.Get("SID")); sid != "" {
				p.mu.Lock()
				sub, ok := p.subscribers[sid]
				if ok {
					sub.expiresAt = time.Now().Add(time.Duration(timeoutSec) * time.Second)
				}
				p.mu.Unlock()
				if !ok {
					http.Error(w, "Unknown SID", http.StatusPreconditionFailed)
					return
				}
				w.Header().Set("SID", sid)
				w.Header().Set("TIMEOUT", fmt.Sprintf("Second-%d", timeoutSec))
				w.WriteHeader(http.StatusOK)
				return
			}

			rawCB := strings.TrimSpace(r.Header.Get("CALLBACK"))
			cbMatch := callbackRegex.FindStringSubmatch(rawCB)
			if cbMatch == nil || !CallbackMatchesRemote(cbMatch[1], r.RemoteAddr) {
				http.Error(w, "Invalid CALLBACK", http.StatusPreconditionFailed)
				return
			}

			sid := "uuid:" + randomUUID()
			sub := &subscriber{
				sid:       sid,
				service:   service,
				callback:  cbMatch[1],
				expiresAt: time.Now().Add(time.Duration(timeoutSec) * time.Second),
			}
			p.mu.Lock()
			p.subscribers[sid] = sub
			p.mu.Unlock()

			w.Header().Set("SID", sid)
			w.Header().Set("TIMEOUT", fmt.Sprintf("Second-%d", timeoutSec))
			w.WriteHeader(http.StatusOK)

			snap := p.store.Snapshot()
			go p.sendGENANotify(sub, snap)

		case "UNSUBSCRIBE":
			sid := strings.TrimSpace(r.Header.Get("SID"))
			p.mu.Lock()
			_, ok := p.subscribers[sid]
			delete(p.subscribers, sid)
			p.mu.Unlock()
			if !ok {
				http.Error(w, "Unknown SID", http.StatusPreconditionFailed)
				return
			}
			w.WriteHeader(http.StatusOK)

		default:
			http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		}
	}
}

// CallbackMatchesRemote restricts UPnP GENA callbacks to the subscribing client IP (SSRF protection).
func CallbackMatchesRemote(callbackURL, remoteAddr string) bool {
	u, err := url.Parse(callbackURL)
	if err != nil || u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return false
	}
	cbIP := net.ParseIP(u.Hostname())
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	remIP := net.ParseIP(strings.Trim(host, "[]"))
	return cbIP != nil && remIP != nil && cbIP.Equal(remIP)
}

func (p *DLNAProtocol) notifySubscribers(snap state.Snapshot) {
	now := time.Now()
	p.mu.Lock()
	var active []*subscriber
	for sid, sub := range p.subscribers {
		if now.After(sub.expiresAt) {
			delete(p.subscribers, sid)
			continue
		}
		active = append(active, sub)
	}
	p.mu.Unlock()

	for _, sub := range active {
		p.sendGENANotify(sub, snap)
	}
}

func (p *DLNAProtocol) sendGENANotify(sub *subscriber, snap state.Snapshot) {
	p.mu.Lock()
	seq := sub.seq
	sub.seq++
	p.mu.Unlock()

	var inner string
	switch sub.service {
	case "RenderingControl":
		mute := "0"
		if snap.Mute {
			mute = "1"
		}
		inner = fmt.Sprintf(`<Event xmlns="urn:schemas-upnp-org:metadata-1-0/RCS/"><InstanceID val="0"><Volume val="%d"/><Mute val="%s"/></InstanceID></Event>`, snap.Volume, mute)
	default:
		inner = fmt.Sprintf(`<Event xmlns="urn:schemas-upnp-org:metadata-1-0/AVT/"><InstanceID val="0"><TransportState val="%s"/><TransportStatus val="%s"/><CurrentTrackDuration val="%s"/></InstanceID></Event>`,
			escapeXMLText(string(snap.TransportState)),
			escapeXMLText(snap.TransportStatus),
			escapeXMLText(snap.Duration),
		)
	}
	body := fmt.Sprintf(`<e:propertyset xmlns:e="urn:schemas-upnp-org:event-1-0"><e:property><LastChange>%s</LastChange></e:property></e:propertyset>`, escapeXMLText(inner))

	req, err := http.NewRequest("NOTIFY", sub.callback, strings.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", `text/xml; charset="utf-8"`)
	req.Header.Set("NT", "upnp:event")
	req.Header.Set("NTS", "upnp:propchange")
	req.Header.Set("SID", sub.sid)
	req.Header.Set("SEQ", strconv.Itoa(seq))
	resp, err := p.httpClient.Do(req)
	if err == nil && resp != nil {
		_ = resp.Body.Close()
	}
}

func extractDIDLTitle(metadata string) string {
	if strings.TrimSpace(metadata) == "" {
		return ""
	}
	dec := xml.NewDecoder(strings.NewReader(metadata))
	for {
		tok, err := dec.Token()
		if err != nil {
			return ""
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "title" {
			var title string
			if err := dec.DecodeElement(&title, &se); err == nil {
				return strings.TrimSpace(title)
			}
			return ""
		}
	}
}

func escapeXMLText(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

func randomUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
