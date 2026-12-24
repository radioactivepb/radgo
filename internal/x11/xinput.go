package x11

import (
	"errors"
	"math"
	"math/bits"
)

// XInput 2 (the X Input Extension, version 2.1 or later), as far as
// smooth scrolling needs it: pointer events with scroll valuators and the
// device-changed event that replaces a device's valuators. Written from
// the XI2 protocol specification (XI2proto.txt).

// XI2 request minor opcodes.
const (
	xiGetClientPointer = 45
	xiSelectEvents     = 46
	xiQueryVersion     = 47
	xiQueryDevice      = 48
	xiGrabDevice       = 51
	xiUngrabDevice     = 52
)

// XI2 event types (the evtype of a GenericEvent).
const (
	XIDeviceChanged = 1
	XIButtonPress   = 4
	XIButtonRelease = 5
	XIMotion        = 6
)

// Special device ids.
const (
	XIAllDevices       = 0
	XIAllMasterDevices = 1
)

// Device uses (DeviceInfo.Use).
const XIMasterPointer = 1

// Flags of a device event.
const (
	// XIPointerEmulated marks a button 4 to 7 event emulated from smooth
	// scrolling, or a scroll valuator change emulated from such a button
	// (and, from XI 2.2 on, pointer events emulated from touches).
	XIPointerEmulated = 1 << 16
)

// Scroll types (ScrollClass.Type).
const (
	XIScrollVertical   = 1
	XIScrollHorizontal = 2
)

// Device class types.
const (
	xiValuatorClass = 2
	xiScrollClass   = 3
)

// XIMask returns the event mask with the given XI2 event types set.
func XIMask(types ...int) uint32 {
	var m uint32
	for _, t := range types {
		m |= 1 << t
	}
	return m
}

// XInput is the XInput extension at version 2.1 or later.
type XInput struct {
	c            *Conn
	ext          Extension
	Major, Minor uint16 // the version the server agreed to
}

// ErrNoXInput2 is returned by NewXInput when the server has no XInput 2.1.
var ErrNoXInput2 = errors.New("x11: no XInput 2.1")

// NewXInput announces XI 2.2 support and returns the extension if the
// server has 2.1 or later (smooth scrolling).
func (c *Conn) NewXInput() (*XInput, error) {
	x, err := c.QueryExtension("XInputExtension")
	if err != nil {
		return nil, err
	}
	if !x.Present {
		return nil, ErrNoXInput2
	}
	var e enc
	e.u16(2)
	e.u16(2)
	ck, err := c.sendReply(x.MajorOpcode, xiQueryVersion, e)
	if err != nil {
		return nil, err
	}
	r, err := c.reply(ck)
	if err != nil {
		return nil, err
	}
	maj, mnr := le.Uint16(r[8:]), le.Uint16(r[10:])
	if maj < 2 || maj == 2 && mnr < 1 {
		return nil, ErrNoXInput2
	}
	return &XInput{c: c, ext: x, Major: maj, Minor: mnr}, nil
}

// Opcode is the extension's major opcode: the Extension byte of its
// GenericEvents.
func (xi *XInput) Opcode() uint8 { return xi.ext.MajorOpcode }

// SelectEvents selects the XI2 events in mask (see XIMask) on win for
// device (a device id, XIAllDevices or XIAllMasterDevices).
func (xi *XInput) SelectEvents(win uint32, device uint16, mask uint32) error {
	var e enc
	e.u32(win)
	e.u16(1) // one mask
	e.u16(0)
	e.u16(device)
	e.u16(1) // one 4-byte unit of mask
	e.u32(mask)
	_, err := xi.c.send(xi.ext.MajorOpcode, xiSelectEvents, e)
	return err
}

