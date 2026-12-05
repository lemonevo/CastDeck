package procutil

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// StartDetached starts cmd and reaps it asynchronously so short-lived helper
// processes (xdg-open, notify-send, open, rundll32) never remain as zombies.
func StartDetached(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

// OpenURL opens a URL in the host's default web browser.
func OpenURL(target string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", target)
	case "windows":
		cmd = HideWindow(exec.Command("rundll32", "url.dll,FileProtocolHandler", target))
	default:
		cmd = exec.Command("xdg-open", target)
	}
	return StartDetached(cmd)
}

// OpenDir opens a local directory in the host's file manager.
func OpenDir(dir string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", dir)
	case "windows":
		cmd = exec.Command("explorer", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	return StartDetached(cmd)
}

// CopyToClipboard copies text to the system clipboard across macOS, Windows, and Linux.
func CopyToClipboard(text string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()

	switch runtime.GOOS {
	case "darwin":
		c := exec.CommandContext(ctx, "pbcopy")
		c.Stdin = strings.NewReader(text)
		_ = c.Run()
	case "windows":
		c := HideWindow(exec.CommandContext(ctx, "clip"))
		c.Stdin = strings.NewReader(text)
		_ = c.Run()
	default:
		for _, args := range [][]string{
			{"wl-copy"},
			{"xclip", "-selection", "clipboard"},
			{"xsel", "--clipboard", "--input"},
		} {
			if p, err := exec.LookPath(args[0]); err == nil {
				c := exec.CommandContext(ctx, p, args[1:]...)
				c.Stdin = strings.NewReader(text)
				if c.Run() == nil {
					return
				}
			}
		}
	}
}
