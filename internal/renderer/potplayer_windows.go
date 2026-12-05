//go:build windows

package renderer

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// detectPotPlayerFromRegistry queries standard Windows Registry keys written by
// the official PotPlayer installer (both 64-bit and 32-bit, HKCU and HKLM, plus App Paths).
func detectPotPlayerFromRegistry() []string {
	var results []string
	addIfNonEmpty := func(s string) {
		s = strings.TrimSpace(strings.Trim(s, `"`))
		if s != "" {
			results = append(results, s)
		}
	}

	type regQuery struct {
		root  syscall.Handle
		path  string
		value string
	}
	queries := []regQuery{
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\DAUM\PotPlayer64`, "ProgramPath"},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\DAUM\PotPlayer64`, "ProgramPath"},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\DAUM\PotPlayer`, "ProgramPath"},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\DAUM\PotPlayer`, "ProgramPath"},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\WOW6432Node\DAUM\PotPlayer`, "ProgramPath"},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\PotPlayerMini64.exe`, ""},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\PotPlayer64.exe`, ""},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\PotPlayerMini.exe`, ""},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\PotPlayer.exe`, ""},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\PotPlayerMini64.exe`, ""},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\App Paths\PotPlayer64.exe`, ""},
	}
	for _, q := range queries {
		if v, ok := readRegString(q.root, q.path, q.value); ok {
			addIfNonEmpty(v)
		}
	}

	// Also check Uninstall DisplayIcon / InstallLocation entries.
	uninstallRoots := []struct {
		root syscall.Handle
		path string
	}{
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\PotPlayer64`},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\PotPlayer`},
		{syscall.HKEY_LOCAL_MACHINE, `SOFTWARE\WOW6432Node\Microsoft\Windows\CurrentVersion\Uninstall\PotPlayer`},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\PotPlayer64`},
		{syscall.HKEY_CURRENT_USER, `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\PotPlayer`},
	}
	for _, u := range uninstallRoots {
		if loc, ok := readRegString(u.root, u.path, "InstallLocation"); ok && strings.TrimSpace(loc) != "" {
			for _, exe := range potPlayerExeNames {
				addIfNonEmpty(filepath.Join(strings.TrimSpace(loc), exe))
			}
		}
		if icon, ok := readRegString(u.root, u.path, "DisplayIcon"); ok && strings.TrimSpace(icon) != "" {
			// Strip optional ",0" icon index suffix.
			if idx := strings.LastIndex(icon, ","); idx > 0 {
				icon = icon[:idx]
			}
			addIfNonEmpty(icon)
		}
	}
	return results
}

func readRegString(root syscall.Handle, subkey, valueName string) (string, bool) {
	subPtr, err := syscall.UTF16PtrFromString(subkey)
	if err != nil {
		return "", false
	}
	var h syscall.Handle
	if err := syscall.RegOpenKeyEx(root, subPtr, 0, syscall.KEY_READ, &h); err != nil {
		return "", false
	}
	defer syscall.RegCloseKey(h)

	var valPtr *uint16
	if valueName != "" {
		valPtr, err = syscall.UTF16PtrFromString(valueName)
		if err != nil {
			return "", false
		}
	}
	var typ uint32
	var bufLen uint32
	if err := syscall.RegQueryValueEx(h, valPtr, nil, &typ, nil, &bufLen); err != nil || bufLen == 0 {
		return "", false
	}
	if typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ {
		return "", false
	}
	buf := make([]uint16, bufLen/2+1)
	if err := syscall.RegQueryValueEx(h, valPtr, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &bufLen); err != nil {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}
