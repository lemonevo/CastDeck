package nva

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

const nirvanaControlSCPD = `<?xml version="1.0" encoding="UTF-8"?>
<scpd xmlns="urn:schemas-upnp-org:service-1-0">
  <specVersion><major>1</major><minor>0</minor></specVersion>
  <actionList>
    <action><name>GetAppInfo</name></action>
    <action><name>SetDanmakuSwitch</name></action>
    <action><name>SwitchQuality</name></action>
  </actionList>
  <serviceStateTable>
    <stateVariable sendEvents="no"><name>SignedIn</name><dataType>boolean</dataType><defaultValue>1</defaultValue></stateVariable>
    <stateVariable sendEvents="no"><name>DanmakuSwitch</name><dataType>boolean</dataType></stateVariable>
  </serviceStateTable>
</scpd>`

// Protocol implements the Bilibili NVA casting receiver over Go net/http + raw TCP hijack.
type Protocol struct {
	cfgStore   *config.Store
	configDir  string
	store      *state.Store
	renderer   renderer.Renderer
	logger     *slog.Logger
	httpClient *http.Client

	mu           sync.Mutex
	sessions     map[*session]struct{}
	lastPos      string
	lastDur      string
	lastSt       state.TransportState
	mediaPlaying bool
	playList     []EpisodeItem
	playIndex    int
}

type session struct {
	proto             *Protocol
	conn              net.Conn
	writeMu           sync.Mutex
	counter           uint32
	closed            bool
	danmakuOpen       bool
	danmakuSwitchSave bool
	danmakuCID        string
	aid               string
	oid               string
	cid               string
	epid              int
	seasonID          int
	roomID            int
	accessKey         string
	playURLType       int
	currentQn         int
	desireQn          int
	desireSpeed       float64
	title             string
	titleP            string
	qnSummary         QualitySummary
}

// NewProtocol creates a Bilibili NVA protocol receiver wired to state & renderer.
func NewProtocol(cfgStore *config.Store, configDir string, store *state.Store, r renderer.Renderer, logger *slog.Logger) *Protocol {
	if logger == nil {
		logger = slog.Default()
	}
	p := &Protocol{
		cfgStore:   cfgStore,
		configDir:  configDir,
		store:      store,
		renderer:   r,
		logger:     logger,
		httpClient: &http.Client{Timeout: 10 * time.Second},
		sessions:   make(map[*session]struct{}),
	}
	store.Subscribe(p.onStateChanged)
	return p
}

func (p *Protocol) Name() string                { return "Bilibili NVA" }
func (p *Protocol) Start(context.Context) error { return nil }
func (p *Protocol) Stop() error {
	p.mu.Lock()
	for s := range p.sessions {
		s.close()
	}
	p.sessions = make(map[*session]struct{})
	p.mu.Unlock()
	return nil
}

// RegisterRoutes mounts the Bilibili NirvanaControl SCPD, action/event endpoints, and NVA session hijack.
func (p *Protocol) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/dlna/NirvanaControl.xml", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
		_, _ = w.Write([]byte(nirvanaControlSCPD))
	})
	mux.HandleFunc("/NirvanaControl/action", p.handleNirvanaAction)
	mux.HandleFunc("/NirvanaControl/event", p.handleNirvanaEvent)
	mux.HandleFunc("/nva/", p.handleNVASession)
}

func (p *Protocol) handleNirvanaAction(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	action := strings.Trim(r.Header.Get("SOAPACTION"), `"`)
	if idx := strings.LastIndex(action, "#"); idx >= 0 {
		action = action[idx+1:]
	}
	if action == "" {
		action = "GetAppInfo"
	}
	var fields strings.Builder
	switch action {
	case "GetAppInfo":
		fields.WriteString(`<PackageName>com.xiaodianshi.tv.yst</PackageName><AppKey>0000000000000000</AppKey><Signature>0000000000000000</Signature><CurrentSignedIn>1</CurrentSignedIn>`)
	case "GetAccountInfo":
		fields.WriteString(`<VipInfo>0</VipInfo>`)
	}
	w.Header().Set("Content-Type", `text/xml; charset="utf-8"`)
	w.Header().Set("EXT", "")
	_, _ = fmt.Fprintf(w, `<s:Envelope xmlns:s="http://schemas.xmlsoap.org/soap/envelope/" s:encodingStyle="http://schemas.xmlsoap.org/soap/encoding/"><s:Body><u:%sResponse xmlns:u="urn:app-bilibili-com:service:NirvanaControl:3">%s</u:%sResponse></s:Body></s:Envelope>`, action, fields.String(), action)
}

