//go:build unix

package wayland

// Bindings for pointer-gestures-unstable-v1: touchpad swipe, pinch and
// hold gestures.

// PointerGestures is zwp_pointer_gestures_v1.
type PointerGestures struct{ Proxy }

// Dispatch decodes event op for the PointerGestures (Object); it has no
// events.
func (*PointerGestures) Dispatch(uint16, *Decoder) error { return nil }

// GetSwipeGesture creates the swipe gesture object for a pointer.
func (g *PointerGestures) GetSwipeGesture(p *Pointer) (*SwipeGesture, error) {
	o := &SwipeGesture{}
	g.NewChild(&o.Proxy, o)
	return o, g.Send(0, func(e *Encoder) { e.Uint(o.id); e.Uint(p.id) })
}

// GetPinchGesture creates the pinch gesture object for a pointer.
func (g *PointerGestures) GetPinchGesture(p *Pointer) (*PinchGesture, error) {
	o := &PinchGesture{}
	g.NewChild(&o.Proxy, o)
	return o, g.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(p.id) })
}

// GetHoldGesture creates the hold gesture object for a pointer (v3+).
// Before v3 it returns nil and no error.
func (g *PointerGestures) GetHoldGesture(p *Pointer) (*HoldGesture, error) {
	if g.ver < 3 {
		return nil, nil
	}
	o := &HoldGesture{}
	g.NewChild(&o.Proxy, o)
	return o, g.Send(3, func(e *Encoder) { e.Uint(o.id); e.Uint(p.id) })
}

// Release destroys the global (v2+); before v2 it does nothing.
func (g *PointerGestures) Release() error {
	if g.ver < 2 {
		return nil
	}
	return g.destroy(2)
}

// SwipeGesture is zwp_pointer_gesture_swipe_v1: three or more fingers
// moving together on a touchpad.
type SwipeGesture struct {
	Proxy
	// OnBegin starts a swipe of fingers fingers over surface (an
	// object id).
	OnBegin func(serial, time, surface, fingers uint32)
	// OnUpdate moves the fingers' centre by dx, dy surface-local units.
	OnUpdate func(time uint32, dx, dy Fixed)
	// OnEnd ends the swipe; cancelled is nonzero when it was cancelled.
	OnEnd func(serial, time uint32, cancelled int32)
}

// Dispatch decodes event op for the SwipeGesture (Object). A short event
// calls no handler; Conn reports the decoding error.
func (g *SwipeGesture) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		serial, t, surf, n := m.Uint(), m.Uint(), m.Uint(), m.Uint()
		if m.Err == nil && g.OnBegin != nil {
			g.OnBegin(serial, t, surf, n)
		}
	case 1:
		t, dx, dy := m.Uint(), m.Fixed(), m.Fixed()
		if m.Err == nil && g.OnUpdate != nil {
			g.OnUpdate(t, dx, dy)
		}
	case 2:
		serial, t, c := m.Uint(), m.Uint(), m.Int()
		if m.Err == nil && g.OnEnd != nil {
			g.OnEnd(serial, t, c)
		}
	}
	return nil
}

// Destroy destroys the gesture object.
func (g *SwipeGesture) Destroy() error { return g.destroy(0) }

// PinchGesture is zwp_pointer_gesture_pinch_v1: two or more fingers
// pinching or turning on a touchpad.
type PinchGesture struct {
	Proxy
	// OnBegin starts a pinch of fingers fingers over surface.
	OnBegin func(serial, time, surface, fingers uint32)
	// OnUpdate gives the centre's motion since the last event (dx, dy,
	// surface-local), the scale relative to the start (1 at the start)
	// and the rotation since the last event in degrees clockwise.
	OnUpdate func(time uint32, dx, dy, scale, rotation Fixed)
	// OnEnd ends the pinch; cancelled is nonzero when it was cancelled.
	OnEnd func(serial, time uint32, cancelled int32)
}

// Dispatch decodes event op for the PinchGesture (Object). A short event
// calls no handler; Conn reports the decoding error.
func (g *PinchGesture) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		serial, t, surf, n := m.Uint(), m.Uint(), m.Uint(), m.Uint()
		if m.Err == nil && g.OnBegin != nil {
			g.OnBegin(serial, t, surf, n)
		}
	case 1:
		t, dx, dy, sc, rot := m.Uint(), m.Fixed(), m.Fixed(), m.Fixed(), m.Fixed()
		if m.Err == nil && g.OnUpdate != nil {
			g.OnUpdate(t, dx, dy, sc, rot)
		}
	case 2:
		serial, t, c := m.Uint(), m.Uint(), m.Int()
		if m.Err == nil && g.OnEnd != nil {
			g.OnEnd(serial, t, c)
		}
	}
	return nil
}

// Destroy destroys the gesture object.
func (g *PinchGesture) Destroy() error { return g.destroy(0) }

// HoldGesture is zwp_pointer_gesture_hold_v1 (v3): fingers resting on a
// touchpad.
type HoldGesture struct {
	Proxy
	// OnBegin starts a hold of fingers fingers over surface.
	OnBegin func(serial, time, surface, fingers uint32)
	// OnEnd ends the hold; cancelled is nonzero when the fingers moved
	// or another gesture began.
	OnEnd func(serial, time uint32, cancelled int32)
}

// Dispatch decodes event op for the HoldGesture (Object). A short event
// calls no handler; Conn reports the decoding error.
func (g *HoldGesture) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		serial, t, surf, n := m.Uint(), m.Uint(), m.Uint(), m.Uint()
		if m.Err == nil && g.OnBegin != nil {
			g.OnBegin(serial, t, surf, n)
		}
	case 1:
		serial, t, c := m.Uint(), m.Uint(), m.Int()
		if m.Err == nil && g.OnEnd != nil {
			g.OnEnd(serial, t, c)
		}
	}
	return nil
}

// Destroy destroys the gesture object.
func (g *HoldGesture) Destroy() error { return g.destroy(0) }
