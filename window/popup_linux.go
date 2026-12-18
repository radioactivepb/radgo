//go:build linux

package window

import (
	"math"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/platform/wayland"
)

// Wayland popups are xdg_popup surfaces. Their buffers hold the margin
// and the content, with the window geometry set to the inner rectangle,
// so the compositor positions and constrains the content only.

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
	if ww.xsurf, err = b.wm.GetXdgSurface(ww.surface); err != nil {
		return nil, err
	}
	pos, err := ww.positioner(o)
	if err != nil {
		return nil, err
	}
	ww.popup, err = ww.xsurf.GetPopup(pw.xsurf, pos)
	pos.Destroy()
	if err != nil {
		return nil, err
	}
	ww.popup.OnConfigure = func(x, y, width, height int32) {
		ww.pendX, ww.pendY, ww.pendW, ww.pendH = int(x), int(y), int(width), int(height)
	}
	ww.popup.OnDone = func() {
		if !ww.dismissed {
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
	if o.Grab && b.seat != nil && b.grabSerial != 0 {
		ww.popup.Grab(b.seat, b.grabSerial)
	}
	if b.fracMgr != nil {
		if ww.frac, err = b.fracMgr.GetFractionalScale(ww.surface); err == nil {
			ww.frac.OnPreferredScale = func(s uint32) { ww.scale120 = s; ww.updateScale() }
		}
		ww.viewport, _ = b.viewporter.GetViewport(ww.surface)
	}
	ww.updateScale()
	if err := ww.surface.Commit(); err != nil {
		return nil, err
	}
	for !ww.configured && !ww.dismissed {
		if err := b.conn.Dispatch(); err != nil {
			return nil, err
		}
	}
	w.frameReady = true
	return ww, nil
}

// geomOrigin returns where a window's geometry starts, in its top-level
// window's content coordinates: the title bar for client-side
// decorations, the inner rectangle for popups.
func (ww *wlWindow) geomOrigin() (x, y int) {
	if ww.popup == nil {
		return 0, -ww.titleH()
	}
	px, py := ww.w.Position()
	return px + ww.popupMargin, py + ww.popupMargin
}

// geomSize returns the size of a window's geometry.
func (ww *wlWindow) geomSize() (w, h int) {
	if ww.popup == nil {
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
	w.frameReady = true
	ww.xsurf.SetWindowGeometry(int32(m), int32(m), int32(ww.popupW), int32(ww.popupH))
}

func (ww *wlWindow) reposition(o PopupOptions) bool {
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
