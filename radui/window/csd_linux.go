//go:build linux

package window

import (
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/wayland"
	"git.radon.win/radon/radgo/radui/text"
)

// Client-side decoration metrics, in logical units.
const (
	decoTitle  = 32
	decoMargin = 10 // invisible resize border, with a shadow drawn in it
	decoButton = 40
	decoCorner = 18 // how far corner resize zones reach along each edge
	decoFont   = 13 // title font size
)

// decoText holds the title bar font, loaded from the system on first use
// and shared by all of a backend's windows.
type decoText struct {
	tried bool
	face  *text.Face
	r     *text.Renderer
}

func (d *decoText) load() bool {
	if !d.tried {
		d.tried = true
		if fonts, err := text.SystemFonts(700); err == nil {
			d.face = text.NewFace(decoFont, fonts...)
			d.r = text.NewRenderer()
		}
	}
	return d.face != nil
}

// decoPart is a region of a decorated window.
type decoPart uint8

const (
	partNone decoPart = iota
	partContent
	partTitle
	partClose
	partMaximize
	partMinimize
	partEdge // with edges in decoEdges
)

func (ww *wlWindow) marginW() int {
	if !ww.ownFrame() || ww.maximized || ww.fullscreen || ww.tiled {
		return 0
	}
	return decoMargin
}

func (ww *wlWindow) titleH() int {
	if !ww.ownFrame() || ww.fullscreen || ww.w.customTitle {
		return 0
	}
	return decoTitle
}

// hit classifies a surface-local logical position and returns the resize
// edges when it is on the border.
func (ww *wlWindow) hit(x, y float64) (decoPart, uint32) {
	m, t := float64(ww.marginW()), float64(ww.titleH())
	gw, gh := float64(ww.w.width), float64(ww.w.height)+t
	if m > 0 && x >= m && x < m+gw && y >= m && y < m+gh {
		if e := ww.corners().cutOff(x-m, y-m, gw, gh); e != 0 {
			return partEdge, e
		}
	}
	if x >= m && x < m+gw && y >= m+t && y < m+gh {
		if ww.w.titleBarPart(x-m, y-m-t) == TitleBarDrag {
			return partTitle, 0 // the app's own title bar (Options.CustomTitleBar)
		}
		return partContent, 0
	}
	if x >= m && x < m+gw && y >= m && y < m+t {
		switch bx := m + gw - x; {
		case bx <= decoButton:
			return partClose, 0
		case bx <= 2*decoButton:
			return partMaximize, 0
		case bx <= 3*decoButton:
			return partMinimize, 0
		}
		return partTitle, 0
	}
	if m == 0 {
		return partNone, 0
	}
	var e uint32
	if x < m+decoCorner {
		e |= wayland.EdgeLeft
	} else if x >= m+gw-decoCorner {
		e |= wayland.EdgeRight
	}
	if y < m+decoCorner {
		e |= wayland.EdgeTop
	} else if y >= m+gh-decoCorner {
		e |= wayland.EdgeBottom
	}
	// Inside the margin only the nearest side counts unless near a corner.
	inX, inY := x >= m && x < m+gw, y >= m && y < m+gh
	if inX && !(x < m+decoCorner || x >= m+gw-decoCorner) {
		e &^= wayland.EdgeLeft | wayland.EdgeRight
	}
	if inY && !(y < m+decoCorner || y >= m+gh-decoCorner) {
		e &^= wayland.EdgeTop | wayland.EdgeBottom
	}
	if e == 0 {
		return partNone, 0
	}
	return partEdge, e
}

// contentPos returns the pointer position relative to the content area.
func (ww *wlWindow) contentPos() (float64, float64) {
	m, t := float64(ww.marginW()), float64(ww.titleH())
	return ww.b.ptrX - m, ww.b.ptrY - m - t
}

func (ww *wlWindow) pointerMoved() {
	b := ww.b
	if ww.roleless() {
		return // sent before the compositor knew
	}
	part, _ := ww.hit(b.ptrX, b.ptrY)
	x, y := ww.contentPos()
	if ww.grab > 0 {
		// A drag that began over the content: the app follows the
		// pointer, even outside the window, until the buttons are up.
		b.app.push(PointerEvent{ww.w, PointerMove, x, y, b.mods})
		return
	}
	if part == partContent {
		kind := PointerMove
		if !ww.inContent {
			kind = PointerEnter
		}
		ww.inContent = true
		b.app.push(PointerEvent{ww.w, kind, x, y, b.mods})
	} else if ww.inContent {
		ww.inContent = false
		b.app.push(PointerEvent{ww.w, PointerLeave, x, y, b.mods})
	}
	if part != ww.hover {
		if ww.ownFrame() && (isButton(part) || isButton(ww.hover)) {
			ww.w.wantFrame() // redraw the hover highlight
		}
		ww.hover = part
	}
	b.applyCursor()
}