// ClientPointer returns the master pointer that core requests of this
// client use (the one a core pointer grab would grab).
func (xi *XInput) ClientPointer() (uint16, error) {
	var e enc
	e.u32(0) // None: this client
	ck, err := xi.c.sendReply(xi.ext.MajorOpcode, xiGetClientPointer, e)
	if err != nil {
		return 0, err
	}
	r, err := xi.c.reply(ck)
	if err != nil {
		return 0, err
	}
	return le.Uint16(r[10:]), nil
}

// GrabDevice actively grabs device for win, asynchronously, with owner
// events, for the XI2 events in mask, as GrabPointer does for the core
// pointer. It returns the grab status (GrabSuccess and so on). A core
// GrabPointer fails while an XI2 grab is active, such as the implicit
// grab of a button press selected with XI2, so a client that selects
// XI2 buttons grabs with this.
func (xi *XInput) GrabDevice(win uint32, device uint16, mask uint32) (uint8, error) {
	var e enc
	e.u32(win)
	e.u32(0) // CurrentTime
	e.u32(0) // no cursor
	e.u16(device)
	e.u8(1) // grab mode Asynchronous
	e.u8(1) // paired device mode Asynchronous
	e.u8(1) // owner events
	e.u8(0)
	e.u16(1) // one 4-byte unit of mask
	e.u32(mask)
	ck, err := xi.c.sendReply(xi.ext.MajorOpcode, xiGrabDevice, e)
	if err != nil {
		return 0, err
	}
	r, err := xi.c.reply(ck)
	if err != nil {
		return 0, err
	}
	return r[8], nil
}

// UngrabDevice releases a grab of device.
func (xi *XInput) UngrabDevice(device uint16) error {
	var e enc
	e.u32(0) // CurrentTime
	e.u16(device)
	e.u16(0)
	_, err := xi.c.send(xi.ext.MajorOpcode, xiUngrabDevice, e)
	return err
}

// Valuator is a device's valuator class.
type Valuator struct {
	Number     uint16
	Label      uint32 // atom
	Min, Max   float64
	Value      float64
	Resolution uint32
	Mode       uint8 // 0 relative, 1 absolute
	raw        int64 // Value in 2^-32 units
}

// ScrollClass says that a valuator scrolls: Increment is the change of
// the valuator for one scroll unit (a wheel notch); it may be negative.
type ScrollClass struct {
	Number    uint16 // the valuator
	Type      uint16 // XIScrollVertical or XIScrollHorizontal
	Flags     uint32
	Increment float64
}

// DeviceClasses are the classes of a device that scrolling needs.
type DeviceClasses struct {
	Valuators []Valuator
	Scroll    []ScrollClass
}

// DeviceInfo is one device of an XIQueryDevice reply.
type DeviceInfo struct {
	ID, Use, Attachment uint16
	Enabled             bool
	Name                string
	DeviceClasses
}

// maxClasses limits the classes read from one device or event; real
// devices have a handful.
const maxClasses = 256

// QueryDevice returns the devices that match id (a device id,
// XIAllDevices or XIAllMasterDevices).
func (xi *XInput) QueryDevice(id uint16) ([]DeviceInfo, error) {
	var e enc
	e.u16(id)
	e.u16(0)
	ck, err := xi.c.sendReply(xi.ext.MajorOpcode, xiQueryDevice, e)
	if err != nil {
		return nil, err
	}
	r, err := xi.c.reply(ck)
	if err != nil {
		return nil, err
	}
	return parseQueryDevice(r)
}

var errXIShort = errors.New("x11: XInput reply or event too short")

func parseQueryDevice(r []byte) ([]DeviceInfo, error) {
	if len(r) < 32 {
		return nil, errXIShort
	}
	n := int(le.Uint16(r[8:]))
	b := r[32:]
	var ds []DeviceInfo
	for range n {
		if len(b) < 12 {
			return nil, errXIShort
		}
		d := DeviceInfo{ID: le.Uint16(b), Use: le.Uint16(b[2:]), Attachment: le.Uint16(b[4:]), Enabled: b[10] != 0}
		nc, nl := int(le.Uint16(b[6:])), int(le.Uint16(b[8:]))
		b = b[12:]
		if len(b) < nl+pad4(nl) {
			return nil, errXIShort
		}
		d.Name = string(b[:nl])
		b = b[nl+pad4(nl):]
		var err error
		if b, err = parseClasses(b, nc, &d.DeviceClasses); err != nil {
			return nil, err
		}
		ds = append(ds, d)
	}
	return ds, nil
}

