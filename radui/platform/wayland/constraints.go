//go:build unix

package wayland

// Bindings for relative-pointer-unstable-v1 and
// pointer-constraints-unstable-v1 (the locked pointer only), for
// pointer lock.

// RelativePointerManager is zwp_relative_pointer_manager_v1.
type RelativePointerManager struct{ Proxy }

// Dispatch decodes event op for the RelativePointerManager (Object); it
// has no events.
func (*RelativePointerManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager.
func (m *RelativePointerManager) Destroy() error { return m.destroy(0) }

// GetRelativePointer creates the relative pointer object for a pointer.
func (m *RelativePointerManager) GetRelativePointer(p *Pointer) (*RelativePointer, error) {
	o := &RelativePointer{}
	m.NewChild(&o.Proxy, o)
	return o, m.Send(1, func(e *Encoder) { e.Uint(o.id); e.Uint(p.id) })
}

// RelativePointer is zwp_relative_pointer_v1: pointer motion as deltas,
// which keep coming when the pointer is locked or at a screen edge.
type RelativePointer struct {
	Proxy
	// OnRelativeMotion gives the motion in surface-local units: dx and
	// dy as the cursor would move (accelerated), and dxUnaccel and
	// dyUnaccel without acceleration. usec is a time stamp in
	// microseconds with an undefined base.
	OnRelativeMotion func(usec uint64, dx, dy, dxUnaccel, dyUnaccel Fixed)
}

// Dispatch decodes event op for the RelativePointer (Object). A short
// event calls no handler; Conn reports the decoding error.
func (r *RelativePointer) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		hi, lo := m.Uint(), m.Uint()
		dx, dy, ux, uy := m.Fixed(), m.Fixed(), m.Fixed(), m.Fixed()
		if m.Err == nil && r.OnRelativeMotion != nil {
			r.OnRelativeMotion(uint64(hi)<<32|uint64(lo), dx, dy, ux, uy)
		}
	}
	return nil
}

// Destroy destroys the relative pointer.
func (r *RelativePointer) Destroy() error { return r.destroy(0) }

// Constraint lifetimes for PointerConstraints.LockPointer.
const (
	// LifetimeOneshot: once the constraint has been deactivated it is
	// dead, and the object should be destroyed.
	LifetimeOneshot = 1
	// LifetimePersistent: the compositor may activate the constraint
	// again, as when the surface regains focus.
	LifetimePersistent = 2
)

// PointerConstraints is zwp_pointer_constraints_v1.
type PointerConstraints struct{ Proxy }

// Dispatch decodes event op for the PointerConstraints (Object); it has
// no events.
func (*PointerConstraints) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the global.
func (c *PointerConstraints) Destroy() error { return c.destroy(0) }

// LockPointer asks to lock p in place over surface s, with no region
// (the whole surface) and lifetime LifetimeOneshot or
// LifetimePersistent. The compositor activates the lock when it sees
// fit, usually while the pointer is over s and s has the keyboard
// focus; LockedPointer.OnLocked says when. A surface may have only one
// constraint at a time: destroy the old one first.
func (c *PointerConstraints) LockPointer(s *Surface, p *Pointer, lifetime uint32) (*LockedPointer, error) {
	o := &LockedPointer{}
	c.NewChild(&o.Proxy, o)
	return o, c.Send(1, func(e *Encoder) {
		e.Uint(o.id)
		e.Uint(s.id)
		e.Uint(p.id)
		e.Uint(0) // no region
		e.Uint(lifetime)
	})
}

// LockedPointer is zwp_locked_pointer_v1, a pointer lock.
type LockedPointer struct {
	Proxy
	// OnLocked says the lock is active: the pointer does not move and
	// wl_pointer sends no motion. OnUnlocked says it is no longer;
	// with LifetimeOneshot the object is then dead.
	OnLocked, OnUnlocked func()
}

// Dispatch decodes event op for the LockedPointer (Object).
func (l *LockedPointer) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		if l.OnLocked != nil {
			l.OnLocked()
		}
	case 1:
		if l.OnUnlocked != nil {
			l.OnUnlocked()
		}
	}
	return nil
}

// Destroy destroys the lock, ending it if it is active.
func (l *LockedPointer) Destroy() error { return l.destroy(0) }

// SetCursorPositionHint says where the cursor should appear when the lock
// ends, in surface-local coordinates. It takes effect with the surface's
// next commit.
func (l *LockedPointer) SetCursorPositionHint(x, y Fixed) error {
	return l.Send(1, func(e *Encoder) { e.Uint(uint32(x)); e.Uint(uint32(y)) })
}
