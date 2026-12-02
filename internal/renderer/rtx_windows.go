//go:build windows

package renderer

import (
	"syscall"
	"unsafe"
)

var (
	user32RTX              = syscall.NewLazyDLL("user32.dll")
	procEnumDisplayDevices = user32RTX.NewProc("EnumDisplayDevicesW")
)

type displayDeviceW struct {
	cb           uint32
	deviceName   [32]uint16
	deviceString [128]uint16
	stateFlags   uint32
	deviceID     [128]uint16
	deviceKey    [128]uint16
}

func detectFallbackGPUs() []string {
	var gpus []string
	seen := map[string]struct{}{}
	for i := uint32(0); i < 16; i++ {
		var dd displayDeviceW
		dd.cb = uint32(unsafe.Sizeof(dd))
		ret, _, _ := procEnumDisplayDevices.Call(0, uintptr(i), uintptr(unsafe.Pointer(&dd)), 0)
		if ret == 0 {
			break
		}
		name := syscall.UTF16ToString(dd.deviceString[:])
		if name == "" {
			continue
		}
		if _, ok := seen[name]; !ok {
			seen[name] = struct{}{}
			gpus = append(gpus, name)
		}
	}
	return gpus
}
