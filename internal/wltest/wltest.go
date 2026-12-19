//go:build linux

// Package wltest drives a wlroots compositor (sway's headless backend)
// from tests: it injects pointer input through
// zwlr_virtual_pointer_manager_v1, so code that needs real input serials
// (clipboard, drag and drop) can be tested end to end, and captures the
// screen through zwlr_screencopy_manager_v1.
package wltest

import (
	"errors"
	"time"

	"git.radon.win/radon/radui-go/v2/platform/wayland"
)

// Pointer is a virtual pointer on its own connection.
type Pointer struct {
	conn *wayland.Conn
	vp   *virtualPointer
	W, H uint32 // output extent for absolute motion
}

type vpManager struct{ wayland.Proxy }

func (*vpManager) Dispatch(uint16, *wayland.Decoder) error { return nil }

type virtualPointer struct{ wayland.Proxy }

func (*virtualPointer) Dispatch(uint16, *wayland.Decoder) error { return nil }

// NewPointer connects to the compositor in WAYLAND_DISPLAY and creates a
// virtual pointer moving over an output of w×h.
func NewPointer(w, h uint32) (*Pointer, error) {
	d, err := wayland.Dial()
	if err != nil {
		return nil, err
	}
	c := d.Conn()
	reg, err := d.GetRegistry()
	if err != nil {
		return nil, err
	}
	if err := c.Roundtrip(); err != nil {
		return nil, err
	}
	g, ok := reg.Find("zwlr_virtual_pointer_manager_v1")
	if !ok {
		c.Close()
		return nil, errors.New("wltest: compositor lacks zwlr_virtual_pointer_manager_v1")
	}
	m := &vpManager{}
	if err := reg.Bind(g, 1, &m.Proxy, m); err != nil {
		return nil, err
	}
	vp := &virtualPointer{}
	c.Register(&vp.Proxy, vp)
	if err := m.Send(0, func(e *wayland.Encoder) { e.Uint(0); e.Uint(vp.ID()) }); err != nil {
		return nil, err
	}
	if err := c.Roundtrip(); err != nil {
		return nil, err
	}
	return &Pointer{conn: c, vp: vp, W: w, H: h}, nil
}

func ms() uint32 { return uint32(time.Now().UnixMilli()) }

// MoveTo moves to (x, y) in output coordinates.
func (p *Pointer) MoveTo(x, y uint32) error {
	p.vp.Send(1, func(e *wayland.Encoder) { e.Uint(ms()); e.Uint(x); e.Uint(y); e.Uint(p.W); e.Uint(p.H) })
	p.vp.Send(4, nil)
	return p.conn.Roundtrip()
}

// Move moves by (dx, dy) surface-local units, as a mouse does: the
// compositor sends relative-pointer motion for it.
func (p *Pointer) Move(dx, dy float64) error {
	p.vp.Send(0, func(e *wayland.Encoder) { e.Uint(ms()); e.Fixed(wayland.FixedFrom(dx)); e.Fixed(wayland.FixedFrom(dy)) })
	p.vp.Send(4, nil)
	return p.conn.Roundtrip()
}

// Button presses (or releases) a button, using evdev codes (wayland.BtnLeft).
func (p *Pointer) Button(button uint32, pressed bool) error {
	st := uint32(0)
	if pressed {
		st = 1
	}
	p.vp.Send(2, func(e *wayland.Encoder) { e.Uint(ms()); e.Uint(button); e.Uint(st) })
	p.vp.Send(4, nil)
	return p.conn.Roundtrip()
}

// Click presses and releases the left button at (x, y).
func (p *Pointer) Click(x, y uint32) error {
	if err := p.MoveTo(x, y); err != nil {
		return err
	}
	if err := p.Button(wayland.BtnLeft, true); err != nil {
		return err
	}
	return p.Button(wayland.BtnLeft, false)
}

// Close destroys the pointer and the connection.
func (p *Pointer) Close() {
	p.vp.Send(8, nil)
	p.conn.Roundtrip()
	p.conn.Close()
}
