package renderer

import (
	"bufio"
	"context"
	"encoding/json"
	"net"
	"slices"
	"testing"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/state"
)

func TestRTXGPUDetectionAndArgs(t *testing.T) {
	if !IsSupportedRTXGPU("NVIDIA GeForce RTX 4070") {
		t.Fatal("expected RTX 4070 to be supported")
	}
	if IsSupportedRTXGPU("NVIDIA GeForce GTX 1080 Ti") {
		t.Fatal("expected GTX 1080 Ti not to be supported")
	}

	cfg := config.DefaultSettings()
	cfg.RTXVideoVSR = 1
	cfg.RTXVideoHDR = 1
	args := BuildMPVArgs(cfg, `\\.\pipe\test`, "", `C:\rtx_video.lua`, "windows", RTXCapability{Supported: true, Detected: true})
	for _, want := range []string{"--hwdec=d3d11va", "--vo=gpu-next", "--gpu-api=d3d11", "--target-colorspace-hint=yes"} {
		if !slices.Contains(args, want) {
			t.Fatalf("expected %q in Windows RTX mpv args: %v", want, args)
		}
	}
}

func TestDarwinArgsBringWindowToFront(t *testing.T) {
	cfg := config.DefaultSettings()
	args := BuildMPVArgs(cfg, "/tmp/mpv.sock", "", "", "darwin", RTXCapability{})
	if !slices.Contains(args, "--macos-app-activation-policy=regular") {
		t.Fatalf("expected regular activation policy on darwin so the window can come forward, got %v", args)
	}
	if slices.Contains(args, "--macos-app-activation-policy=accessory") {
		t.Fatalf("accessory activation policy prevents the window from coming forward: %v", args)
	}
	if !slices.Contains(args, "--focus-on=open") {
		t.Fatalf("expected --focus-on=open so a cast is brought to the front, got %v", args)
	}
}

func TestMPVJSONIPCCommandsAndEvents(t *testing.T) {
	serverConn, clientConn := net.Pipe()
	defer serverConn.Close()
	defer clientConn.Close()

	received := make(chan []any, 32)
	readerDone := make(chan struct{})
	go func() {
		defer close(readerDone)
		sc := bufio.NewScanner(serverConn)
		for sc.Scan() {
			var payload struct {
				Command []any `json:"command"`
			}
			if json.Unmarshal(sc.Bytes(), &payload) == nil {
				received <- payload.Command
			}
		}
	}()

	cfg := config.DefaultSettings()
	store := state.NewStore(75)
	r := NewMPVRenderer(config.NewStore(cfg), "", "mpv", store, nil)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	// Queue a subtitle before file-loaded to verify deferred sub-add
	_ = r.SetSubtitleFile("/tmp/danmaku.ass", "弹幕")

	go r.attachIPCConn(ctx, clientConn)

	// Push simulated mpv events after client reader attaches
	go func() {
		_, _ = serverConn.Write([]byte(`{"event":"start-file"}` + "\n"))
		_, _ = serverConn.Write([]byte(`{"id":2,"data":125.7}` + "\n"))
		_, _ = serverConn.Write([]byte(`{"id":5,"data":3661.0}` + "\n"))
		_, _ = serverConn.Write([]byte(`{"event":"file-loaded"}` + "\n"))
	}()

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		snap := store.Snapshot()
		if snap.Position == "00:02:05" && snap.Duration == "01:01:01" {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	snap := store.Snapshot()
	if snap.Position != "00:02:05" || snap.Duration != "01:01:01" {
		t.Fatalf("unexpected state from mpv IPC events: %+v", snap)
	}

	if err := r.Seek("00:05:00"); err != nil {
		t.Fatalf("Seek command failed: %v", err)
	}
	cfg.PlayerOntop = 0
	cfg.PlayerHW = 0
	r.ApplyLiveSettings()

	foundSub := false
	foundSeek := false
	foundOntop := false
	foundHwdec := false
	timeout := time.After(2 * time.Second)
	for !(foundSub && foundSeek && foundOntop && foundHwdec) {
		select {
		case cmd := <-received:
			if len(cmd) > 0 && cmd[0] == "sub-add" {
				foundSub = true
			}
			if len(cmd) >= 2 && cmd[0] == "seek" && cmd[1] == "00:05:00" {
				foundSeek = true
			}
			if len(cmd) >= 3 && cmd[0] == "set_property" && cmd[1] == "ontop" && cmd[2] == false {
				foundOntop = true
			}
			if len(cmd) >= 3 && cmd[0] == "set_property" && cmd[1] == "hwdec" && cmd[2] == "no" {
				foundHwdec = true
			}
		case <-timeout:
			t.Fatalf("timed out waiting for IPC commands (sub=%v, seek=%v, ontop=%v, hwdec=%v)", foundSub, foundSeek, foundOntop, foundHwdec)
		}
	}
	cancel()
	_ = clientConn.Close()
	_ = serverConn.Close()
	<-readerDone
}

func TestSwitchableRendererAndIINAStartParsing(t *testing.T) {
	store := state.NewStore(80)
	noop := NewNoopRenderer(store, nil)
	sw := NewSwitchableRenderer(noop)
	if sw.Name() != "Noop" {
		t.Fatalf("expected Noop, got %s", sw.Name())
	}
	pot := NewPotPlayerRenderer(config.NewStore(config.DefaultSettings()), store, nil)
	if err := sw.Swap(context.Background(), pot); err != nil {
		t.Fatalf("Swap failed: %v", err)
	}
	if sw.Name() != "PotPlayer" {
		t.Fatalf("expected PotPlayer after Swap, got %s", sw.Name())
	}
	if parseStartSeconds("01:02:03") != 3723 || parseStartSeconds("45") != 45 {
		t.Fatal("unexpected parseStartSeconds result")
	}

	iinaArgs := BuildIINAArgs("/tmp/iina.sock", 30, "https://example.com/video.mp4")
	for _, want := range []string{"--no-stdin", "--keep-running", "--mpv-input-ipc-server=/tmp/iina.sock", "--mpv-start=30", "https://example.com/video.mp4"} {
		if !slices.Contains(iinaArgs, want) {
			t.Fatalf("expected %q in IINA args: %v", want, iinaArgs)
		}
	}
	if slices.Contains(iinaArgs, "--") {
		t.Fatalf("did not expect -- before mediaURL in iina-cli args (in iina-cli -- introduces raw mpv options): %v", iinaArgs)
	}
	if iinaArgsNoStart := BuildIINAArgs("/tmp/iina.sock", 0, "https://example.com/live.m3u8"); slices.Contains(iinaArgsNoStart, "--mpv-start=0") {
		t.Fatalf("did not expect --mpv-start=0 when startSec is 0: %v", iinaArgsNoStart)
	}

	m3u := "#EXTM3U\n#EXTINF:-1,CCTV-1\n" + "http" + "://example.com/cctv1.m3u8\n#EXTINF:-1,CCTV-5\n" + "http" + "://example.com/cctv5.m3u8\n"
	entries := ParseM3U8Entries(m3u)
	if len(entries) != 2 || entries[0].Title != "CCTV-1" || entries[1].Title != "CCTV-5" {
		t.Fatalf("unexpected ParseM3U8Entries: %+v", entries)
	}
}
