package wayland

// Bindings for the stable xdg-shell protocol.

// WmBase is xdg_wm_base. It answers pings itself.
type WmBase struct{ Proxy }

func (w *WmBase) Dispatch(op uint16, m *Decoder) error {
	if op == 0 { // ping
		serial := m.Uint()
		return w.Send(3, func(e *Encoder) { e.Uint(serial) })
	}
	return nil
}

// Destroy destroys the object.
func (w *WmBase) Destroy() error { return w.Send(0, nil) }

// GetXdgSurface assigns the xdg_surface role to s.
func (w *WmBase) GetXdgSurface(s *Surface) (*XdgSurface, error) {
	x := &XdgSurface{}
	w.conn.Register(&x.Proxy, x)
	return x, w.Send(2, func(e *Encoder) { e.Uint(x.id); e.Uint(s.id) })
}

// XdgSurface is xdg_surface. By default it acknowledges every configure
// right after OnConfigure returns.
type XdgSurface struct {
	Proxy
	OnConfigure func(serial uint32)
}

func (x *XdgSurface) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		serial := m.Uint()
		if x.OnConfigure != nil {
			x.OnConfigure(serial)
		}
		return x.AckConfigure(serial)
	}
	return nil
}

// Destroy destroys the object.
func (x *XdgSurface) Destroy() error { return x.Send(0, nil) }

// GetToplevel gives the surface the toplevel role.
func (x *XdgSurface) GetToplevel() (*Toplevel, error) {
	t := &Toplevel{}
	x.conn.Register(&t.Proxy, t)
	return t, x.Send(1, func(e *Encoder) { e.Uint(t.id) })
}

// SetWindowGeometry sets the visible window bounds in surface coordinates,
// which excludes client-drawn shadows.
func (x *XdgSurface) SetWindowGeometry(px, py, w, h int32) error {
	return x.Send(3, func(e *Encoder) { e.Int(px); e.Int(py); e.Int(w); e.Int(h) })
}

// AckConfigure acknowledges a configure event.
func (x *XdgSurface) AckConfigure(serial uint32) error {
	return x.Send(4, func(e *Encoder) { e.Uint(serial) })
}

// Toplevel states, from xdg_toplevel.state.
const (
	StateMaximized  = 1
	StateFullscreen = 2
	StateResizing   = 3
	StateActivated  = 4
	StateTiledLeft  = 5
	StateTiledRight = 6
	StateTiledTop   = 7
	StateTiledBot   = 8
	StateSuspended  = 9
)

// Toplevel is xdg_toplevel.
type Toplevel struct {
	Proxy
	// OnConfigure receives the suggested size (0 means the client decides)
	// and the active states.
	OnConfigure func(width, height int32, states []uint32)
	OnClose     func()
}

func (t *Toplevel) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		w, h := m.Int(), m.Int()
		raw := m.Array()
		states := make([]uint32, 0, len(raw)/4)
		for i := 0; i+4 <= len(raw); i += 4 {
			states = append(states, order.Uint32(raw[i:]))
		}
		if t.OnConfigure != nil {
			t.OnConfigure(w, h, states)
		}
	case 1:
		if t.OnClose != nil {
			t.OnClose()
		}
	}
	return nil
}

// Destroy destroys the toplevel.
func (t *Toplevel) Destroy() error { return t.Send(0, nil) }

// SetTitle sets the window title.
func (t *Toplevel) SetTitle(s string) error { return t.Send(2, func(e *Encoder) { e.String(s) }) }

// SetAppID sets the application id, which compositors match to a .desktop file.
func (t *Toplevel) SetAppID(s string) error { return t.Send(3, func(e *Encoder) { e.String(s) }) }

// Move starts an interactive move, from a pointer button press with the given serial.
func (t *Toplevel) Move(seat Object, serial uint32) error {
	return t.Send(5, func(e *Encoder) { e.Object(seat); e.Uint(serial) })
}

// SetMinSize sets the minimum window size.
func (t *Toplevel) SetMinSize(w, h int32) error {
	return t.Send(8, func(e *Encoder) { e.Int(w); e.Int(h) })
}
