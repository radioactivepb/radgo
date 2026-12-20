//go:build linux

package window

import (
	"encoding/binary"
	"math"

	"git.radon.win/radon/radgo/radui/internal/x11"
)

// Top-level window position on X11.
//
// ScreenPosition is the content's root position (TranslateCoordinates)
// less the left and top of _NET_FRAME_EXTENTS, which a window manager
// that draws frames sets; without one the extents are 0. SetScreenPosition
// is a ConfigureWindow of x and y: under a reparenting window manager it
// is a ConfigureRequest, which ICCCM 4.1.2.3 has the window manager
// honour for the frame's top left with the default NorthWest
// win_gravity, so the two round-trip. Both convert with the one X11
// scale (Xft.dpi), like the monitor list.

func (ww *x11Window) screenPosition() (x, y int, ok bool) {
	if ww.pop != nil || ww.withdrawn {
		return 0, 0, false
	}
	b := ww.b
	rx, ry, err := b.c.TranslateCoordinates(ww.id, b.scr.Root, 0, 0)
	if err != nil {
		return 0, 0, false
	}
	left, top := ww.frameExtents()
	s := ww.w.scale
	return int(math.Round(float64(int(rx)-left) / s)), int(math.Round(float64(int(ry)-top) / s)), true
}

func (ww *x11Window) setScreenPosition(x, y int) bool {
	if ww.pop != nil || ww.withdrawn {
		return false
	}
	s := ww.w.scale
	px := clampCoord(int(math.Round(float64(x) * s)))
	py := clampCoord(int(math.Round(float64(y) * s)))
	ww.b.c.ConfigureWindow(ww.id, x11.Values{
		{Bit: x11.ConfigX, Val: uint32(int32(px))},
		{Bit: x11.ConfigY, Val: uint32(int32(py))},
	})
	return ww.b.c.Flush() == nil
}

// clampCoord keeps a device-pixel coordinate in X11's INT16 range.
func clampCoord(v int) int { return min(max(v, -32768), 32767) }

// frameExtents reads the left and top of _NET_FRAME_EXTENTS (CARDINAL[4]:
// left, right, top, bottom), or 0, 0 when the window manager has not
// set it. Values past 32767 are taken as 0: they would be a broken
// window manager's, not a frame.
func (ww *x11Window) frameExtents() (left, top int) {
	b := ww.b
	if b.atomFrameExtents == 0 {
		a, err := b.c.InternAtom("_NET_FRAME_EXTENTS", false)
		if err != nil {
			return 0, 0
		}
		b.atomFrameExtents = a
	}
	p, err := b.c.GetProperty(ww.id, b.atomFrameExtents, 16)
	if err != nil {
		return 0, 0
	}
	return parseFrameExtents(p)
}

func parseFrameExtents(p x11.Property) (left, top int) {
	if p.Type != x11.AtomCardinal || p.Format != 32 || len(p.Value) < 16 {
		return 0, 0
	}
	l := binary.LittleEndian.Uint32(p.Value[0:])
	t := binary.LittleEndian.Uint32(p.Value[8:])
	if l > 32767 || t > 32767 {
		return 0, 0
	}
	return int(l), int(t)
}
