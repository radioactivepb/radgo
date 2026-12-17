//go:build unix

package wayland

// Bindings for tablet-v2 (zwp_tablet_manager_v2): drawing tablets and
// pens. Pads (the tablet's own buttons, rings and strips) are announced
// but not bound: TabletSeat destroys each pad it is given unless
// OnPadAdded keeps it.

// Tablet tool types (TabletTool.Type), Linux input event codes.
const (
	ToolPen      = 0x140
	ToolEraser   = 0x141
	ToolBrush    = 0x142
	ToolPencil   = 0x143
	ToolAirbrush = 0x144
	ToolFinger   = 0x145
	ToolMouse    = 0x146
	ToolLens     = 0x147
)

// Tablet tool capabilities (TabletTool.OnCapability).
const (
	ToolCapTilt     = 1
	ToolCapPressure = 2
	ToolCapDistance = 3
	ToolCapRotation = 4
	ToolCapSlider   = 5
	ToolCapWheel    = 6
)

// Linux input event codes for the buttons on a pen (TabletTool.OnButton).
const (
	BtnStylus  = 0x14b
	BtnStylus2 = 0x14c
	BtnStylus3 = 0x149
)

// TabletManager is zwp_tablet_manager_v2.
type TabletManager struct{ Proxy }

// Dispatch decodes event op for the TabletManager (Object); it has no
// events.
func (*TabletManager) Dispatch(uint16, *Decoder) error { return nil }

// GetTabletSeat creates the tablet seat for a seat. Set its handlers
// before the next dispatch: the compositor announces the tablets and
// tools it already knows right away.
func (t *TabletManager) GetTabletSeat(s *Seat) (*TabletSeat, error) {
	o := &TabletSeat{}
	t.NewChild(&o.Proxy, o)
	return o, t.Send(0, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// Destroy destroys the manager.
func (t *TabletManager) Destroy() error { return t.destroy(1) }

// TabletSeat is zwp_tablet_seat_v2: the tablets, tools and pads of a
// seat.
type TabletSeat struct {
	Proxy
	// OnTabletAdded introduces a tablet; its description follows on
	// the tablet, ending with its OnDone.
	OnTabletAdded func(t *Tablet)
	// OnToolAdded introduces a tool (a pen, an eraser, a puck); its
	// description follows on the tool, ending with its OnDone.
	OnToolAdded func(t *TabletTool)
	// OnPadAdded introduces a pad and returns true to keep it. When it
	// is nil or returns false the pad is destroyed at once, and its
	// events are dropped.
	OnPadAdded func(p *TabletPad) bool
}

// Dispatch decodes event op for the TabletSeat (Object).
func (s *TabletSeat) Dispatch(op uint16, m *Decoder) error {
	id := m.Uint()
	if m.Err != nil {
		return nil // Conn reports the short event
	}
	switch op {
	case 0:
		t := &Tablet{}
		t.ver = s.ver
		if err := s.conn.registerServer(id, &t.Proxy, t); err != nil {
			return err
		}
		if s.OnTabletAdded != nil {
			s.OnTabletAdded(t)
		}
	case 1:
		t := &TabletTool{}
		t.ver = s.ver
		if err := s.conn.registerServer(id, &t.Proxy, t); err != nil {
			return err
		}
		if s.OnToolAdded != nil {
			s.OnToolAdded(t)
		}
	case 2:
		p := &TabletPad{}
		p.ver = s.ver
		if err := s.conn.registerServer(id, &p.Proxy, p); err != nil {
			return err
		}
		if s.OnPadAdded == nil || !s.OnPadAdded(p) {
			p.Destroy()
		}
	}
	return nil
}

// Destroy destroys the tablet seat.
func (s *TabletSeat) Destroy() error { return s.destroy(0) }

// Tablet is zwp_tablet_v2: one drawing tablet (or pen screen).
type Tablet struct {
	Proxy
	Name     string
	VID, PID uint32
	// OnDone ends the tablet's description (Name, VID and PID).
	OnDone func()
	// OnRemoved says the tablet was unplugged; destroy it.
	OnRemoved func()
}

// Dispatch decodes event op for the Tablet (Object).
func (t *Tablet) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		t.Name = m.String()
	case 1:
		t.VID, t.PID = m.Uint(), m.Uint()
	case 3:
		if t.OnDone != nil {
			t.OnDone()
		}
	case 4:
		if t.OnRemoved != nil {
			t.OnRemoved()
		}
	}
	return nil
}

// Destroy destroys the tablet object.
func (t *Tablet) Destroy() error { return t.destroy(0) }

