package pluginrpc

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"castdeck/internal/procutil"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

// Message is a single JSON-Lines frame exchanged over stdin/stdout between host and plugin.
type Message struct {
	ID       uint64          `json:"id,omitempty"`
	Method   string          `json:"method,omitempty"`
	Params   json.RawMessage `json:"params,omitempty"`
	OK       *bool           `json:"ok,omitempty"`
	Error    string          `json:"error,omitempty"`
	Event    string          `json:"event,omitempty"`
	Port     int             `json:"port,omitempty"`
	Snapshot *state.Snapshot `json:"snapshot,omitempty"`
}

// ServeRenderer runs inside a renderer plugin subprocess, reading RPC calls from
// stdin, executing them on r, and streaming state.Store snapshots to stdout.
func ServeRenderer(ctx context.Context, r renderer.Renderer, store *state.Store) error {
	if err := r.Start(ctx); err != nil {
		return err
	}
	defer func() { _ = r.Stop() }()

	var writeMu sync.Mutex
	enc := json.NewEncoder(os.Stdout)
	send := func(msg Message) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = enc.Encode(msg)
	}

	if store != nil {
		store.Subscribe(func(snap state.Snapshot) {
			cp := snap
			send(Message{Event: "state", Snapshot: &cp})
		})
	}
	send(Message{Event: "ready"})

	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req Message
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		err := dispatchRendererCall(r, req.Method, req.Params)
		ok := err == nil
		resp := Message{ID: req.ID, OK: &ok}
		if err != nil {
			resp.Error = err.Error()
		}
		send(resp)
	}
	return scanner.Err()
}

