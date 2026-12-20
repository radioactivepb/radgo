//go:build unix

package wayland

import (
	"errors"
	"fmt"
	"syscall"
)

// Seat capabilities.
const (
	SeatPointer  = 1
	SeatKeyboard = 2
	SeatTouch    = 4
)

// Seat is wl_seat, a group of input devices.
type Seat struct {
	Proxy
	Capabilities uint32
	Name         string

	OnCapabilities func(caps uint32)
	OnName         func(name string)
}

// Dispatch decodes event op for the Seat (Object).
func (s *Seat) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		s.Capabilities = m.Uint()
		if s.OnCapabilities != nil {
			s.OnCapabilities(s.Capabilities)
		}
	case 1:
		s.Name = m.String()
		if s.OnName != nil {
			s.OnName(s.Name)
		}
	}
	return nil
}

// GetPointer creates the seat's pointer object.
func (s *Seat) GetPointer() (*Pointer, error) {
	p := &Pointer{}
	s.NewChild(&p.Proxy, p)
	return p, s.Send(0, func(e *Encoder) { e.Uint(p.id) })
}

// GetKeyboard creates the seat's keyboard object.
func (s *Seat) GetKeyboard() (*Keyboard, error) {
	k := &Keyboard{}
	s.NewChild(&k.Proxy, k)
	return k, s.Send(1, func(e *Encoder) { e.Uint(k.id) })
}

// GetTouch creates the seat's touch object. Call it only once the seat
// has announced SeatTouch in its capabilities; asking a seat that never
// had touch is a protocol error.
func (s *Seat) GetTouch() (*Touch, error) {
	t := &Touch{}
	s.NewChild(&t.Proxy, t)
	return t, s.Send(2, func(e *Encoder) { e.Uint(t.id) })
}

// Release destroys the seat object (v5+); events still on their way are
// dropped.
func (s *Seat) Release() error {
	if s.ver < 5 {
		return nil
	}
	return s.destroy(3)
}

// Pointer button states and axes.
const (
	ButtonReleased = 0
	ButtonPressed  = 1

	AxisVertical   = 0
	AxisHorizontal = 1

	AxisSourceWheel      = 0
	AxisSourceFinger     = 1
	AxisSourceContinuous = 2
	AxisSourceWheelTilt  = 3
)

// Linux input event codes for the common mouse buttons.
const (
	BtnLeft    = 0x110
	BtnRight   = 0x111
	BtnMiddle  = 0x112
	BtnSide    = 0x113
	BtnExtra   = 0x114
	BtnForward = 0x115
	BtnBack    = 0x116
)

// Pointer is wl_pointer. Since v5 the compositor groups events that belong
// together and ends each group with OnFrame.
type Pointer struct {
	Proxy
	OnEnter      func(serial, surface uint32, x, y Fixed)
	OnLeave      func(serial, surface uint32)
	OnMotion     func(time uint32, x, y Fixed)
	OnButton     func(serial, time, button, state uint32)
	OnAxis       func(time, axis uint32, value Fixed)
	OnFrame      func()
	OnAxisSource func(source uint32)
	OnAxisStop   func(time, axis uint32)
	// OnAxisDiscrete reports wheel clicks (v5 to v7).
	OnAxisDiscrete func(axis uint32, discrete int32)
	// OnAxisValue120 reports wheel motion in 1/120ths of a click (v8+).
	OnAxisValue120 func(axis uint32, value120 int32)
	// OnAxisRelativeDirection tells whether scrolling is inverted (v9+).
	OnAxisRelativeDirection func(axis, direction uint32)
}

