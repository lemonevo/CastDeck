//go:build !windows

package procutil

import "os/exec"

// HideWindow is a no-op on non-Windows platforms.
func HideWindow(cmd *exec.Cmd) *exec.Cmd { return cmd }

// NoConsoleWindow is a no-op on non-Windows platforms.
func NoConsoleWindow(cmd *exec.Cmd) *exec.Cmd { return cmd }