func (p *Protocol) handleNirvanaEvent(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case "SUBSCRIBE":
		w.Header().Set("SID", "uuid:"+p.cfgStore.Get().USN)
		w.Header().Set("TIMEOUT", "Second-1800")
		w.WriteHeader(http.StatusOK)
	case "UNSUBSCRIBE":
		w.WriteHeader(http.StatusOK)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (p *Protocol) handleNVASession(w http.ResponseWriter, r *http.Request) {
	method := strings.ToUpper(r.Method)
	if method != "SETUP" && method != "RESTORE" && method != "STARTRESTORE" {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}
	conn, rw, err := hj.Hijack()
	if err != nil {
		p.logger.Warn("nva hijack failed", "err", err)
		return
	}
	// Echo the protocol token the client originally sent ("NVA/1.0" or "HTTP/1.0").
	// The listener records it in X-CastDeck-NVA-Protocol; fall back to a plain
	// HTTP/1.0 handshake for direct (non-listener) requests.
	protoLine := "HTTP/1.0 200 OK"
	if proto := strings.TrimSpace(r.Header.Get("X-CastDeck-NVA-Protocol")); strings.Contains(proto, "NVA") {
		protoLine = "NVA/1.0 200 OK"
	}
	p.logger.Info("nva session setup", "method", method, "path", r.URL.Path,
		"proto", r.Header.Get("X-CastDeck-NVA-Protocol"), "session", r.Header.Get("Session"), "reply", protoLine)
	resp := fmt.Sprintf("%s\r\nSession: %s\r\nUUID: %s\r\nNvaVersion: 1\r\nContent-Length: 0\r\n\r\n",
		protoLine, r.Header.Get("Session"), p.cfgStore.Get().USN)
	_, _ = rw.WriteString(resp)
	_ = rw.Flush()

	sess := &session{
		proto:             p,
		conn:              conn,
		danmakuOpen:       p.store.Snapshot().DisplaySubtitle,
		danmakuSwitchSave: true,
		desireSpeed:       1.0,
		playURLType:       1,
	}
	p.mu.Lock()
	p.sessions[sess] = struct{}{}
	p.mu.Unlock()

	go sess.run()
}

func (p *Protocol) broadcast(method string, payload any) {
	p.mu.Lock()
	list := make([]*session, 0, len(p.sessions))
	for s := range p.sessions {
		list = append(list, s)
	}
	p.mu.Unlock()
	for _, s := range list {
		s.sendCommand(method, payload)
	}
}

func (p *Protocol) onStateChanged(snap state.Snapshot) {
	p.mu.Lock()
	posChanged := snap.Position != p.lastPos || snap.Duration != p.lastDur
	stChanged := snap.TransportState != p.lastSt
	p.lastPos = snap.Position
	p.lastDur = snap.Duration
	p.lastSt = snap.TransportState
	sendPlaySuccess := false
	if stChanged {
		switch snap.TransportState {
		case state.StatePlaying:
			if !p.mediaPlaying {
				p.mediaPlaying = true
				sendPlaySuccess = true
			}
		case state.StateNoMediaPresent, state.StateStopped:
			p.mediaPlaying = false
		}
	}
	p.mu.Unlock()

	if posChanged {
		dur := parseClockSeconds(snap.Duration)
		if dur > 0 {
			p.broadcast("OnProgress", map[string]any{
				"duration": dur,
				"position": parseClockSeconds(snap.Position),
			})
		}
	}
	if stChanged {
		switch snap.TransportState {
		case state.StatePlaying:
			if sendPlaySuccess {
				p.broadcast("PLAY_SUCCESS", nil)
			}
			p.broadcast("OnPlayState", map[string]any{"playState": 4})
		case state.StatePausedPlayback:
			p.broadcast("OnPlayState", map[string]any{"playState": 5})
		case state.StateNoMediaPresent:
			p.broadcast("OnPlayState", map[string]any{"playState": 6})
			go p.playNextEpisode()
		case state.StateStopped:
			p.broadcast("OnPlayState", map[string]any{"playState": 7})
		}
	}
}

func (p *Protocol) playNextEpisode() {
	p.mu.Lock()
	p.playIndex++
	if p.playIndex >= len(p.playList) {
		p.mu.Unlock()
		return
	}
	nextEp := p.playList[p.playIndex]
	var active *session
	for s := range p.sessions {
		if !s.closed {
			active = s
			break
		}
	}
	p.mu.Unlock()

	if active == nil {
		return
	}
	active.cid = nextEp.CID
	active.aid = nextEp.AID
	active.oid = nextEp.AID
	if nextEp.EPID != 0 {
		active.epid = nextEp.EPID
		active.oid = strconv.Itoa(nextEp.EPID)
	}
	active.titleP = nextEp.Title

	res, err := FetchPlayURL(p.httpClient, PlayURLRequest{
		AccessKey:   active.accessKey,
		AID:         active.aid,
		OID:         active.oid,
		CID:         active.cid,
		PlayURLType: active.playURLType,
		DesireQn:    active.desireQn,
	})
	if err != nil {
		p.logger.Warn("nva auto-next playurl failed", "cid", active.cid, "err", err)
		return
	}
	active.currentQn = res.Quality.CurQn
	active.qnSummary = res.Quality
	active.playResolved(res.VideoURL, res.AudioURL, "0")
}

func (s *session) run() {
	defer func() {
		s.close()
		s.proto.mu.Lock()
		delete(s.proto.sessions, s)
		s.proto.mu.Unlock()
	}()

	stopPing := make(chan struct{})
	defer close(stopPing)
	go func() {
		ticker := time.NewTicker(1 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-stopPing:
				return
			case <-ticker.C:
				s.sendPing()
			}
		}
	}()

	var cache []byte
	buf := make([]byte, 4096)
	for {
		n, err := s.conn.Read(buf)
		if n > 0 {
			cache = append(cache, buf[:n]...)
			var frames []Frame
			frames, cache = ParseFrames(cache)
			for _, f := range frames {
				if f.Type == ByteSendCmd {
					s.handleCommand(f)
				}
			}
		}
		if err != nil {
			return
		}
	}
}

