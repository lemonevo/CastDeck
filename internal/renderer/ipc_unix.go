//go:build !windows

package renderer

import (
	"net"
	"os"
	"time"
)

func dialMPVIPC(path string) (net.Conn, error) {
	return net.DialTimeout("unix", path, 2*time.Second)
}

func cleanupMPVIPCPath(path string) {
	if path != "" {
		_ = os.Remove(path)
	}
}
