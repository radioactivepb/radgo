//go:build linux

// Package wltest drives a compositor from tests: it injects pointer input,
// so code that needs real input serials (clipboard, drag and drop) can be
// tested end to end, and captures the screen through
// zwlr_screencopy_manager_v1 (wlroots only).
//
// The input goes through zwlr_virtual_pointer_manager_v1 on wlroots (sway's
// headless backend), through KWin's org_kde_kwin_fake_input, which a KWin
// started with KWIN_WAYLAND_NO_PERMISSION_CHECKS=1 offers to everybody, and
// through org.gnome.Mutter.RemoteDesktop on Mutter's session bus.
package wltest

import (
	"errors"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Pointer is a virtual pointer on its own connection.
type Pointer struct {
	conn *wayland.Conn
	vp   *virtualPointer
	W, H uint32 // output extent for absolute motion

	other input // KWin's or Mutter's, in place of conn and vp
}

// input is what KWin and Mutter have in place of a virtual pointer.
type input interface {
	moveTo(x, y float64) error
	move(dx, dy float64) error
	button(button uint32, pressed bool) error
	key(code uint32, pressed bool) error
	close()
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
		if g, ok := reg.Find("org_kde_kwin_fake_input"); ok {
			in, err := newKWinInput(c, reg, g)
			return &Pointer{other: in, W: w, H: h}, err
		}
		c.Close()
		if in, err := newMutterInput(); err == nil {
			return &Pointer{other: in, W: w, H: h}, nil
		}
		return nil, errors.New("wltest: compositor lacks zwlr_virtual_pointer_manager_v1 and has no other way for input")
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
	if p.other != nil {
		return p.other.moveTo(float64(x), float64(y))
	}
	p.vp.Send(1, func(e *wayland.Encoder) { e.Uint(ms()); e.Uint(x); e.Uint(y); e.Uint(p.W); e.Uint(p.H) })
	p.vp.Send(4, nil)
	return p.conn.Roundtrip()
}

// Move moves by (dx, dy) surface-local units, as a mouse does: the
// compositor sends relative-pointer motion for it.
func (p *Pointer) Move(dx, dy float64) error {
	if p.other != nil {
		return p.other.move(dx, dy)
	}
	p.vp.Send(0, func(e *wayland.Encoder) { e.Uint(ms()); e.Fixed(wayland.FixedFrom(dx)); e.Fixed(wayland.FixedFrom(dy)) })
	p.vp.Send(4, nil)
	return p.conn.Roundtrip()
}

// Button presses (or releases) a button, using evdev codes (wayland.BtnLeft).
func (p *Pointer) Button(button uint32, pressed bool) error {
	if p.other != nil {
		return p.other.button(button, pressed)
	}
	st := uint32(0)
	if pressed {
		st = 1
	}
	p.vp.Send(2, func(e *wayland.Encoder) { e.Uint(ms()); e.Uint(button); e.Uint(st) })
	p.vp.Send(4, nil)
	return p.conn.Roundtrip()
}

// Key presses (or releases) a key, using evdev codes. It works on KWin and
// Mutter only.
func (p *Pointer) Key(code uint32, pressed bool) error {
	if p.other == nil {
		return errors.ErrUnsupported
	}
	return p.other.key(code, pressed)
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
	if p.other != nil {
		p.other.close()
		return
	}
	p.vp.Send(8, nil)
	p.conn.Roundtrip()
	p.conn.Close()
}
