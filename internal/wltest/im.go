//go:build linux

package wltest

import (
	"errors"
	"sync"
	"time"

	"git.radon.win/radon/radui-go/v2/platform/wayland"
)

// InputMethod is a fake input method (zwp_input_method_v2) on its own
// connection, for testing text-input-v3 clients end to end.
type InputMethod struct {
	conn *wayland.Conn
	im   *inputMethod
}

// IMState is what the text-input client last told the input method.
type IMState struct {
	Active         bool
	Surrounding    string
	Cursor, Anchor uint32
	ContentHint    uint32
	ContentPurpose uint32
	Dones          uint32 // done events seen; commit serials echo this
}

type imManager struct{ wayland.Proxy }

func (*imManager) Dispatch(uint16, *wayland.Decoder) error { return nil }

type inputMethod struct {
	wayland.Proxy
	mu          sync.Mutex
	pending     IMState
	cur         IMState
	unavailable bool
}

func (m *inputMethod) Dispatch(op uint16, d *wayland.Decoder) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch op {
	case 0: // activate
		m.pending = IMState{Active: true}
	case 1: // deactivate
		m.pending.Active = false
	case 2: // surrounding_text
		m.pending.Surrounding = d.String()
		m.pending.Cursor = d.Uint()
		m.pending.Anchor = d.Uint()
	case 3: // text_change_cause
		d.Uint()
	case 4: // content_type
		m.pending.ContentHint = d.Uint()
		m.pending.ContentPurpose = d.Uint()
	case 5: // done
		m.pending.Dones = m.cur.Dones + 1
		m.cur = m.pending
	case 6: // unavailable
		m.unavailable = true
	}
	return nil
}

// NewInputMethod binds the compositor's input method manager for its
// first seat.
func NewInputMethod() (*InputMethod, error) {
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
	gm, ok1 := reg.Find("zwp_input_method_manager_v2")
	gs, ok2 := reg.Find("wl_seat")
	if !ok1 || !ok2 {
		c.Close()
		return nil, errors.New("wltest: compositor lacks zwp_input_method_manager_v2 or a seat")
	}
	m := &imManager{}
	if err := reg.Bind(gm, 1, &m.Proxy, m); err != nil {
		return nil, err
	}
	seat := &wayland.Seat{}
	if err := reg.Bind(gs, 1, &seat.Proxy, seat); err != nil {
		return nil, err
	}
	im := &inputMethod{}
	c.Register(&im.Proxy, im)
	m.Send(0, func(e *wayland.Encoder) { e.Uint(seat.ID()); e.Uint(im.ID()) })
	if err := c.Roundtrip(); err != nil {
		return nil, err
	}
	if im.unavailable {
		c.Close()
		return nil, errors.New("wltest: another input method is bound")
	}
	return &InputMethod{conn: c, im: im}, nil
}

// State returns the state as of the last done event, after reading
// pending events.
func (m *InputMethod) State() IMState {
	m.conn.Roundtrip()
	m.im.mu.Lock()
	defer m.im.mu.Unlock()
	return m.im.cur
}

// WaitActive waits until the client has enabled text input.
func (m *InputMethod) WaitActive(d time.Duration, active bool) (IMState, bool) {
	end := time.Now().Add(d)
	for {
		s := m.State()
		if s.Active == active || time.Now().After(end) {
			return s, s.Active == active
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Preedit sets the preedit string, with the cursor in bytes (-1 hides it).
func (m *InputMethod) Preedit(s string, begin, end int32) {
	m.im.Send(1, func(e *wayland.Encoder) { e.String(s); e.Int(begin); e.Int(end) })
}

// CommitString inserts s.
func (m *InputMethod) CommitString(s string) {
	m.im.Send(0, func(e *wayland.Encoder) { e.String(s) })
}

// DeleteSurrounding deletes bytes around the cursor.
func (m *InputMethod) DeleteSurrounding(before, after uint32) {
	m.im.Send(2, func(e *wayland.Encoder) { e.Uint(before); e.Uint(after) })
}

// Commit applies the pending requests.
func (m *InputMethod) Commit() error {
	m.im.mu.Lock()
	serial := m.im.cur.Dones
	m.im.mu.Unlock()
	m.im.Send(3, func(e *wayland.Encoder) { e.Uint(serial) })
	return m.conn.Roundtrip()
}

// Close destroys the input method and the connection.
func (m *InputMethod) Close() {
	m.im.Send(6, nil)
	m.conn.Roundtrip()
	m.conn.Close()
}
