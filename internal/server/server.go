package server

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/deps"
	"castdeck/internal/pluginmgr"
	"castdeck/internal/protocol"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

const (
	Version             = "1.0.0"
	maxJSONPayloadBytes = 64 * 1024
	maxLogReadBytes     = 256 * 1024
	remoteHeaderPin     = "X-Macast-Remote-Pin"
	localHeaderCSRF     = "X-Macast-CSRF"

	// runtimeLogFile is the log file the main process writes (see cmd/castdeck).
	// The local settings page reads the same file so the "Runtime Logs" panel is
	// populated; keep these two in sync via config.RuntimeLogFile.
	runtimeLogFile = config.RuntimeLogFile
)

var seekPosRegex = regexp.MustCompile(`^\d{1,2}:\d{2}:\d{2}$`)

// Server hosts local settings UI/APIs, LAN remote control, and HTTP protocol routes.
type Server struct {
	cfgStore  *config.Store
	cfgPath   string
	store     *state.Store
	renderer  renderer.Renderer
	protocols []protocol.HTTPProtocol
	logger    *slog.Logger
	pluginMgr *pluginmgr.Manager

	settingsPage      []byte
	remotePage        []byte
	csrfToken         string
	httpSrv           *http.Server
	onListen          func(port int)
	onSettingsChanged func()
	mu                sync.RWMutex
	boundPort         int
}

// SetOnListen registers a callback invoked with the actual bound TCP port once listening.
func (s *Server) SetOnListen(fn func(port int)) {
	s.onListen = fn
}

// SetOnSettingsChanged registers a callback invoked after settings are saved via the local Web UI.
func (s *Server) SetOnSettingsChanged(fn func()) {
	s.onSettingsChanged = fn
}

func (s *Server) notifySettingsChanged() {
	if s.onSettingsChanged != nil {
		go s.onSettingsChanged()
	}
}

// SetPluginManager attaches a shared remote plugin manager to the server.
func (s *Server) SetPluginManager(pm *pluginmgr.Manager) {
	s.mu.Lock()
	s.pluginMgr = pm
	s.mu.Unlock()
}

func (s *Server) getPluginManager() *pluginmgr.Manager {
	s.mu.RLock()
	pm := s.pluginMgr
	s.mu.RUnlock()
	return pm
}

// snapshot returns an independent copy of the current settings safe to read.
func (s *Server) snapshot() *config.Settings {
	return s.cfgStore.Get()
}

// ensureRemotePin returns the active LAN remote PIN, generating and persisting one
// if it is missing so the value stays stable across requests.
func (s *Server) ensureRemotePin() string {
	cfg := s.cfgStore.Get()
	if cfg.RemoteControl != 1 {
		return ""
	}
	if strings.TrimSpace(cfg.RemoteControlPin) != "" {
		return cfg.RemoteControlPin
	}
	var pin string
	updated := s.cfgStore.Update(func(c *config.Settings) { pin = c.EnsureRemotePin() })
	if s.cfgPath != "" {
		_ = config.Save(s.cfgPath, updated)
	}
	return pin
}

func New(
	cfgStore *config.Store,
	cfgPath string,
	store *state.Store,
	r renderer.Renderer,
	logger *slog.Logger,
	protocols ...protocol.HTTPProtocol,
) *Server {
	if logger == nil {
		logger = slog.Default()
	}
	cfgDir := filepath.Dir(cfgPath)
	if cfgPath == "" {
		if d, err := config.DefaultConfigDir(); err == nil {
			cfgDir = d
		}
	}
	return &Server{
		cfgStore:     cfgStore,
		cfgPath:      cfgPath,
		store:        store,
		renderer:     r,
		protocols:    protocols,
		logger:       logger,
		pluginMgr:    pluginmgr.New(cfgDir, cfgStore.Get().PluginRepoURL),
		settingsPage: readEmbeddedWebFile("settings_rtx.html"),
		remotePage:   readEmbeddedWebFile("remote.html"),
		csrfToken:    newCSRFToken(),
	}
}

