//go:build linux

package window

import (
	"math"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Touch, tablet and touchpad gestures on Wayland (#188): wl_touch,
// zwp_tablet_manager_v2 and zwp_pointer_gestures_v1. The globals are
// bound when the seat first reports its capabilities, so newWayland
// needs no change for them.

type wlTouchInput struct {
	bound    bool // the globals were looked for
	touch    *wayland.Touch
	points   map[int32]*wlTouchPoint
	gestures *wayland.PointerGestures
	swipe    *wayland.SwipeGesture
	pinch    *wayland.PinchGesture
	hold     *wayland.HoldGesture
	gesture  *wlWindow // the window a gesture began over
	gKind    GestureKind
	rotation float64 // the pinch's rotation so far
	scale    float64 // the pinch's latest scale
	fingers  int
	tablets  *wayland.TabletManager
	tseat    *wayland.TabletSeat
	tools    []*wlTool
}

type wlTouchPoint struct {
	ww   *wlWindow
	x, y float64 // content coordinates
	deco bool    // went down on the decorations: drives them, not the app
}

// wlTool is one tablet tool and the state its events build up until
// the frame event.
type wlTool struct {
	t         *wayland.TabletTool
	cursor    *wayland.CursorShapeDevice
	ww        *wlWindow // the window it is in range over, nil none
	inSerial  uint32    // proximity_in serial, for set_cursor
	x, y      float64   // content coordinates
	pressure  float64
	tiltX     float64
	tiltY     float64
	barrel    bool
	down      bool
	pendIn    bool // events of the current frame
	pendMove  bool
	pendDown  bool
	pendUp    bool
	pendOut   bool
	pendPress bool // a pressure, tilt or button change alone
}

func (b *wlBackend) touchInput() error { return nil }

// toContent converts surface-local coordinates to content ones.
func (ww *wlWindow) toContent(x, y float64) (float64, float64) {
	m, t := float64(ww.marginW()), float64(ww.titleH())
	return x - m, y - m - t
}

// touchCaps binds touch, tablet and gesture input as the seat's
// capabilities change.
func (b *wlBackend) touchCaps(caps uint32) {
	ti := &b.touchIn
	if b.reg == nil || b.seat == nil {
		return // a backend made by hand in a test
	}
	if !ti.bound {
		ti.bound = true
		if g, ok := b.reg.Find("zwp_pointer_gestures_v1"); ok {
			pg := &wayland.PointerGestures{}
			if b.reg.Bind(g, 3, &pg.Proxy, pg) == nil {
				ti.gestures = pg
			}
		}
		if g, ok := b.reg.Find("zwp_tablet_manager_v2"); ok {
			tm := &wayland.TabletManager{}
			if b.reg.Bind(g, 1, &tm.Proxy, tm) == nil {
				ti.tablets = tm
				if ts, err := tm.GetTabletSeat(b.seat); err == nil {
					ti.tseat = ts
					ts.OnToolAdded = b.addTool
				}
			}
		}
	}
	if caps&wayland.SeatTouch != 0 && ti.touch == nil {
		if t, err := b.seat.GetTouch(); err == nil {
			ti.touch = t
			ti.points = map[int32]*wlTouchPoint{}
			b.setupTouch(t)
		}
	} else if caps&wayland.SeatTouch == 0 && ti.touch != nil {
		ti.touch.Release()
		ti.touch = nil
		b.touchesCancelled()
	}
	// Gesture objects belong to the pointer: made with it, gone with it.
	if b.pointer != nil && ti.gestures != nil && ti.pinch == nil {
		b.setupGestures()
	} else if b.pointer == nil && ti.pinch != nil {
		b.endGesture(true)
		ti.pinch.Destroy()
		ti.swipe.Destroy()
		if ti.hold != nil {
			ti.hold.Destroy()
		}
		ti.pinch, ti.swipe, ti.hold = nil, nil, nil
	}
}

// closeTouch releases the touch, tablet and gesture objects.
func (b *wlBackend) closeTouch() {
	ti := &b.touchIn
	if ti.touch != nil {
		ti.touch.Release()
	}
	if ti.pinch != nil {
		ti.pinch.Destroy()
		ti.swipe.Destroy()
		if ti.hold != nil {
			ti.hold.Destroy()
		}
	}
	if ti.gestures != nil {
		ti.gestures.Release()
	}
	for _, t := range ti.tools {
		if t.cursor != nil {
			t.cursor.Destroy()
		}
		t.t.Destroy()
	}
	if ti.tseat != nil {
		ti.tseat.Destroy()
	}
	if ti.tablets != nil {
		ti.tablets.Destroy()
	}
	*ti = wlTouchInput{bound: true}
}

// touchWindowClosed forgets touches, pens and a gesture on a window
// that is closing; the app hears nothing more about them.
func (b *wlBackend) touchWindowClosed(ww *wlWindow) {
	ti := &b.touchIn
	for id, p := range ti.points {
		if p.ww == ww {
			delete(ti.points, id)
		}
	}
	for _, t := range ti.tools {
		if t.ww == ww {
			t.ww = nil
		}
	}
	if ti.gesture == ww {
		ti.gesture = nil
	}
}

func (b *wlBackend) setupTouch(t *wayland.Touch) {
	ti := &b.touchIn
	t.OnDown = func(serial, _, surf uint32, id int32, fx, fy wayland.Fixed) {
		b.serial = serial
		ww := b.windows[surf]
		if ww == nil || ww.w.closed {
			return
		}
		if old := ti.points[id]; old != nil { // a repeated id: end the old point
			b.touchEnded(id, old, TouchCancel)
		}
		sx, sy := fx.Float(), fy.Float()
		if part, _ := ww.hit(sx, sy); part != partContent {
			// The title bar, its buttons and the resize edges work by
			// touch as by the left button.
			ti.points[id] = &wlTouchPoint{ww: ww, x: sx, y: sy, deco: true}
			ww.decoTouch(serial, sx, sy, true)
			return
		}
		x, y := ww.toContent(sx, sy)
		ti.points[id] = &wlTouchPoint{ww: ww, x: x, y: y}
		// A touch down is a press too (xdg_popup.grab): a menu or list
		// opened by touch grabs with its serial.
		b.grabSerial, b.quietSerial = serial, serial
		b.app.pushTouch(TouchEvent{ww.w, TouchDown, int(id), x, y, b.mods})
	}
	t.OnMotion = func(_ uint32, id int32, fx, fy wayland.Fixed) {
		p := ti.points[id]
		if p == nil {
			return
		}
		if p.deco {
			p.x, p.y = fx.Float(), fy.Float()
			return
		}
		p.x, p.y = p.ww.toContent(fx.Float(), fy.Float())
		b.app.pushTouch(TouchEvent{p.ww.w, TouchMove, int(id), p.x, p.y, b.mods})
	}
	t.OnUp = func(serial, _ uint32, id int32) {
		b.serial = serial
		if p := ti.points[id]; p != nil {
			b.touchEnded(id, p, TouchUp)
		}
	}
	t.OnCancel = b.touchesCancelled
}

// touchEnded reports the end of touch point id.
func (b *wlBackend) touchEnded(id int32, p *wlTouchPoint, kind TouchKind) {
	delete(b.touchIn.points, id)
	if p.deco {
		if kind == TouchUp {
			p.ww.decoTouch(b.serial, p.x, p.y, false)
		} else if p.ww.press != partNone {
			p.ww.press = partNone
			p.ww.w.wantFrame()
		}
		return
	}
	b.app.pushTouch(TouchEvent{p.ww.w, kind, int(id), p.x, p.y, b.mods})
}

// touchesCancelled ends every touch point: the compositor took the
// touches over (wl_touch.cancel), or the seat lost its touchscreen.
func (b *wlBackend) touchesCancelled() {
	ids := make([]int32, 0, len(b.touchIn.points))
	for id := range b.touchIn.points {
		ids = append(ids, id)
	}
	// In id order, so the app sees the same order every time.
	for i := 1; i < len(ids); i++ {
		for j := i; j > 0 && ids[j] < ids[j-1]; j-- {
			ids[j], ids[j-1] = ids[j-1], ids[j]
		}
	}
	for _, id := range ids {
		b.touchEnded(id, b.touchIn.points[id], TouchCancel)
	}
}

// decoTouch drives the client-side decorations with a touch at
// surface position sx, sy, as decoButton does with the left button
// at the pointer's position.
func (ww *wlWindow) decoTouch(serial uint32, sx, sy float64, pressed bool) {
	b := ww.b
	px, py := b.ptrX, b.ptrY
	b.ptrX, b.ptrY = sx, sy
	ww.decoButton(serial, wayland.BtnLeft, pressed)
	b.ptrX, b.ptrY = px, py
}

// --- touchpad gestures ---

func (b *wlBackend) setupGestures() {
	ti := &b.touchIn
	var err error
	if ti.pinch, err = ti.gestures.GetPinchGesture(b.pointer); err != nil {
		ti.pinch = nil
		return
	}
	if ti.swipe, err = ti.gestures.GetSwipeGesture(b.pointer); err != nil {
		ti.pinch.Destroy()
		ti.pinch, ti.swipe = nil, nil
		return
	}
	ti.hold, _ = ti.gestures.GetHoldGesture(b.pointer)
	begin := func(kind GestureKind) func(serial, time, surf, fingers uint32) {
		return func(serial, _, surf, fingers uint32) {
			b.endGesture(true) // gestures do not overlap; a lost end
			ww := b.windows[surf]
			if ww == nil || ww.w.closed || ww != b.ptrFocus || !ww.inContent {
				return
			}
			ti.gesture, ti.gKind, ti.fingers = ww, kind, int(fingers)
			ti.rotation, ti.scale = 0, 1
			b.pushGesture(kind, 0, 0, false)
		}
	}
	end := func(_, _ uint32, cancelled int32) { b.endGesture(cancelled != 0) }
	ti.pinch.OnBegin = begin(GesturePinchBegin)
	ti.pinch.OnUpdate = func(_ uint32, dx, dy, scale, rot wayland.Fixed) {
		if ti.gesture == nil || ti.gKind != GesturePinchBegin {
			return
		}
		if s := scale.Float(); s > 0 && !math.IsInf(s, 0) {
			ti.scale = s
		}
		ti.rotation += rot.Float()
		b.pushGesture(GesturePinchUpdate, dx.Float(), dy.Float(), false)
	}
	ti.pinch.OnEnd = end
	ti.swipe.OnBegin = begin(GestureSwipeBegin)
	ti.swipe.OnUpdate = func(_ uint32, dx, dy wayland.Fixed) {
		if ti.gesture == nil || ti.gKind != GestureSwipeBegin {
			return
		}
		b.pushGesture(GestureSwipeUpdate, dx.Float(), dy.Float(), false)
	}
	ti.swipe.OnEnd = end
	if ti.hold != nil {
		ti.hold.OnBegin = begin(GestureHoldBegin)
		ti.hold.OnEnd = end
	}
}

// pushGesture reports the current gesture with event kind kind.
func (b *wlBackend) pushGesture(kind GestureKind, dx, dy float64, cancelled bool) {
	ti := &b.touchIn
	ww := ti.gesture
	x, y := ww.contentPos()
	e := GestureEvent{Window: ww.w, Kind: kind, X: x, Y: y, Scale: 1, DX: dx, DY: dy,
		Fingers: ti.fingers, Cancelled: cancelled, Mods: b.mods}
	if ti.gKind == GesturePinchBegin {
		e.Scale, e.Rotation = ti.scale, ti.rotation
	}
	b.app.push(e)
}

// endGesture ends the current gesture, if any.
func (b *wlBackend) endGesture(cancelled bool) {
	ti := &b.touchIn
	if ti.gesture == nil {
		return
	}
	kind := GesturePinchEnd
	switch ti.gKind {
	case GestureSwipeBegin:
		kind = GestureSwipeEnd
	case GestureHoldBegin:
		kind = GestureHoldEnd
	}
	if !ti.gesture.w.closed {
		b.pushGesture(kind, 0, 0, cancelled)
	}
	ti.gesture = nil
}

// --- tablets ---

func (b *wlBackend) addTool(t *wayland.TabletTool) {
	ti := &b.touchIn
	tl := &wlTool{t: t}
	ti.tools = append(ti.tools, tl)
	if b.cursorMgr != nil {
		tl.cursor, _ = b.cursorMgr.GetTabletTool(t)
	}
	t.OnRemoved = func() {
		b.toolOut(tl)
		for i, x := range ti.tools {
			if x == tl {
				ti.tools = append(ti.tools[:i], ti.tools[i+1:]...)
				break
			}
		}
		if tl.cursor != nil {
			tl.cursor.Destroy()
		}
		t.Destroy()
	}
	t.OnProximityIn = func(serial, _, surf uint32) {
		ww := b.windows[surf]
		if ww == nil || ww.w.closed {
			return
		}
		b.toolOut(tl) // a lost proximity-out
		tl.ww, tl.pendIn = ww, true
		tl.pressure, tl.tiltX, tl.tiltY, tl.barrel, tl.down = 0, 0, 0, false, false
		tl.inSerial = serial
		b.applyToolCursor(tl)
	}
	t.OnProximityOut = func() { tl.pendOut = true }
	t.OnMotion = func(fx, fy wayland.Fixed) {
		if tl.ww != nil {
			tl.x, tl.y = tl.ww.toContent(fx.Float(), fy.Float())
			tl.pendMove = true
		}
	}
	t.OnDown = func(serial uint32) {
		b.serial = serial
		tl.pendDown = true
	}
	t.OnUp = func() { tl.pendUp = true }
	t.OnPressure = func(p uint32) {
		tl.pressure = min(float64(p)/65535, 1)
		tl.pendPress = true
	}
	t.OnTilt = func(x, y wayland.Fixed) {
		tl.tiltX = max(-90, min(90, x.Float()))
		tl.tiltY = max(-90, min(90, y.Float()))
		tl.pendPress = true
	}
	t.OnButton = func(serial, button, state uint32) {
		b.serial = serial
		if button == wayland.BtnStylus {
			tl.barrel = state == 1
			tl.pendPress = true
		}
	}
	t.OnFrame = func(uint32) { b.toolFrame(tl) }
}

// toolFrame reports what the tool's events since the last frame did.
func (b *wlBackend) toolFrame(tl *wlTool) {
	in, move, down, up, out, change := tl.pendIn, tl.pendMove, tl.pendDown, tl.pendUp, tl.pendOut, tl.pendPress
	tl.pendIn, tl.pendMove, tl.pendDown, tl.pendUp, tl.pendOut, tl.pendPress = false, false, false, false, false, false
	if tl.ww == nil || tl.ww.w.closed {
		tl.ww, tl.down = nil, false
		return
	}
	if in {
		b.pushPen(tl, PenEnter)
	}
	if !in && (move || change && !down && !up) {
		b.pushPen(tl, PenMove)
	}
	if down && !tl.down {
		tl.down = true
		if tl.pressure == 0 {
			tl.pressure = 1 // a tool without pressure
		}
		b.pushPen(tl, PenDown)
	}
	if up && tl.down {
		tl.down = false
		tl.pressure = 0
		b.pushPen(tl, PenUp)
	}
	if out {
		b.toolOut(tl)
	}
}

// toolOut reports that the tool left its window.
// applyToolCursor shows the cursor of the window tl is in range over
// for tl. The window's own cursor is used (not the decorations' resize
// cursors, which follow the pointer).
func (b *wlBackend) applyToolCursor(tl *wlTool) {
	if tl.ww == nil {
		return
	}
	c := tl.ww.cursor
	switch {
	case c == CursorHidden:
		tl.t.SetCursor(tl.inSerial, nil, 0, 0)
	case tl.cursor != nil && int(c) < len(cursorShapes):
		tl.cursor.SetShape(tl.inSerial, cursorShapes[c])
	}
}

// applyToolCursors re-applies ww's cursor to the tools in range over it.
func (b *wlBackend) applyToolCursors(ww *wlWindow) {
	for _, tl := range b.touchIn.tools {
		if tl.ww == ww {
			b.applyToolCursor(tl)
		}
	}
}

func (b *wlBackend) toolOut(tl *wlTool) {
	if tl.ww == nil {
		return
	}
	if !tl.ww.w.closed {
		if tl.down {
			tl.down, tl.pressure = false, 0
			b.pushPen(tl, PenUp)
		}
		b.pushPen(tl, PenLeave)
	}
	tl.ww, tl.down = nil, false
}

func (b *wlBackend) pushPen(tl *wlTool, kind PenKind) {
	b.app.pushPen(PenEvent{Window: tl.ww.w, Kind: kind, X: tl.x, Y: tl.y,
		Pressure: tl.pressure, TiltX: tl.tiltX, TiltY: tl.tiltY,
		Eraser: tl.t.Type == wayland.ToolEraser, BarrelButton: tl.barrel, Mods: b.mods})
}
