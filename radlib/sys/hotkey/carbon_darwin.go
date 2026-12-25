//go:build darwin

package hotkey

import (
	"context"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"git.radon.win/radon/radgo/internal/nsevent"
	"git.radon.win/radon/radgo/radlib/sys/objc"
)

// Manager holds registered hotkeys. Close unregisters them.
//
// On macOS the hotkeys arrive as events in the application's AppKit
// event queue (NSEventTypeSystemDefined, subtype 6 and 9). The event loop
// of radui's windows passes them on by itself. A program with a loop of its
// own passes each NSEvent to HandleEvent, which reports whether it was a
// hotkey.
type Manager struct {
	mu     sync.Mutex
	refs   map[uintptr]string // EventHotKeyRef -> ID
	events chan Event
	bound  []Binding
	closed bool
	remove func() // takes HandleEvent out of radui's loop
}

// Binding is a hotkey as registered.
type Binding struct {
	ID   string
	Keys string // as macOS writes them: "⌃⌥T"
}

var macKeys = map[string]uint32{
	"a": 0x00, "s": 0x01, "d": 0x02, "f": 0x03, "h": 0x04, "g": 0x05, "z": 0x06, "x": 0x07,
	"c": 0x08, "v": 0x09, "b": 0x0B, "q": 0x0C, "w": 0x0D, "e": 0x0E, "r": 0x0F, "y": 0x10,
	"t": 0x11, "1": 0x12, "2": 0x13, "3": 0x14, "4": 0x15, "6": 0x16, "5": 0x17, "Equal": 0x18,
	"9": 0x19, "7": 0x1A, "Minus": 0x1B, "8": 0x1C, "0": 0x1D, "BracketRight": 0x1E, "o": 0x1F,
	"u": 0x20, "BracketLeft": 0x21, "i": 0x22, "p": 0x23, "Return": 0x24, "l": 0x25, "j": 0x26,
	"Apostrophe": 0x27, "k": 0x28, "Semicolon": 0x29, "Backslash": 0x2A, "Comma": 0x2B,
	"Slash": 0x2C, "n": 0x2D, "m": 0x2E, "Period": 0x2F, "Tab": 0x30, "Space": 0x31,
	"Grave": 0x32, "Backspace": 0x33, "Escape": 0x35,
	"F1": 0x7A, "F2": 0x78, "F3": 0x63, "F4": 0x76, "F5": 0x60, "F6": 0x61, "F7": 0x62,
	"F8": 0x64, "F9": 0x65, "F10": 0x6D, "F11": 0x67, "F12": 0x6F, "F13": 0x69, "F14": 0x6B,
	"F15": 0x71, "F16": 0x6A, "F17": 0x40, "F18": 0x4F, "F19": 0x50, "F20": 0x5A,
	"Insert": 0x72, "Home": 0x73, "PageUp": 0x74, "Delete": 0x75, "End": 0x77,
	"PageDown": 0x79, "Left": 0x7B, "Right": 0x7C, "Down": 0x7D, "Up": 0x7E,
}

// eventHotKeyExists is what RegisterEventHotKey says of keys the program
// holds already.
const eventHotKeyExists = -9878

// Carbon modifier masks.
const (
	cmdKey     = 0x0100
	shiftKey   = 0x0200
	optionKey  = 0x0800
	controlKey = 0x1000
)

// Register registers the hotkeys with Carbon, which uses nothing of o; o
// may be nil.
func Register(ctx context.Context, o *Options, keys ...Hotkey) (*Manager, error) {
	if err := objc.Framework("Carbon"); err != nil {
		return nil, ErrUnavailable
	}
	target, err := objc.CallFunc("GetApplicationEventTarget")
	if err != nil {
		return nil, ErrUnavailable
	}
	m := &Manager{refs: map[uintptr]string{}, events: make(chan Event, 32)}
	for i, k := range keys {
		c, err := parse(k.Keys)
		if err != nil {
			m.Close()
			return nil, err
		}
		code, ok := macKeys[c.key]
		if !ok {
			m.Close()
			return nil, fmt.Errorf("%w %q: no such key on a Mac", ErrBadKeys, k.Keys)
		}
		var mod uint32
		desc := ""
		if c.mods&modCtrl != 0 {
			mod |= controlKey
			desc += "⌃"
		}
		if c.mods&modAlt != 0 {
			mod |= optionKey
			desc += "⌥"
		}
		if c.mods&modShift != 0 {
			mod |= shiftKey
			desc += "⇧"
		}
		if c.mods&modSuper != 0 {
			mod |= cmdKey
			desc += "⌘"
		}
		// EventHotKeyID {OSType signature; UInt32 id} is 8 bytes, passed
		// in one register.
		const signature = 'r'<<24 | 'a'<<16 | 'd'<<8 | 'h'
		hkid := uintptr(signature) | uintptr(i+1)<<32
		var ref uintptr
		st, err := objc.CallFunc("RegisterEventHotKey", code, mod, hkid, target, uintptr(0), unsafe.Pointer(&ref))
		if err != nil || int32(st) != 0 {
			m.Close()
			if int32(st) == eventHotKeyExists {
				return nil, fmt.Errorf("%w: %s", ErrInUse, k.Keys)
			}
			return nil, fmt.Errorf("hotkey: RegisterEventHotKey %s: status %d", k.Keys, int32(st))
		}
		m.refs[ref] = k.ID
		key := c.key
		if len(key) == 1 {
			key = string(key[0] - 'a' + 'A')
			if c.key[0] >= '0' && c.key[0] <= '9' {
				key = c.key
			}
		}
		m.bound = append(m.bound, Binding{ID: k.ID, Keys: desc + key})
	}
	m.remove = nsevent.Add(m.HandleEvent)
	return m, nil
}

// Bindings lists the registered hotkeys.
func (m *Manager) Bindings() []Binding { return m.bound }

// Events delivers presses and releases found by HandleEvent. It is
// closed by Close.
func (m *Manager) Events() <-chan Event { return m.events }

// Configure does nothing on macOS.
func (m *Manager) Configure(context.Context, string) error { return nil }

// HandleEvent checks an NSEvent from the program's event loop and, if
// it is one of the hotkeys, sends it to Events and returns true.
func (m *Manager) HandleEvent(nsEvent uintptr) bool {
	ev := objc.ID(nsEvent)
	if ev == 0 || ev.SendUint("type") != 14 { // NSEventTypeSystemDefined
		return false
	}
	sub := ev.SendUint("subtype")
	if sub != 6 && sub != 9 { // kEventHotKeyPressedSubtype, ...ReleasedSubtype
		return false
	}
	ref := uintptr(ev.Send("data1"))
	// The send is non-blocking, so it is done under m.mu: Close takes the
	// same lock before it closes m.events, so the channel cannot be
	// closed between the check and the send (#377).
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.refs[ref]
	if !ok || m.closed {
		return false
	}
	select {
	case m.events <- Event{ID: id, Pressed: sub == 6, Time: time.Now()}:
	default:
	}
	return true
}

// Close unregisters the hotkeys.
func (m *Manager) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil
	}
	m.closed = true
	if m.remove != nil {
		m.remove()
	}
	for ref := range m.refs {
		objc.CallFunc("UnregisterEventHotKey", ref)
	}
	close(m.events)
	return nil
}
