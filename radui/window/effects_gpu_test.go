//go:build windows || darwin

package window_test

import (
	"os"

	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/window"
)

func init() {
	// RADUI_GPU=off turns the card off for all tests, so there is nothing to test.
	if os.Getenv("RADUI_GPU") != "off" {
		window.TestedRenderer = gpu.New(nil)
	}
}
