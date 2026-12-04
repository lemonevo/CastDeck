package server

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"castdeck/internal/config"
	"castdeck/internal/pluginmgr"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

func newTestServer(t *testing.T) (*Server, *state.Store, string) {
	t.Helper()
	cfgPath := filepath.Join(t.TempDir(), config.SettingsFile)
	cfg := config.DefaultSettings()
	cfg.RemoteControl = 1
	cfg.RemoteControlPin = "123456"
	store := state.NewStore(80)
	rend := renderer.NewNoopRenderer(store, nil)
	return New(config.NewStore(cfg), cfgPath, store, rend, nil), store, cfgPath
}

func TestEmbeddedWebPagesAndAssets(t *testing.T) {
	srv, _, _ := newTestServer(t)
	h := srv.Handler()

	// Root settings page requires loopback
	reqRemote := httptest.NewRequest(http.MethodGet, "/", nil)
	reqRemote.RemoteAddr = "192.168.1.99:40000"
	recRemote := httptest.NewRecorder()
	h.ServeHTTP(recRemote, reqRemote)
	if recRemote.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for non-loopback /, got %d", recRemote.Code)
	}

	reqLocal := httptest.NewRequest(http.MethodGet, "/", nil)
	reqLocal.RemoteAddr = "127.0.0.1:40000"
	recLocal := httptest.NewRecorder()
	h.ServeHTTP(recLocal, reqLocal)
	if recLocal.Code != http.StatusOK || !strings.Contains(recLocal.Body.String(), "settings.js") {
		t.Fatalf("expected embedded settings_rtx.html, got %d", recLocal.Code)
	}

	// Remote control page & static asset
	for _, path := range []string{"/remote", "/assets/settings.css", "/assets/remote.js"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.RemoteAddr = "192.168.1.99:40000"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.Len() == 0 {
			t.Fatalf("GET %s expected non-empty 200, got %d", path, rec.Code)
		}
	}
}

func TestLocalAPIAndCSRFSettingsSave(t *testing.T) {
	srv, _, cfgPath := newTestServer(t)
	h := srv.Handler()

	// Fetch CSRF token
	req := httptest.NewRequest(http.MethodGet, "/api?query=session", nil)
	req.RemoteAddr = "127.0.0.1:54321"
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for loopback session, got %d", rec.Code)
	}
	var session map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &session); err != nil || session["csrf_token"] == "" {
		t.Fatalf("expected csrf_token, got %s", rec.Body.String())
	}

	// POST without CSRF rejected
	form := url.Values{"set-language": {"en_US"}}
	reqNoCSRF := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	reqNoCSRF.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqNoCSRF.RemoteAddr = "127.0.0.1:54321"
	recNoCSRF := httptest.NewRecorder()
	h.ServeHTTP(recNoCSRF, reqNoCSRF)
	if recNoCSRF.Code != http.StatusForbidden {
		t.Fatalf("expected 403 without CSRF, got %d", recNoCSRF.Code)
	}

	// POST with valid CSRF updates and persists language
	reqOK := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	reqOK.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqOK.Header.Set(localHeaderCSRF, session["csrf_token"])
	reqOK.RemoteAddr = "127.0.0.1:54321"
	recOK := httptest.NewRecorder()
	h.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 with valid CSRF, got %d", recOK.Code)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil || loaded.Language != "en_US" {
		t.Fatalf("expected persisted Language=en_US, got %+v (err=%v)", loaded, err)
	}
}

