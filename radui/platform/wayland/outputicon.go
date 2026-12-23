//go:build unix

package wayland

// Bindings for xdg-output-unstable-v1 (zxdg_output_manager_v1, version 3)
// and xdg-toplevel-icon-v1 (graduated from package staging, same API).

// XdgOutputManager is zxdg_output_manager_v1: it describes outputs in the
// compositor's logical space (position and size after scale and
// transform), which wl_output does not.
type XdgOutputManager struct{ Proxy }

// Dispatch decodes event op for the XdgOutputManager (Object); it has none.
func (*XdgOutputManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager; outputs already made stay.
func (m *XdgOutputManager) Destroy() error { return m.destroy(0) }

// GetXdgOutput makes the xdg_output of o.
func (m *XdgOutputManager) GetXdgOutput(o *Output) (*XdgOutput, error) {
	x := &XdgOutput{}
	m.NewChild(&x.Proxy, x)
	return x, m.Send(1, func(e *Encoder) { e.Uint(x.id); e.Uint(o.id) })
}

// XdgOutputInfo is an output's logical geometry and names.
type XdgOutputInfo struct {
	// X, Y, Width and Height are the output's area in the compositor's
	// logical space.
	X, Y, Width, Height int32
	// Name and Description (version 2 and later; with version 3 the
	// compositor may send them on wl_output only).
	Name, Description string
}

// XdgOutput is zxdg_output_v1. Its events are atomic with the wl_output's
// done (version 3), or with its own done (versions 1 and 2), at which point
// Info holds them. Bind the manager at version 3 and read Info in the
// Output's OnDone; with versions 1 and 2, Info is complete in OnDone here.
type XdgOutput struct {
	Proxy
	// Info is the latest geometry: every event updates it at once, so
	// with version 3 it is complete when the wl_output's done arrives.
	Info XdgOutputInfo
	// OnDone is called on the (deprecated) done event of versions 1 and 2.
	OnDone func()
}

// Dispatch decodes event op for the XdgOutput (Object).
func (x *XdgOutput) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0: // logical_position
		px, py := m.Int(), m.Int()
		if m.Err == nil {
			x.Info.X, x.Info.Y = px, py
		}
	case 1: // logical_size
		w, h := m.Int(), m.Int()
		if m.Err == nil {
			x.Info.Width, x.Info.Height = w, h
		}
	case 2: // done
		if x.OnDone != nil {
			x.OnDone()
		}
	case 3: // name
		if s := m.String(); m.Err == nil {
			x.Info.Name = s
		}
	case 4: // description
		if s := m.String(); m.Err == nil {
			x.Info.Description = s
		}
	}
	return nil
}

// Destroy destroys the xdg_output.
func (x *XdgOutput) Destroy() error { return x.destroy(0) }

// ToplevelIconManager is xdg_toplevel_icon_manager_v1: it sets a
// toplevel's icon from pixel buffers or an icon name, so the title bar and
// task switcher show it without an installed desktop file.
type ToplevelIconManager struct {
	Proxy
	// Sizes lists the icon sizes the compositor prefers, in surface-local
	// units, from the latest icon_size events. It may stay empty.
	Sizes []int32
	// OnIconSize reports one preferred size; OnDone follows the last one.
	OnIconSize func(size int32)
	// OnDone ends a list of sizes (possibly empty).
	OnDone func()

	done bool // the last event was done; a new icon_size starts a new list
}

// Dispatch decodes event op for the ToplevelIconManager (Object).
func (m *ToplevelIconManager) Dispatch(op uint16, d *Decoder) error {
	switch op {
	case 0: // icon_size
		v := d.Int()
		if d.Err != nil {
			return nil
		}
		if m.done {
			// A fresh slice: a caller may still hold the old list.
			m.Sizes, m.done = nil, false
		}
		m.Sizes = append(m.Sizes, v)
		if m.OnIconSize != nil {
			m.OnIconSize(v)
		}
	case 1: // done
		m.done = true
		if m.OnDone != nil {
			m.OnDone()
		}
	}
	return nil
}

// Destroy destroys the manager. Icons already set stay.
func (m *ToplevelIconManager) Destroy() error { return m.destroy(0) }

// CreateIcon creates an empty icon. Give it buffers and/or a name, then
// pass it to SetIcon.
func (m *ToplevelIconManager) CreateIcon() (*ToplevelIcon, error) {
	o := &ToplevelIcon{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *Encoder) { e.Uint(o.id) })
}

// SetIcon sets t's icon from the next commit of t's surface. A nil icon
// resets it to the default. After this the icon is immutable and can be
// destroyed without t losing it.
func (m *ToplevelIconManager) SetIcon(t *Toplevel, icon *ToplevelIcon) error {
	return m.Send(2, func(e *Encoder) {
		e.Uint(t.id)
		if icon == nil {
			e.Uint(0)
		} else {
			e.Uint(icon.id)
		}
	})
}

// ToplevelIcon is xdg_toplevel_icon_v1.
type ToplevelIcon struct{ Proxy }

// Dispatch decodes event op for the ToplevelIcon (Object); it has none.
func (*ToplevelIcon) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the icon. A toplevel it was set on keeps it.
func (i *ToplevelIcon) Destroy() error { return i.destroy(0) }

// SetName sets an XDG icon theme name; the compositor falls back to the
// buffers if it can't resolve it. A name too long for one request is
// refused with an error and not sent.
func (i *ToplevelIcon) SetName(name string) error {
	return i.Send(1, func(e *Encoder) { e.String(name) })
}

// AddBuffer adds pixels for one size and scale. b must be a square wl_shm
// buffer, kept alive and unchanged while the icon exists.
func (i *ToplevelIcon) AddBuffer(b *Buffer, scale int32) error {
	return i.Send(2, func(e *Encoder) { e.Uint(b.id); e.Int(scale) })
}
