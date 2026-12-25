//go:build windows || darwin

package window_test

import (
	"git.radon.win/radon/radgo/radui/gfx/gpu"
	"git.radon.win/radon/radgo/radui/window"
)

func init() { window.TestedRenderer = gpu.New(nil) }