func TestRemoteAPIAuthAndPlaybackControl(t *testing.T) {
	srv, store, _ := newTestServer(t)
	h := srv.Handler()

	req := httptest.NewRequest(http.MethodGet, "/remote-api", nil)
	req.Header.Set(remoteHeaderPin, "000000")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for wrong PIN, got %d", rec.Code)
	}

	demoURL := "http" + "://example.com/video.mp4"
	payload := bytes.NewBufferString(`{"action":"cast","url":"` + demoURL + `","title":"Demo"}`)
	req2 := httptest.NewRequest(http.MethodPost, "/remote-api", payload)
	req2.Header.Set(remoteHeaderPin, "123456")
	rec2 := httptest.NewRecorder()
	h.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK {
		t.Fatalf("expected 200 for cast, got %d", rec2.Code)
	}
	snap := store.Snapshot()
	if snap.URL != demoURL || snap.Title != "Demo" || snap.TransportState != state.StatePlaying {
		t.Fatalf("unexpected state after cast: %+v", snap)
	}

	req3 := httptest.NewRequest(http.MethodPost, "/remote-api", bytes.NewBufferString(`{"action":"volume","value":45}`))
	req3.Header.Set(remoteHeaderPin, "123456")
	rec3 := httptest.NewRecorder()
	h.ServeHTTP(rec3, req3)
	if store.Snapshot().Volume != 45 {
		t.Fatalf("expected volume 45, got %d", store.Snapshot().Volume)
	}
}

// TestConcurrentSettingsReadWrite exercises concurrent reads (launch-param,
// plugin-info) against writes (set-language, save-launch-param) and direct store
// mutations. It must stay race-free under `go test -race`.
func TestConcurrentSettingsReadWrite(t *testing.T) {
	srv, _, _ := newTestServer(t)
	h := srv.Handler()

	reqSess := httptest.NewRequest(http.MethodGet, "/api?query=session", nil)
	reqSess.RemoteAddr = "127.0.0.1:54321"
	recSess := httptest.NewRecorder()
	h.ServeHTTP(recSess, reqSess)
	var session map[string]string
	_ = json.Unmarshal(recSess.Body.Bytes(), &session)

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			lang := "zh_CN"
			if n%2 == 0 {
				lang = "en_US"
			}
			form := url.Values{"set-language": {lang}}
			req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			req.Header.Set(localHeaderCSRF, session["csrf_token"])
			req.RemoteAddr = "127.0.0.1:54321"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
		}(i)
	}
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, q := range []string{"launch-param", "plugin-info", "interfaces"} {
				req := httptest.NewRequest(http.MethodGet, "/api?query="+q, nil)
				req.RemoteAddr = "127.0.0.1:54321"
				rec := httptest.NewRecorder()
				h.ServeHTTP(rec, req)
			}
		}()
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < 20; i++ {
			srv.cfgStore.Update(func(c *config.Settings) { c.PlayerDefaultVolume = 20 + i })
		}
	}()
	wg.Wait()
}

func setupTestPluginManager(t *testing.T, srv *Server) *pluginmgr.Manager {
	t.Helper()
	repoDir := t.TempDir()
	binName := "castdeck-plugin-bilibili"
	if runtime.GOOS == "windows" {
		binName += ".exe"
	}

	// Build a valid .tar.gz archive containing a mock plugin binary.
	var buf bytes.Buffer
	gzw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gzw)
	payload := []byte("#!/bin/sh\necho ok\n")
	if err := tw.WriteHeader(&tar.Header{
		Name: binName,
		Mode: 0o755,
		Size: int64(len(payload)),
	}); err != nil {
		t.Fatalf("tar header: %v", err)
	}
	if _, err := tw.Write(payload); err != nil {
		t.Fatalf("tar write: %v", err)
	}
	_ = tw.Close()
	_ = gzw.Close()

	archivePath := filepath.Join(repoDir, "castdeck-plugin-bilibili.tar.gz")
	if err := os.WriteFile(archivePath, buf.Bytes(), 0o644); err != nil {
		t.Fatalf("write archive: %v", err)
	}
	sum := sha256.Sum256(buf.Bytes())

	archiveURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(archivePath)}).String()
	cat := pluginmgr.Catalog{
		SchemaVersion: 1,
		Plugins: []pluginmgr.PluginEntry{
			{
				ID:               "bilibili",
				Type:             "protocol",
				Title:            "哔哩哔哩投屏（Bilibili 投屏）",
				Version:          "v0.34",
				Platform:         "darwin,win32,linux",
				Author:           "lemonevo",
				Desc:             "B 站弹幕投屏扩展协议",
				SupportsParallel: true,
				Assets: map[string]pluginmgr.Asset{
					runtime.GOOS + "/" + runtime.GOARCH: {
						URL:    archiveURL,
						SHA256: hex.EncodeToString(sum[:]),
						Binary: binName,
						Size:   int64(buf.Len()),
					},
				},
			},
		},
	}
	catBytes, err := json.Marshal(cat)
	if err != nil {
		t.Fatalf("marshal catalog: %v", err)
	}
	catPath := filepath.Join(repoDir, "index.json")
	if err := os.WriteFile(catPath, catBytes, 0o644); err != nil {
		t.Fatalf("write catalog: %v", err)
	}
	catURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(catPath)}).String()
	pm := pluginmgr.New(t.TempDir(), catURL)
	srv.SetPluginManager(pm)
	return pm
}

