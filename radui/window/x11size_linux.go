//go:build linux

package window

import (
	"image"

	"git.radon.win/radon/radgo/internal/x11"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Window size, icon and the monitor list on X11.
//
// SetSize is a ConfigureWindow of the content size in device pixels; the
// window manager may change or refuse it, and the ConfigureNotify that
// follows reports what the window got. The icon is _NET_WM_ICON (CARDINAL
// width, height, then ARGB pixels, not premultiplied, per image); images
// that would make the request larger than the server takes are left
// out, largest first. Monitor names are the RandR 1.5 monitor name atoms;
// the work area is the current desktop's _NET_WORKAREA (one rectangle
// over the whole screen in EWMH, so for a monitor it is that rectangle
// cut to the monitor), or the monitor when the window manager has none.

func (ww *x11Window) setSize(width, height int) error {
	s := ww.w.scale
	ww.b.c.ConfigureWindow(ww.id, x11.Values{
		{Bit: x11.ConfigWidth, Val: uint32(clampPx(scaled(width, s)))},
		{Bit: x11.ConfigHeight, Val: uint32(clampPx(scaled(height, s)))},
	})
	return ww.b.c.Flush()
}

func (ww *x11Window) setSizeLimits(minW, minH, maxW, maxH int) error {
	ww.minW, ww.minH, ww.maxW, ww.maxH = minW, minH, maxW, maxH
	ww.sendSizeHints()
	return ww.b.c.Flush()
}

func (ww *x11Window) setIcon(icons []*image.NRGBA) error {
	b := ww.b
	atom, err := b.netWMIcon()
	if err != nil {
		return err
	}
	if len(icons) == 0 {
		b.c.DeleteProperty(ww.id, atom)
		return b.c.Sync() // a round trip: the change is visible to other clients on return
	}
	// ChangeProperty's header is 24 bytes; keep well inside the limit.
	limit := b.c.MaxRequestBytes() - 64
	for len(icons) > 0 && x11IconBytes(icons) > limit {
		icons = icons[1:]
	}
	if len(icons) == 0 {
		return errUnsupportedHere("icons this large are")
	}
	b.c.ChangeProperty32(ww.id, atom, x11.AtomCardinal, x11IconData(icons)...)
	return b.c.Sync()
}

// netWMIcon interns _NET_WM_ICON on first use.
func (b *x11Backend) netWMIcon() (uint32, error) {
	if b.atomIcon == 0 {
		a, err := b.c.InternAtom("_NET_WM_ICON", false)
		if err != nil {
			return 0, err
		}
		b.atomIcon = a
	}
	return b.atomIcon, nil
}

func x11IconBytes(icons []*image.NRGBA) int {
	n := 0
	for _, im := range icons {
		n += 8 + 4*im.Rect.Dx()*im.Rect.Dy()
	}
	return n
}

// x11IconData lays out _NET_WM_ICON: for each image its width, height
// and rows of 0xAARRGGBB, not premultiplied.
func x11IconData(icons []*image.NRGBA) []uint32 {
	out := make([]uint32, 0, x11IconBytes(icons)/4)
	for _, im := range icons {
		w, h := im.Rect.Dx(), im.Rect.Dy()
		out = append(out, uint32(w), uint32(h))
		for y := range h {
			row := im.Pix[y*im.Stride:][:4*w]
			for x := 0; x < 4*w; x += 4 {
				out = append(out, uint32(row[x+3])<<24|uint32(row[x])<<16|uint32(row[x+1])<<8|uint32(row[x+2]))
			}
		}
	}
	return out
}

func (b *x11Backend) monitorList() []Monitor {
	wa, haveWA := b.workArea()
	ms := make([]Monitor, 0, len(b.monitors))
	for _, m := range b.monitors {
		ms = append(ms, b.toMonitor(m, wa, haveWA))
	}
	return ms
}

// toMonitor converts a RandR monitor; wa is the work area in root
// pixels, when haveWA.
func (b *x11Backend) toMonitor(m x11.Monitor, wa gfx.Rect, haveWA bool) Monitor {
	s := b.scale
	px := monitorRect(m)
	area := px
	if haveWA {
		if r := px.Intersect(wa); r.W > 0 && r.H > 0 {
			area = r
		}
	}
	div := func(r gfx.Rect) gfx.Rect { return gfx.Rect{X: r.X / s, Y: r.Y / s, W: r.W / s, H: r.H / s} }
	return Monitor{
		Name:      b.monitorName(m.Name),
		Bounds:    div(px),
		WorkArea:  div(area),
		Scale:     s,
		RefreshHz: m.Refresh,
		Primary:   m.Primary,
	}
}

// monitorName returns a monitor name atom's text, cached; "" for 0 or on
// error.
func (b *x11Backend) monitorName(a uint32) string {
	if a == 0 {
		return ""
	}
	if n, ok := b.atomNames[a]; ok {
		return n
	}
	n, err := b.c.GetAtomName(a)
	if err != nil {
		return ""
	}
	if b.atomNames == nil {
		b.atomNames = map[uint32]string{}
	}
	b.atomNames[a] = n
	return n
}

// workArea reads the current desktop's _NET_WORKAREA, in root pixels.
func (b *x11Backend) workArea() (gfx.Rect, bool) {
	as, err := b.c.InternAtoms("_NET_WORKAREA", "_NET_CURRENT_DESKTOP")
	if err != nil {
		return gfx.Rect{}, false
	}
	p, err := b.c.GetProperty(b.scr.Root, as[0], 4*4*64)
	if err != nil {
		return gfx.Rect{}, false
	}
	desk := 0
	if cp, err := b.c.GetProperty(b.scr.Root, as[1], 4); err == nil {
		if v := cp.Uint32s(); len(v) == 1 {
			desk = int(v[0])
		}
	}
	return x11WorkArea(p.Uint32s(), desk)
}

// x11WorkArea picks desktop desk's rectangle from _NET_WORKAREA's
// values (x, y, width, height per desktop), the first one when desk is
// out of range.
func x11WorkArea(v []uint32, desk int) (gfx.Rect, bool) {
	if len(v) < 4 {
		return gfx.Rect{}, false
	}
	if desk < 0 || desk >= len(v)/4 { // no 4*desk: it overflows on 32-bit (#304)
		desk = 0
	}
	r := v[4*desk:]
	if r[2] == 0 || r[3] == 0 {
		return gfx.Rect{}, false
	}
	return gfx.Rect{X: float64(int32(r[0])), Y: float64(int32(r[1])), W: float64(r[2]), H: float64(r[3])}, true
}

// subpixel is unknown: the desktop's setting is all X11 has.
func (ww *x11Window) subpixel() Subpixel { return SubpixelUnknown }

func (ww *x11Window) monitor() (Monitor, bool) {
	if ww.pop != nil {
		return ww.pop.top.monitor()
	}
	if ww.mon.W == 0 {
		return Monitor{}, false
	}
	wa, ok := ww.b.workArea()
	return ww.b.toMonitor(ww.mon, wa, ok), true
}

// sameMonitor compares two monitors by place, size and name.
func sameMonitor(a, b x11.Monitor) bool {
	return a.X == b.X && a.Y == b.Y && a.W == b.W && a.H == b.H && a.Name == b.Name
}
