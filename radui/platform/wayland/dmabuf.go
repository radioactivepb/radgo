//go:build unix

package wayland

// Bindings for linux-dmabuf-v1 at version 4: buffers in a graphics card's
// memory.

// DmabufManager is zwp_linux_dmabuf_v1. Bind it at version 4: before that
// it has no feedback, and version 6 says some of it in another way.
//
// Experimental: made for package gfx/gpu, and may change with it.
type DmabufManager struct{ Proxy }

// Dispatch decodes event op for the DmabufManager (Object). It ignores the
// formats of versions before 4.
func (*DmabufManager) Dispatch(uint16, *Decoder) error { return nil }

// Destroy destroys the manager. What was made from it stays valid.
func (d *DmabufManager) Destroy() error { return d.destroy(0) }

// CreateParams starts a buffer.
func (d *DmabufManager) CreateParams() (*DmabufParams, error) {
	p := &DmabufParams{}
	d.NewChild(&p.Proxy, p)
	return p, d.Send(1, func(e *Encoder) { e.Uint(p.id) })
}

// GetDefaultFeedback asks which cards and formats the compositor takes.
func (d *DmabufManager) GetDefaultFeedback() (*DmabufFeedback, error) {
	f := &DmabufFeedback{}
	d.NewChild(&f.Proxy, f)
	return f, d.Send(2, func(e *Encoder) { e.Uint(f.id) })
}

// GetSurfaceFeedback asks the same for one surface. The answer changes
// when the surface could be shown in a better way, such as on the screen
// directly.
func (d *DmabufManager) GetSurfaceFeedback(s *Surface) (*DmabufFeedback, error) {
	f := &DmabufFeedback{}
	d.NewChild(&f.Proxy, f)
	return f, d.Send(3, func(e *Encoder) { e.Uint(f.id); e.Uint(s.id) })
}

// DmabufFeedback is zwp_linux_dmabuf_feedback_v1. The compositor sends a
// table of formats, the main device and then the tranches, best first: the
// device, flags and formats of each, and OnTrancheDone. OnDone ends the
// list. The whole of it can come again.
//
// Experimental: made for package gfx/gpu, and may change with it.
type DmabufFeedback struct {
	Proxy
	OnDone func()
	// OnFormatTable gives a file to map privately, size bytes long. An
	// entry has 16 bytes: the format (4), nothing (4) and the modifier
	// (8). The descriptor is the callback's to close.
	OnFormatTable func(fd int, size uint32)
	// OnMainDevice and OnTrancheTargetDevice give a dev_t, in the byte
	// order of the machine.
	OnMainDevice          func(dev []byte)
	OnTrancheDone         func()
	OnTrancheTargetDevice func(dev []byte)
	// OnTrancheFormats gives indices into the table, 16 bits each.
	OnTrancheFormats func(indices []byte)
	// OnTrancheFlags: 1 means that the buffers may go to the screen
	// directly.
	OnTrancheFlags func(flags uint32)
}

// Dispatch decodes event op for the DmabufFeedback (Object).
func (f *DmabufFeedback) Dispatch(op uint16, m *Decoder) error {
	call := func(h func()) {
		if h != nil {
			h()
		}
	}
	bytes := func(h func([]byte)) {
		if b := m.Array(); h != nil {
			h(b)
		}
	}
	switch op {
	case 0:
		call(f.OnDone)
	case 1:
		fd, size := m.FD(), m.Uint()
		if m.Err != nil || f.OnFormatTable == nil {
			closeFD(fd)
			return nil
		}
		f.OnFormatTable(fd, size)
	case 2:
		bytes(f.OnMainDevice)
	case 3:
		call(f.OnTrancheDone)
	case 4:
		bytes(f.OnTrancheTargetDevice)
	case 5:
		bytes(f.OnTrancheFormats)
	case 6:
		if v := m.Uint(); f.OnTrancheFlags != nil {
			f.OnTrancheFlags(v)
		}
	}
	return nil
}

// eventFDs counts the descriptors of event op (fdEventer).
func (*DmabufFeedback) eventFDs(op uint16) int {
	if op == 1 {
		return 1
	}
	return 0
}

// Destroy destroys the object.
func (f *DmabufFeedback) Destroy() error { return f.destroy(0) }

// DmabufParams is zwp_linux_buffer_params_v1: a buffer in the making. It
// makes one buffer; destroy it after that.
//
// Experimental: made for package gfx/gpu, and may change with it.
type DmabufParams struct {
	Proxy
	OnCreated func(b *Buffer)
	OnFailed  func()
}

// Dispatch decodes event op for the DmabufParams (Object).
func (p *DmabufParams) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		b := &Buffer{}
		if err := p.conn.registerServer(m.Uint(), &b.Proxy, b); err != nil {
			return err
		}
		if p.OnCreated == nil {
			return b.Destroy()
		}
		p.OnCreated(b)
	case 1:
		if p.OnFailed != nil {
			p.OnFailed()
		}
	}
	return nil
}

// Destroy destroys the object. A buffer made from it stays valid.
func (p *DmabufParams) Destroy() error { return p.destroy(0) }

// Add adds a plane. The compositor gets a copy of fd.
func (p *DmabufParams) Add(fd int, plane, offset, stride uint32, modifier uint64) error {
	return p.Send(1, func(e *Encoder) {
		e.FD(fd)
		e.Uint(plane)
		e.Uint(offset)
		e.Uint(stride)
		e.Uint(uint32(modifier >> 32))
		e.Uint(uint32(modifier))
	})
}

// CreateImmed makes the buffer without an answer, for parameters that the
// compositor is sure to take: it may end the connection otherwise.
func (p *DmabufParams) CreateImmed(w, h int32, format uint32) (*Buffer, error) {
	b := &Buffer{}
	p.NewChild(&b.Proxy, b)
	return b, p.Send(3, func(e *Encoder) { e.Uint(b.id); e.Int(w); e.Int(h); e.Uint(format); e.Uint(0) })
}

// Create asks for the buffer. format is a DRM format code. OnCreated or
// OnFailed answers.
func (p *DmabufParams) Create(w, h int32, format uint32) error {
	return p.Send(2, func(e *Encoder) { e.Int(w); e.Int(h); e.Uint(format); e.Uint(0) })
}