// Dispatch decodes event op for the Pointer (Object).
func (p *Pointer) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		serial, surf, x, y := m.Uint(), m.Uint(), m.Fixed(), m.Fixed()
		if p.OnEnter != nil {
			p.OnEnter(serial, surf, x, y)
		}
	case 1:
		serial, surf := m.Uint(), m.Uint()
		if p.OnLeave != nil {
			p.OnLeave(serial, surf)
		}
	case 2:
		t, x, y := m.Uint(), m.Fixed(), m.Fixed()
		if p.OnMotion != nil {
			p.OnMotion(t, x, y)
		}
	case 3:
		serial, t, b, st := m.Uint(), m.Uint(), m.Uint(), m.Uint()
		if p.OnButton != nil {
			p.OnButton(serial, t, b, st)
		}
	case 4:
		t, axis, v := m.Uint(), m.Uint(), m.Fixed()
		if p.OnAxis != nil {
			p.OnAxis(t, axis, v)
		}
	case 5:
		if p.OnFrame != nil {
			p.OnFrame()
		}
	case 6:
		if src := m.Uint(); p.OnAxisSource != nil {
			p.OnAxisSource(src)
		}
	case 7:
		t, axis := m.Uint(), m.Uint()
		if p.OnAxisStop != nil {
			p.OnAxisStop(t, axis)
		}
	case 8:
		axis, d := m.Uint(), m.Int()
		if p.OnAxisDiscrete != nil {
			p.OnAxisDiscrete(axis, d)
		}
	case 9:
		axis, v := m.Uint(), m.Int()
		if p.OnAxisValue120 != nil {
			p.OnAxisValue120(axis, v)
		}
	case 10:
		axis, dir := m.Uint(), m.Uint()
		if p.OnAxisRelativeDirection != nil {
			p.OnAxisRelativeDirection(axis, dir)
		}
	}
	return nil
}

// SetCursor sets the pointer image to a surface, or hides it when s is nil.
// serial is the serial of the latest enter event.
func (p *Pointer) SetCursor(serial uint32, s *Surface, hotX, hotY int32) error {
	return p.Send(0, func(e *Encoder) {
		e.Uint(serial)
		if s == nil {
			e.Uint(0)
		} else {
			e.Uint(s.id)
		}
		e.Int(hotX)
		e.Int(hotY)
	})
}

// Release destroys the pointer object (v3+); events still on their way are
// dropped.
func (p *Pointer) Release() error {
	if p.ver < 3 {
		return nil
	}
	return p.destroy(1)
}

// Touch is wl_touch. Each touch point has an id that is unique while
// the point is down; it is reused after OnUp or OnCancel. Events that
// happen together end with OnFrame. Positions are surface-local.
type Touch struct {
	Proxy
	// OnDown starts touch point id on surface (an object id) at x, y.
	OnDown func(serial, time, surface uint32, id int32, x, y Fixed)
	// OnUp ends touch point id.
	OnUp func(serial, time uint32, id int32)
	// OnMotion moves touch point id to x, y.
	OnMotion func(time uint32, id int32, x, y Fixed)
	// OnFrame ends a group of events that belong together.
	OnFrame func()
	// OnCancel tells that the compositor took over the touch sequence
	// (for a gesture): every current point is gone, with no OnUp.
	OnCancel func()
	// OnShape gives the size of touch point id's contact as an ellipse:
	// the major and minor axis lengths in surface-local units (v6+).
	OnShape func(id int32, major, minor Fixed)
	// OnOrientation gives the angle of touch point id's major axis in
	// degrees, clockwise from the surface's y axis (v6+).
	OnOrientation func(id int32, orientation Fixed)
}

// Dispatch decodes event op for the Touch (Object). A short event calls
// no handler; Conn reports the decoding error.
func (t *Touch) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		serial, tm, surf, id, x, y := m.Uint(), m.Uint(), m.Uint(), m.Int(), m.Fixed(), m.Fixed()
		if m.Err == nil && t.OnDown != nil {
			t.OnDown(serial, tm, surf, id, x, y)
		}
	case 1:
		serial, tm, id := m.Uint(), m.Uint(), m.Int()
		if m.Err == nil && t.OnUp != nil {
			t.OnUp(serial, tm, id)
		}
	case 2:
		tm, id, x, y := m.Uint(), m.Int(), m.Fixed(), m.Fixed()
		if m.Err == nil && t.OnMotion != nil {
			t.OnMotion(tm, id, x, y)
		}
	case 3:
		if t.OnFrame != nil {
			t.OnFrame()
		}
	case 4:
		if t.OnCancel != nil {
			t.OnCancel()
		}
	case 5:
		id, major, minor := m.Int(), m.Fixed(), m.Fixed()
		if m.Err == nil && t.OnShape != nil {
			t.OnShape(id, major, minor)
		}
	case 6:
		id, o := m.Int(), m.Fixed()
		if m.Err == nil && t.OnOrientation != nil {
			t.OnOrientation(id, o)
		}
	}
	return nil
}