func TestPluginEndpointsAndUnescapedLaunchParam(t *testing.T) {
	srv, _, cfgPath := newTestServer(t)
	setupTestPluginManager(t, srv)
	srv.cfgStore.Update(func(c *config.Settings) { c.Extra["AirPlay_DeviceName"] = "CastDeck <客厅 & 卧室>" })
	h := srv.Handler()

	// launch-param includes Extra keys and avoids HTML escaping
	reqLP := httptest.NewRequest(http.MethodGet, "/api?query=launch-param", nil)
	reqLP.RemoteAddr = "127.0.0.1:54321"
	recLP := httptest.NewRecorder()
	h.ServeHTTP(recLP, reqLP)
	if recLP.Code != http.StatusOK {
		t.Fatalf("expected 200 for launch-param, got %d", recLP.Code)
	}
	bodyLP := recLP.Body.String()
	if !strings.Contains(bodyLP, `"AirPlay_DeviceName": "CastDeck <客厅 & 卧室>"`) {
		t.Fatalf("expected unescaped Extra field in launch-param, got: %s", bodyLP)
	}
	if strings.Contains(bodyLP, `\u003c`) || strings.Contains(bodyLP, `\u0026`) {
		t.Fatalf("unexpected HTML-escaped characters in launch-param: %s", bodyLP)
	}

	// plugin-info returns only the 2 core built-in components (MPV + DLNA) initially
	reqPI := httptest.NewRequest(http.MethodGet, "/api?query=plugin-info", nil)
	reqPI.RemoteAddr = "127.0.0.1:54321"
	recPI := httptest.NewRecorder()
	h.ServeHTTP(recPI, reqPI)
	var piResp struct {
		Plugins []map[string]any `json:"plugins"`
	}
	if err := json.Unmarshal(recPI.Body.Bytes(), &piResp); err != nil || len(piResp.Plugins) != 2 {
		t.Fatalf("expected 2 core components initially, got err=%v body=%s", err, recPI.Body.String())
	}

	// plugin-repo fetches the remote catalog from file:// URL
	reqPR := httptest.NewRequest(http.MethodGet, "/api?query=plugin-repo", nil)
	reqPR.RemoteAddr = "127.0.0.1:54321"
	recPR := httptest.NewRecorder()
	h.ServeHTTP(recPR, reqPR)
	var prResp struct {
		Code    int              `json:"code"`
		RepoURL string           `json:"repo_url"`
		Plugins []map[string]any `json:"plugins"`
	}
	if err := json.Unmarshal(recPR.Body.Bytes(), &prResp); err != nil || prResp.Code != 0 || len(prResp.Plugins) == 0 {
		t.Fatalf("expected plugin-repo plugins, got err=%v body=%s", err, recPR.Body.String())
	}

	// activate-plugin updates Macast_Protocol and persists
	reqSess := httptest.NewRequest(http.MethodGet, "/api?query=session", nil)
	reqSess.RemoteAddr = "127.0.0.1:54321"
	recSess := httptest.NewRecorder()
	h.ServeHTTP(recSess, reqSess)
	var session map[string]string
	_ = json.Unmarshal(recSess.Body.Bytes(), &session)

	form := url.Values{"activate-plugin": {`{"type":"protocol","title":"DLNA"}`}}
	reqAct := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
	reqAct.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	reqAct.Header.Set(localHeaderCSRF, session["csrf_token"])
	reqAct.RemoteAddr = "127.0.0.1:54321"
	recAct := httptest.NewRecorder()
	h.ServeHTTP(recAct, reqAct)
	if recAct.Code != http.StatusOK {
		t.Fatalf("expected 200 for activate-plugin, got %d", recAct.Code)
	}
	loaded, err := config.Load(cfgPath)
	if err != nil || loaded.MacastProtocol != "DLNA" {
		t.Fatalf("expected persisted MacastProtocol, got %+v (err=%v)", loaded, err)
	}
}