// titleAreasChanged notices that SetTitleBarAreas moved a still pointer
// between the content and the title bar. No motion comes to say so, and
// inContent decides where a press, a scroll or a gesture goes and which
// cursor shows. A held button keeps the pointer with the app until the
// release, which looks again. A pointer that stays on its side is left
// alone: a TitleBar sets its areas at every layout.
func (ww *wlWindow) titleAreasChanged() {
	if ww.b.ptrFocus != ww || ww.grab > 0 {
		return
	}
	if part, _ := ww.hit(ww.b.ptrX, ww.b.ptrY); (part == partContent) != ww.inContent {
		ww.pointerMoved()
	}
}

var _ titleAreasWatcher = (*wlWindow)(nil)

func (ww *wlWindow) pointerLeft() {
	// The compositor ended a drag that began over the content (a grab by
	// another client, a workspace switch). Every press the app saw gets
	// its release, so no widget is left believing a button is down.
	if len(ww.held) > 0 {
		x, y := ww.contentPos()
		for i := len(ww.held) - 1; i >= 0; i-- {
			ww.b.app.push(ButtonEvent{ww.w, ww.held[i].btn, false, x, y, ww.b.mods})
		}
		ww.held = ww.held[:0]
	}
	if ww.inContent || ww.grab > 0 {
		x, y := ww.contentPos()
		ww.b.app.push(PointerEvent{ww.w, PointerLeave, x, y, ww.b.mods})
	}
	ww.inContent = false
	ww.grab = 0
	if isButton(ww.hover) {
		ww.w.wantFrame()
	}
	ww.hover, ww.press = partNone, partNone
}

func isButton(p decoPart) bool { return p == partClose || p == partMaximize || p == partMinimize }

func (ww *wlWindow) effectiveCursor() Cursor {
	if ww.inContent {
		return ww.cursor
	}
	if ww.hover == partEdge {
		_, e := ww.hit(ww.b.ptrX, ww.b.ptrY)
		switch e {
		case wayland.EdgeLeft, wayland.EdgeRight:
			return CursorResizeEW
		case wayland.EdgeTop, wayland.EdgeBottom:
			return CursorResizeNS
		case wayland.EdgeTopLeft, wayland.EdgeBottomRight:
			return CursorResizeNWSE
		default:
			return CursorResizeNESW
		}
	}
	return CursorDefault
}

// decoButton handles a mouse button on the decorations.
func (ww *wlWindow) decoButton(serial, button uint32, pressed bool) {
	b := ww.b
	part, edges := ww.hit(b.ptrX, b.ptrY)
	if b.seat == nil || ww.top == nil {
		return // hidden: the compositor sent this before it knew
	}
	if !pressed {
		if button == wayland.BtnLeft && ww.press == part && isButton(part) {
			switch part {
			case partClose:
				b.app.push(CloseEvent{ww.w})
			case partMaximize:
				ww.toggleMaximize()
			case partMinimize:
				ww.top.SetMinimized()
			}
		}
		if ww.press != partNone {
			ww.press = partNone
			ww.w.wantFrame()
		}
		return
	}
	switch {
	case button == wayland.BtnRight && (part == partTitle || isButton(part)):
		m := float64(ww.marginW())
		ww.top.ShowWindowMenu(b.seat, serial, int32(b.ptrX-m), int32(b.ptrY-m))
	case button != wayland.BtnLeft:
	case part == partTitle:
		now := time.Now()
		if now.Sub(ww.lastTitleClick) < 400*time.Millisecond {
			ww.lastTitleClick = time.Time{}
			ww.toggleMaximize()
			return
		}
		ww.lastTitleClick = now
		ww.top.Move(b.seat, serial)
	case part == partEdge:
		ww.top.Resize(b.seat, serial, edges)
	case isButton(part):
		ww.press = part
		ww.w.wantFrame()
	}
}

func (ww *wlWindow) toggleMaximize() {
	if ww.maximized {
		ww.top.UnsetMaximized()
	} else {
		ww.top.SetMaximized()
	}
}

