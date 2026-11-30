//go:build !windows

package app

import (
	"context"
	"syscall"
	"testing"
	"time"
)

func cpuSeconds(t *testing.T) float64 {
	t.Helper()

	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		t.Skipf("getrusage: %v", err)
	}

	return float64(ru.Utime.Sec+ru.Stime.Sec) + float64(ru.Utime.Usec+ru.Stime.Usec)/1e6
}

// TestIdleTickCPUStaysLow drives the app tick with no input for two seconds,
// the way the window loop would, and fails when it burns CPU doing nothing.
func TestIdleTickCPUStaysLow(t *testing.T) {
	app := newTestApp(t)
	ctx := context.Background()

	// Let first-frame work (scans, fonts, watchers) finish before measuring.
	for range 30 {
		if err := app.tickWatch(ctx); err != nil {
			t.Fatal(err)
		}

		time.Sleep(10 * time.Millisecond)
	}

	startCPU, start := cpuSeconds(t), time.Now()

	for time.Since(start) < 2*time.Second {
		if err := app.tickWatch(ctx); err != nil {
			t.Fatal(err)
		}

		time.Sleep(16 * time.Millisecond)
	}

	used := cpuSeconds(t) - startCPU
	wall := time.Since(start).Seconds()

	if used/wall > 0.40 {
		t.Fatalf("idle tick used %.0f%% of a core (%.2fs CPU in %.2fs); the budget is 40%%", used/wall*100, used, wall)
	}

	t.Logf("idle tick CPU: %.1f%% of a core", used/wall*100)
}
