//go:build unix

package wayland

// Bindings for the stable xdg-shell protocol.

// WmBase is xdg_wm_base. It answers pings itself.
type WmBase struct{ Proxy }

// Dispatch decodes event op for the WmBase (Object).
func (w *WmBase) Dispatch(op uint16, m *Decoder) error {
	if op == 0 { // ping
		serial := m.Uint()
		return w.Send(3, func(e *Encoder) { e.Uint(serial) })
	}
	return nil
}

// Destroy destroys the object.
func (w *WmBase) Destroy() error { return w.destroy(0) }

// GetXdgSurface assigns the xdg_surface role to s.
func (w *WmBase) GetXdgSurface(s *Surface) (*XdgSurface, error) {
	x := &XdgSurface{}
	w.NewChild(&x.Proxy, x)
	return x, w.Send(2, func(e *Encoder) { e.Uint(x.id); e.Uint(s.id) })
}

// XdgSurface is xdg_surface. By default it acknowledges every configure
// right after OnConfigure returns.
type XdgSurface struct {
	Proxy
	OnConfigure func(serial uint32)
}

// Dispatch decodes event op for the XdgSurface (Object).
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
func (x *XdgSurface) Destroy() error { return x.destroy(0) }

// GetToplevel gives the surface the toplevel role.
func (x *XdgSurface) GetToplevel() (*Toplevel, error) {
	t := &Toplevel{}
	x.NewChild(&t.Proxy, t)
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
	// Constrained states (v6+): the edge cannot be resized.
	StateConstrainedLeft   = 10
	StateConstrainedRight  = 11
	StateConstrainedTop    = 12
	StateConstrainedBottom = 13
)

// Resize edges for Toplevel.Resize.
const (
	EdgeNone        = 0
	EdgeTop         = 1
	EdgeBottom      = 2
	EdgeLeft        = 4
	EdgeTopLeft     = 5
	EdgeBottomLeft  = 6
	EdgeRight       = 8
	EdgeTopRight    = 9
	EdgeBottomRight = 10
)

// Window manager capabilities (v5+).
const (
	WMCapWindowMenu = 1
	WMCapMaximize   = 2
	WMCapFullscreen = 3
	WMCapMinimize   = 4
)

// Toplevel is xdg_toplevel.
type Toplevel struct {
	Proxy
	// OnConfigure receives the suggested size (0 means the client decides)
	// and the active states.
	OnConfigure func(width, height int32, states []uint32)
	OnClose     func()
	// OnConfigureBounds suggests a maximum size, such as the work area
	// (v4+).
	OnConfigureBounds func(width, height int32)
	// OnWMCapabilities lists what the window manager supports (v5+).
	OnWMCapabilities func(caps []uint32)
}

func uint32s(raw []byte) []uint32 {
	v := make([]uint32, 0, len(raw)/4)
	for i := 0; i+4 <= len(raw); i += 4 {
		v = append(v, order.Uint32(raw[i:]))
	}
	return v
}

// Dispatch decodes event op for the Toplevel (Object).
func (t *Toplevel) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		w, h := m.Int(), m.Int()
		states := uint32s(m.Array())
		if t.OnConfigure != nil {
			t.OnConfigure(w, h, states)
		}
	case 1:
		if t.OnClose != nil {
			t.OnClose()
		}
	case 2:
		w, h := m.Int(), m.Int()
		if t.OnConfigureBounds != nil {
			t.OnConfigureBounds(w, h)
		}
	case 3:
		caps := uint32s(m.Array())
		if t.OnWMCapabilities != nil {
			t.OnWMCapabilities(caps)
		}
	}
	return nil
}

// Destroy destroys the toplevel.
func (t *Toplevel) Destroy() error { return t.destroy(0) }

// SetTitle sets the window title. A title over 4083 bytes is cut there,
// on a UTF-8 boundary, as GTK does: a longer request would make the
// compositor close the connection.
func (t *Toplevel) SetTitle(s string) error {
	s = clampString(s, maxString)
	return t.Send(2, func(e *Encoder) { e.String(s) })
}

// SetAppID sets the application id, which compositors match to a .desktop
// file. An id over 4083 bytes is cut there, on a UTF-8 boundary, like the
// title.
func (t *Toplevel) SetAppID(s string) error {
	s = clampString(s, maxString)
	return t.Send(3, func(e *Encoder) { e.String(s) })
}

// Move starts an interactive move, from a pointer button press with the given serial.
func (t *Toplevel) Move(seat Object, serial uint32) error {
	return t.Send(5, func(e *Encoder) { e.Object(seat); e.Uint(serial) })
}

// SetParent makes t a child of parent, or a top-level window when nil.
func (t *Toplevel) SetParent(parent *Toplevel) error {
	return t.Send(1, func(e *Encoder) {
		if parent == nil {
			e.Uint(0)
		} else {
			e.Uint(parent.id)
		}
	})
}

// ShowWindowMenu asks for the compositor's window menu at (x, y).
func (t *Toplevel) ShowWindowMenu(seat *Seat, serial uint32, x, y int32) error {
	return t.Send(4, func(e *Encoder) { e.Uint(seat.id); e.Uint(serial); e.Int(x); e.Int(y) })
}

// Resize starts an interactive resize from the given edges.
func (t *Toplevel) Resize(seat *Seat, serial, edges uint32) error {
	return t.Send(6, func(e *Encoder) { e.Uint(seat.id); e.Uint(serial); e.Uint(edges) })
}

// SetMaxSize sets the maximum window size; 0 means unlimited.
func (t *Toplevel) SetMaxSize(w, h int32) error {
	return t.Send(7, func(e *Encoder) { e.Int(w); e.Int(h) })
}

// SetMaximized asks for the window to be maximized.
func (t *Toplevel) SetMaximized() error { return t.Send(9, nil) }

// UnsetMaximized asks for the window to be restored.
func (t *Toplevel) UnsetMaximized() error { return t.Send(10, nil) }

// SetFullscreen asks for fullscreen, on output or wherever the compositor
// chooses when nil.
func (t *Toplevel) SetFullscreen(output *Output) error {
	return t.Send(11, func(e *Encoder) {
		if output == nil {
			e.Uint(0)
		} else {
			e.Uint(output.id)
		}
	})
}

// UnsetFullscreen leaves fullscreen.
func (t *Toplevel) UnsetFullscreen() error { return t.Send(12, nil) }

// SetMinimized asks for the window to be minimized.
func (t *Toplevel) SetMinimized() error { return t.Send(13, nil) }

// SetMinSize sets the minimum window size.
func (t *Toplevel) SetMinSize(w, h int32) error {
	return t.Send(8, func(e *Encoder) { e.Int(w); e.Int(h) })
}
