//go:build unix

package wayland

import "syscall"

func closeFD(fd int) { syscall.Close(fd) }

// id returns the object id of a possibly nil proxy owner, 0 for nil.
func id[T any, P interface {
	*T
	ID() uint32
}](p P) uint32 {
	if p == nil {
		return 0
	}
	return p.ID()
}

// Bindings for wl_data_device_manager (clipboard and drag and drop) and
// zwp_primary_selection_device_manager_v1 (the middle-click selection).

// Drag-and-drop actions.
const (
	DndNone = 0
	DndCopy = 1
	DndMove = 2
	DndAsk  = 4
)

// DataDeviceManager is wl_data_device_manager.
type DataDeviceManager struct{ Proxy }

// Dispatch decodes event op for the DataDeviceManager (Object).
func (*DataDeviceManager) Dispatch(uint16, *Decoder) error { return nil }

// CreateDataSource creates a source the client offers data from.
func (m *DataDeviceManager) CreateDataSource() (*DataSource, error) {
	s := &DataSource{}
	m.NewChild(&s.Proxy, s)
	return s, m.Send(0, func(e *Encoder) { e.Uint(s.id) })
}

// GetDataDevice creates the data device of a seat.
func (m *DataDeviceManager) GetDataDevice(seat *Seat) (*DataDevice, error) {
	d := &DataDevice{}
	m.NewChild(&d.Proxy, d)
	return d, m.Send(1, func(e *Encoder) { e.Uint(d.id); e.Uint(seat.id) })
}

// DataSource is wl_data_source: data this client offers.
type DataSource struct {
	Proxy
	// OnSend asks for the data in mime type to be written to fd, which
	// the handler must close.
	OnSend      func(mime string, fd int)
	OnCancelled func()
	OnTarget    func(mime string) // DnD: the target accepts mime ("" none)
	OnDropped   func()            // DnD: the user dropped
	OnFinished  func()            // DnD: the target finished
	OnAction    func(action uint32)
}

// Dispatch decodes event op for the DataSource (Object).
func (s *DataSource) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		if mime := m.String(); s.OnTarget != nil {
			s.OnTarget(mime)
		}
	case 1:
		mime := m.String()
		fd := m.FD()
		if m.Err != nil {
			return nil
		}
		if s.OnSend != nil {
			s.OnSend(mime, fd)
		} else {
			closeFD(fd)
		}
	case 2:
		if s.OnCancelled != nil {
			s.OnCancelled()
		}
	case 3:
		if s.OnDropped != nil {
			s.OnDropped()
		}
	case 4:
		if s.OnFinished != nil {
			s.OnFinished()
		}
	case 5:
		if a := m.Uint(); s.OnAction != nil {
			s.OnAction(a)
		}
	}
	return nil
}

// eventFDs: send (1) carries an fd.
func (*DataSource) eventFDs(op uint16) int {
	if op == 1 {
		return 1
	}
	return 0
}

// Offer adds a mime type the source can provide. A mime type over 4083
// bytes does not fit in a request; it is refused with an error.
func (s *DataSource) Offer(mime string) error {
	return s.Send(0, func(e *Encoder) { e.String(mime) })
}

// Destroy destroys the source.
func (s *DataSource) Destroy() error { return s.destroy(1) }

// SetActions sets the DnD actions the source supports (v3).
func (s *DataSource) SetActions(actions uint32) error {
	if s.ver < 3 {
		return nil
	}
	return s.Send(2, func(e *Encoder) { e.Uint(actions) })
}

// DataDevice is wl_data_device: a seat's clipboard and DnD endpoint.
type DataDevice struct {
	Proxy
	// OnDataOffer introduces a new offer before it is used by Enter or
	// Selection; its mime types arrive on the offer right after.
	OnDataOffer func(o *DataOffer)
	// OnEnter: a drag entered a surface at (x, y) carrying o (may be nil).
	OnEnter  func(serial, surface uint32, x, y Fixed, o *DataOffer)
	OnLeave  func()
	OnMotion func(time uint32, x, y Fixed)
	OnDrop   func()
	// OnSelection gives the new clipboard offer, or nil when empty.
	OnSelection func(o *DataOffer)
}