// Handler builds the root http.Handler with gzip middleware and registered routes.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", s.handleHealthz)
	mux.HandleFunc("/api", s.handleAPI)
	mux.HandleFunc("/remote", s.handleRemotePage)
	mux.HandleFunc("/remote-api", s.handleRemoteAPI)
	mux.Handle("/assets/", http.StripPrefix("/assets/", embeddedAssetsHandler()))

	for _, p := range s.protocols {
		p.RegisterRoutes(mux)
	}

	mux.HandleFunc("/", s.handleRoot)
	return withGzip(mux)
}

// Start listens on cfg.ApplicationPort (falling back to an OS-assigned port if 0)
// and serves until ctx is canceled.
func (s *Server) Start(ctx context.Context) error {
	cfg := s.cfgStore.Get()
	addr := fmt.Sprintf("0.0.0.0:%d", cfg.ApplicationPort)
	ln, err := net.Listen("tcp", addr)
	if err != nil && cfg.ApplicationPort != 0 {
		s.logger.Warn("configured port unavailable, falling back to random port", "port", cfg.ApplicationPort, "err", err)
		ln, err = net.Listen("tcp", "0.0.0.0:0")
	}
	if err != nil {
		return err
	}

	tcpAddr, _ := ln.Addr().(*net.TCPAddr)
	if tcpAddr != nil {
		s.mu.Lock()
		s.boundPort = tcpAddr.Port
		s.mu.Unlock()
		if s.onListen != nil {
			go s.onListen(tcpAddr.Port)
		}
	}

	s.httpSrv = &http.Server{
		Handler:           s.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}

	s.logger.Info("http server listening", "addr", ln.Addr().String())
	errCh := make(chan error, 1)
	go func() {
		if serveErr := s.httpSrv.Serve(wrapNVAListener(ln)); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_ = s.httpSrv.Shutdown(shutdownCtx)
		return nil
	case err := <-errCh:
		return err
	}
}

// BoundPort returns the actual TCP port the server is listening on.
func (s *Server) BoundPort() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.boundPort
}

