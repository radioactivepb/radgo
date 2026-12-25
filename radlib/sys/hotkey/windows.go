//go:build windows

package hotkey

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"syscall"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/winshell"
	"git.radon.win/radon/radgo/radlib/sys/win32"
)

var (
	user32               = win32.NewDLL("user32.dll")
	procRegisterHotKey   = user32.Proc("RegisterHotKey")
	procUnregisterHotKey = user32.Proc("UnregisterHotKey")
)

const (
	wmHotkey                     = 0x0312 // WM_HOTKEY
	errorHotkeyAlreadyRegistered = syscall.Errno(1409)

	// releasePoll is how often a held hotkey's key is checked for its
	// release: Windows reports only the press.
	releasePoll = 15 * time.Millisecond
)

// Manager holds registered hotkeys. Close unregisters them.
//
// On Windows the hotkeys belong to a hidden window with its own thread
// (RegisterHotKey); the program's event loop needs to do nothing.
type Manager struct {
	w *winshell.Window

	mu     sync.Mutex
	events chan Event
	closed bool

	keys  map[uintptr]winHotkey // by hotkey ID; used on the window's thread
	bound []Binding
}

type winHotkey struct {
	id   string
	vk   uint32
	held bool
}

// Binding is a hotkey as registered.
type Binding struct {
	ID   string
	Keys string // as Windows writes them: "Ctrl+Alt+T"
}

// Register registers the hotkeys with RegisterHotKey, all or none: if
// one cannot be registered, those before it are released again and the
// error names the keys (wrapping ErrInUse when another program holds
// them). Windows uses nothing of o, which may be nil.
func Register(ctx context.Context, o *Options, keys ...Hotkey) (*Manager, error) {
	type parsed struct {
		k       Hotkey
		c       combo
		vk, mod uint32
	}
	var ps []parsed
	for _, k := range keys {
		c, err := parse(k.Keys)
		if err != nil {
			return nil, err
		}
		vk, mod, err := winKey(c)
		if err != nil {
			return nil, err
		}
		ps = append(ps, parsed{k, c, vk, mod})
	}
	if err := procRegisterHotKey.Find(); err != nil {
		return nil, ErrUnavailable
	}
	m := &Manager{events: make(chan Event, 32), keys: map[uintptr]winHotkey{}}
	w, err := winshell.Start(0, m.handle)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	m.w = w
	err = w.Call(ctx, func() error {
		for i, p := range ps {
			id := uintptr(i + 1)
			if r, _, e := procRegisterHotKey.Call(uintptr(w.HWND()), id, uintptr(p.mod), uintptr(p.vk)); r == 0 {
				if errors.Is(e, errorHotkeyAlreadyRegistered) {
					return fmt.Errorf("%w: %s", ErrInUse, winText(p.c))
				}
				return fmt.Errorf("hotkey: RegisterHotKey %s: %w", winText(p.c), e)
			}
			m.keys[id] = winHotkey{id: p.k.ID, vk: p.vk}
			m.bound = append(m.bound, Binding{ID: p.k.ID, Keys: winText(p.c)})
		}
		return nil
	})
	if err != nil {
		m.Close()
		return nil, err
	}
	return m, nil
}

// handle runs on the window's thread.
func (m *Manager) handle(msg uint32, wp, lp uintptr) (uintptr, bool) {
	switch msg {
	case wmHotkey:
		k, ok := m.keys[wp]
		if !ok || k.held {
			return 0, true
		}
		k.held = true
		m.keys[wp] = k
		m.send(Event{ID: k.id, Pressed: true, Time: time.Now()})
		// Windows reports no release: poll the key until it is up, so
		// push-to-talk works. The timer's ID is the hotkey's.
		win32.SetTimer(m.w.HWND(), wp, uint32(releasePoll/time.Millisecond))
		return 0, true
	case win32.WM_TIMER:
		k, ok := m.keys[wp]
		if !ok || !k.held {
			return 0, false
		}
		if win32.GetAsyncKeyState(int32(k.vk)) < 0 { // the high bit: down
			return 0, true // still down
		}
		// A release is never dropped (a push-to-talk key would stay
		// on): with Events full, the timer keeps running and the next
		// tick tries again.
		if !m.send(Event{ID: k.id, Pressed: false, Time: time.Now()}) {
			return 0, true
		}
		win32.KillTimer(m.w.HWND(), wp)
		k.held = false
		m.keys[wp] = k
		return 0, true
	}
	return 0, false
}

// send is non-blocking and done under m.mu, so Close cannot close the
// channel between the check and the send. It reports false when Events
// is full; after Close it reports true (there is nobody to tell).
func (m *Manager) send(ev Event) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return true
	}
	select {
	case m.events <- ev:
		return true
	default:
		return false
	}
}

// Bindings lists the registered hotkeys.
func (m *Manager) Bindings() []Binding { return m.bound }

// Events delivers presses and releases. It is closed by Close.
func (m *Manager) Events() <-chan Event { return m.events }

// Configure does nothing on Windows.
func (m *Manager) Configure(context.Context, string) error { return nil }

// HandleEvent does nothing on Windows, where hotkeys need no help from
// the program's event loop; it returns false.
func (m *Manager) HandleEvent(uintptr) bool { return false }

// Close unregisters the hotkeys and closes Events.
func (m *Manager) Close() error {
	m.mu.Lock()
	if m.closed {
		m.mu.Unlock()
		return nil
	}
	m.closed = true
	close(m.events)
	m.mu.Unlock()
	if m.w != nil {
		m.w.Close(func() {
			for id := range m.keys {
				procUnregisterHotKey.Call(uintptr(m.w.HWND()), id)
				win32.KillTimer(m.w.HWND(), id)
			}
		})
	}
	return nil
}