// TabletTool is zwp_tablet_tool_v2: a pen, eraser or other tool used on
// the seat's tablets. Its events between two OnFrame calls happen
// together. Positions are surface-local.
type TabletTool struct {
	Proxy
	// Type is the tool's type (ToolPen, ToolEraser, ...), set before
	// OnDone.
	Type uint32
	// OnCapability adds a capability (ToolCapTilt, ...) to the
	// description, which ends with OnDone.
	OnCapability func(c uint32)
	OnDone       func()
	// OnRemoved says the tool is gone for good; destroy it.
	OnRemoved func()
	// OnProximityIn: the tool came within range of tablet (an object
	// id) over surface (an object id).
	OnProximityIn  func(serial, tablet, surface uint32)
	OnProximityOut func()
	// OnDown and OnUp: the tip touched or left the tablet.
	OnDown func(serial uint32)
	OnUp   func()
	// OnMotion moves the tool to x, y.
	OnMotion func(x, y Fixed)
	// OnPressure gives the pressure, 0 to 65535.
	OnPressure func(pressure uint32)
	// OnTilt gives the tilt in degrees, positive toward +x and +y.
	OnTilt func(x, y Fixed)
	// OnButton reports a button on the tool (BtnStylus, ...), state 1
	// pressed.
	OnButton func(serial, button, state uint32)
	// OnFrame ends a group of events.
	OnFrame func(time uint32)
}

// Dispatch decodes event op for the TabletTool (Object). A short event
// calls no handler; Conn reports the decoding error.
func (t *TabletTool) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		t.Type = m.Uint()
	case 3:
		if c := m.Uint(); m.Err == nil && t.OnCapability != nil {
			t.OnCapability(c)
		}
	case 4:
		if t.OnDone != nil {
			t.OnDone()
		}
	case 5:
		if t.OnRemoved != nil {
			t.OnRemoved()
		}
	case 6:
		serial, tab, surf := m.Uint(), m.Uint(), m.Uint()
		if m.Err == nil && t.OnProximityIn != nil {
			t.OnProximityIn(serial, tab, surf)
		}
	case 7:
		if t.OnProximityOut != nil {
			t.OnProximityOut()
		}
	case 8:
		if s := m.Uint(); m.Err == nil && t.OnDown != nil {
			t.OnDown(s)
		}
	case 9:
		if t.OnUp != nil {
			t.OnUp()
		}
	case 10:
		x, y := m.Fixed(), m.Fixed()
		if m.Err == nil && t.OnMotion != nil {
			t.OnMotion(x, y)
		}
	case 11:
		if p := m.Uint(); m.Err == nil && t.OnPressure != nil {
			t.OnPressure(p)
		}
	case 13:
		x, y := m.Fixed(), m.Fixed()
		if m.Err == nil && t.OnTilt != nil {
			t.OnTilt(x, y)
		}
	case 17:
		serial, b, st := m.Uint(), m.Uint(), m.Uint()
		if m.Err == nil && t.OnButton != nil {
			t.OnButton(serial, b, st)
		}
	case 18:
		if tm := m.Uint(); m.Err == nil && t.OnFrame != nil {
			t.OnFrame(tm)
		}
	}
	return nil
}

// SetCursor sets the cursor shown for the tool over the client's
// surfaces, or hides it when s is nil; serial is the latest
// proximity-in's.
func (t *TabletTool) SetCursor(serial uint32, s *Surface, hotX, hotY int32) error {
	return t.Send(0, func(e *Encoder) {
		e.Uint(serial)
		if s == nil {
			e.Uint(0)
		} else {
			e.Uint(s.id)
		}
		e.Int(hotX)
		e.Int(hotY)
	})
}

// Destroy destroys the tool object.
func (t *TabletTool) Destroy() error { return t.destroy(1) }

// TabletPad is zwp_tablet_pad_v2. No events are decoded: radui does not
// use pads.
type TabletPad struct{ Proxy }

// Dispatch decodes event op for the TabletPad (Object); it decodes none.
func (*TabletPad) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the pad object.
func (p *TabletPad) Destroy() error { return p.destroy(1) }

// GetTabletTool creates the cursor shape object for a tablet tool, so
// the compositor draws a named cursor for the tool over the client's
// surfaces (SetShape with the serial of the tool's latest
// proximity-in).
func (c *CursorShapeManager) GetTabletTool(t *TabletTool) (*CursorShapeDevice, error) {
	o := &CursorShapeDevice{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(2, func(e *Encoder) { e.Uint(o.id); e.Uint(t.id) })
}
