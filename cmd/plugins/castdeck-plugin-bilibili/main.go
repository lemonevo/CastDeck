package main

import (
	"context"
	"flag"
	"io"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"castdeck/internal/config"
	"castdeck/internal/nva"
	"castdeck/internal/pluginhost"
	"castdeck/internal/pluginrpc"
	"castdeck/internal/state"
)

func main() {
	cfgPath := flag.String("config", "", "Path to castdeck_setting.json")
	cfgDir := flag.String("config-dir", "", "CastDeck config directory")
	flag.Parse()

	if *cfgDir == "" && *cfgPath != "" {
		*cfgDir = filepath.Dir(*cfgPath)
	}
	if *cfgDir == "" {
		if d, err := config.DefaultConfigDir(); err == nil {
			*cfgDir = d
		}
	}
	if *cfgPath == "" && *cfgDir != "" {
		*cfgPath = filepath.Join(*cfgDir, config.SettingsFile)
	}

	var logWriter io.Writer = os.Stderr
	if *cfgDir != "" {
		if err := os.MkdirAll(*cfgDir, 0o755); err == nil {
			if lf, err := os.OpenFile(filepath.Join(*cfgDir, "nva-plugin.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644); err == nil {
				logWriter = io.MultiWriter(os.Stderr, lf)
				defer lf.Close()
			}
		}
	}
	logger := slog.New(slog.NewTextHandler(logWriter, &slog.HandlerOptions{Level: slog.LevelInfo}))

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		logger.Error("load config failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pluginhost.ExitOnParentExit(ctx, stop, logger)

	store := state.NewStore(cfg.PlayerDefaultVolume)
	hostRend := pluginrpc.NewHostRendererClient(os.Stdout)
	go pluginrpc.ReadHostStateLoop(os.Stdin, store)

	cfgStore := config.NewStore(cfg)
	proto := nva.NewProtocol(cfgStore, *cfgDir, store, hostRend, logger)
	defer func() { _ = proto.Stop() }()

	mux := http.NewServeMux()
	proto.RegisterRoutes(mux)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		logger.Error("listen failed", "err", err)
		os.Exit(1)
	}
	tcpAddr := ln.Addr().(*net.TCPAddr)
	srv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
	}

	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()

	hostRend.SendReady(tcpAddr.Port)
	if err := srv.Serve(pluginrpc.WrapNVAListener(ln)); err != nil && err != http.ErrServerClosed {
		logger.Error("nva plugin server exited", "err", err)
		os.Exit(1)
	}
}
