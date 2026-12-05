package renderer

import (
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"sync"

	"castdeck/internal/config"
	"castdeck/internal/procutil"
)

var rtxPattern = regexp.MustCompile(`(^|[\s-])RTX([\s-]|$)`)

// RTXCapability describes whether the host supports NVIDIA RTX Video VSR/HDR.
type RTXCapability struct {
	Supported bool
	Detected  bool
	GPUs      []string
}

var (
	rtxOnce   sync.Once
	cachedRTX RTXCapability
)

// IsSupportedRTXGPU returns true when a display adapter name identifies an NVIDIA RTX GPU.
func IsSupportedRTXGPU(name string) bool {
	norm := strings.ToUpper(strings.TrimSpace(name))
	return strings.Contains(norm, "NVIDIA") && rtxPattern.MatchString(norm)
}

// DetectRTXCapability probes NVIDIA RTX Video capability (Windows-only feature).
func DetectRTXCapability() RTXCapability {
	rtxOnce.Do(func() {
		if runtime.GOOS != "windows" {
			cachedRTX = RTXCapability{Supported: false, Detected: true}
			return
		}
		var gpus []string
		cmd := exec.Command("nvidia-smi", "--query-gpu=name", "--format=csv,noheader")
		procutil.HideWindow(cmd)
		if out, err := cmd.Output(); err == nil {
			for _, line := range strings.Split(string(out), "\n") {
				if name := strings.TrimSpace(line); name != "" {
					gpus = append(gpus, name)
				}
			}
		}
		if len(gpus) == 0 {
			gpus = detectFallbackGPUs()
		}
		supported := false
		for _, name := range gpus {
			if IsSupportedRTXGPU(name) {
				supported = true
				break
			}
		}
		cachedRTX = RTXCapability{
			Supported: supported,
			Detected:  len(gpus) > 0,
			GPUs:      gpus,
		}
	})
	return cachedRTX
}

// BuildRTXMPVArgs returns Windows mpv flags enabling RTX Video Super Resolution / HDR.
func BuildRTXMPVArgs(cfg *config.Settings, rtxScriptPath string, goos string, cap RTXCapability) []string {
	if goos != "windows" || !cap.Supported {
		return nil
	}
	vsr := cfg.RTXVideoVSR == 1
	hdr := cfg.RTXVideoHDR == 1
	if !vsr && !hdr {
		return nil
	}
	args := []string{
		"--vo=gpu-next",
		"--gpu-api=d3d11",
		"--script-opts-append=macast_rtx-vsr=" + boolYesNo(vsr),
		"--script-opts-append=macast_rtx-hdr=" + boolYesNo(hdr),
	}
	if strings.TrimSpace(rtxScriptPath) != "" {
		args = append(args, "--script="+rtxScriptPath)
	}
	if hdr {
		args = append(args, "--target-colorspace-hint=yes")
	}
	return args
}

func boolYesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