func (s *session) handleCommand(f Frame) {
	s.proto.logger.Info("nva command", "method", f.Method)
	switch f.Method {
	case "GetVolume":
		s.sendResponse(f.Counter, map[string]any{"volume": s.proto.store.Snapshot().Volume})
	case "SetVolume":
		if vol := intParam(f.Params, "volume", -1); vol >= 0 && vol <= 100 {
			_ = s.proto.renderer.SetVolume(vol)
		}
	case "Pause":
		s.sendResponse(f.Counter, nil)
		_ = s.proto.renderer.Pause()
	case "Resume":
		s.sendResponse(f.Counter, nil)
		_ = s.proto.renderer.Play()
	case "Stop":
		s.sendResponse(f.Counter, nil)
		_ = s.proto.renderer.StopPlayback()
	case "SwitchDanmaku":
		s.sendResponse(f.Counter, nil)
		open := boolParam(f.Params, "open", true)
		s.danmakuOpen = open
		_ = s.proto.renderer.SetSubtitleVisible(open)
		s.proto.store.Update(func(st *state.Snapshot) { st.DisplaySubtitle = open })
		s.proto.broadcast("OnDanmakuSwitch", map[string]any{"open": open})
	case "SwitchSpeed":
		spd := floatParam(f.Params, "speed", 1.0)
		if spd <= 0 {
			spd = 1.0
		}
		s.desireSpeed = spd
		_ = s.proto.renderer.SetSpeed(spd)
		_ = s.proto.renderer.ShowText(fmt.Sprintf("修改倍速：%.2gX", spd), 2000)
		s.proto.store.Update(func(st *state.Snapshot) { st.Speed = strconv.FormatFloat(spd, 'f', -1, 64) })
		s.proto.broadcast("SpeedChanged", map[string]any{
			"currSpeed":        spd,
			"supportSpeedList": []float64{0.5, 0.75, 1, 1.25, 1.5, 2},
		})
	case "Seek":
		s.sendResponse(f.Counter, nil)
		posSec := intParam(f.Params, "seekTs", 0)
		pos := fmt.Sprintf("%02d:%02d:%02d", posSec/3600, (posSec%3600)/60, posSec%60)
		_ = s.proto.renderer.Seek(pos)
	case "Play":
		s.sendResponse(f.Counter, nil)
		s.handlePlay(f.Params, "")
	case "PlayUrl":
		s.sendResponse(f.Counter, nil)
		rawURL := strParam(f.Params, "url")
		s.title = strParam(f.Params, "title")
		var inner map[string]any
		if u, err := url.Parse(rawURL); err == nil {
			if ext := u.Query().Get("nva_ext"); ext != "" {
				var wrapper struct {
					Content map[string]any `json:"content"`
				}
				if json.Unmarshal([]byte(ext), &wrapper) == nil && wrapper.Content != nil {
					inner = wrapper.Content
				}
			}
		}
		if inner == nil {
			inner = f.Params
		}
		s.handlePlay(inner, rawURL)
	case "SwitchQn":
		s.sendResponse(f.Counter, nil)
		qn := intParam(f.Params, "qn", intParam(f.Params, "quality", intParam(f.Params, "curQn", 0)))
		if qn == 0 || qn == s.currentQn {
			return
		}
		prev := s.currentQn
		s.desireQn = qn
		res, err := FetchPlayURL(s.proto.httpClient, PlayURLRequest{
			AccessKey:   s.accessKey,
			AID:         s.aid,
			OID:         s.oid,
			CID:         s.cid,
			PlayURLType: s.playURLType,
			DesireQn:    s.desireQn,
		})
		if err != nil {
			s.desireQn = prev
			s.currentQn = prev
			s.proto.broadcast("OnQnSwitch", s.qnSummary)
			_ = s.proto.renderer.ShowText("该画质不可用（可能需要登录 B 站或大会员）", 4000)
			return
		}
		s.currentQn = res.Quality.CurQn
		s.qnSummary = res.Quality
		s.playResolved(res.VideoURL, res.AudioURL, s.proto.store.Snapshot().Position)
	default:
		s.sendResponse(f.Counter, nil)
	}
}