type singleConnListener struct {
	ch   chan net.Conn
	done chan struct{}
}

func (l *singleConnListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.ch:
		return c, nil
	case <-l.done:
		return nil, net.ErrClosed
	}
}

func (l *singleConnListener) Close() error {
	select {
	case <-l.done:
	default:
		close(l.done)
	}
	return nil
}

func (l *singleConnListener) Addr() net.Addr {
	return &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1), Port: 49542}
}

func TestNVAListenerRewritesProtocolHandshake(t *testing.T) {
	// Real Bilibili clients open the NVA session with "SETUP /projection HTTP/1.0"
	// (and may advertise gzip); the listener must route it to /nva/ and keep the
	// connection hijackable despite the gzip middleware.
	cases := []struct {
		name      string
		reqLine   string
		extraHdr  string
		wantProto string
	}{
		{"real client /projection HTTP/1.0 + gzip", "SETUP /projection HTTP/1.0", "Accept-Encoding: gzip\r\n", "HTTP/1.0"},
		{"legacy /nva NVA/1.0", "SETUP /nva/123 NVA/1.0", "", "NVA/1.0"},
		{"restore on arbitrary path", "RESTORE /whatever HTTP/1.0", "", "HTTP/1.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mux := http.NewServeMux()
			mux.HandleFunc("/nva/", func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "SETUP" && r.Method != "RESTORE" {
					http.Error(w, "bad method", http.StatusBadRequest)
					return
				}
				if r.Header.Get("X-CastDeck-NVA") != "1" {
					http.Error(w, "bad nva header", http.StatusBadRequest)
					return
				}
				proto := "HTTP/1.0"
				if strings.Contains(r.Header.Get("X-CastDeck-NVA-Protocol"), "NVA") {
					proto = "NVA/1.0"
				}
				hj, ok := w.(http.Hijacker)
				if !ok {
					http.Error(w, "no hijack", http.StatusInternalServerError)
					return
				}
				conn, rw, err := hj.Hijack()
				if err != nil {
					return
				}
				defer conn.Close()
				_, _ = rw.WriteString(proto + " 200 OK\r\nSession: " + r.Header.Get("Session") + "\r\nContent-Length: 0\r\n\r\n")
				_ = rw.Flush()
			})

			ln := &singleConnListener{
				ch:   make(chan net.Conn, 1),
				done: make(chan struct{}),
			}
			defer ln.Close()

			// Wrap with the real gzip middleware to prove NVA requests bypass it.
			srv := &http.Server{Handler: withGzip(mux)}
			go func() { _ = srv.Serve(wrapNVAListener(ln)) }()
			defer srv.Close()

			clientConn, serverConn := net.Pipe()
			defer clientConn.Close()
			ln.ch <- serverConn

			go func() {
				_, _ = clientConn.Write([]byte(tc.reqLine + "\r\nHost: localhost\r\n" + tc.extraHdr + "Session: abc-1\r\n\r\n"))
			}()

			buf := make([]byte, 512)
			n, err := clientConn.Read(buf)
			if err != nil && n == 0 {
				t.Fatalf("read response: %v", err)
			}
			resp := string(buf[:n])
			if !strings.HasPrefix(resp, tc.wantProto+" 200 OK\r\n") || !strings.Contains(resp, "Session: abc-1") {
				t.Fatalf("unexpected NVA handshake response: %q", resp)
			}
		})
	}
}

