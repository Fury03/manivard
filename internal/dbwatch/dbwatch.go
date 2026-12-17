// Package dbwatch ends the process when the database stays unreachable, so the platform
// restarts it with fresh connections instead of leaving it hung.
package dbwatch

import (
	"context"
	"log/slog"
	"os"
	"time"
)

// Config sets the check. Zero values use the defaults: every 15 s, 5 s per ping, exit after 8 misses.
type Config struct {
	Interval time.Duration
	Timeout  time.Duration
	Failures int
	// Exit is called after Failures consecutive misses; nil exits the process with status 1.
	Exit func()
	Log  *slog.Logger
}

// Run pings until ctx ends. It returns after calling Exit.
func Run(ctx context.Context, ping func(context.Context) error, c Config) {
	if c.Interval <= 0 {
		c.Interval = 15 * time.Second
	}
	if c.Timeout <= 0 {
		c.Timeout = 5 * time.Second
	}
	if c.Failures <= 0 {
		c.Failures = 8
	}
	if c.Exit == nil {
		c.Exit = func() { os.Exit(1) }
	}
	if c.Log == nil {
		c.Log = slog.Default()
	}
	misses := 0
	t := time.NewTicker(c.Interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		pctx, cancel := context.WithTimeout(ctx, c.Timeout)
		err := ping(pctx)
		cancel()
		if err == nil {
			misses = 0
			continue
		}
		if ctx.Err() != nil {
			return
		}
		misses++
		c.Log.Warn("database ping failed", "misses", misses, "of", c.Failures, "err", err)
		if misses >= c.Failures {
			c.Log.Error("database unreachable, exiting so the platform restarts the process")
			c.Exit()
			return
		}
	}
}
