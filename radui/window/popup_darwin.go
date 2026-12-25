//go:build darwin

package window

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// macOS popups are borderless child windows. AppKit does not place them,
// so PlacePopup does what a Wayland compositor would. They never become
// key, so the keyboard stays with the top-level window.

func (b *cocoaBackend) newPopup(w, parent *Window, o PopupOptions) (windowBackend, error) {
	pcw, ok := parent.be.(*cocoaWindow)
	if !ok {
		return nil, ErrNoPopups
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	const borderless = 0
	win := darwin.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:",
		darwin.Rect{Size: darwin.Size{W: float64(w.width), H: float64(w.height)}}, uint64(borderless), uint64(2), false)
	if win == 0 {
		return nil, ErrNoPopups
	}
	cw := &cocoaWindow{b: b, w: w, win: win, pace: framePace{interval: pcw.pace.interval}, parent: pcw, grab: o.Grab}
	win.Send("setReleasedWhenClosed:", false)
	win.Send("setOpaque:", false)
	win.Send("setBackgroundColor:", darwin.Class("NSColor").Send("clearColor"))
	win.Send("setHasShadow:", false)  // the app draws its own in the margin
	win.Send("setLevel:", int64(101)) // NSPopUpMenuWindowLevel
	win.Send("setAcceptsMouseMovedEvents:", true)
	if o.Passive {
		win.Send("setIgnoresMouseEvents:", true)
	}
	cw.view = darwin.Alloc("NSView")
	win.Send("setContentView:", cw.view)
	cw.view.Send("setWantsLayer:", true)
	cw.layer = cw.view.Send("layer")
	cw.layer.Send("setContentsGravity:", darwin.String("topLeft"))
	area := darwin.Class("NSTrackingArea").Send("alloc").Send("initWithRect:options:owner:userInfo:",
		darwin.Rect{}, uint64(0x1|0x2|0x80|0x200), cw.view, darwin.ID(0))
	cw.view.Send("addTrackingArea:", area)
	area.Release()
	cw.place(o)
	pcw.win.Send("addChildWindow:ordered:", win, int64(1)) // NSWindowAbove
	win.Send("orderFront:", darwin.ID(0))
	b.windows = append(b.windows, cw)
	w.width, w.height = 0, 0
	cw.sync()
	w.wantFrame()
	return cw, nil
}

// topContent returns the top-level window's content rectangle in screen
// coordinates (y up).
func (cw *cocoaWindow) topContent() darwin.Rect {
	top := cw
	for top.parent != nil {
		top = top.parent
	}
	return top.win.SendRect("contentRectForFrameRect:", top.win.SendRect("frame"))
}

// place positions the popup for o and reports where it went.
func (cw *cocoaWindow) place(o PopupOptions) {
	cr := cw.topContent()
	topY := cr.Origin.Y + cr.Size.H // screen y of the content's top edge
	// The visible part of the screen, in top-level content coordinates.
	screen := gfx.Rect{X: -1e6, Y: -1e6, W: 2e6, H: 2e6}
	if scr := cw.parent.win.Send("screen"); scr != 0 {
		vf := scr.SendRect("visibleFrame")
		screen = gfx.Rect{X: vf.Origin.X - cr.Origin.X, Y: topY - (vf.Origin.Y + vf.Size.H), W: vf.Size.W, H: vf.Size.H}
	}
	m := float64(o.Margin)
	// A popup larger than the screen is cut to it, as Wayland's resize
	// adjustment does; the ResizeEvent from sync reports the smaller
	// size, and menus scroll (issue #56).
	pw, ph := min(float64(o.Width), math.Floor(screen.W)), min(float64(o.Height), math.Floor(screen.H))
	x, y := PlacePopup(o.Anchor, o.Side, pw, ph, screen)
	x, y = math.Round(x-m), math.Round(y-m)
	fw, fh := pw+2*m, ph+2*m
	cw.win.Send("setFrame:display:", darwin.Rect{
		Origin: darwin.Point{X: cr.Origin.X + x, Y: topY - y - fh},
		Size:   darwin.Size{W: fw, H: fh},
	}, false)
	cw.w.setPosition(int(x), int(y))
}

func (cw *cocoaWindow) reposition(o PopupOptions) bool {
	defer darwin.PoolPop(darwin.PoolPush())
	if cw.parent == nil {
		return false
	}
	cw.place(o)
	cw.sync()
	return true
}

// checkGrab dismisses grabbing popups when the app loses the keyboard,
// as a click outside its windows does.
func (b *cocoaBackend) checkGrab() {
	if !b.nsapp.SendBool("isActive") {
		b.dismissGrabs()
	}
}

func (b *cocoaBackend) dismissGrabs() {
	for _, cw := range b.windows {
		if cw.grab && !cw.dismissed {
			cw.dismissed = true
			b.app.push(CloseEvent{cw.w})
		}
	}
}