// Release destroys the touch object (v3+); events still on their way are
// dropped. Before v3 there is no request for it and Release does nothing.
func (t *Touch) Release() error {
	if t.ver < 3 {
		return nil
	}
	return t.destroy(0)
}

// Keymap formats and key states.
const (
	KeymapNone  = 0
	KeymapXKBv1 = 1

	KeyReleased = 0
	KeyPressed  = 1
)

// Keyboard is wl_keyboard. Key codes are Linux evdev codes; add 8 to get
// XKB keycodes.
type Keyboard struct {
	Proxy
	// OnKeymap receives the keymap file. The callee owns fd; ReadKeymap
	// reads and closes it. If OnKeymap is nil the fd is closed.
	OnKeymap func(format uint32, fd int, size uint32)
	// OnEnter receives the keys already held down when focus arrives.
	OnEnter     func(serial, surface uint32, keys []uint32)
	OnLeave     func(serial, surface uint32)
	OnKey       func(serial, time, key, state uint32)
	OnModifiers func(serial, depressed, latched, locked, group uint32)
	// OnRepeatInfo gives the repeat rate in keys per second (0 disables
	// repeat) and the delay in milliseconds (v4+).
	OnRepeatInfo func(rate, delay int32)
}

// Dispatch decodes event op for the Keyboard (Object).
func (k *Keyboard) Dispatch(op uint16, m *Decoder) error {
	switch op {
	case 0:
		format, fd, size := m.Uint(), m.FD(), m.Uint()
		if m.Err != nil {
			return nil
		}
		if k.OnKeymap != nil {
			k.OnKeymap(format, fd, size)
		} else {
			syscall.Close(fd)
		}
	case 1:
		serial, surf, raw := m.Uint(), m.Uint(), m.Array()
		keys := make([]uint32, 0, len(raw)/4)
		for i := 0; i+4 <= len(raw); i += 4 {
			keys = append(keys, order.Uint32(raw[i:]))
		}
		if k.OnEnter != nil {
			k.OnEnter(serial, surf, keys)
		}
	case 2:
		serial, surf := m.Uint(), m.Uint()
		if k.OnLeave != nil {
			k.OnLeave(serial, surf)
		}
	case 3:
		serial, t, key, st := m.Uint(), m.Uint(), m.Uint(), m.Uint()
		if k.OnKey != nil {
			k.OnKey(serial, t, key, st)
		}
	case 4:
		serial, dep, lat, loc, grp := m.Uint(), m.Uint(), m.Uint(), m.Uint(), m.Uint()
		if k.OnModifiers != nil {
			k.OnModifiers(serial, dep, lat, loc, grp)
		}
	case 5:
		rate, delay := m.Int(), m.Int()
		if k.OnRepeatInfo != nil {
			k.OnRepeatInfo(rate, delay)
		}
	}
	return nil
}

// eventFDs: keymap (0) carries an fd.
func (*Keyboard) eventFDs(op uint16) int {
	if op == 0 {
		return 1
	}
	return 0
}

// Release destroys the keyboard object (v3+); events still on their way are
// dropped.
func (k *Keyboard) Release() error {
	if k.ver < 3 {
		return nil
	}
	return k.destroy(0)
}

// ReadKeymap reads the keymap text from a keymap fd from OnKeymap
// (without the trailing NUL) and closes the fd. size is the size the
// compositor gave; when the file is shorter, ReadKeymap reads up to its
// end. The file is read rather than mapped, so a short file, or one that
// shrinks while it is read, cannot fault the process.
func ReadKeymap(fd int, size uint32) (string, error) {
	defer syscall.Close(fd)
	if size == 0 || size > 64<<20 {
		return "", fmt.Errorf("wayland: implausible keymap size %d", size)
	}
	var st syscall.Stat_t
	if err := syscall.Fstat(fd, &st); err != nil {
		return "", fmt.Errorf("wayland: stat keymap: %w", err)
	}
	b := make([]byte, min(int64(size), max(st.Size, 0)))
	n := 0
	for n < len(b) {
		m, err := syscall.Pread(fd, b[n:], int64(n))
		if err == syscall.EINTR {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("wayland: read keymap: %w", err)
		}
		if m <= 0 {
			break // the file shrank
		}
		n += m
	}
	for n > 0 && b[n-1] == 0 {
		n--
	}
	if n == 0 {
		return "", errors.New("wayland: empty keymap")
	}
	return string(b[:n]), nil
}
