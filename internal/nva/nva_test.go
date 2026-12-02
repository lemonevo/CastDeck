package nva

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"castdeck/internal/config"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

func TestWireFramingRoundTripAndPartialChunk(t *testing.T) {
	cmdBytes, err := EncodeCommand(7, "SwitchDanmaku", map[string]any{"open": false})
	if err != nil {
		t.Fatalf("EncodeCommand: %v", err)
	}
	resBytes, err := EncodeResponse(9, map[string]any{"volume": 55})
	if err != nil {
		t.Fatalf("EncodeResponse: %v", err)
	}

	combined := append(append([]byte{}, cmdBytes...), resBytes...)
	half := len(cmdBytes) + 3
	f1, rem1 := ParseFrames(combined[:half])
	if len(f1) != 1 || f1[0].Method != "SwitchDanmaku" || f1[0].Counter != 7 {
		t.Fatalf("unexpected first parse: %+v", f1)
	}
	f2, rem2 := ParseFrames(append(rem1, combined[half:]...))
	if len(f2) != 1 || f2[0].Type != ByteRetCmd || f2[0].Counter != 9 || len(rem2) != 0 {
		t.Fatalf("unexpected second parse: %+v rem=%d", f2, len(rem2))
	}
}

func TestDanmakuXMLToASSCleanEscapingAndCommas(t *testing.T) {
	rawXML := `<i>
		<d p="12.5,1,25,16711680,1700000000,0,abc,998877">hello, {world}\n</d>
		<d p="bad_time,1,25,16777215,1700000000,0,abc,111">skip me</d>
		<d p="5.0,5,25,16777215,1700000000,0,abc,222">   </d>
	</i>`
	ass, err := ConvertXMLToASS([]byte(rawXML), "12345")
	if err != nil {
		t.Fatalf("ConvertXMLToASS failed: %v", err)
	}
	if strings.Contains(ass, "skip me") {
		t.Fatal("invalid timestamp danmaku should be skipped")
	}
	if !strings.Contains(ass, "Dialogue: 0,0:00:12.50,0:00:22.50,dark,998877,0000,0000,0000,,") {
		t.Fatalf("expected danmaku ID in ASS Name field, got:\n%s", ass)
	}
	if !strings.Contains(ass, `hello, （world）／n`) {
		t.Fatalf("expected escaped ASS control chars, got:\n%s", ass)
	}
}

func TestSignParamsDASHParsingAndSCPDRoute(t *testing.T) {
	q1 := SignParams(map[string]string{"cid": "123", "qn": "80"}, 1700000000, "demo_key", "demo_sec")
	q2 := SignParams(map[string]string{"qn": "80", "cid": "123"}, 1700000000, "demo_key", "demo_sec")
	if q1 != q2 || !strings.Contains(q1, "&sign=") {
		t.Fatalf("unexpected signed query: %q vs %q", q1, q2)
	}

	dashJSON := `{"code":0,"data":{"quality":80,"accept_quality":[80,64],"accept_description":["1080P","720P"],"dash":{"video":[{"id":64,"base_url":"v720"},{"id":80,"base_url":"v1080"}],"audio":[{"id":30216,"base_url":"a64"},{"id":30280,"base_url":"a192"}]}}}`
	res, err := ParsePlayURLResponse([]byte(dashJSON), 80)
	if err != nil {
		t.Fatalf("ParsePlayURLResponse failed: %v", err)
	}
	if res.VideoURL != "v1080" || res.AudioURL != "a192" || res.Quality.CurQn != 80 {
		t.Fatalf("unexpected DASH result: %+v", res)
	}

	cfg := config.DefaultSettings()
	store := state.NewStore(80)
	p := NewProtocol(cfg, t.TempDir(), store, renderer.NewNoopRenderer(store, nil), nil)
	mux := http.NewServeMux()
	p.RegisterRoutes(mux)

	req := httptest.NewRequest(http.MethodGet, "/dlna/NirvanaControl.xml", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "SetDanmakuSwitch") {
		t.Fatalf("unexpected NirvanaControl.xml response: %d", rec.Code)
	}
}

func TestParseVideoInfoResponse(t *testing.T) {
	viewJSON := `{"code":0,"data":{"title":"测试合集","auto_play":{"cid_list":[
		{"aid":100,"title":"P1","long_title":"第一集","is_portrait":false,"playurl_args":{"object_id":100,"cid":1001}},
		{"aid":100,"title":"P2","long_title":"","is_portrait":true,"playurl_args":{"object_id":100,"cid":1002}}
	]}}}`
	title, items, idx, err := ParseVideoInfoResponse([]byte(viewJSON), "1002")
	if err != nil {
		t.Fatalf("ParseVideoInfoResponse failed: %v", err)
	}
	if title != "测试合集" || len(items) != 2 || idx != 1 || items[0].Title != "第一集" || items[1].Title != "P2" {
		t.Fatalf("unexpected video info result: title=%q idx=%d items=%+v", title, idx, items)
	}
}
