package main

import (
	"errors"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// onScreen can't be done on Wayland, where a program doesn't see the screen.
func onScreen(*window.Window) (*gfx.Surface, error) {
	return nil, errors.New("only possible on Windows")
}

func keepInFront(*window.Window) error { return nil }
