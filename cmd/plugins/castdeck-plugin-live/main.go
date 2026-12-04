package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"castdeck/internal/config"
	"castdeck/internal/pluginrpc"
	"castdeck/internal/renderer"
	"castdeck/internal/state"
)

func main() {
	cfgPath := flag.String("config", "", "Path to castdeck_setting.json")
	cfgDir := flag.String("config-dir", "", "CastDeck config directory")
	mpvBin := flag.String("mpv", "mpv", "Path to mpv executable")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if *cfgDir == "" && *cfgPath != "" {
		*cfgDir = filepath.Dir(*cfgPath)
	}
	if *cfgPath == "" && *cfgDir != "" {
		*cfgPath = filepath.Join(*cfgDir, config.SettingsFile)
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		logger.Error("load config failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	store := state.NewStore(cfg.PlayerDefaultVolume)
	cfgStore := config.NewStore(cfg)
	r := renderer.NewLiveRenderer(cfgStore, *cfgDir, *mpvBin, store, logger)
	if err := pluginrpc.ServeRenderer(ctx, r, store); err != nil {
		logger.Error("live plugin exited", "err", err)
		os.Exit(1)
	}
}
