//go:build windows

package renderer

import (
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"syscall"
	"time"
	"unsafe"
)

var (
	kernel32                = syscall.NewLazyDLL("kernel32.dll")
	procCreateEventW        = kernel32.NewProc("CreateEventW")
	procGetOverlappedResult = kernel32.NewProc("GetOverlappedResult")
	procCancelIoEx          = kernel32.NewProc("CancelIoEx")
	procResetEvent          = kernel32.NewProc("ResetEvent")
)

const (
	errIOPending  = syscall.Errno(997) // ERROR_IO_PENDING
	errBrokenPipe = syscall.Errno(109) // ERROR_BROKEN_PIPE
	errPipeEnded  = syscall.Errno(232) // ERROR_NO_DATA
	errOpAborted  = syscall.Errno(995) // ERROR_OPERATION_ABORTED
)

// pipeConn wraps an overlapped Windows named pipe handle so concurrent Read
// (from the mpv event loop) and Write (from sendCommand) never deadlock.
// Opening a Windows named pipe synchronously via os.OpenFile serializes all
// I/O on the handle, causing Write to block forever while Read waits for events.
type pipeConn struct {
	h       syscall.Handle
	readMu  sync.Mutex
	rEv     syscall.Handle
	writeMu sync.Mutex
	wEv     syscall.Handle

	closeOnce sync.Once
	closed    bool
	closeMu   sync.RWMutex
}

func createManualResetEvent() (syscall.Handle, error) {
	r1, _, err := procCreateEventW.Call(0, 1, 0, 0)
	if r1 == 0 {
		return 0, err
	}
	return syscall.Handle(r1), nil
}

func dialMPVIPC(path string) (net.Conn, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, fmt.Errorf("invalid windows mpv pipe path %s: %w", path, err)
	}
	h, err := syscall.CreateFile(
		name,
		syscall.GENERIC_READ|syscall.GENERIC_WRITE,
		0,
		nil,
		syscall.OPEN_EXISTING,
		syscall.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("open windows mpv pipe %s: %w", path, err)
	}
	rEv, err := createManualResetEvent()
	if err != nil {
		_ = syscall.CloseHandle(h)
		return nil, fmt.Errorf("create pipe read event: %w", err)
	}
	wEv, err := createManualResetEvent()
	if err != nil {
		_ = syscall.CloseHandle(rEv)
		_ = syscall.CloseHandle(h)
		return nil, fmt.Errorf("create pipe write event: %w", err)
	}
	return &pipeConn{h: h, rEv: rEv, wEv: wEv}, nil
}

func (p *pipeConn) Read(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	p.readMu.Lock()
	defer p.readMu.Unlock()

	p.closeMu.RLock()
	if p.closed {
		p.closeMu.RUnlock()
		return 0, net.ErrClosed
	}
	h := p.h
	ev := p.rEv
	p.closeMu.RUnlock()

	_, _, _ = procResetEvent.Call(uintptr(ev))
	ov := syscall.Overlapped{HEvent: ev}
	var n uint32
	err := syscall.ReadFile(h, b, &n, &ov)
	if err == nil {
		return int(n), nil
	}
	if !errors.Is(err, errIOPending) {
		return 0, normalizePipeErr(err)
	}
	r1, _, gerr := procGetOverlappedResult.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&ov)),
		uintptr(unsafe.Pointer(&n)),
		1, // bWait = TRUE
	)
	if r1 == 0 {
		return 0, normalizePipeErr(gerr)
	}
	return int(n), nil
}

func (p *pipeConn) Write(b []byte) (int, error) {
	if len(b) == 0 {
		return 0, nil
	}
	p.writeMu.Lock()
	defer p.writeMu.Unlock()

	p.closeMu.RLock()
	if p.closed {
		p.closeMu.RUnlock()
		return 0, net.ErrClosed
	}
	h := p.h
	ev := p.wEv
	p.closeMu.RUnlock()

	_, _, _ = procResetEvent.Call(uintptr(ev))
	ov := syscall.Overlapped{HEvent: ev}
	var n uint32
	err := syscall.WriteFile(h, b, &n, &ov)
	if err == nil {
		return int(n), nil
	}
	if !errors.Is(err, errIOPending) {
		return 0, normalizePipeErr(err)
	}
	r1, _, gerr := procGetOverlappedResult.Call(
		uintptr(h),
		uintptr(unsafe.Pointer(&ov)),
		uintptr(unsafe.Pointer(&n)),
		1, // bWait = TRUE
	)
	if r1 == 0 {
		return 0, normalizePipeErr(gerr)
	}
	return int(n), nil
}

func (p *pipeConn) Close() error {
	var closeErr error
	p.closeOnce.Do(func() {
		p.closeMu.Lock()
		p.closed = true
		h := p.h
		rEv := p.rEv
		wEv := p.wEv
		p.closeMu.Unlock()

		_, _, _ = procCancelIoEx.Call(uintptr(h), 0)
		closeErr = syscall.CloseHandle(h)
		_ = syscall.CloseHandle(rEv)
		_ = syscall.CloseHandle(wEv)
	})
	return closeErr
}

func normalizePipeErr(err error) error {
	if errors.Is(err, errBrokenPipe) || errors.Is(err, errPipeEnded) {
		return io.EOF
	}
	if errors.Is(err, errOpAborted) {
		return net.ErrClosed
	}
	return err
}

func (p *pipeConn) LocalAddr() net.Addr              { return dummyAddr("pipe") }
func (p *pipeConn) RemoteAddr() net.Addr             { return dummyAddr("pipe") }
func (p *pipeConn) SetDeadline(time.Time) error      { return nil }
func (p *pipeConn) SetReadDeadline(time.Time) error  { return nil }
func (p *pipeConn) SetWriteDeadline(time.Time) error { return nil }

type dummyAddr string

func (d dummyAddr) Network() string { return string(d) }
func (d dummyAddr) String() string  { return string(d) }

func cleanupMPVIPCPath(string) {}