func (s *Server) handleRoot(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.Redirect(w, r, "/", http.StatusFound)
		return
	}
	if !isLoopbackRemote(r.RemoteAddr) {
		http.Error(w, "Local settings are available only on this computer", http.StatusForbidden)
		return
	}
	setSecurityHeaders(w)

	switch r.Method {
	case http.MethodGet, http.MethodHead:
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write(s.settingsPage)
	case http.MethodPost:
		s.handleLocalSettingsPost(w, r)
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleLocalSettingsPost(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.Header.Get(localHeaderCSRF))
	if token == "" || subtle.ConstantTimeCompare([]byte(token), []byte(s.csrfToken)) != 1 {
		http.Error(w, "Invalid local settings session", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONPayloadBytes)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid form payload", http.StatusRequestEntityTooLarge)
		return
	}

	if raw := r.FormValue("save-launch-param"); raw != "" || r.Form.Has("save-launch-param") {
		updated := config.DefaultSettings()
		if err := json.Unmarshal([]byte(raw), updated); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		var all map[string]any
		if err := json.Unmarshal([]byte(raw), &all); err == nil {
			updated.Extra = extractExtraFields(all)
		}
		if err := updated.Validate(); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		s.cfgStore.Set(updated)
		if s.cfgPath != "" {
			if err := config.Save(s.cfgPath, updated); err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
				return
			}
		}
		s.notifySettingsChanged()
		writeJSON(w, http.StatusOK, map[string]any{"code": 0, "message": "success"})
		return
	}

	if r.Form.Has("set-language") {
		lang := strings.TrimSpace(r.FormValue("set-language"))
		if lang != "auto" && lang != "zh_CN" && lang != "en_US" {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Unsupported language"})
			return
		}
		cfgCopy := s.cfgStore.Update(func(c *config.Settings) { c.Language = lang })
		if s.cfgPath != "" {
			if err := config.Save(s.cfgPath, cfgCopy); err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
				return
			}
		}
		s.notifySettingsChanged()
		writeJSON(w, http.StatusOK, map[string]any{"code": 0, "message": "success", "language": lang, "locale": resolveServerLocale(lang)})
		return
	}

	if r.Form.Has("toggle-protocol") || r.Form.Has("toggle-extra-protocol") {
		raw := r.FormValue("toggle-protocol")
		if raw == "" {
			raw = r.FormValue("toggle-extra-protocol")
		}
		var req struct {
			Title   string `json:"title"`
			Enabled *bool  `json:"enabled"`
		}
		if err := json.Unmarshal([]byte(raw), &req); err != nil || strings.TrimSpace(req.Title) == "" {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Invalid protocol payload"})
			return
		}
		title := strings.TrimSpace(req.Title)
		enable := !s.snapshot().IsProtocolEnabled(title)
		if req.Enabled != nil {
			enable = *req.Enabled
		}
		ok := true
		cfgCopy := s.cfgStore.Update(func(c *config.Settings) { ok = c.SetProtocolEnabled(title, enable) })
		if !ok {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "At least one protocol must remain enabled"})
			return
		}
		if s.cfgPath != "" {
			_ = config.Save(s.cfgPath, cfgCopy)
		}
		s.notifySettingsChanged()
		writeJSON(w, http.StatusOK, map[string]any{
			"code":              0,
			"message":           "success",
			"active_protocol":   cfgCopy.MacastProtocol,
			"extra_protocols":   cfgCopy.ExtraProtocols,
			"enabled_protocols": cfgCopy.EnabledProtocols(),
		})
		return
	}

	if r.Form.Has("install-plugin") {
		var req struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal([]byte(r.FormValue("install-plugin")), &req); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Invalid plugin payload"})
			return
		}
		target := strings.TrimSpace(req.ID)
		if target == "" {
			target = strings.TrimSpace(req.Title)
		}
		if target == "" {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Missing plugin id"})
			return
		}
		pm := s.getPluginManager()
		mf, err := pm.Install(r.Context(), target)
		if err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		cfgCopy := s.cfgStore.Update(func(c *config.Settings) {
			if !slices.Contains(c.InstalledPlugins, mf.Title) {
				c.InstalledPlugins = append(c.InstalledPlugins, mf.Title)
			}
		})
		if s.cfgPath != "" {
			_ = config.Save(s.cfgPath, cfgCopy)
		}
		s.notifySettingsChanged()
		writeJSON(w, http.StatusOK, map[string]any{
			"code":    0,
			"message": "success",
			"plugin":  mf,
		})
		return
	}

	if r.Form.Has("remove-plugin") {
		var req struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal([]byte(r.FormValue("remove-plugin")), &req); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Invalid plugin payload"})
			return
		}
		target := strings.TrimSpace(req.ID)
		if target == "" {
			target = strings.TrimSpace(req.Title)
		}
		if isCoreComponent(target) || isCoreComponent(req.Title) {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Core components cannot be removed"})
			return
		}
		pm := s.getPluginManager()
		mf, _ := pm.FindInstalled(target)
		title := strings.TrimSpace(req.Title)
		if mf != nil {
			title = mf.Title
		}
		if err := pm.Uninstall(target); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		cfgCopy := s.cfgStore.Update(func(c *config.Settings) {
			c.InstalledPlugins = slices.DeleteFunc(c.InstalledPlugins, func(x string) bool { return x == title || x == target })
			c.ExtraProtocols = slices.DeleteFunc(c.ExtraProtocols, func(x string) bool { return x == title || x == target })
			if c.MacastRenderer == title || c.MacastRenderer == target {
				c.MacastRenderer = "MPV"
			}
			if c.MacastProtocol == title || c.MacastProtocol == target {
				c.MacastProtocol = "DLNA"
			}
		})
		if s.cfgPath != "" {
			_ = config.Save(s.cfgPath, cfgCopy)
		}
		s.notifySettingsChanged()
		writeJSON(w, http.StatusOK, map[string]any{
			"code":            0,
			"message":         "success",
			"extra_protocols": cfgCopy.ExtraProtocols,
			"active_renderer": cfgCopy.MacastRenderer,
			"active_protocol": cfgCopy.MacastProtocol,
		})
		return
	}

	if r.Form.Has("activate-plugin") {
		var req struct {
			Type  string `json:"type"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal([]byte(r.FormValue("activate-plugin")), &req); err != nil || strings.TrimSpace(req.Title) == "" {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Invalid plugin payload"})
			return
		}
		title := strings.TrimSpace(req.Title)
		pluginType := strings.TrimSpace(req.Type)
		cfgCopy := s.cfgStore.Update(func(c *config.Settings) {
			if !isCoreComponent(title) && !slices.Contains(c.InstalledPlugins, title) {
				c.InstalledPlugins = append(c.InstalledPlugins, title)
			}
			if pluginType == "protocol" {
				c.MacastProtocol = title
			} else {
				c.MacastRenderer = title
			}
		})
		if s.cfgPath != "" {
			if err := config.Save(s.cfgPath, cfgCopy); err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
				return
			}
		}
		s.notifySettingsChanged()
		writeJSON(w, http.StatusOK, map[string]any{"code": 0, "message": "success"})
		return
	}

	if r.Form.Has("install-dep") {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal([]byte(r.FormValue("install-dep")), &req); err != nil || strings.TrimSpace(req.ID) == "" {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": "Invalid dependency payload"})
			return
		}
		pluginsDir := ""
		if pm := s.getPluginManager(); pm != nil {
			pluginsDir = pm.PluginsDir()
		}
		res := deps.InstallDependency(r.Context(), req.ID, s.snapshot(), pluginsDir)
		if res.Installed {
			s.notifySettingsChanged()
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"code":         0,
			"installed":    res.Installed,
			"action":       res.Action,
			"path":         res.Path,
			"download_url": res.DownloadURL,
			"install_cmd":  res.InstallCmd,
			"message":      res.Message,
			"env":          res.Env,
		})
		return
	}

	http.Error(w, "Unsupported local settings action", http.StatusBadRequest)
}

func (s *Server) handleRemotePage(w http.ResponseWriter, r *http.Request) {
	if s.snapshot().RemoteControl != 1 {
		http.Error(w, "LAN remote control is disabled", http.StatusForbidden)
		return
	}
	setSecurityHeaders(w)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(s.remotePage)
}

func (s *Server) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "ok",
		"version":  Version,
		"platform": config.PlatformName(),
		"renderer": s.renderer.Name(),
	})
}

func (s *Server) handleAPI(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackRemote(r.RemoteAddr) {
		http.Error(w, "Local settings are available only on this computer", http.StatusForbidden)
		return
	}
	setSecurityHeaders(w)

	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	query := r.URL.Query().Get("query")
	switch query {
	case "session":
		writeJSON(w, http.StatusOK, map[string]string{"csrf_token": s.csrfToken})
	case "log":
		logPath := ""
		if s.cfgPath != "" {
			logPath = filepath.Join(filepath.Dir(s.cfgPath), runtimeLogFile)
		}
		writeJSON(w, http.StatusOK, map[string]string{"logs": readLogTail(logPath, maxLogReadBytes)})
	case "launch-param":
		mapped, err := s.snapshot().ToMap()
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, mapped)
	case "interfaces":
		ifaces, err := config.ListNetworkInterfaces(s.snapshot().BlockedInterfaces)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"interfaces": ifaces})
	case "plugin-info":
		cfg := s.snapshot()
		port := s.BoundPort()
		if port == 0 {
			port = cfg.ApplicationPort
		}
		var remoteURLs []string
		for _, ip := range config.ActiveIPv4Addresses(cfg.BlockedInterfaces) {
			remoteURLs = append(remoteURLs, fmt.Sprintf("http://%s:%d/remote", ip, port))
		}
		pin := ""
		if cfg.RemoteControl == 1 {
			pin = s.ensureRemotePin()
		}
		pm := s.getPluginManager()
		writeJSON(w, http.StatusOK, map[string]any{
			"platform":          config.PlatformName(),
			"target":            pluginmgr.TargetKey(),
			"version":           Version,
			"language":          cfg.Language,
			"locale":            resolveServerLocale(cfg.Language),
			"active_renderer":   cfg.MacastRenderer,
			"active_protocol":   cfg.MacastProtocol,
			"extra_protocols":   cfg.ExtraProtocols,
			"enabled_protocols": cfg.EnabledProtocols(),
			"plugin_repo_url":   pm.CatalogURL(),
			"plugins_dir":       pm.PluginsDir(),
			"remote_enabled":    cfg.RemoteControl == 1,
			"remote_pin":        pin,
			"remote_urls":       remoteURLs,
			"plugins":           s.installedComponents(),
			"env":               deps.CheckEnvironment(cfg, pm.PluginsDir()),
		})
	case "env-check":
		pluginsDir := ""
		if pm := s.getPluginManager(); pm != nil {
			pluginsDir = pm.PluginsDir()
		}
		writeJSON(w, http.StatusOK, deps.CheckEnvironment(s.snapshot(), pluginsDir))
	case "plugin-repo":
		writeJSON(w, http.StatusOK, s.loadRemotePluginRepo(r.Context()))
	default:
		writeJSON(w, http.StatusOK, map[string]string{
			"api?query=log":          "get tail logs of macast",
			"api?query=launch-param": "get settings of macast",
			"api?query=interfaces":   "list local IPv4 network interfaces",
			"api?query=plugin-info":  "get local runtime and plugin metadata",
			"api?query=plugin-repo":  "get available plugins from repository",
			"api?query=session":      "get a local settings CSRF token",
		})
	}
}

func (s *Server) handleRemoteAPI(w http.ResponseWriter, r *http.Request) {
	cfg := s.snapshot()
	if cfg.RemoteControl != 1 {
		http.Error(w, "LAN remote control is disabled", http.StatusForbidden)
		return
	}
	expected := s.ensureRemotePin()
	provided := strings.TrimSpace(r.Header.Get(remoteHeaderPin))
	if provided == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		http.Error(w, "Invalid remote control PIN", http.StatusForbidden)
		return
	}
	setSecurityHeaders(w)

	switch r.Method {
	case http.MethodGet:
		snap := s.store.Snapshot()
		writeJSON(w, http.StatusOK, map[string]any{
			"friendly_name": cfg.DLNAFriendlyName,
			"title":         snap.Title,
			"url":           snap.URL,
			"position":      snap.Position,
			"duration":      snap.Duration,
			"volume":        snap.Volume,
			"mute":          snap.Mute,
			"state":         snap.TransportState,
		})
	case http.MethodPost:
		body, err := io.ReadAll(io.LimitReader(r.Body, maxJSONPayloadBytes+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		if len(body) == 0 || len(body) > maxJSONPayloadBytes {
			http.Error(w, "Invalid remote payload size", http.StatusRequestEntityTooLarge)
			return
		}
		var payload struct {
			Action   string `json:"action"`
			URL      string `json:"url"`
			Title    string `json:"title"`
			Position string `json:"position"`
			Value    *int   `json:"value"`
		}
		if err := json.Unmarshal(body, &payload); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		if err := s.dispatchRemoteAction(strings.ToLower(strings.TrimSpace(payload.Action)), payload.URL, payload.Title, payload.Position, payload.Value); err != nil {
			writeJSON(w, http.StatusOK, map[string]any{"code": 1, "message": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"code": 0, "message": "success"})
	default:
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) dispatchRemoteAction(action, rawURL, title, position string, value *int) error {
	switch action {
	case "cast":
		parsed, err := url.Parse(strings.TrimSpace(rawURL))
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return errors.New("Only http/https URLs are supported")
		}
		if strings.TrimSpace(title) == "" {
			title = s.snapshot().DLNAFriendlyName
		}
		if err := s.renderer.SetMediaURL(strings.TrimSpace(rawURL), "0"); err != nil {
			return err
		}
		_ = s.renderer.SetMediaTitle(title)
		return s.renderer.Play()
	case "play":
		return s.renderer.Play()
	case "pause":
		return s.renderer.Pause()
	case "stop":
		return s.renderer.StopPlayback()
	case "volume":
		if value == nil {
			return errors.New("Invalid volume")
		}
		return s.renderer.SetVolume(*value)
	case "seek":
		pos := strings.TrimSpace(position)
		if !seekPosRegex.MatchString(pos) {
			return errors.New("Invalid position")
		}
		return s.renderer.Seek(pos)
	default:
		return errors.New("Unsupported remote action")
	}
}

func readLogTail(path string, maxBytes int64) string {
	if path == "" {
		return ""
	}
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	if info.Size() > maxBytes {
		_, _ = f.Seek(info.Size()-maxBytes, io.SeekStart)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return ""
	}
	return string(data)
}

func extractExtraFields(all map[string]any) map[string]any {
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

func setSecurityHeaders(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; object-src 'none'; base-uri 'none'; frame-ancestors 'none'")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	_ = enc.Encode(payload)
}

func isCoreComponent(title string) bool {
	switch strings.TrimSpace(title) {
	case "MPV", "DLNA":
		return true
	default:
		return false
	}
}

func (s *Server) installedComponents() []map[string]any {
	items := []map[string]any{
		{
			"id":       "mpv",
			"type":     "renderer",
			"renderer": "MPV",
			"title":    "MPV",
			"builtin":  true,
			"version":  Version,
			"platform": "darwin,win32,linux",
			"author":   "CastDeck",
			"desc":     "核心 MPV 播放器渲染器（支持 Windows RTX VSR/HDR）",
		},
		{
			"id":       "dlna",
			"type":     "protocol",
			"protocol": "DLNA",
			"title":    "DLNA",
			"builtin":  true,
			"version":  Version,
			"platform": "darwin,win32,linux",
			"author":   "CastDeck",
			"desc":     "核心 DLNA / UPnP 投屏接收协议",
		},
	}
	if pm := s.getPluginManager(); pm != nil {
		for _, mf := range pm.ListInstalled() {
			items = append(items, map[string]any{
				"id":                mf.ID,
				"type":              mf.Type,
				"title":             mf.Title,
				"builtin":           false,
				"version":           mf.Version,
				"platform":          mf.Platform,
				"author":            mf.Author,
				"desc":              mf.Desc,
				"desc_en":           mf.DescEN,
				"supports_parallel": mf.SupportsParallel,
				"size_bytes":        mf.SizeBytes,
			})
		}
	}
	return items
}

func (s *Server) loadRemotePluginRepo(ctx context.Context) map[string]any {
	pm := s.getPluginManager()
	if pm == nil {
		return map[string]any{"code": 1, "message": "plugin manager unavailable", "plugins": []any{}}
	}
	cat, err := pm.FetchCatalog(ctx)
	if err != nil {
		return map[string]any{
			"code":     1,
			"message":  err.Error(),
			"repo_url": pm.CatalogURL(),
			"target":   pluginmgr.TargetKey(),
			"plugins":  []any{},
		}
	}
	installedIDs := map[string]bool{}
	for _, mf := range pm.ListInstalled() {
		installedIDs[mf.ID] = true
	}
	target := pluginmgr.TargetKey()
	out := make([]map[string]any, 0, len(cat.Plugins))
	for _, p := range cat.Plugins {
		asset, ok := p.Assets[target]
		out = append(out, map[string]any{
			"id":                p.ID,
			"type":              p.Type,
			"title":             p.Title,
			"version":           p.Version,
			"platform":          p.Platform,
			"author":            p.Author,
			"desc":              p.Desc,
			"desc_en":           p.DescEN,
			"supports_parallel": p.SupportsParallel,
			"installed":         installedIDs[p.ID],
			"available":         ok && strings.TrimSpace(asset.URL) != "",
			"asset_size":        asset.Size,
		})
	}
	return map[string]any{
		"code":     0,
		"repo_url": pm.CatalogURL(),
		"target":   target,
		"plugins":  out,
	}
}

func resolveServerLocale(lang string) string {
	switch strings.TrimSpace(lang) {
	case "zh_CN", "en_US":
		return strings.TrimSpace(lang)
	default:
		return ""
	}
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func newCSRFToken() string {
	var b [32]byte
	_, _ = rand.Read(b[:])
	return base64.RawURLEncoding.EncodeToString(b[:])
}

type gzipResponseWriter struct {
	http.ResponseWriter
	writer *gzip.Writer
}

func (g *gzipResponseWriter) Write(p []byte) (int, error) {
	return g.writer.Write(p)
}

func withGzip(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// NVA session handshakes hijack the raw connection; a gzip wrapper would
		// hide the http.Hijacker interface and break the handshake, so bypass it.
		if r.Header.Get("X-CastDeck-NVA") == "1" {
			next.ServeHTTP(w, r)
			return
		}
		if !strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Add("Vary", "Accept-Encoding")
		gz := gzip.NewWriter(w)
		defer gz.Close()
		next.ServeHTTP(&gzipResponseWriter{ResponseWriter: w, writer: gz}, r)
	})
}
