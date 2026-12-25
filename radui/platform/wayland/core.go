//go:build unix

package wayland

import "slices"

// Typed bindings for the core protocol objects. These are
// written by hand for now; a generator over the protocol XML replaces them
// once more interfaces are needed.

// Display is wl_display, the singleton with id 1.
type Display struct {
	Proxy
}

// Sync asks the server to emit done on the returned callback once all
// earlier requests are processed.
func (d *Display) Sync() (*Callback, error) {
	cb := &Callback{}
	d.NewChild(&cb.Proxy, cb)
	return cb, d.Send(0, func(e *Encoder) { e.Uint(cb.id) })
}

// GetRegistry creates the global registry object.
func (d *Display) GetRegistry() (*Registry, error) {
	r := &Registry{}
	d.NewChild(&r.Proxy, r)
	return r, d.Send(1, func(e *Encoder) { e.Uint(r.id) })
}

// Dispatch decodes event op for the Display (Object).
func (d *Display) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0: // error
		obj, code, msg := m.Uint(), m.Uint(), m.String()
		return &ProtocolError{ObjectID: obj, Code: code, Message: msg}
	case 1: // delete_id
		d.conn.forget(m.Uint())
	}
	return nil
}

// Callback is wl_callback.
type Callback struct {
	Proxy
	OnDone func(data uint32)

	surface *Surface // whose frame it is for, or nil
}

// Dispatch decodes event op for the Callback (Object). done is a
// destructor event: the callback is destroyed once it arrives.
func (c *Callback) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		data := m.Uint()
		c.conn.destroyed(c.id)
		if s := c.surface; s != nil {
			s.frames = slices.DeleteFunc(s.frames, func(f *Callback) bool { return f == c })
		}
		if c.OnDone != nil {
			c.OnDone(data)
		}
	}
	return nil
}

// Global describes one entry announced by wl_registry.
type Global struct {
	Name      uint32
	Interface string
	Version   uint32
}

// Registry is wl_registry.
type Registry struct {
	Proxy
	Globals        map[uint32]Global
	OnGlobal       func(Global)
	OnGlobalRemove func(name uint32)
}

// Find returns the first global with the given interface name.
func (r *Registry) Find(iface string) (Global, bool) {
	for _, g := range r.Globals {
		if g.Interface == iface {
			return g, true
		}
	}
	return Global{}, false
}

// Bind binds global g at version v to obj, which must embed p.
func (r *Registry) Bind(g Global, v uint32, p *Proxy, obj Object) error {
	if v > g.Version {
		v = g.Version
	}
	r.conn.Register(p, obj)
	p.ver = v
	return r.Send(0, func(e *Encoder) {
		e.Uint(g.Name)
		e.String(g.Interface)
		e.Uint(v)
		e.Uint(p.id)
	})
}

// Dispatch decodes event op for the Registry (Object).
func (r *Registry) Dispatch(op uint16, m *Decoder) error {
	if r.Globals == nil {
		r.Globals = make(map[uint32]Global)
	}
	switch op {
	case 0:
		g := Global{Name: m.Uint(), Interface: m.String(), Version: m.Uint()}
		r.Globals[g.Name] = g
		if r.OnGlobal != nil {
			r.OnGlobal(g)
		}
	case 1:
		name := m.Uint()
		delete(r.Globals, name)
		if r.OnGlobalRemove != nil {
			r.OnGlobalRemove(name)
		}
	}
	return nil
}

// Compositor is wl_compositor.
type Compositor struct{ Proxy }

// Dispatch decodes event op for the Compositor (Object).
func (c *Compositor) Dispatch(uint16, *Decoder) error { return nil }

// CreateSurface creates a new wl_surface.
func (c *Compositor) CreateSurface() (*Surface, error) {
	s := &Surface{}
	c.NewChild(&s.Proxy, s)
	return s, c.Send(0, func(e *Encoder) { e.Uint(s.id) })
}

// Surface is wl_surface.
type Surface struct {
	Proxy
	OnEnter, OnLeave       func(output uint32)
	OnPreferredBufferScale func(scale int32)

	frames []*Callback // of Frame, not done yet
}

// Dispatch decodes event op for the Surface (Object).
func (s *Surface) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		if id := m.Uint(); s.OnEnter != nil {
			s.OnEnter(id)
		}
	case 1:
		if id := m.Uint(); s.OnLeave != nil {
			s.OnLeave(id)
		}
	case 2:
		if v := m.Int(); s.OnPreferredBufferScale != nil {
			s.OnPreferredBufferScale(v)
		}
	}
	return nil
}

// Destroy deletes the surface. Callbacks of Frame that are not done yet
// go with it: OnDone is not called any more.
func (s *Surface) Destroy() error {
	err := s.destroy(0)
	// The compositor drops them without a done event, and only that
	// event makes the client forget a callback: every surface closed
	// before its last frame was shown, as menus and tooltips are, would
	// stay in memory with all that OnDone holds.
	for _, cb := range s.frames {
		cb.conn.destroyed(cb.id)
	}
	s.frames = nil
	return err
}

// Attach sets the pending buffer. A nil buffer unmaps the surface.
func (s *Surface) Attach(b *Buffer, x, y int32) error {
	return s.Send(1, func(e *Encoder) {
		if b == nil {
			e.Uint(0)
		} else {
			e.Uint(b.id)
		}
		e.Int(x)
		e.Int(y)
	})
}

