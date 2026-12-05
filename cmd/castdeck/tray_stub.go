//go:build (!darwin || !cgo) && !windows && !linux

package main

import "context"

func refreshTrayMenu() {}

func showTrayAlert(_, _, _ string) {}

func runWithTray(
	ctx context.Context,
	_ func() trayMenuState,
	_ func(action string),
) {
	<-ctx.Done()
}
