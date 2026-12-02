//go:build !darwin && !windows

package autostart

import (
	"errors"
	"os"
	"path/filepath"
)

func desktopEntryPath() (string, error) {
	cfgDir, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(cfgDir, "autostart", "macast-rtx-go.desktop"), nil
}

func syncForOS(enabled bool, execPath string) error {
	p, err := desktopEntryPath()
	if err != nil {
		return err
	}
	if !enabled {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, BuildDesktopEntry(execPath), 0o644)
}
