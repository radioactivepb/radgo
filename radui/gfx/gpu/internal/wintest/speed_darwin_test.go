//go:build arm64

package main

import (
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/metal"
)

// openCard opens the Mac's card.
func openCard(tb testing.TB) *metal.Device {
	d, err := metal.Open(metal.Options{})
	if err != nil {
		if os.Getenv("RADUI_GPU_TEST") != "" {
			tb.Fatal(err)
		}
		tb.Skip(err)
	}
	return d
}

var began = time.Now()

// now returns the time on a clock that is good for short times.
func now() time.Duration { return time.Since(began) }