// parseClasses reads n classes from b into dc and returns the rest of b.
// Classes other than valuators and scrolling are skipped.
func parseClasses(b []byte, n int, dc *DeviceClasses) ([]byte, error) {
	if n > maxClasses {
		return nil, errors.New("x11: XInput device has too many classes")
	}
	for range n {
		if len(b) < 6 {
			return nil, errXIShort
		}
		typ, size := le.Uint16(b), 4*int(le.Uint16(b[2:]))
		if size < 6 || size > len(b) {
			return nil, errXIShort
		}
		c := b[:size]
		b = b[size:]
		switch typ {
		case xiValuatorClass:
			if size < 44 {
				return nil, errXIShort
			}
			dc.Valuators = append(dc.Valuators, Valuator{Number: le.Uint16(c[6:]), Label: le.Uint32(c[8:]),
				Min: fp3232(c[12:]), Max: fp3232(c[20:]), Value: fp3232(c[28:]), Resolution: le.Uint32(c[36:]), Mode: c[40],
				raw: raw3232(c[28:])})
		case xiScrollClass:
			if size < 24 {
				return nil, errXIShort
			}
			dc.Scroll = append(dc.Scroll, ScrollClass{Number: le.Uint16(c[6:]), Type: le.Uint16(c[8:]),
				Flags: le.Uint32(c[12:]), Increment: fp3232(c[16:])})
		}
	}
	return b, nil
}

// fp3232 decodes an FP3232: a signed 32-bit integral part, then a 32-bit
// fraction.
func fp3232(b []byte) float64 {
	return float64(int32(le.Uint32(b))) + float64(le.Uint32(b[4:]))/(1<<32)
}

// raw3232 is an FP3232 as one signed 64-bit number of 2^-32 units, so
// that differences wrap the way the server's 32-bit integral part does.
func raw3232(b []byte) int64 {
	return int64(uint64(le.Uint32(b))<<32 | uint64(le.Uint32(b[4:])))
}

// fp1616 decodes an FP1616.
func fp1616(b []byte) float64 { return float64(int32(le.Uint32(b))) / 65536 }

// IsXIEvent reports whether ev is a GenericEvent of the extension, and
// returns its evtype.
func (xi *XInput) IsXIEvent(ev []byte) (uint16, bool) {
	if Code(ev) != GenericEvent || len(ev) < 32 || ev[1] != xi.ext.MajorOpcode {
		return 0, false
	}
	return le.Uint16(ev[8:]), true
}

// DeviceEvent is an XI2 ButtonPress, ButtonRelease or Motion event.
type DeviceEvent struct {
	Type           uint16
	Device, Source uint16
	Time           uint32
	Detail         uint32 // button
	Root, Event    uint32
	Child          uint32
	RootX, RootY   float64
	EventX, EventY float64
	Flags          uint32
	Buttons        uint32 // held buttons 1 to 31, bit n for button n
	Mods           uint32 // effective modifiers
	Group          uint8  // effective group
	// The valuators in the event: their numbers, and their values in
	// 2^-32 units.
	valNums []uint16
	valVals []int64
}

// maxValuators limits the valuators read from one event (a device has at
// most a few dozen).
const maxValuators = 1024

