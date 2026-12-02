//go:build windows

package autostart

import "os/exec"

const runRegKey = `HKCU\Software\Microsoft\Windows\CurrentVersion\Run`

func syncForOS(enabled bool, execPath string) error {
	if !enabled {
		_ = exec.Command("reg", "delete", runRegKey, "/v", WindowsName, "/f").Run()
		return nil
	}
	return exec.Command("reg", "add", runRegKey, "/v", WindowsName, "/t", "REG_SZ", "/d", `"`+execPath+`"`, "/f").Run()
}