// Dispatch decodes event op for the DataDevice (Object).
func (d *DataDevice) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		o := &DataOffer{}
		o.ver = d.ver
		id := m.Uint()
		if m.Err != nil {
			return nil // Conn reports the short event
		}
		if err := d.conn.registerServer(id, &o.Proxy, o); err != nil {
			return err
		}
		if d.OnDataOffer != nil {
			d.OnDataOffer(o)
		}
	case 1:
		serial, surf, x, y := m.Uint(), m.Uint(), m.Fixed(), m.Fixed()
		o, _ := d.conn.Lookup(m.Uint()).(*DataOffer)
		if d.OnEnter != nil {
			d.OnEnter(serial, surf, x, y, o)
		}
	case 2:
		if d.OnLeave != nil {
			d.OnLeave()
		}
	case 3:
		t, x, y := m.Uint(), m.Fixed(), m.Fixed()
		if d.OnMotion != nil {
			d.OnMotion(t, x, y)
		}
	case 4:
		if d.OnDrop != nil {
			d.OnDrop()
		}
	case 5:
		o, _ := d.conn.Lookup(m.Uint()).(*DataOffer)
		if d.OnSelection != nil {
			d.OnSelection(o)
		}
	}
	return nil
}

// StartDrag starts a drag of source from surface origin, with an optional
// icon surface, for the button press with the given serial.
func (d *DataDevice) StartDrag(source *DataSource, origin, icon *Surface, serial uint32) error {
	return d.Send(0, func(e *Encoder) {
		e.Uint(id(source))
		e.Uint(id(origin))
		e.Uint(id(icon))
		e.Uint(serial)
	})
}

// SetSelection makes source the clipboard (nil clears it). serial is
// that of the input event that caused it.
func (d *DataDevice) SetSelection(source *DataSource, serial uint32) error {
	return d.Send(1, func(e *Encoder) { e.Uint(id(source)); e.Uint(serial) })
}

// Release destroys the device (v2+); events still on their way are
// dropped.
func (d *DataDevice) Release() error {
	if d.ver < 2 {
		return nil
	}
	return d.destroy(2)
}

// DataOffer is wl_data_offer: data another client (or this one) offers.
//
// Its events update the fields and then call the matching handler, if
// set. The first mime types arrive right after DataDevice.OnDataOffer, so
// set OnOffer there to see every one; during a drag more types, and
// action changes, may follow at any time. Handlers run on the goroutine
// that dispatches.
type DataOffer struct {
	Proxy
	Mimes         []string // mime types offered so far, in order
	SourceActions uint32   // DnD actions the source supports (Dnd*), v3
	Action        uint32   // DnD action the compositor chose (Dnd*), v3
	// OnOffer is called for each mime type announced, after it is
	// appended to Mimes.
	OnOffer func(mime string)
	// OnSourceActions is called when the source's supported actions
	// change, after SourceActions is set (v3).
	OnSourceActions func(actions uint32)
	// OnAction is called when the compositor chooses an action (one of
	// DndNone, DndCopy, DndMove, DndAsk), after Action is set (v3).
	OnAction func(action uint32)
}

// Dispatch decodes event op for the DataOffer (Object).
func (o *DataOffer) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		mime := m.String()
		if m.Err != nil {
			return nil
		}
		o.Mimes = append(o.Mimes, mime)
		if o.OnOffer != nil {
			o.OnOffer(mime)
		}
	case 1:
		a := m.Uint()
		if m.Err != nil {
			return nil
		}
		o.SourceActions = a
		if o.OnSourceActions != nil {
			o.OnSourceActions(a)
		}
	case 2:
		a := m.Uint()
		if m.Err != nil {
			return nil
		}
		o.Action = a
		if o.OnAction != nil {
			o.OnAction(a)
		}
	}
	return nil
}

// Has reports whether the offer includes mime.
func (o *DataOffer) Has(mime string) bool {
	for _, x := range o.Mimes {
		if x == mime {
			return true
		}
	}
	return false
}

// Accept tells a drag source which mime type would be accepted ("" none).
func (o *DataOffer) Accept(serial uint32, mime string) error {
	return o.Send(0, func(e *Encoder) {
		e.Uint(serial)
		if mime == "" {
			e.Uint(0) // null string
		} else {
			e.String(mime)
		}
	})
}

// Receive asks for the data in mime to be written to fd. The caller
// should close its copy of fd after the request is flushed.
func (o *DataOffer) Receive(mime string, fd int) error {
	return o.Send(1, func(e *Encoder) { e.String(mime); e.FD(fd) })
}

// Destroy destroys the offer.
func (o *DataOffer) Destroy() error {
	err := o.Send(2, nil)
	o.conn.dropServer(o.id)
	return err
}