// drawDecorations paints the shadow, title bar and buttons around the
// content area of a whole-buffer surface.
func (ww *wlWindow) drawDecorations(s *gfx.Surface) {
	s.ResetState()
	sc := ww.w.scale
	m, t := float64(ww.marginW()), float64(ww.titleH())
	gw := float64(ww.w.width)

	// Clear only the decoration area; the content belongs to the app.
	_, _, mp, tp := ww.layout()
	fw, fh, _, _ := ww.layout()
	frame := []gfx.Rect{
		{X: 0, Y: 0, W: float64(s.W), H: float64(mp + tp)},
		{X: 0, Y: float64(mp + tp), W: float64(mp), H: float64(fh)},
		{X: float64(mp + fw), Y: float64(mp + tp), W: float64(s.W - mp - fw), H: float64(fh)},
		{X: 0, Y: float64(mp + tp + fh), W: float64(s.W), H: float64(s.H - mp - tp - fh)},
	}
	for _, r := range frame {
		s.Save()
		s.ClipRect(r)
		s.Clear(gfx.Transparent)
		// Its corners are round, so it is kept out of the content's
		// (#289). Round corners of the content bring their own part.
		ww.drawShadow(s)
		s.Restore()
	}
	if t == 0 {
		return
	}
	defer func() {
		_, list := ww.cornersFor(fw, fh, mp, tp)
		for i := range list {
			if list[i].at.Min.Y < mp+tp {
				list[i].apply(s)
			}
		}
	}()
	// At a scale such as 1.1 the bar ends inside a pixel row of the content.
	s.Save()
	defer s.Restore()
	s.ClipRect(frame[0])
	bg := gfx.RGB(38, 38, 40)
	fg := gfx.RGB(150, 150, 150)
	if ww.activated {
		bg, fg = gfx.RGB(52, 52, 56), gfx.RGB(225, 225, 225)
	}
	// In whole pixels, as wide as the content and down to it: a part of a
	// pixel would let the desktop show through (#353).
	s.FillRect(gfx.Rect{X: float64(mp), Y: float64(mp), W: float64(fw), H: float64(tp)}, bg)
	s.FillRect(gfx.Rect{X: float64(mp), Y: float64(mp+tp) - sc, W: float64(fw), H: sc}, gfx.RGB(20, 20, 22))
	s.Scale(sc, sc)

	ww.drawTitle(s, m, t, gw, fg)

	for i, part := range []decoPart{partClose, partMaximize, partMinimize} {
		x := m + gw - float64(i+1)*decoButton
		r := gfx.Rect{X: x, Y: m, W: decoButton, H: t - 1}
		if ww.hover == part {
			hl := gfx.RGBA(255, 255, 255, 28)
			if ww.press == part {
				hl = gfx.RGBA(255, 255, 255, 50)
			}
			if part == partClose {
				hl = gfx.RGB(196, 43, 28)
			}
			s.FillRect(r, hl)
		}
		cx, cy := x+decoButton/2, m+t/2
		var p gfx.Path
		st := gfx.StrokeStyle{Width: 1.4, Cap: gfx.RoundCap}
		switch part {
		case partClose:
			p.MoveTo(cx-5, cy-5).LineTo(cx+5, cy+5).MoveTo(cx+5, cy-5).LineTo(cx-5, cy+5)
		case partMaximize:
			if ww.maximized {
				p.Rect(gfx.Rect{X: cx - 5, Y: cy - 3, W: 8, H: 8})
				p.MoveTo(cx-3, cy-3).LineTo(cx-3, cy-5).LineTo(cx+5, cy-5).LineTo(cx+5, cy+3).LineTo(cx+3, cy+3)
			} else {
				p.Rect(gfx.Rect{X: cx - 5, Y: cy - 5, W: 10, H: 10})
			}
		case partMinimize:
			p.MoveTo(cx-5, cy+4).LineTo(cx+5, cy+4)
		}
		s.Stroke(&p, st, fg)
	}
}

// drawTitle draws the window title centred in the title bar, or in the
// space beside the buttons, truncated with an ellipsis when too long.
func (ww *wlWindow) drawTitle(s *gfx.Surface, m, t, gw float64, fg gfx.Color) {
	title := ww.w.title
	if title == "" || !ww.b.deco.load() {
		return
	}
	const pad = 12
	left, right := m+pad, m+gw-3*decoButton-pad
	if right-left < 20 {
		return
	}
	l := ww.b.deco.face.Layout(title, text.Options{MaxWidth: right - left, Truncate: true, Align: text.AlignLeft})
	x := m + (gw-l.Width)/2 // centred on the whole bar if it fits there
	if x < left || x+l.Width > right {
		x = left + max(0, (right-left-l.Width)/2) // else in the space left
	}
	y := m + (t-1-l.Height)/2
	s.Save()
	s.ClipRect(gfx.Rect{X: left, Y: m, W: right - left, H: t})
	ww.b.deco.r.DrawLayout(s, l, x, y, fg)
	s.Restore()
}

// decoKey is everything the decorations' pixels depend on.
type decoKey struct {
	w, h, m, t                              int
	scale                                   float64
	title                                   string
	maximized, fullscreen, tiled, activated bool
	hover, press                            decoPart
	corners                                 wlRadii
}

func (ww *wlWindow) decoState() decoKey {
	fw, fh, m, t := ww.layout()
	return decoKey{fw, fh, m, t, ww.w.scale, ww.w.title, ww.maximized, ww.fullscreen, ww.tiled, ww.activated, ww.hover, ww.press, ww.corners()}
}
