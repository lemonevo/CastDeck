//go:build darwin

package autostart

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
)

func launchAgentPath() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, "Library", "LaunchAgents", AppLabel+".plist"), nil
}

func syncForOS(enabled bool, execPath string) error {
	plistPath, err := launchAgentPath()
	if err != nil {
		return err
	}
	if !enabled {
		_ = exec.Command("launchctl", "unload", plistPath).Run()
		if err := os.Remove(plistPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(plistPath), 0o755); err != nil {
		return err
	}
	tmp := plistPath + ".tmp"
	if err := os.WriteFile(tmp, BuildLaunchAgentPlist(execPath), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, plistPath); err != nil {
		return err
	}
	_ = exec.Command("launchctl", "load", plistPath).Run()
	return nil
}
