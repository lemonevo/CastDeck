//go:build darwin

package airplay

import (
	"os"
	"path/filepath"
)

func darwinUxPlayAccessoryDylib() string {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return ""
	}
	candidates := []string{
		filepath.Join(filepath.Dir(exe), "..", "Helpers", "libuxplay_accessory.dylib"),
		filepath.Join(filepath.Dir(exe), "libuxplay_accessory.dylib"),
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}
