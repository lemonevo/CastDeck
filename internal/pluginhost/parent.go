// Package pluginhost contains helpers shared by out-of-process CastDeck plugins.
package pluginhost

import (
	"context"
	"log/slog"
	"os"
	"time"
)

const parentPollInterval = 5 * time.Second

// ExitOnParentExit cancels the plugin once the CastDeck process that launched
// it is gone, so a crashed or force-quit app cannot leave plugin processes
// (and their children, e.g. uxplay) running forever.
func ExitOnParentExit(ctx context.Context, stop context.CancelFunc, logger *slog.Logger) {
	parent := os.Getppid()
	if parent <= 1 {
		return
	}
	go func() {
		ticker := time.NewTicker(parentPollInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if os.Getppid() != parent {
					if logger != nil {
						logger.Info("launcher exited; stopping plugin", "parent", parent)
					}
					stop()
					return
				}
			}
		}
	}()
}
