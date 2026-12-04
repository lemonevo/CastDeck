package main

import (
	"context"
	"flag"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"castdeck/internal/airplay"
	"castdeck/internal/config"
	"castdeck/internal/pluginhost"
)

func main() {
	cfgPath := flag.String("config", "", "Path to castdeck_setting.json")
	flag.Parse()

	logger := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelInfo}))
	if *cfgPath == "" {
		if d, err := config.DefaultConfigDir(); err == nil {
			*cfgPath = filepath.Join(d, config.SettingsFile)
		}
	}

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		logger.Error("load config failed", "err", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	pluginhost.ExitOnParentExit(ctx, stop, logger)

	ap := airplay.NewCompanion(cfg, logger)
	if err := ap.Start(ctx); err != nil {
		logger.Error("airplay plugin exited with error", "err", err)
		os.Exit(1)
	}
}
