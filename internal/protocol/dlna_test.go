package protocol

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"castdeck/internal/config"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

func newTestDLNA(t *testing.T) (*DLNAProtocol, *http.ServeMux, *state.Store) {
	t.Helper()
	cfg := config.DefaultSettings()
	cfg.DLNAFriendlyName = "CastDeck Go Test"
	store := state.NewStore(80)
	rend := renderer.NewNoopRenderer(store, nil)
	dlna := NewDLNAProtocol(config.NewStore(cfg), "0.8.0-go", store, rend, nil)
	mux := http.NewServeMux()
	dlna.RegisterRoutes(mux)
	return dlna, mux, store
}

func TestDescriptionAndSCPDRoutes(t *testing.T) {
	_, mux, _ := newTestDLNA(t)

	for _, path := range []string{
		"/description.xml",
		"/dlna/AVTransport.xml",
		"/dlna/RenderingControl.xml",
		"/dlna/ConnectionManager.xml",
	} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s expected 200, got %d", path, rec.Code)
		}
		if rec.Body.Len() == 0 {
			t.Fatalf("GET %s returned empty body", path)
		}
	}
}

func TestSOAPSetURIPlayPauseVolumeAndProtocolInfo(t *testing.T) {
	_, mux, store := newTestDLNA(t)

	demoURL := "http" + "://192.168.1.9/demo.mp4"
	soapNS := "http" + "://schemas.xmlsoap.org/soap/envelope/"
	dcNS := "http" + "://purl.org/dc/elements/1.1/"

	soapSetURI := `<?xml version="1.0" encoding="utf-8"?>` +
		`<s:Envelope xmlns:s="` + soapNS + `"><s:Body>` +
		`<u:SetAVTransportURI xmlns:u="urn:schemas-upnp-org:service:AVTransport:1">` +
		`<InstanceID>0</InstanceID>` +
		`<CurrentURI>` + demoURL + `</CurrentURI>` +
		`<CurrentURIMetaData>&lt;DIDL-Lite xmlns:dc="` + dcNS + `"&gt;&lt;item&gt;&lt;dc:title&gt;Test Movie&lt;/dc:title&gt;&lt;/item&gt;&lt;/DIDL-Lite&gt;</CurrentURIMetaData>` +
		`</u:SetAVTransportURI></s:Body></s:Envelope>`
	req := httptest.NewRequest(http.MethodPost, "/AVTransport/action", bytes.NewBufferString(soapSetURI))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("SetAVTransportURI failed: %d %s", rec.Code, rec.Body.String())
	}
	snap := store.Snapshot()
	if snap.URL != demoURL || snap.Title != "Test Movie" || snap.TransportState != state.StatePlaying {
		t.Fatalf("unexpected state after SetAVTransportURI: %+v", snap)
	}

	// SetVolume
	soapVol := `<s:Envelope xmlns:s="` + soapNS + `"><s:Body><u:SetVolume xmlns:u="urn:schemas-upnp-org:service:RenderingControl:1"><DesiredVolume>65</DesiredVolume></u:SetVolume></s:Body></s:Envelope>`
	req2 := httptest.NewRequest(http.MethodPost, "/RenderingControl/action", bytes.NewBufferString(soapVol))
	rec2 := httptest.NewRecorder()
	mux.ServeHTTP(rec2, req2)
	if rec2.Code != http.StatusOK || store.Snapshot().Volume != 65 {
		t.Fatalf("SetVolume failed: code=%d vol=%d", rec2.Code, store.Snapshot().Volume)
	}

	// GetProtocolInfo
	soapProto := `<s:Envelope xmlns:s="` + soapNS + `"><s:Body><u:GetProtocolInfo xmlns:u="urn:schemas-upnp-org:service:ConnectionManager:1"></u:GetProtocolInfo></s:Body></s:Envelope>`
	req3 := httptest.NewRequest(http.MethodPost, "/ConnectionManager/action", bytes.NewBufferString(soapProto))
	rec3 := httptest.NewRecorder()
	mux.ServeHTTP(rec3, req3)
	if rec3.Code != http.StatusOK || !strings.Contains(rec3.Body.String(), "http-get:*:video/mp4") {
		t.Fatalf("GetProtocolInfo unexpected response: %d %s", rec3.Code, rec3.Body.String())
	}
}

func TestCallbackMatchesRemotePreventsSSRF(t *testing.T) {
	if !CallbackMatchesRemote("http"+"://192.168.1.20:8080/cb", "192.168.1.20:51234") {
		t.Fatal("expected matching remote IP to be allowed")
	}
	if CallbackMatchesRemote("http"+"://127.0.0.1:8080/cb", "192.168.1.20:51234") {
		t.Fatal("expected mismatched callback IP to be rejected")
	}
}

func TestDescriptionIncludesNirvanaControlWhenNVAEnabled(t *testing.T) {
	dlna, _, _ := newTestDLNA(t)
	if strings.Contains(string(dlna.BuildDescriptionXML()), "NirvanaControl") {
		t.Fatal("expected NirvanaControl to be omitted when NVA is disabled")
	}
	dlna.cfgStore.Update(func(c *config.Settings) {
		c.ExtraProtocols = []string{"哔哩哔哩投屏（Bilibili 投屏）"}
	})
	xml := string(dlna.BuildDescriptionXML())
	if !strings.Contains(xml, "urn:app-bilibili-com:service:NirvanaControl:3") || !strings.Contains(xml, "<capability>254</capability>") {
		t.Fatalf("expected NirvanaControl service and capability tags when NVA is enabled, got:\n%s", xml)
	}
}
