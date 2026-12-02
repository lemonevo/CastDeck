//go:build windows

package renderer

import (
	"fmt"
	"net"
	"os"
	"time"
)

type pipeConn struct {
	*os.File
}

func (p pipeConn) LocalAddr() net.Addr                { return dummyAddr("pipe") }
func (p pipeConn) RemoteAddr() net.Addr               { return dummyAddr("pipe") }
func (p pipeConn) SetDeadline(time.Time) error        { return nil }
func (p pipeConn) SetReadDeadline(time.Time) error    { return nil }
func (p pipeConn) SetWriteDeadline(time.Time) error   { return nil }

type dummyAddr string

func (d dummyAddr) Network() string { return string(d) }
func (d dummyAddr) String() string  { return string(d) }

func dialMPVIPC(path string) (net.Conn, error) {
	f, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		return nil, fmt.Errorf("open windows mpv pipe %s: %w", path, err)
	}
	return pipeConn{File: f}, nil
}

func cleanupMPVIPCPath(string) {}