// DecodeDeviceEvent decodes an XI2 device event.
func DecodeDeviceEvent(ev []byte) (DeviceEvent, error) {
	if len(ev) < 80 {
		return DeviceEvent{}, errXIShort
	}
	d := DeviceEvent{Type: le.Uint16(ev[8:]), Device: le.Uint16(ev[10:]), Time: le.Uint32(ev[12:]),
		Detail: le.Uint32(ev[16:]), Root: le.Uint32(ev[20:]), Event: le.Uint32(ev[24:]), Child: le.Uint32(ev[28:]),
		RootX: fp1616(ev[32:]), RootY: fp1616(ev[36:]), EventX: fp1616(ev[40:]), EventY: fp1616(ev[44:]),
		Source: le.Uint16(ev[52:]), Flags: le.Uint32(ev[56:]), Mods: le.Uint32(ev[72:]), Group: ev[79]}
	nb, nv := 4*int(le.Uint16(ev[48:])), 4*int(le.Uint16(ev[50:]))
	b := ev[80:]
	if nb > len(b) {
		return DeviceEvent{}, errXIShort
	}
	if nb > 0 {
		d.Buttons = le.Uint32(b)
	}
	b = b[nb:]
	if nv > len(b) || nv > maxValuators/8 {
		return DeviceEvent{}, errXIShort
	}
	mask := b[:nv]
	b = b[nv:]
	for i, m := range mask {
		for m != 0 {
			bit := bits.TrailingZeros8(m)
			m &^= 1 << bit
			if len(b) < 8 {
				return DeviceEvent{}, errXIShort
			}
			d.valNums = append(d.valNums, uint16(8*i+bit))
			d.valVals = append(d.valVals, raw3232(b))
			b = b[8:]
		}
	}
	return d, nil
}

// Valuator returns valuator n's value in 2^-32 units, if the event has it.
func (d *DeviceEvent) Valuator(n uint16) (int64, bool) {
	for i, v := range d.valNums {
		if v == n {
			return d.valVals[i], true
		}
	}
	return 0, false
}

// HasValuators reports whether the event carries any valuator.
func (d *DeviceEvent) HasValuators() bool { return len(d.valNums) > 0 }

// CoreState returns the event's modifiers and buttons 1 to 5 as a core
// event's state field.
func (d *DeviceEvent) CoreState() uint16 {
	s := uint16(d.Mods&0xff) | uint16(d.Group&3)<<13
	s |= uint16(d.Buttons>>1&0x1f) << 8 // button n is bit n; Button1Mask is 1<<8
	return s
}

// Input returns the event as a core InputEvent, with positions rounded
// down to whole pixels.
func (d *DeviceEvent) Input() InputEvent {
	return InputEvent{Detail: uint8(min(d.Detail, 255)), Time: d.Time, Root: d.Root, Window: d.Event, Child: d.Child,
		RootX: clamp16(d.RootX), RootY: clamp16(d.RootY), X: clamp16(d.EventX), Y: clamp16(d.EventY), State: d.CoreState()}
}

func clamp16(v float64) int16 { return int16(max(min(math.Floor(v), 32767), -32768)) }

// DeviceChangedEvent is an XI_DeviceChanged: the device's classes were
// replaced, because another slave device drove a master (Reason 1,
// SlaveSwitch) or the device itself changed (Reason 2).
type DeviceChangedEvent struct {
	Device, Source uint16
	Time           uint32
	Reason         uint8
	DeviceClasses
}

// DecodeDeviceChanged decodes an XI_DeviceChanged event.
func DecodeDeviceChanged(ev []byte) (DeviceChangedEvent, error) {
	if len(ev) < 32 {
		return DeviceChangedEvent{}, errXIShort
	}
	d := DeviceChangedEvent{Device: le.Uint16(ev[10:]), Time: le.Uint32(ev[12:]), Source: le.Uint16(ev[18:]), Reason: ev[20]}
	_, err := parseClasses(ev[32:], int(le.Uint16(ev[16:])), &d.DeviceClasses)
	return d, err
}

