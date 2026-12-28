//go:build linux

package window

import (
	"image"
	"math"
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Wayland popups are xdg_popup surfaces. Their buffers hold the margin
// and the content, with the window geometry set to the inner rectangle,
// so the compositor positions and constrains the content only.
//
// A popup needs a parent that is on the screen: Mutter ends the connection
// over one whose parent has had no buffer (#353). NewPopup over such a
// parent (a new window before its first frame, a window just shown again,
// a popup not drawn yet) makes only the surface and returns. The popup is
// opened when the parent's first frame has been sent (openEarly), and
// until its first configure it takes no frames (roleless).

func (b *wlBackend) newPopup(w, parent *Window, o PopupOptions) (windowBackend, error) {
	pw, ok := parent.be.(*wlWindow)
	if !ok {
		return nil, ErrNoPopups
	}
	ww := &wlWindow{b: b, w: w, entered: map[uint32]bool{}, bufferScale: 1, parent: pw,
		popupMargin: o.Margin, popupW: o.Width, popupH: o.Height}
	// Start at the parent's scale; the outputs the popup enters may
	// change it.
	ww.scale120, ww.preferredScale = pw.scale120, pw.preferredScale
	var err error
	if ww.surface, err = b.comp.CreateSurface(); err != nil {
		return nil, err
	}
	b.windows[ww.surface.ID()] = ww
	ww.surface.OnEnter = func(id uint32) { ww.entered[id] = true; ww.updateScale() }
	ww.surface.OnLeave = func(id uint32) { delete(ww.entered, id); ww.updateScale() }
	ww.surface.OnPreferredBufferScale = func(s int32) { ww.preferredScale = s; ww.updateScale() }
	if b.fracMgr != nil {
		if ww.frac, err = b.fracMgr.GetFractionalScale(ww.surface); err == nil {
			ww.frac.OnPreferredScale = func(s uint32) { ww.scale120 = s; ww.updateScale() }
		}
		ww.viewport, _ = b.viewporter.GetViewport(ww.surface)
	}
	ww.updateScale()
	if pw.dismissed && pw.early == nil {
		// The parent's CloseEvent is still to come: this popup goes the
		// same way. dismissPopup has taken the parent off the screen, or
		// the compositor has, and Mutter allows no popup over it then.
		ww.dismissed = true
		b.app.push(CloseEvent{w})
		return ww, nil
	}
	if !pw.mapped {
		ww.early = &earlyPopup{o: o, serial: b.grabSerial}
		ww.guessPlace(o)
		return ww, nil
	}
	if err := ww.openPopup(o, b.grabSerial); err != nil {
		return nil, err
	}
	for !ww.configured && !ww.dismissed {
		if err := b.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
	w.wantFrame()
	return ww, nil
}

// openPopup gives ww's surface the xdg_popup role, placed by o, and asks for
// its first configure. serial is that of the input a grab answers.
func (ww *wlWindow) openPopup(o PopupOptions, serial uint32) error {
	b, w := ww.b, ww.w
	var err error
	q := &ww.quiet
	if q.o.Width == 0 && ww.wantQuiet(o) { // not opened before
		q.o, q.serials = o, b.quietSerials()
	}
	if len(q.serials) > 0 {
		serial, q.serials = q.serials[0], q.serials[1:]
		q.on = true
	}
	grab := (o.Grab || q.on) && b.seat != nil && serial != 0 && !b.dragging() && ww.grabFree()
	if ww.xsurf, err = b.wm.GetXdgSurface(ww.surface); err != nil {
		return err
	}
	pos, err := ww.positioner(o)
	if err != nil {
		return err
	}
	ww.popup, err = ww.xsurf.GetPopup(ww.parent.xsurf, pos) // a layer surface has no xsurf
	pos.Destroy()
	if err != nil {
		return err
	}
	if l := ww.parent.layer.surf; l != nil {
		if err := l.GetPopup(ww.popup); err != nil {
			return err
		}
	}
	ww.popup.OnConfigure = func(x, y, width, height int32) {
		ww.pendX, ww.pendY, ww.pendW, ww.pendH = int(x), int(y), int(width), int(height)
	}
	ww.popup.OnDone = func() {
		if !ww.dismissed && !ww.quietRefused() {
			ww.dismissed = true
			b.app.push(CloseEvent{w})
		}
	}
	ww.xsurf.OnConfigure = func(uint32) { ww.applyPopupConfigure() }
	if o.Passive {
		if r, err := b.comp.CreateRegion(); err == nil {
			ww.surface.SetInputRegion(r) // empty: input falls through
			r.Destroy()
		}
	}
	if grab {
		ww.grabbed = true
		ww.popup.Grab(b.seat, serial)
	}
	return ww.surface.Commit()
}

// grabFree makes way for a grab by ww, which is about to open. xdg-shell
// wants the parent of a grabbing popup to be the newest grabbing one, or a
// toplevel when there is none, and Mutter counts those of all the client's
// windows: it ends the connection over a menu in one window while another
// has one open. So the grabbing popups that ww doesn't belong to are
// dismissed, as a press outside them would have done. It reports false for a
// popup over one without a grab, which can't have one.
func (ww *wlWindow) grabFree() bool {
	if ww.parent.parent != nil && !ww.parent.grabbed {
		return false
	}
	for {
		var old *wlWindow
		for _, x := range ww.b.windows {
			if x.grabbed && !x.dismissed && !ww.under(x) && (old == nil || old.under(x)) {
				old = x // the lowest of a chain; the others go with it
			}
		}
		if old == nil {
			return true
		}
		old.dismissPopup()
	}
}

// under reports whether ww belongs, through any number of popups, to p.
func (ww *wlWindow) under(p *wlWindow) bool {
	for x := ww.parent; x != nil; x = x.parent {
		if x == p {
			return true
		}
	}
	return false
}

// dismissPopup takes a popup and those over it off the screen, topmost first,
// and tells the app to close them, as when the compositor dismisses them.
func (ww *wlWindow) dismissPopup() {
	cs := ww.w.children
	for i := len(cs) - 1; i >= 0; i-- {
		if c, ok := cs[i].be.(*wlWindow); ok {
			c.dismissPopup()
		}
	}
	if ww.popup != nil {
		ww.letGo()
		ww.popup.Destroy()
		ww.xsurf.Destroy()
		ww.popup, ww.xsurf = nil, nil
		ww.surface.Attach(nil, 0, 0)
		ww.surface.Commit()
	}
	if !ww.dismissed {
		ww.dismissed = true
		ww.b.app.push(CloseEvent{ww.w})
	}
}

// leaveOutside dismisses a popup that is about to be drawn and no longer
// touches its parent, which has become smaller. Mutter dismisses such a popup
// itself, and ends the connection if another one is open over it.
func (ww *wlWindow) leaveOutside() {
	if ww.popup == nil || !slices.ContainsFunc(ww.w.children, func(c *Window) bool {
		cw, ok := c.be.(*wlWindow)
		return ok && cw.popup != nil
	}) {
		return
	}
	// Both whole surfaces, from the parent's window geometry.
	r := image.Rect(0, 0, ww.w.width, ww.w.height).Add(image.Pt(ww.pendX-ww.popupMargin, ww.pendY-ww.popupMargin))
	p := ww.parent
	in := image.Rect(0, 0, p.popupW, p.popupH).Inset(-p.popupMargin)
	switch {
	case p.w.layer != nil: // without a window geometry
		in = image.Rect(0, 0, p.w.width, p.w.height)
	case p.parent == nil:
		in = image.Rect(0, 0, p.geoms.shown[0], p.geoms.shown[1]).Inset(-p.geoms.margin)
	}
	if r.Min.X > in.Max.X || r.Max.X < in.Min.X || r.Min.Y > in.Max.Y || r.Max.Y < in.Min.Y {
		ww.dismissPopup()
	}
}

// popupsMoved corrects the positions of ww's popups after its title bar has
// come or gone: they stay where they are, and its content has moved.
func (ww *wlWindow) popupsMoved() {
	for _, c := range ww.w.children {
		if cw, ok := c.be.(*wlWindow); ok && cw.configured {
			ox, oy := ww.geomOrigin()
			c.setPosition(ox+cw.pendX-cw.popupMargin, oy+cw.pendY-cw.popupMargin)
			cw.popupsMoved()
		}
	}
}

// earlyPopup is a popup that came before its parent was on the screen.
type earlyPopup struct {
	o      PopupOptions
	serial uint32 // the grab serial when NewPopup was called
	moved  bool   // Reposition came between the role and the first configure
}

// roleless reports whether ww can take no frame because it is hidden, or a
// popup that still waits for its parent or for its first configure, or that
// was dismissed (dismissPopup).
func (ww *wlWindow) roleless() bool {
	return ww.hidden || ww.early != nil || ww.parent != nil && ww.popup == nil
}

// openEarly opens the popups that waited for ww to be on the screen, oldest
// first. Their configures come with the events that follow.
func (ww *wlWindow) openEarly() {
	for _, c := range ww.w.children {
		cw, ok := c.be.(*wlWindow)
		if !ok || cw.early == nil || cw.popup != nil || cw.dismissed {
			continue
		}
		if err := cw.openPopup(cw.early.o, cw.early.serial); err != nil {
			ww.b.app.fail(err)
			return
		}
	}
}

// guessPlace puts a popup that isn't open yet where the compositor will put
// it if there is room.
func (ww *wlWindow) guessPlace(o PopupOptions) {
	const far = 1 << 20
	ox, oy := ww.parent.geomOrigin()
	gw, gh := ww.parent.geomSize()
	ax, ay, aw, ah := anchorRect(o.Anchor, o.Side, ox, oy, gw, gh)
	x, y := PlacePopup(gfx.Rect{X: float64(ax), Y: float64(ay), W: float64(aw), H: float64(ah)}, o.Side,
		float64(o.Width), float64(o.Height), gfx.Rect{X: -far, Y: -far, W: 2 * far, H: 2 * far})
	ww.w.x, ww.w.y = ox+int(x)-o.Margin, oy+int(y)-o.Margin
}

// geomOrigin returns where a window's geometry starts, in its top-level
// window's content coordinates: the title bar for client-side
// decorations, the inner rectangle for popups.
func (ww *wlWindow) geomOrigin() (x, y int) {
	if ww.parent == nil {
		return 0, -ww.titleH()
	}
	px, py := ww.w.Position()
	return px + ww.popupMargin, py + ww.popupMargin
}

// geomSize returns the size of a window's geometry.
func (ww *wlWindow) geomSize() (w, h int) {
	if ww.parent == nil {
		return ww.w.width, ww.w.height + ww.titleH()
	}
	return ww.popupW, ww.popupH
}

// positioner builds the placement rules for o against the parent.
func (ww *wlWindow) positioner(o PopupOptions) (*wayland.Positioner, error) {
	pos, err := ww.b.wm.CreatePositioner()
	if err != nil {
		return nil, err
	}
	ox, oy := ww.parent.geomOrigin()
	gw, gh := ww.parent.geomSize()
	ax, ay, aw, ah := anchorRect(o.Anchor, o.Side, ox, oy, gw, gh)
	pos.SetSize(int32(o.Width), int32(o.Height))
	pos.SetAnchorRect(ax, ay, aw, ah)
	anchor, gravity, adjust := uint32(wayland.AnchorBottomLeft), uint32(wayland.AnchorBottomRight),
		uint32(wayland.AdjustFlipY|wayland.AdjustSlideX|wayland.AdjustSlideY)
	switch o.Side {
	case PopupAbove:
		anchor, gravity = wayland.AnchorTopLeft, wayland.AnchorTopRight
	case PopupBelowAlignRight:
		anchor, gravity = wayland.AnchorBottomRight, wayland.AnchorBottomLeft
	case PopupAboveAlignRight:
		anchor, gravity = wayland.AnchorTopRight, wayland.AnchorTopLeft
	case PopupRight:
		anchor, gravity = wayland.AnchorTopRight, wayland.AnchorBottomRight
		adjust = wayland.AdjustFlipX | wayland.AdjustSlideX | wayland.AdjustSlideY
	case PopupLeft:
		anchor, gravity = wayland.AnchorTopLeft, wayland.AnchorBottomLeft
		adjust = wayland.AdjustFlipX | wayland.AdjustSlideX | wayland.AdjustSlideY
	}
	pos.SetAnchor(anchor)
	pos.SetGravity(gravity)
	// When flipping and sliding still leave the popup off screen (a menu
	// taller than the screen), let the compositor shrink it along the
	// axis it opens on (submenus: across too). applyPopupConfigure takes
	// the smaller size and reports it in a ResizeEvent; menus then scroll
	// (issue #56).
	adjust |= wayland.AdjustResizeY
	if o.Side == PopupRight || o.Side == PopupLeft {
		adjust |= wayland.AdjustResizeX
	}
	pos.SetConstraintAdjustment(adjust)
	return pos, nil
}

// anchorRect converts a popup anchor in top-level content coordinates
// to the xdg_positioner anchor rectangle, relative to the parent's
// geometry at (ox, oy) with size gw x gh. The protocol requires the
// rectangle to lie inside the parent's geometry and to be at least 1x1:
// compositors reject a zero width or height (invalid_positioner) and
// disconnect the client (issue #55). So a point anchor, or one clipped
// to nothing at the parent's edge, becomes a 1x1 rectangle pulled
// inside the geometry. An axis that was empty grows away from the
// popup, so the edge the popup attaches to stays on the point and,
// when the compositor does not flip it, a point popup lands where
// PlacePopup (X11, macOS, in-window) puts it (issue #70). With a 1x1
// anchor one direction has to be off by one: if the compositor flips
// the popup, it is one unit off (Below flipped above has its bottom at
// y-1, Right flipped left its right edge at x-1). The clamp also moves
// the popup by one unit at any parent edge it attaches past (Below at
// y=0, Above at y=gh, Right at x=0, Left at x=gw), and so does the cross
// axis at the far edge (Below and Above at x=gw, Right and Left at y=gh).
// PopupBelowAlignRight and PopupAboveAlignRight line up the popup's
// right edge with the point, so their empty x axis grows to the left,
// as Right's does.
func anchorRect(a gfx.Rect, side PopupSide, ox, oy, gw, gh int) (x, y, w, h int32) {
	gw, gh = max(gw, 1), max(gh, 1)
	xl, xh := axisSpan(a.X, a.W, ox)
	yl, yh := axisSpan(a.Y, a.H, oy)
	x0, x1 := anchorSpan(xl, xh, gw, side == PopupRight || side.alignRight())
	y0, y1 := anchorSpan(yl, yh, gh, side.below())
	return int32(x0), int32(y0), int32(x1 - x0), int32(y1 - y0)
}

// axisSpan returns the anchor's extent on one axis relative to the
// parent origin o. An empty axis (a point) is rounded to the nearest
// unit, as PlacePopup does, instead of widened to the unit around it.
func axisSpan(pos, size float64, o int) (int, int) {
	if size <= 0 {
		p := int(math.Round(pos)) - o
		return p, p
	}
	return int(math.Floor(pos)) - o, int(math.Ceil(pos+size)) - o
}

// anchorSpan returns lo..hi clamped to 0..size and at least one long.
// When lo..hi is empty, the unit added goes before lo if back (the
// popup attaches to the span's far edge) and after it otherwise.
func anchorSpan(lo, hi, size int, back bool) (int, int) {
	if hi <= lo {
		hi = lo + 1
		if back {
			lo, hi = lo-1, lo
		}
	}
	lo = clampInt(lo, 0, size-1)
	return lo, clampInt(hi, lo+1, size)
}

func clampInt(v, lo, hi int) int { return max(lo, min(v, hi)) }

func (ww *wlWindow) applyPopupConfigure() {
	w := ww.w
	first := !ww.configured
	ww.configured = true
	m := ww.popupMargin
	if ww.pendW > 0 && ww.pendH > 0 {
		ww.popupW, ww.popupH = ww.pendW, ww.pendH
	}
	ox, oy := ww.parent.geomOrigin()
	w.setPosition(ox+ww.pendX-m, oy+ww.pendY-m)
	if nw, nh := ww.popupW+2*m, ww.popupH+2*m; nw != w.width || nh != w.height || first {
		w.width, w.height = nw, nh
		fw, fh := w.FramebufferSize()
		ww.b.app.push(ResizeEvent{w, nw, nh, fw, fh})
	}
	w.wantFrame()
	ww.xsurf.SetWindowGeometry(int32(m), int32(m), int32(ww.popupW), int32(ww.popupH))
	if e := ww.early; e != nil {
		ww.early = nil
		if e.moved {
			ww.reposition(e.o)
		}
	}
}

func (ww *wlWindow) reposition(o PopupOptions) bool {
	if e := ww.early; e != nil {
		if ww.popup != nil {
			if ww.popup.Version() < 3 {
				return false
			}
			e.moved = true // its first configure is still for the old place
		}
		o.Grab, o.Passive = e.o.Grab, e.o.Passive
		e.o = o
		w := ww.w
		ww.popupW, ww.popupH = o.Width, o.Height
		w.width, w.height = o.Width+2*o.Margin, o.Height+2*o.Margin
		ww.guessPlace(o)
		return true
	}
	if ww.popup == nil || ww.popup.Version() < 3 {
		return false
	}
	pos, err := ww.positioner(o)
	if err != nil {
		return false
	}
	ww.repositions++
	ww.popup.Reposition(pos, ww.repositions)
	pos.Destroy()
	return true
}

// popupRect is a popup's geometry for tests, in top-level coordinates.
func (ww *wlWindow) popupRect() gfx.Rect {
	x, y := ww.geomOrigin()
	return gfx.Rect{X: float64(x), Y: float64(y), W: float64(ww.popupW), H: float64(ww.popupH)}
}