func (s *session) handlePlay(params map[string]any, directURL string) {
	s.aid = strParam(params, "aid")
	s.oid = strParam(params, "oid")
	if s.oid == "" {
		s.oid = s.aid
	}
	s.cid = strParam(params, "cid")
	s.epid = intParam(params, "epId", 0)
	s.seasonID = intParam(params, "seasonId", 0)
	s.roomID = intParam(params, "roomId", 0)
	s.accessKey = strParam(params, "accessKey")
	s.desireQn = intParam(params, "userDesireQn", 80)
	s.currentQn = s.desireQn
	s.desireSpeed = floatParam(params, "userDesireSpeed", 1.0)
	s.danmakuSwitchSave = boolParam(params, "danmakuSwitchSave", true)
	if s.danmakuSwitchSave {
		s.danmakuOpen = s.proto.store.Snapshot().DisplaySubtitle
	}
	s.titleP = ""
	s.playURLType = 1
	if s.epid != 0 {
		s.oid = strconv.Itoa(s.epid)
		s.playURLType = 2
	}
	if s.roomID != 0 {
		s.oid = strconv.Itoa(s.roomID)
		s.playURLType = 4
	}
	start := strconv.Itoa(intParam(params, "seekTs", 0))

	if directURL != "" {
		s.playResolved(directURL, "", start)
		return
	}
	res, err := FetchPlayURL(s.proto.httpClient, PlayURLRequest{
		AccessKey:   s.accessKey,
		AID:         s.aid,
		OID:         s.oid,
		CID:         s.cid,
		PlayURLType: s.playURLType,
		DesireQn:    s.desireQn,
	})
	if err != nil {
		s.proto.logger.Warn("nva playurl failed", "err", err)
		return
	}
	s.currentQn = res.Quality.CurQn
	s.qnSummary = res.Quality
	s.playResolved(res.VideoURL, res.AudioURL, start)
}

func (s *session) playResolved(videoURL, audioURL, start string) {
	if videoURL == "" {
		return
	}
	s.proto.mu.Lock()
	s.proto.mediaPlaying = false
	s.proto.mu.Unlock()

	_ = s.proto.renderer.SetMediaURL(videoURL, start)
	if audioURL != "" {
		_ = s.proto.renderer.SetAudioFile(audioURL)
	}
	_ = s.proto.renderer.SetSpeed(s.desireSpeed)
	fullTitle := strings.TrimSpace(s.title + " " + s.titleP)
	if fullTitle != "" {
		_ = s.proto.renderer.SetMediaTitle(fullTitle)
	}

	contentType := 1
	if s.epid != 0 {
		contentType = 2
	}
	if s.roomID != 0 {
		contentType = 4
	}
	aidInt, _ := strconv.Atoi(s.aid)
	cidInt, _ := strconv.Atoi(s.cid)
	s.proto.broadcast("OnEpisodeSwitch", map[string]any{
		"playItem": map[string]any{
			"aid":         aidInt,
			"cid":         cidInt,
			"contentType": contentType,
			"epId":        s.epid,
			"seasonId":    s.seasonID,
		},
		"qnDesc": s.qnSummary,
		"title":  fullTitle,
	})
	s.proto.broadcast("OnPlayState", map[string]any{"playState": 3})
	s.proto.broadcast("OnQnSwitch", s.qnSummary)
	s.proto.broadcast("OnDanmakuSwitch", map[string]any{"open": s.danmakuOpen})

	if s.cid != "" && s.playURLType != 4 {
		go s.loadDanmakuAsync(s.cid)
		go s.loadVideoInfoAsync()
	}
}

