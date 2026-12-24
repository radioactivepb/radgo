package main

import (
	"errors"
	"slices"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/window"
)

// keepInFront keeps the window in front of all others: whoever uses the
// computer meanwhile may cover it, and then onScreen sees something else.
func keepInFront(w *window.Window) error {
	const async = 0x4000 // SWP_ASYNCWINDOWPOS: the window's thread may wait for this one
	return win32.SetWindowPos(win32.HWND(w.Native()), win32.HWND_TOPMOST, 0, 0, 0, 0,
		win32.SWP_NOMOVE|win32.SWP_NOSIZE|win32.SWP_NOACTIVATE|async)
}

// onScreen returns what the screen shows where the window's content is.
func onScreen(w *window.Window) (*gfx.Surface, error) {
	at := win32.ClientToScreen(win32.HWND(w.Native()), win32.Point{})
	fw, fh := w.FramebufferSize()
	screen := win32.GetDC(0)
	defer win32.ReleaseDC(0, screen)
	dc, err := win32.CreateCompatibleDC(screen)
	if err != nil {
		return nil, err
	}
	defer win32.DeleteDC(dc)
	bi := win32.BitmapInfo{Header: win32.BitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(win32.BitmapInfoHeader{})), Width: int32(fw), Height: -int32(fh), Planes: 1, BitCount: 32,
	}}
	dib, bits, err := win32.CreateDIBSection(dc, &bi, win32.DIB_RGB_COLORS)
	if err != nil {
		return nil, err
	}
	defer win32.DeleteObject(win32.HGDIOBJ(dib))
	old := win32.SelectObject(dc, win32.HGDIOBJ(dib))
	defer win32.SelectObject(dc, old)
	if err := win32.BitBlt(dc, 0, 0, int32(fw), int32(fh), screen, at.X, at.Y, win32.SRCCOPY); err != nil {
		return nil, err
	}
	win32.GdiFlush()
	if len(bits) < 4*fw*fh {
		return nil, errors.New("the picture is too small")
	}
	s := gfx.NewSurfaceFrom(slices.Clone(bits), fw, fh, 4*fw)
	for i := 3; i < len(s.Pix); i += 4 {
		s.Pix[i] = 255
	}
	return s, nil
}