// Frame requests a callback when it is a good time to draw the next frame.
// It is not called once the surface is destroyed.
func (s *Surface) Frame() (*Callback, error) {
	cb := &Callback{surface: s}
	s.NewChild(&cb.Proxy, cb)
	s.frames = append(s.frames, cb)
	return cb, s.Send(3, func(e *Encoder) { e.Uint(cb.id) })
}

// Damage marks a region, in surface coordinates, as changed.
func (s *Surface) Damage(x, y, w, h int32) error {
	return s.Send(2, func(e *Encoder) { e.Int(x); e.Int(y); e.Int(w); e.Int(h) })
}

// Commit applies pending state.
func (s *Surface) Commit() error { return s.Send(6, nil) }

// SetBufferScale sets the buffer scale (wl_surface v3+).
func (s *Surface) SetBufferScale(scale int32) error {
	return s.Send(8, func(e *Encoder) { e.Int(scale) })
}

// DamageBuffer marks a region, in buffer coordinates, as changed
// (wl_surface v4+).
func (s *Surface) DamageBuffer(x, y, w, h int32) error {
	return s.Send(9, func(e *Encoder) { e.Int(x); e.Int(y); e.Int(w); e.Int(h) })
}

// Shm formats.
const (
	FormatARGB8888 = 0
	FormatXRGB8888 = 1
)

// Shm is wl_shm.
type Shm struct {
	Proxy
	Formats []uint32
}

// Dispatch decodes event op for the Shm (Object).
func (s *Shm) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		s.Formats = append(s.Formats, m.Uint())
	}
	return nil
}

// CreatePool creates a wl_shm_pool backed by fd, which the caller still owns.
func (s *Shm) CreatePool(fd int, size int32) (*ShmPool, error) {
	p := &ShmPool{}
	s.NewChild(&p.Proxy, p)
	return p, s.Send(0, func(e *Encoder) { e.Uint(p.id); e.FD(fd); e.Int(size) })
}

// ShmPool is wl_shm_pool.
type ShmPool struct{ Proxy }

// Dispatch decodes event op for the ShmPool (Object).
func (p *ShmPool) Dispatch(uint16, *Decoder) error { return nil }

// CreateBuffer creates a buffer from part of the pool.
func (p *ShmPool) CreateBuffer(offset, width, height, stride int32, format uint32) (*Buffer, error) {
	b := &Buffer{}
	p.NewChild(&b.Proxy, b)
	return b, p.Send(0, func(e *Encoder) {
		e.Uint(b.id)
		e.Int(offset)
		e.Int(width)
		e.Int(height)
		e.Int(stride)
		e.Uint(format)
	})
}

// Destroy destroys the pool. Buffers created from it stay valid.
func (p *ShmPool) Destroy() error { return p.destroy(1) }

// Resize grows the pool.
func (p *ShmPool) Resize(size int32) error { return p.Send(2, func(e *Encoder) { e.Int(size) }) }

// Buffer is wl_buffer.
type Buffer struct {
	Proxy
	OnRelease func()
}

// Dispatch decodes event op for the Buffer (Object).
func (b *Buffer) Dispatch(op uint16, m *Decoder) error {
	if op == 0 && b.OnRelease != nil {
		b.OnRelease()
	}
	return nil
}

// Destroy destroys the buffer.
func (b *Buffer) Destroy() error { return b.destroy(0) }

// CreateRegion creates a new wl_region, empty until rectangles are added.
func (c *Compositor) CreateRegion() (*Region, error) {
	r := &Region{}
	c.NewChild(&r.Proxy, r)
	return r, c.Send(1, func(e *Encoder) { e.Uint(r.id) })
}

// Region is wl_region, a set of rectangles in surface coordinates.
type Region struct{ Proxy }

// Dispatch decodes event op for the Region (Object).
func (r *Region) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the region.
func (r *Region) Destroy() error { return r.destroy(0) }

// Add adds a rectangle.
func (r *Region) Add(x, y, w, h int32) error {
	return r.Send(1, func(e *Encoder) { e.Int(x); e.Int(y); e.Int(w); e.Int(h) })
}

// Subtract removes a rectangle.
func (r *Region) Subtract(x, y, w, h int32) error {
	return r.Send(2, func(e *Encoder) { e.Int(x); e.Int(y); e.Int(w); e.Int(h) })
}

// SetOpaqueRegion says which part of the surface is opaque, so that the
// compositor needn't draw what is behind it; what is transparent there all
// the same comes out wrong. nil means nothing (the default). It takes effect
// with the next Commit. The region is copied, so it may be destroyed right
// away.
//
// Experimental: new in 0.6.
func (s *Surface) SetOpaqueRegion(r *Region) error {
	return s.Send(4, func(e *Encoder) {
		if r == nil {
			e.Uint(0)
		} else {
			e.Uint(r.id)
		}
	})
}

// SetInputRegion sets where the surface takes pointer and touch input.
// nil means everywhere (the default); an empty region means nowhere.
// The region is copied, so it may be destroyed right away.
func (s *Surface) SetInputRegion(r *Region) error {
	return s.Send(5, func(e *Encoder) {
		if r == nil {
			e.Uint(0)
		} else {
			e.Uint(r.id)
		}
	})
}