func (s *session) loadVideoInfoAsync() {
	title, list, idx, err := FetchVideoInfo(s.proto.httpClient, s.epid, s.seasonID, s.oid, s.cid)
	if err != nil {
		s.proto.logger.Debug("nva fetch video info skipped", "err", err)
		return
	}
	if title != "" {
		s.title = title
	}
	if idx >= 0 && idx < len(list) {
		s.titleP = list[idx].Title
		if fullTitle := strings.TrimSpace(s.title + " " + s.titleP); fullTitle != "" {
			_ = s.proto.renderer.SetMediaTitle(fullTitle)
		}
	}
	s.proto.mu.Lock()
	s.proto.playList = list
	s.proto.playIndex = idx
	s.proto.mu.Unlock()
}

func (s *session) loadDanmakuAsync(cid string) {
	outPath := DanmakuFilePath(s.proto.configDir, cid)
	needDownload := s.danmakuCID != cid
	if !needDownload {
		if info, err := os.Stat(outPath); err != nil || info.Size() < 512 {
			needDownload = true
		}
	}
	if needDownload {
		if _, err := DownloadDanmaku(s.proto.httpClient, cid, outPath); err != nil {
			s.proto.logger.Warn("danmaku download failed", "cid", cid, "err", err)
			_ = s.proto.renderer.ShowText("弹幕加载失败", 3000)
			return
		}
		s.danmakuCID = cid
	}
	if info, err := os.Stat(outPath); err != nil || info.Size() < 512 {
		s.proto.logger.Info("no danmaku data for cid", "cid", cid)
		_ = s.proto.renderer.ShowText("该视频暂无弹幕", 3000)
		return
	}
	_ = s.proto.renderer.SetSubtitleFile(outPath, "弹幕")
	_ = s.proto.renderer.SetSubtitleVisible(s.danmakuOpen)
}

func (s *session) sendPing() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return
	}
	s.counter++
	_, _ = s.conn.Write(EncodePing(s.counter))
}

func (s *session) sendResponse(counter uint32, payload any) {
	raw, err := EncodeResponse(counter, payload)
	if err != nil {
		return
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !s.closed {
		_, _ = s.conn.Write(raw)
	}
}

func (s *session) sendCommand(method string, payload any) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if s.closed {
		return
	}
	s.counter++
	raw, err := EncodeCommand(s.counter, method, payload)
	if err == nil {
		_, _ = s.conn.Write(raw)
	}
}

func (s *session) close() {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !s.closed {
		s.closed = true
		_ = s.conn.Close()
	}
}

func parseClockSeconds(clock string) int {
	parts := strings.Split(strings.TrimSpace(clock), ":")
	if len(parts) < 3 {
		return 0
	}
	h, _ := strconv.Atoi(parts[0])
	m, _ := strconv.Atoi(parts[1])
	sec, _ := strconv.Atoi(parts[2])
	return h*3600 + m*60 + sec
}

func strParam(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	if v, ok := m[key]; ok && v != nil {
		return strings.TrimSpace(fmt.Sprint(v))
	}
	return ""
}

func intParam(m map[string]any, key string, def int) int {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int(x)
	case int:
		return x
	case string:
		if n, err := strconv.Atoi(strings.TrimSpace(x)); err == nil {
			return n
		}
	}
	return def
}

func floatParam(m map[string]any, key string, def float64) float64 {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case int:
		return float64(x)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f
		}
	}
	return def
}

func boolParam(m map[string]any, key string, def bool) bool {
	if m == nil {
		return def
	}
	v, ok := m[key]
	if !ok || v == nil {
		return def
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return !strings.EqualFold(strings.TrimSpace(x), "false") && strings.TrimSpace(x) != "0"
	case float64:
		return x != 0
	}
	return def
}