// Finish ends a successful drop (v3).
func (o *DataOffer) Finish() error {
	if o.ver < 3 {
		return nil
	}
	return o.Send(3, nil)
}

// SetActions sets the DnD actions the target accepts and prefers (v3).
func (o *DataOffer) SetActions(actions, preferred uint32) error {
	if o.ver < 3 {
		return nil
	}
	return o.Send(4, func(e *Encoder) { e.Uint(actions); e.Uint(preferred) })
}

// PrimarySelectionManager is zwp_primary_selection_device_manager_v1.
type PrimarySelectionManager struct{ Proxy }

// Dispatch decodes event op for the PrimarySelectionManager (Object).
func (*PrimarySelectionManager) Dispatch(uint16, *Decoder) error { return nil }

// CreateSource creates a primary selection source.
func (m *PrimarySelectionManager) CreateSource() (*PrimarySource, error) {
	s := &PrimarySource{}
	m.NewChild(&s.Proxy, s)
	return s, m.Send(0, func(e *Encoder) { e.Uint(s.id) })
}

// GetDevice creates the primary selection device of a seat.
func (m *PrimarySelectionManager) GetDevice(seat *Seat) (*PrimaryDevice, error) {
	d := &PrimaryDevice{}
	m.NewChild(&d.Proxy, d)
	return d, m.Send(1, func(e *Encoder) { e.Uint(d.id); e.Uint(seat.id) })
}

// PrimarySource is zwp_primary_selection_source_v1.
type PrimarySource struct {
	Proxy
	OnSend      func(mime string, fd int)
	OnCancelled func()
}

// Dispatch decodes event op for the PrimarySource (Object).
func (s *PrimarySource) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		mime := m.String()
		fd := m.FD()
		if m.Err != nil {
			return nil
		}
		if s.OnSend != nil {
			s.OnSend(mime, fd)
		} else {
			closeFD(fd)
		}
	case 1:
		if s.OnCancelled != nil {
			s.OnCancelled()
		}
	}
	return nil
}

// eventFDs: send (0) carries an fd.
func (*PrimarySource) eventFDs(op uint16) int {
	if op == 0 {
		return 1
	}
	return 0
}

// Offer adds a mime type. A mime type over 4083 bytes is refused with an
// error, as by DataSource.Offer.
func (s *PrimarySource) Offer(mime string) error {
	return s.Send(0, func(e *Encoder) { e.String(mime) })
}

// Destroy destroys the source.
func (s *PrimarySource) Destroy() error { return s.destroy(1) }

// PrimaryDevice is zwp_primary_selection_device_v1.
type PrimaryDevice struct {
	Proxy
	OnDataOffer func(o *PrimaryOffer)
	OnSelection func(o *PrimaryOffer)
}

// Dispatch decodes event op for the PrimaryDevice (Object).
func (d *PrimaryDevice) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		o := &PrimaryOffer{}
		o.ver = d.ver
		id := m.Uint()
		if m.Err != nil {
			return nil // Conn reports the short event
		}
		if err := d.conn.registerServer(id, &o.Proxy, o); err != nil {
			return err
		}
		if d.OnDataOffer != nil {
			d.OnDataOffer(o)
		}
	case 1:
		o, _ := d.conn.Lookup(m.Uint()).(*PrimaryOffer)
		if d.OnSelection != nil {
			d.OnSelection(o)
		}
	}
	return nil
}

// SetSelection sets the primary selection (nil clears it).
func (d *PrimaryDevice) SetSelection(source *PrimarySource, serial uint32) error {
	return d.Send(0, func(e *Encoder) { e.Uint(id(source)); e.Uint(serial) })
}

// Destroy destroys the device.
func (d *PrimaryDevice) Destroy() error { return d.destroy(1) }

// PrimaryOffer is zwp_primary_selection_offer_v1.
type PrimaryOffer struct {
	Proxy
	Mimes []string
}

// Dispatch decodes event op for the PrimaryOffer (Object).
func (o *PrimaryOffer) Dispatch(op uint16, m *Decoder) error {
	if op == 0 {
		o.Mimes = append(o.Mimes, m.String())
	}
	return nil
}

// Receive asks for the data in mime to be written to fd.
func (o *PrimaryOffer) Receive(mime string, fd int) error {
	return o.Send(0, func(e *Encoder) { e.String(mime); e.FD(fd) })
}

// Destroy destroys the offer.
func (o *PrimaryOffer) Destroy() error {
	err := o.Send(1, nil)
	o.conn.dropServer(o.id)
	return err
}