// Scroller turns the absolute scroll valuators of XI2 pointer events into
// scroll deltas, for the master pointer devices it is told about. It
// keeps, per device, the scroll classes and the last value of each
// scroll valuator (the baseline). Without a baseline the first event
// only sets one.
type Scroller struct {
	devs map[uint16]*scrollDev
}

// MaxScrollStep is the largest change, in scroll units, taken from one
// event: a bigger jump means the baseline is stale (another client had
// the events, or the driver reset the valuator), so the event only sets a
// new baseline.
const MaxScrollStep = 1000

type scrollDev struct {
	axes []scrollAxis
}

type scrollAxis struct {
	ScrollClass
	last  int64
	valid bool
	seen  bool // last is an event's value, not a queried one
}

// SetDevice replaces a device's scroll classes, taking the valuators'
// current values as baselines. It is called with XIQueryDevice's answer
// and on XI_DeviceChanged.
func (s *Scroller) SetDevice(id uint16, dc DeviceClasses) {
	if s.devs == nil {
		s.devs = map[uint16]*scrollDev{}
	}
	d := &scrollDev{}
	for _, sc := range dc.Scroll {
		if sc.Increment == 0 || math.IsNaN(sc.Increment) || sc.Type != XIScrollVertical && sc.Type != XIScrollHorizontal {
			continue
		}
		a := scrollAxis{ScrollClass: sc}
		for _, v := range dc.Valuators {
			if v.Number == sc.Number {
				a.last, a.valid = v.raw, true
			}
		}
		d.axes = append(d.axes, a)
	}
	s.devs[id] = d
}

// Reset forgets every baseline: the next value of each axis only sets one.
func (s *Scroller) Reset() {
	for _, d := range s.devs {
		for i := range d.axes {
			d.axes[i].valid, d.axes[i].seen = false, false
		}
	}
}

// Active reports whether device id has a scroll valuator, so that its
// scrolls come as valuator changes.
func (s *Scroller) Active(id uint16) bool {
	d := s.devs[id]
	return d != nil && len(d.axes) > 0
}

// Stop reports whether ev ends a finger scroll, as the libinput driver
// says it: with scroll valuators, none of which has changed since the
// event before. A value that equals a queried one (SetDevice) does not
// count, as a queued event can be as new as the answer. Call it before
// Scroll, which takes ev's values as the new baselines.
func (s *Scroller) Stop(ev *DeviceEvent) bool {
	d := s.devs[ev.Device]
	if d == nil || ev.Flags&XIPointerEmulated != 0 {
		return false
	}
	stop := false
	for i := range d.axes {
		a := &d.axes[i]
		v, has := ev.Valuator(a.Number)
		if !has {
			continue
		}
		if !a.seen || v != a.last {
			return false
		}
		stop = true
	}
	return stop
}

// Scroll returns the scroll in ev, in scroll units (wheel notches),
// positive down and right, and whether ev had a scroll valuator with a
// baseline. Every scroll valuator in ev becomes the new baseline. A
// change emulated from a legacy button (XIPointerEmulated) sets the
// baseline but is not reported, since the button event itself is.
func (s *Scroller) Scroll(ev *DeviceEvent) (dx, dy float64, ok bool) {
	d := s.devs[ev.Device]
	if d == nil {
		return 0, 0, false
	}
	for i := range d.axes {
		a := &d.axes[i]
		v, has := ev.Valuator(a.Number)
		if !has {
			continue
		}
		last, valid := a.last, a.valid
		a.last, a.valid, a.seen = v, true, true
		if !valid || ev.Flags&XIPointerEmulated != 0 {
			continue
		}
		// Subtracting as unsigned wraps like the server's 32-bit
		// integral part.
		step := float64(int64(uint64(v)-uint64(last))) / (1 << 32) / a.Increment
		if math.Abs(step) > MaxScrollStep {
			continue
		}
		if a.Type == XIScrollVertical {
			dy += step
		} else {
			dx += step
		}
		ok = true
	}
	return dx, dy, ok
}
