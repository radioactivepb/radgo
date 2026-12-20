//go:build unix

package wayland

// Bindings for xdg_positioner and xdg_popup, from the stable xdg-shell
// protocol.

// CreatePositioner creates a positioner for placing popups.
func (w *WmBase) CreatePositioner() (*Positioner, error) {
	p := &Positioner{}
	w.NewChild(&p.Proxy, p)
	return p, w.Send(1, func(e *Encoder) { e.Uint(p.id) })
}

// Anchor edges and gravities, from xdg_positioner.anchor and
// xdg_positioner.gravity, which share their values.
const (
	AnchorNone        = 0
	AnchorTop         = 1
	AnchorBottom      = 2
	AnchorLeft        = 3
	AnchorRight       = 4
	AnchorTopLeft     = 5
	AnchorBottomLeft  = 6
	AnchorTopRight    = 7
	AnchorBottomRight = 8
)

// Constraint adjustments, from xdg_positioner.constraint_adjustment: what
// the compositor may do when the popup would leave the screen.
const (
	AdjustSlideX  = 1
	AdjustSlideY  = 2
	AdjustFlipX   = 4
	AdjustFlipY   = 8
	AdjustResizeX = 16
	AdjustResizeY = 32
)

// Positioner is xdg_positioner: the rules for placing a popup next to a
// rectangle of its parent. The rules are copied when a popup is created
// or repositioned, so the positioner may be destroyed right after.
type Positioner struct{ Proxy }

// Dispatch decodes event op for the Positioner (Object).
func (p *Positioner) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the positioner.
func (p *Positioner) Destroy() error { return p.destroy(0) }

// SetSize sets the popup's window geometry size; both must be positive.
func (p *Positioner) SetSize(w, h int32) error {
	return p.Send(1, func(e *Encoder) { e.Int(w); e.Int(h) })
}

// SetAnchorRect sets the rectangle, relative to the parent's window
// geometry and inside it, that the popup is placed against.
func (p *Positioner) SetAnchorRect(x, y, w, h int32) error {
	return p.Send(2, func(e *Encoder) { e.Int(x); e.Int(y); e.Int(w); e.Int(h) })
}

// SetAnchor sets the point of the anchor rectangle the popup attaches to.
func (p *Positioner) SetAnchor(a uint32) error {
	return p.Send(3, func(e *Encoder) { e.Uint(a) })
}

// SetGravity sets the direction the popup extends from the anchor point.
func (p *Positioner) SetGravity(g uint32) error {
	return p.Send(4, func(e *Encoder) { e.Uint(g) })
}

// SetConstraintAdjustment sets the Adjust* flags.
func (p *Positioner) SetConstraintAdjustment(flags uint32) error {
	return p.Send(5, func(e *Encoder) { e.Uint(flags) })
}

// SetOffset moves the popup from the position the rules give.
func (p *Positioner) SetOffset(x, y int32) error {
	return p.Send(6, func(e *Encoder) { e.Int(x); e.Int(y) })
}

// SetReactive asks the compositor to place the popup again when the
// parent moves or resizes (v3+).
func (p *Positioner) SetReactive() error { return p.Send(7, nil) }

// GetPopup gives the surface the popup role. parent may be nil when
// another protocol (layer-shell) provides it.
func (x *XdgSurface) GetPopup(parent *XdgSurface, pos *Positioner) (*Popup, error) {
	p := &Popup{}
	x.NewChild(&p.Proxy, p)
	return p, x.Send(2, func(e *Encoder) {
		e.Uint(p.id)
		if parent == nil {
			e.Uint(0)
		} else {
			e.Uint(parent.id)
		}
		e.Uint(pos.id)
	})
}

// Popup is xdg_popup. Popups must be destroyed topmost first.
type Popup struct {
	Proxy
	// OnConfigure gives the popup's window geometry relative to the
	// parent's. The xdg_surface configure that follows applies it.
	OnConfigure func(x, y, w, h int32)
	// OnDone means the compositor dismissed the popup, as for a click
	// outside the client's surfaces. It stays mapped until destroyed.
	OnDone func()
	// OnRepositioned confirms a Reposition by its token (v3+).
	OnRepositioned func(token uint32)
}

// Dispatch decodes event op for the Popup (Object).
func (p *Popup) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		x, y, w, h := m.Int(), m.Int(), m.Int(), m.Int()
		if p.OnConfigure != nil {
			p.OnConfigure(x, y, w, h)
		}
	case 1:
		if p.OnDone != nil {
			p.OnDone()
		}
	case 2:
		if t := m.Uint(); p.OnRepositioned != nil {
			p.OnRepositioned(t)
		}
	}
	return nil
}

// Destroy destroys the popup; it must be the topmost one.
func (p *Popup) Destroy() error { return p.destroy(0) }

// Grab makes the popup take pointer and keyboard input until it is
// dismissed. serial must come from a recent button press or key event,
// and the call must come before the popup's first commit.
func (p *Popup) Grab(seat *Seat, serial uint32) error {
	return p.Send(1, func(e *Encoder) { e.Uint(seat.id); e.Uint(serial) })
}

// Reposition places the popup again with new rules (v3+). A configure
// follows, after OnRepositioned with the same token.
func (p *Popup) Reposition(pos *Positioner, token uint32) error {
	return p.Send(2, func(e *Encoder) { e.Uint(pos.id); e.Uint(token) })
}