func TestPluginInstallRemoveAndAutoLocale(t *testing.T) {
	srv, _, cfgPath := newTestServer(t)
	pm := setupTestPluginManager(t, srv)
	h := srv.Handler()

	// auto language should return empty locale so browser navigator.language takes effect
	reqInfo := httptest.NewRequest(http.MethodGet, "/api?query=plugin-info", nil)
	reqInfo.RemoteAddr = "127.0.0.1:54321"
	recInfo := httptest.NewRecorder()
	h.ServeHTTP(recInfo, reqInfo)
	var info struct {
		Language         string   `json:"language"`
		Locale           string   `json:"locale"`
		InstalledPlugins []string `json:"installed_plugins"`
	}
	if err := json.Unmarshal(recInfo.Body.Bytes(), &info); err != nil {
		t.Fatalf("unmarshal plugin-info: %v", err)
	}
	if info.Language != "auto" || info.Locale != "" || len(info.InstalledPlugins) != 0 {
		t.Fatalf("unexpected initial plugin-info: %+v", info)
	}

	// Fetch CSRF token
	reqSess := httptest.NewRequest(http.MethodGet, "/api?query=session", nil)
	reqSess.RemoteAddr = "127.0.0.1:54321"
	recSess := httptest.NewRecorder()
	h.ServeHTTP(recSess, reqSess)
	var sess map[string]string
	_ = json.Unmarshal(recSess.Body.Bytes(), &sess)

	postForm := func(key, val string) *httptest.ResponseRecorder {
		form := url.Values{key: {val}}
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set(localHeaderCSRF, sess["csrf_token"])
		req.RemoteAddr = "127.0.0.1:54321"
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	bili := "哔哩哔哩投屏（Bilibili 投屏）"
	recInst := postForm("install-plugin", `{"id":"bilibili","title":"`+bili+`"}`)
	if recInst.Code != http.StatusOK || !strings.Contains(recInst.Body.String(), bili) {
		t.Fatalf("install-plugin failed: %d %s", recInst.Code, recInst.Body.String())
	}
	// Verify binary was actually extracted to disk.
	if m, binPath := pm.FindInstalled("bilibili"); m == nil || binPath == "" {
		t.Fatalf("expected installed binary on disk, got manifest=%v path=%q", m, binPath)
	}

	// Activate then remove should reset protocol to DLNA, delete files from disk, and clear InstalledPlugins
	_ = postForm("activate-plugin", `{"type":"protocol","title":"`+bili+`"}`)
	recRm := postForm("remove-plugin", `{"id":"bilibili","title":"`+bili+`"}`)
	if recRm.Code != http.StatusOK || !strings.Contains(recRm.Body.String(), `"active_protocol": "DLNA"`) {
		t.Fatalf("remove-plugin failed: %d %s", recRm.Code, recRm.Body.String())
	}
	if _, err := os.Stat(filepath.Join(pm.PluginsDir(), "bilibili")); !os.IsNotExist(err) {
		t.Fatalf("expected plugin directory deleted from disk, stat err=%v", err)
	}

	loaded, err := config.Load(cfgPath)
	if err != nil || loaded.MacastProtocol != "DLNA" || len(loaded.InstalledPlugins) != 0 {
		t.Fatalf("expected clean persisted config after remove, got %+v (err=%v)", loaded, err)
	}
}
