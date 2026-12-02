//go:build !windows

package renderer

func detectFallbackGPUs() []string {
	return nil
}
