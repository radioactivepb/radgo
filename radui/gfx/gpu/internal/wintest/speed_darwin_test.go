//go:build arm64

package main

import (
	"os"
	"testing"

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
