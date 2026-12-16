package server

import (
	"context"
	"time"
)

// effectiveDelayMs resolves the effective delay for one response/emission:
// a declared local delay (including explicit zero) replaces the global default.
func effectiveDelayMs(global time.Duration, localMs int, hasLocal bool) int {
	if hasLocal {
		return localMs
	}
	if global <= 0 {
		return 0
	}
	return int(global.Milliseconds())
}

// waitForDelay waits delayMs while honoring request and server-lifecycle
// cancellation. It reports whether the wait completed and the caller may write.
func waitForDelay(ctx context.Context, lifecycle context.Context, delayMs int) bool {
	if ctx == nil {
		ctx = context.Background()
	}
	if lifecycle == nil {
		lifecycle = context.Background()
	}
	if ctx.Err() != nil || lifecycle.Err() != nil {
		return false
	}
	if delayMs <= 0 {
		return true
	}
	timer := time.NewTimer(time.Duration(delayMs) * time.Millisecond)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-lifecycle.Done():
		return false
	case <-timer.C:
		return ctx.Err() == nil && lifecycle.Err() == nil
	}
}
