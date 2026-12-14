//go:build unix

package wayland

// Bindings for staging and unstable protocols: fractional-scale-v1,
// viewporter, xdg-decoration-unstable-v1 and cursor-shape-v1.

// FractionalScaleManager is wp_fractional_scale_manager_v1.
type FractionalScaleManager struct{ Proxy }

// Dispatch decodes event op for the FractionalScaleManager (Object).
func (*FractionalScaleManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager.
func (f *FractionalScaleManager) Destroy() error { return f.destroy(0) }

// GetFractionalScale creates the scale object for a surface.
func (f *FractionalScaleManager) GetFractionalScale(s *Surface) (*FractionalScale, error) {
	o := &FractionalScale{}
	f.NewChild(&o.Proxy, o)
	return o, f.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// FractionalScale is wp_fractional_scale_v1.
type FractionalScale struct {
	Proxy
	// OnPreferredScale gives the scale as a multiple of 1/120.
	OnPreferredScale func(scale120 uint32)
}

// Dispatch decodes event op for the FractionalScale (Object).
func (f *FractionalScale) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		if v := m.Uint(); f.OnPreferredScale != nil {
			f.OnPreferredScale(v)
		}
	}
	return nil
}

// Destroy destroys the object.
func (f *FractionalScale) Destroy() error { return f.destroy(0) }

// Viewporter is wp_viewporter.
type Viewporter struct{ Proxy }

// Dispatch decodes event op for the Viewporter (Object).
func (*Viewporter) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the viewporter.
func (v *Viewporter) Destroy() error { return v.destroy(0) }

// GetViewport creates the viewport object for a surface.
func (v *Viewporter) GetViewport(s *Surface) (*Viewport, error) {
	o := &Viewport{}
	v.NewChild(&o.Proxy, o)
	return o, v.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// Viewport is wp_viewport: it crops and scales a surface's buffer.
type Viewport struct{ Proxy }

// Dispatch decodes event op for the Viewport (Object).
func (*Viewport) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the viewport.
func (v *Viewport) Destroy() error { return v.destroy(0) }

// SetSource selects the part of the buffer to show, in buffer pixels
// divided by the buffer scale. All -1 unsets it.
func (v *Viewport) SetSource(x, y, w, h Fixed) error {
	return v.Send(1, func(e *Encoder) { e.Fixed(x); e.Fixed(y); e.Fixed(w); e.Fixed(h) })
}

// SetDestination sets the surface size in surface-local units. -1, -1
// unsets it.
func (v *Viewport) SetDestination(w, h int32) error {
	return v.Send(2, func(e *Encoder) { e.Int(w); e.Int(h) })
}

// Decoration modes.
const (
	DecorationClientSide = 1
	DecorationServerSide = 2
)

// DecorationManager is zxdg_decoration_manager_v1.
type DecorationManager struct{ Proxy }

// Dispatch decodes event op for the DecorationManager (Object).
func (*DecorationManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager.
func (d *DecorationManager) Destroy() error { return d.destroy(0) }

// GetToplevelDecoration creates the decoration object for a toplevel. It
// must be called before the toplevel's surface has a buffer attached.
func (d *DecorationManager) GetToplevelDecoration(t *Toplevel) (*ToplevelDecoration, error) {
	o := &ToplevelDecoration{}
	d.NewChild(&o.Proxy, o)
	return o, d.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(t.id) })
}

// ToplevelDecoration is zxdg_toplevel_decoration_v1.
type ToplevelDecoration struct {
	Proxy
	Mode uint32
	// OnConfigure reports the mode the compositor chose; it takes effect
	// with the next xdg_surface configure.
	OnConfigure func(mode uint32)
}

// Dispatch decodes event op for the ToplevelDecoration (Object).
func (d *ToplevelDecoration) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		d.Mode = m.Uint()
		if d.OnConfigure != nil {
			d.OnConfigure(d.Mode)
		}
	}
	return nil
}

// Destroy destroys the object.
func (d *ToplevelDecoration) Destroy() error { return d.destroy(0) }

// SetMode asks for a decoration mode.
func (d *ToplevelDecoration) SetMode(mode uint32) error {
	return d.Send(1, func(e *Encoder) { e.Uint(mode) })
}

// UnsetMode lets the compositor choose.
func (d *ToplevelDecoration) UnsetMode() error { return d.Send(2, nil) }

// Cursor shapes from cursor-shape-v1.
const (
	CursorDefault = 1 + iota
	CursorContextMenu
	CursorHelp
	CursorPointer
	CursorProgress
	CursorWait
	CursorCell
	CursorCrosshair
	CursorText
	CursorVerticalText
	CursorAlias
	CursorCopy
	CursorMove
	CursorNoDrop
	CursorNotAllowed
	CursorGrab
	CursorGrabbing
	CursorEResize
	CursorNResize
	CursorNEResize
	CursorNWResize
	CursorSResize
	CursorSEResize
	CursorSWResize
	CursorWResize
	CursorEWResize
	CursorNSResize
	CursorNESWResize
	CursorNWSEResize
	CursorColResize
	CursorRowResize
	CursorAllScroll
	CursorZoomIn
	CursorZoomOut
	CursorDndAsk    // v2
	CursorAllResize // v2
)

// CursorShapeManager is wp_cursor_shape_manager_v1.
type CursorShapeManager struct{ Proxy }

// Dispatch decodes event op for the CursorShapeManager (Object).
func (*CursorShapeManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager.
func (c *CursorShapeManager) Destroy() error { return c.destroy(0) }

// GetPointer creates a cursor shape device for a pointer.
func (c *CursorShapeManager) GetPointer(p *Pointer) (*CursorShapeDevice, error) {
	o := &CursorShapeDevice{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(p.id) })
}

// CursorShapeDevice is wp_cursor_shape_device_v1.
type CursorShapeDevice struct{ Proxy }

// Dispatch decodes event op for the CursorShapeDevice (Object).
func (*CursorShapeDevice) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the device.
func (c *CursorShapeDevice) Destroy() error { return c.destroy(0) }

// SetShape sets the cursor; serial is from the latest pointer enter.
func (c *CursorShapeDevice) SetShape(serial, shape uint32) error {
	return c.Send(1, func(e *Encoder) { e.Uint(serial); e.Uint(shape) })
}

// Exporter is zxdg_exporter_v2 (xdg-foreign-unstable-v2): it gives a
// toplevel a handle that another client, such as the desktop portal,
// can use to place a dialog over it.
type Exporter struct{ Proxy }

// Dispatch decodes event op for the Exporter (Object).
func (*Exporter) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the exporter.
func (x *Exporter) Destroy() error { return x.destroy(0) }

// ExportToplevel exports the toplevel whose surface is s; its handle
// arrives in Exported.OnHandle.
func (x *Exporter) ExportToplevel(s *Surface) (*Exported, error) {
	o := &Exported{}
	x.NewChild(&o.Proxy, o)
	return o, x.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(s.id) })
}

// Exported is zxdg_exported_v2, an exported toplevel.
type Exported struct {
	Proxy
	Handle   string
	OnHandle func(handle string)
}

// Dispatch decodes event op for the Exported (Object).
func (x *Exported) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		x.Handle = m.String()
		if x.OnHandle != nil {
			x.OnHandle(x.Handle)
		}
	}
	return nil
}

// Destroy revokes the export.
func (x *Exported) Destroy() error { return x.destroy(0) }
