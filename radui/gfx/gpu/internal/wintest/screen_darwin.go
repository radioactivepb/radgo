package main

import (
	"errors"
	"slices"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
	"git.radon.win/radon/radgo/radui/window"
)

// onScreen returns the picture that the window's layer has, which is what
// the system puts on the screen. The screen itself may only be read by
// programs that the user allows to.
func onScreen(w *window.Window) (*gfx.Surface, error) {
	ref := uintptr(darwin.ID(w.Native()).Send("layer").Send("contents"))
	if ref == 0 {
		return nil, errors.New("the window's layer is empty")
	}
	get := func(what string) int { return int(ffi.Call(darwin.Func("IOSurfaceGet"+what), ref)) }
	s := &darwin.Surface{Ref: ref, W: get("Width"), H: get("Height"), Stride: get("BytesPerRow")}
	if fw, fh := w.FramebufferSize(); s.W != fw || s.H != fh {
		return nil, errors.New("the window's picture has another size")
	}
	pix, err := s.Lock() // waits for the card
	if err != nil {
		return nil, err
	}
	defer s.Unlock()
	return gfx.NewSurfaceFrom(slices.Clone(pix), s.W, s.H, s.Stride), nil
}

// keepInFront keeps the window in front of all others, for whoever
// watches: onScreen doesn't need it.
func keepInFront(w *window.Window) error {
	w.SetKeepAbove(true)
	return nil
}
