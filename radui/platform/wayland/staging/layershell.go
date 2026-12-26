//go:build unix

package staging

import "git.radon.win/radon/radgo/radui/platform/wayland"

// Layers for LayerShell.GetLayerSurface and LayerSurface.SetLayer, from the
// lowest to the highest. Ordinary windows are between LayerBottom and
// LayerTop.
const (
	LayerBackground = 0
	LayerBottom     = 1
	LayerTop        = 2
	LayerOverlay    = 3
)

// Bits for LayerSurface.SetAnchor.
const (
	LayerAnchorTop    = 1
	LayerAnchorBottom = 2
	LayerAnchorLeft   = 4
	LayerAnchorRight  = 8
)

// Values for LayerSurface.SetKeyboardInteractivity.
const (
	LayerKeyboardNone      = 0 // never the focus
	LayerKeyboardExclusive = 1 // the focus while the surface is shown, on the top and overlay layers
	LayerKeyboardOnDemand  = 2 // the focus as an ordinary window gets it; version 4 and later
)

// LayerShell is zwlr_layer_shell_v1: surfaces that belong to the desktop
// rather than among the windows, such as panels, launchers, lock-like
// overlays and wallpapers.
type LayerShell struct{ wayland.Proxy }

// Dispatch decodes event op for the LayerShell (Object).
func (*LayerShell) Dispatch(uint16, *wayland.Decoder) error { return nil }

// GetLayerSurface gives s the layer role on output o; with a nil o the
// compositor picks the output, usually the one in use. s must have no
// other role and no buffer. namespace says what the surface is for and
// can't be changed later. Set the size and anchors, commit s without a
// buffer, and wait for LayerSurface.OnConfigure before attaching one. A
// namespace too long for one request gives an error and a nil
// LayerSurface, and uses up no object id.
func (l *LayerShell) GetLayerSurface(s *wayland.Surface, o *wayland.Output, layer uint32, namespace string) (*LayerSurface, error) {
	// Two words more than the requests checkNewString is made for.
	if err := checkNewString(namespace + "12345678"); err != nil {
		return nil, err
	}
	ls := &LayerSurface{}
	l.NewChild(&ls.Proxy, ls)
	return ls, l.Send(0, func(e *wayland.Encoder) {
		e.Uint(ls.ID())
		e.Uint(s.ID())
		if o == nil {
			e.Uint(0)
		} else {
			e.Uint(o.ID())
		}
		e.Uint(layer)
		e.String(namespace)
	})
}

// Destroy destroys the LayerShell; its surfaces stay. Before version 3
// there is no request for it, and Destroy does nothing.
func (l *LayerShell) Destroy() error {
	if l.Version() < 3 {
		return nil
	}
	return l.SendDestructor(1, nil)
}

// LayerSurface is zwlr_layer_surface_v1. What the Set methods set is applied
// with the surface's next commit.
type LayerSurface struct {
	wayland.Proxy
	// OnConfigure gives the size the surface should have, in surface-local
	// units; 0 leaves that side to the client. Answer it with AckConfigure
	// before the next commit.
	OnConfigure func(serial, width, height uint32)
	// OnClosed says that the surface is no longer shown, as when its output
	// is gone. It should be destroyed.
	OnClosed func()
}

// Dispatch decodes event op for the LayerSurface (Object).
func (l *LayerSurface) Dispatch(op uint16, d *wayland.Decoder) error {
	switch op {
	case 0: // configure
		serial, w, h := d.Uint(), d.Uint(), d.Uint()
		if d.Err == nil && l.OnConfigure != nil {
			l.OnConfigure(serial, w, h)
		}
	case 1: // closed
		if l.OnClosed != nil {
			l.OnClosed()
		}
	}
	return nil
}

// SetSize asks for a size in surface-local units. 0 leaves a side to the
// compositor, and needs the surface anchored to both edges of that side.
func (l *LayerSurface) SetSize(width, height uint32) error {
	return l.Send(0, func(e *wayland.Encoder) { e.Uint(width); e.Uint(height) })
}

// SetAnchor anchors the surface to the edges in the LayerAnchor bits. It is
// centered along a side with neither or both of its edges.
func (l *LayerSurface) SetAnchor(edges uint32) error {
	return l.Send(1, func(e *wayland.Encoder) { e.Uint(edges) })
}

// SetExclusiveZone reserves zone units from the anchored edge, which windows
// and other surfaces then keep clear. With 0 the surface itself keeps clear
// of what others have reserved, and with -1 it goes over it.
func (l *LayerSurface) SetExclusiveZone(zone int32) error {
	return l.Send(2, func(e *wayland.Encoder) { e.Int(zone) })
}

// SetMargin sets the distances from the anchored edges.
func (l *LayerSurface) SetMargin(top, right, bottom, left int32) error {
	return l.Send(3, func(e *wayland.Encoder) { e.Int(top); e.Int(right); e.Int(bottom); e.Int(left) })
}

// SetKeyboardInteractivity says how the surface gets the keyboard focus
// (LayerKeyboardNone and the others).
func (l *LayerSurface) SetKeyboardInteractivity(mode uint32) error {
	return l.Send(4, func(e *wayland.Encoder) { e.Uint(mode) })
}

// GetPopup makes the surface the parent of p, which was made with a nil
// parent (wayland.XdgSurface.GetPopup) and has not been committed.
func (l *LayerSurface) GetPopup(p *wayland.Popup) error {
	return l.Send(5, func(e *wayland.Encoder) { e.Uint(p.ID()) })
}

// AckConfigure answers OnConfigure.
func (l *LayerSurface) AckConfigure(serial uint32) error {
	return l.Send(6, func(e *wayland.Encoder) { e.Uint(serial) })
}

// Destroy takes the surface off the screen.
func (l *LayerSurface) Destroy() error { return l.SendDestructor(7, nil) }

// SetLayer moves the surface to another layer. It needs version 2.
func (l *LayerSurface) SetLayer(layer uint32) error {
	return l.Send(8, func(e *wayland.Encoder) { e.Uint(layer) })
}
