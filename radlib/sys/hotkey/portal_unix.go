//go:build unix && !darwin

package hotkey

import (
	"context"
	"errors"
	"sync"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/portal"
)

// Manager holds registered hotkeys. Close unregisters them.
type Manager struct {
	p      *portal.Portal
	gs     *portal.GlobalShortcuts
	events chan Event
	bound  []Binding
	once   sync.Once
	done   chan struct{}
}

// Binding is a hotkey as the desktop bound it.
type Binding struct {
	ID string
	// Keys describes the bound keys for showing to the user, in the
	// desktop's words ("Ctrl+Alt+T"); empty if the user left it unbound.
	Keys string
}

// Register asks for the hotkeys. On Linux the desktop may show a dialog
// first, so this can take until the user answers; Bindings then lists
// what was bound. o may be nil.
func Register(ctx context.Context, o *Options, keys ...Hotkey) (*Manager, error) {
	var parent string
	if o != nil {
		parent = o.Parent
	}
	list := make([]portal.Shortcut, 0, len(keys))
	for _, k := range keys {
		s := portal.Shortcut{ID: k.ID, Description: k.Description}
		if k.Keys != "" {
			c, err := parse(k.Keys)
			if err != nil {
				return nil, err
			}
			s.PreferredTrigger = c.xdg()
		}
		list = append(list, s)
	}
	// A bus that accepts and never answers is given 2 seconds, as before.
	cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	p, err := portal.Open(cctx)
	cancel()
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrUnavailable
	}
	gs, err := p.GlobalShortcuts(ctx)
	if err != nil {
		p.Close()
		if errors.Is(err, portal.ErrUnavailable) {
			return nil, ErrUnavailable
		}
		return nil, err
	}
	bound, err := gs.Bind(ctx, parent, list)
	if err != nil {
		gs.Close()
		p.Close()
		return nil, err
	}
	m := &Manager{p: p, gs: gs, events: make(chan Event, 32), done: make(chan struct{})}
	for _, b := range bound {
		m.bound = append(m.bound, Binding{ID: b.ID, Keys: b.TriggerDescription})
	}
	go m.forward()
	return m, nil
}

func (m *Manager) forward() {
	defer close(m.events)
	for {
		select {
		case ev := <-m.gs.Events():
			select {
			case m.events <- Event{ID: ev.ID, Pressed: ev.Pressed, Time: ev.Time, ActivationToken: ev.Token}:
			default:
			}
		case <-m.done:
			return
		}
	}
}

// Bindings lists the hotkeys as the desktop bound them.
func (m *Manager) Bindings() []Binding { return m.bound }

// Events delivers presses and releases. It is closed by Close. Events
// are dropped while its 32-entry buffer is full.
func (m *Manager) Events() <-chan Event { return m.events }

// Configure opens the desktop's settings for these hotkeys, where the
// user can change the keys (KDE; other desktops may not offer it).
func (m *Manager) Configure(ctx context.Context, parent string) error {
	return m.gs.Configure(ctx, parent)
}

// HandleEvent does nothing on Linux; see the macOS documentation.
func (m *Manager) HandleEvent(uintptr) bool { return false }

// Close unregisters the hotkeys.
func (m *Manager) Close() error {
	m.once.Do(func() {
		close(m.done)
		m.gs.Close()
		m.p.Close()
	})
	return nil
}