func dispatchRendererCall(r renderer.Renderer, method string, raw json.RawMessage) error {
	switch method {
	case "SetMediaURL":
		var p struct {
			URL   string `json:"url"`
			Start string `json:"start"`
		}
		if err := json.Unmarshal(raw, &p); err != nil {
			return err
		}
		return r.SetMediaURL(p.URL, p.Start)
	case "SetMediaTitle":
		var p struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetMediaTitle(p.Title)
	case "Play":
		return r.Play()
	case "Pause":
		return r.Pause()
	case "StopPlayback":
		return r.StopPlayback()
	case "Seek":
		var p struct {
			Position string `json:"position"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.Seek(p.Position)
	case "SetVolume":
		var p struct {
			Volume int `json:"volume"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetVolume(p.Volume)
	case "SetMute":
		var p struct {
			Mute bool `json:"mute"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetMute(p.Mute)
	case "SetSpeed":
		var p struct {
			Speed float64 `json:"speed"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetSpeed(p.Speed)
	case "SetAudioFile":
		var p struct {
			URL string `json:"url"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetAudioFile(p.URL)
	case "SetSubtitleFile":
		var p struct {
			Path  string `json:"path"`
			Title string `json:"title"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetSubtitleFile(p.Path, p.Title)
	case "SetSubtitleVisible":
		var p struct {
			Visible bool `json:"visible"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.SetSubtitleVisible(p.Visible)
	case "ShowText":
		var p struct {
			Text       string `json:"text"`
			DurationMS int    `json:"duration_ms"`
		}
		_ = json.Unmarshal(raw, &p)
		return r.ShowText(p.Text, p.DurationMS)
	default:
		return fmt.Errorf("unknown renderer method %q", method)
	}
}

// RemoteRenderer implements renderer.Renderer in the host process by spawning a
// downloaded renderer plugin binary and communicating over stdin/stdout JSON-Lines.
type RemoteRenderer struct {
	name    string
	binPath string
	cfgPath string
	cfgDir  string
	mpvBin  string
	store   *state.Store
	logger  *slog.Logger

	mu      sync.Mutex
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	pending map[uint64]chan Message
	nextID  atomic.Uint64
	started bool
}

// NewRemoteRenderer creates a host-side proxy for an installed renderer plugin binary.
func NewRemoteRenderer(name, binPath, cfgPath, cfgDir, mpvBin string, store *state.Store, logger *slog.Logger) *RemoteRenderer {
	if logger == nil {
		logger = slog.Default()
	}
	return &RemoteRenderer{
		name:    name,
		binPath: binPath,
		cfgPath: cfgPath,
		cfgDir:  cfgDir,
		mpvBin:  mpvBin,
		store:   store,
		logger:  logger,
		pending: make(map[uint64]chan Message),
	}
}

func (r *RemoteRenderer) Name() string { return r.name }

func (r *RemoteRenderer) Start(ctx context.Context) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.started {
		return nil
	}
	args := []string{}
	if r.cfgPath != "" {
		args = append(args, "-config", r.cfgPath)
	}
	if r.cfgDir != "" {
		args = append(args, "-config-dir", r.cfgDir)
	}
	if r.mpvBin != "" {
		args = append(args, "-mpv", r.mpvBin)
	}
	cmd := exec.CommandContext(ctx, r.binPath, args...)
	procutil.HideWindow(cmd)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start renderer plugin %s: %w", r.name, err)
	}
	r.cmd = cmd
	r.stdin = stdin
	r.started = true

	readyCh := make(chan struct{}, 1)
	go r.readLoop(stdout, readyCh)

	select {
	case <-readyCh:
		return nil
	case <-time.After(5 * time.Second):
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *RemoteRenderer) readLoop(stdout io.Reader, readyCh chan<- struct{}) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	sentReady := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.Event == "ready" && !sentReady {
			sentReady = true
			select {
			case readyCh <- struct{}{}:
			default:
			}
			continue
		}
		if msg.Event == "state" && msg.Snapshot != nil && r.store != nil {
			snap := *msg.Snapshot
			r.store.Update(func(s *state.Snapshot) {
				*s = snap
			})
			continue
		}
		if msg.ID != 0 {
			r.mu.Lock()
			ch, ok := r.pending[msg.ID]
			if ok {
				delete(r.pending, msg.ID)
			}
			r.mu.Unlock()
			if ok {
				ch <- msg
			}
		}
	}
	r.mu.Lock()
	for id, ch := range r.pending {
		ok := false
		ch <- Message{ID: id, OK: &ok, Error: "renderer plugin exited"}
		delete(r.pending, id)
	}
	r.mu.Unlock()
}

func (r *RemoteRenderer) Stop() error {
	r.mu.Lock()
	cmd := r.cmd
	stdin := r.stdin
	r.cmd = nil
	r.stdin = nil
	r.started = false
	r.mu.Unlock()
	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return nil
}

func (r *RemoteRenderer) call(method string, params any) error {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	id := r.nextID.Add(1)
	ch := make(chan Message, 1)

	r.mu.Lock()
	if !r.started || r.stdin == nil {
		r.mu.Unlock()
		return errors.New("renderer plugin not running")
	}
	r.pending[id] = ch
	line, err := json.Marshal(Message{ID: id, Method: method, Params: raw})
	if err == nil {
		_, err = r.stdin.Write(append(line, '\n'))
	}
	if err != nil {
		delete(r.pending, id)
		r.mu.Unlock()
		return err
	}
	r.mu.Unlock()

	select {
	case resp := <-ch:
		if resp.OK != nil && !*resp.OK {
			return errors.New(resp.Error)
		}
		return nil
	case <-time.After(10 * time.Second):
		r.mu.Lock()
		delete(r.pending, id)
		r.mu.Unlock()
		return fmt.Errorf("renderer plugin call %s timed out", method)
	}
}

func (r *RemoteRenderer) SetMediaURL(u, start string) error {
	return r.call("SetMediaURL", map[string]any{"url": u, "start": start})
}
func (r *RemoteRenderer) SetMediaTitle(title string) error {
	return r.call("SetMediaTitle", map[string]any{"title": title})
}
func (r *RemoteRenderer) Play() error         { return r.call("Play", nil) }
func (r *RemoteRenderer) Pause() error        { return r.call("Pause", nil) }
func (r *RemoteRenderer) StopPlayback() error { return r.call("StopPlayback", nil) }
func (r *RemoteRenderer) Seek(pos string) error {
	return r.call("Seek", map[string]any{"position": pos})
}
func (r *RemoteRenderer) SetVolume(vol int) error {
	return r.call("SetVolume", map[string]any{"volume": vol})
}
func (r *RemoteRenderer) SetMute(mute bool) error {
	return r.call("SetMute", map[string]any{"mute": mute})
}
func (r *RemoteRenderer) SetSpeed(speed float64) error {
	return r.call("SetSpeed", map[string]any{"speed": speed})
}
func (r *RemoteRenderer) SetAudioFile(u string) error {
	return r.call("SetAudioFile", map[string]any{"url": u})
}
func (r *RemoteRenderer) SetSubtitleFile(path, title string) error {
	return r.call("SetSubtitleFile", map[string]any{"path": path, "title": title})
}
func (r *RemoteRenderer) SetSubtitleVisible(visible bool) error {
	return r.call("SetSubtitleVisible", map[string]any{"visible": visible})
}
func (r *RemoteRenderer) ShowText(text string, durationMS int) error {
	return r.call("ShowText", map[string]any{"text": text, "duration_ms": durationMS})
}

// HostRendererClient runs inside a protocol plugin subprocess (such as Bilibili NVA)
// and forwards renderer calls to the host process over stdout JSON-Lines.
type HostRendererClient struct {
	writeMu sync.Mutex
	enc     *json.Encoder
}

// NewHostRendererClient creates a renderer.Renderer backed by stdout JSON-Lines to the host.
func NewHostRendererClient(w io.Writer) *HostRendererClient {
	return &HostRendererClient{enc: json.NewEncoder(w)}
}

// SendReady notifies the host that the protocol plugin HTTP server is listening on port.
func (c *HostRendererClient) SendReady(port int) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	_ = c.enc.Encode(Message{Event: "ready", Port: port})
}

func (c *HostRendererClient) sendCall(method string, params any) error {
	var raw json.RawMessage
	if params != nil {
		b, err := json.Marshal(params)
		if err != nil {
			return err
		}
		raw = b
	}
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.enc.Encode(Message{Method: method, Params: raw})
}

func (c *HostRendererClient) Name() string                { return "HostRenderer" }
func (c *HostRendererClient) Start(context.Context) error { return nil }
func (c *HostRendererClient) Stop() error                 { return nil }
func (c *HostRendererClient) SetMediaURL(u, s string) error {
	return c.sendCall("SetMediaURL", map[string]any{"url": u, "start": s})
}
func (c *HostRendererClient) SetMediaTitle(t string) error {
	return c.sendCall("SetMediaTitle", map[string]any{"title": t})
}
func (c *HostRendererClient) Play() error         { return c.sendCall("Play", nil) }
func (c *HostRendererClient) Pause() error        { return c.sendCall("Pause", nil) }
func (c *HostRendererClient) StopPlayback() error { return c.sendCall("StopPlayback", nil) }
func (c *HostRendererClient) Seek(pos string) error {
	return c.sendCall("Seek", map[string]any{"position": pos})
}
func (c *HostRendererClient) SetVolume(v int) error {
	return c.sendCall("SetVolume", map[string]any{"volume": v})
}
func (c *HostRendererClient) SetMute(m bool) error {
	return c.sendCall("SetMute", map[string]any{"mute": m})
}
func (c *HostRendererClient) SetSpeed(s float64) error {
	return c.sendCall("SetSpeed", map[string]any{"speed": s})
}
func (c *HostRendererClient) SetAudioFile(u string) error {
	return c.sendCall("SetAudioFile", map[string]any{"url": u})
}
func (c *HostRendererClient) SetSubtitleFile(p, t string) error {
	return c.sendCall("SetSubtitleFile", map[string]any{"path": p, "title": t})
}
func (c *HostRendererClient) SetSubtitleVisible(v bool) error {
	return c.sendCall("SetSubtitleVisible", map[string]any{"visible": v})
}
func (c *HostRendererClient) ShowText(text string, ms int) error {
	return c.sendCall("ShowText", map[string]any{"text": text, "duration_ms": ms})
}

// ReadHostStateLoop runs inside a protocol plugin subprocess to apply state snapshots pushed by the host.
func ReadHostStateLoop(r io.Reader, store *state.Store) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.Event == "state" && msg.Snapshot != nil && store != nil {
			snap := *msg.Snapshot
			store.Update(func(s *state.Snapshot) {
				*s = snap
			})
		}
	}
}

// NVAProxy implements protocol.HTTPProtocol in the host process, forwarding
// /dlna/NirvanaControl.xml, /NirvanaControl/*, and raw hijacked /nva/ TCP sessions
// to an installed castdeck-plugin-bilibili subprocess.
type NVAProxy struct {
	renderer renderer.Renderer
	store    *state.Store
	logger   *slog.Logger

	mu      sync.RWMutex
	port    int
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	writeMu sync.Mutex
}

// NewNVAProxy creates a host-side proxy for the Bilibili NVA protocol plugin.
func NewNVAProxy(r renderer.Renderer, store *state.Store, logger *slog.Logger) *NVAProxy {
	if logger == nil {
		logger = slog.Default()
	}
	p := &NVAProxy{
		renderer: r,
		store:    store,
		logger:   logger,
	}
	if store != nil {
		store.Subscribe(p.pushState)
	}
	return p
}

func (p *NVAProxy) Name() string                { return "Bilibili NVA Proxy" }
func (p *NVAProxy) Start(context.Context) error { return nil }

// StartPlugin spawns the installed Bilibili NVA plugin binary and waits for its loopback port.
func (p *NVAProxy) StartPlugin(ctx context.Context, binPath, cfgPath, cfgDir string) error {
	_ = p.Stop()

	args := []string{}
	if cfgPath != "" {
		args = append(args, "-config", cfgPath)
	}
	if cfgDir != "" {
		args = append(args, "-config-dir", cfgDir)
	}
	cmd := exec.CommandContext(ctx, binPath, args...)
	procutil.HideWindow(cmd)
	cmd.Stderr = os.Stderr
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		_ = stdin.Close()
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("start bilibili plugin: %w", err)
	}

	readyCh := make(chan int, 1)
	go p.readPluginOutput(stdout, readyCh)

	var port int
	select {
	case port = <-readyCh:
	case <-time.After(5 * time.Second):
		_ = cmd.Process.Kill()
		return errors.New("bilibili plugin did not report ready port in time")
	case <-ctx.Done():
		_ = cmd.Process.Kill()
		return ctx.Err()
	}

	p.mu.Lock()
	p.cmd = cmd
	p.stdin = stdin
	p.port = port
	p.mu.Unlock()

	if p.store != nil {
		p.pushState(p.store.Snapshot())
	}
	p.logger.Info("bilibili nva plugin started", "port", port, "bin", binPath)
	return nil
}

func (p *NVAProxy) readPluginOutput(stdout io.Reader, readyCh chan<- int) {
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	sentReady := false
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var msg Message
		if err := json.Unmarshal([]byte(line), &msg); err != nil {
			continue
		}
		if msg.Event == "ready" && msg.Port > 0 && !sentReady {
			sentReady = true
			readyCh <- msg.Port
			continue
		}
		if msg.Method != "" && p.renderer != nil {
			if err := dispatchRendererCall(p.renderer, msg.Method, msg.Params); err != nil {
				p.logger.Debug("nva plugin renderer call failed", "method", msg.Method, "err", err)
			}
		}
	}
}

func (p *NVAProxy) pushState(snap state.Snapshot) {
	p.mu.RLock()
	stdin := p.stdin
	p.mu.RUnlock()
	if stdin == nil {
		return
	}
	cp := snap
	b, err := json.Marshal(Message{Event: "state", Snapshot: &cp})
	if err != nil {
		return
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()
	_, _ = stdin.Write(append(b, '\n'))
}

// Stop terminates the running Bilibili NVA plugin subprocess if any.
func (p *NVAProxy) Stop() error {
	p.mu.Lock()
	cmd := p.cmd
	stdin := p.stdin
	p.cmd = nil
	p.stdin = nil
	p.port = 0
	p.mu.Unlock()

	if stdin != nil {
		_ = stdin.Close()
	}
	if cmd != nil && cmd.Process != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	}
	return nil
}

// RegisterRoutes mounts the NirvanaControl and /nva/ proxy routes on the host HTTP server.
func (p *NVAProxy) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/dlna/NirvanaControl.xml", p.proxyHTTP)
	mux.HandleFunc("/NirvanaControl/action", p.proxyHTTP)
	mux.HandleFunc("/NirvanaControl/event", p.proxyHTTP)
	mux.HandleFunc("/nva/", p.proxyNVAHijack)
}

func (p *NVAProxy) activePort() int {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.port
}

func (p *NVAProxy) proxyHTTP(w http.ResponseWriter, r *http.Request) {
	port := p.activePort()
	if port == 0 {
		http.Error(w, "Bilibili NVA plugin is not installed or enabled", http.StatusNotFound)
		return
	}
	targetURL := (&url.URL{
		Scheme:   "http",
		Host:     fmt.Sprintf("127.0.0.1:%d", port),
		Path:     r.URL.Path,
		RawQuery: r.URL.RawQuery,
	}).String()
	req, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, r.Body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadGateway)
		return
	}
	for k, vals := range r.Header {
		for _, v := range vals {
			req.Header.Add(k, v)
		}
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		http.Error(w, "Bilibili NVA plugin unreachable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	for k, vals := range resp.Header {
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (p *NVAProxy) proxyNVAHijack(w http.ResponseWriter, r *http.Request) {
	port := p.activePort()
	if port == 0 {
		http.Error(w, "Bilibili NVA plugin is not installed or enabled", http.StatusNotFound)
		return
	}
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "Hijacking not supported", http.StatusInternalServerError)
		return
	}
	upstream, err := net.DialTimeout("tcp", fmt.Sprintf("127.0.0.1:%d", port), 3*time.Second)
	if err != nil {
		http.Error(w, "Bilibili NVA plugin unreachable", http.StatusBadGateway)
		return
	}
	clientConn, clientRW, err := hj.Hijack()
	if err != nil {
		_ = upstream.Close()
		return
	}

	protoToken := "HTTP/1.1"
	if r.Header.Get("X-CastDeck-NVA") == "1" {
		protoToken = "NVA/1.0"
	}
	var head strings.Builder
	fmt.Fprintf(&head, "%s %s %s\r\n", r.Method, r.URL.RequestURI(), protoToken)
	for k, vals := range r.Header {
		if strings.EqualFold(k, "X-CastDeck-NVA") {
			continue
		}
		for _, v := range vals {
			fmt.Fprintf(&head, "%s: %s\r\n", k, v)
		}
	}
	head.WriteString("\r\n")
	if _, err := upstream.Write([]byte(head.String())); err != nil {
		_ = upstream.Close()
		_ = clientConn.Close()
		return
	}

	go func() {
		defer upstream.Close()
		defer clientConn.Close()
		_, _ = io.Copy(upstream, clientRW)
	}()
	go func() {
		defer upstream.Close()
		defer clientConn.Close()
		_, _ = io.Copy(clientConn, upstream)
	}()
}
