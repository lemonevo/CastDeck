//go:build windows

package autostart

import (
	"os/exec"

	"castdeck/internal/procutil"
)

const runRegKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func syncForOS(enabled bool, execPath string) error {
	if !enabled {
		cmd := exec.Command("reg", "delete", runRegKey, "/v", WindowsName, "/f")
		procutil.HideWindow(cmd)
		_ = cmd.Run()
		return nil
	}
	cmd := exec.Command("reg", "add", runRegKey, "/v", WindowsName, "/t", "REG_SZ", "/d", `"`+execPath+`"`, "/f")
	procutil.HideWindow(cmd)
	return cmd.Run()
}
