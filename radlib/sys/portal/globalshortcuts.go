//go:build unix

package portal

import (
	"context"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const ifGlobalShortcuts = "org.freedesktop.portal.GlobalShortcuts"

// Shortcut is a global shortcut a program asks for. The user (or the
// desktop) decides the actual key: PreferredTrigger is only a
// suggestion, in the XDG shortcuts format ("CTRL+ALT+n", "LOGO+space").
type Shortcut struct {
	ID               string
	Description      string
	PreferredTrigger string
	// TriggerDescription is filled in from the portal: how the bound
	// keys read to the user ("Ctrl+Alt+N"), or empty if unbound.
	TriggerDescription string
}

// ShortcutEvent reports a global shortcut being pressed or released.
type ShortcutEvent struct {
	ID      string
	Pressed bool // false on release
	Time    time.Time
	Token   string // activation token, when the portal sends one
}

// GlobalShortcuts is a session of the GlobalShortcuts portal: shortcuts
// that work while other programs have the keyboard focus.
type GlobalShortcuts struct {
	*Session
	events chan ShortcutEvent
}

// GlobalShortcuts starts a global shortcuts session. Bind then asks for
// the shortcuts; Events reports them.
func (p *Portal) GlobalShortcuts(ctx context.Context) (*GlobalShortcuts, error) {
	if _, err := p.Version(ctx, ifGlobalShortcuts); err != nil {
		return nil, err
	}
	s, err := p.createSession(ctx, ifGlobalShortcuts, nil)
	if err != nil {
		return nil, err
	}
	g := &GlobalShortcuts{Session: s, events: make(chan ShortcutEvent, 32)}
	for member, pressed := range map[string]bool{"Activated": true, "Deactivated": false} {
		pressed := pressed
		stop, err := p.subscribe(ifGlobalShortcuts, member, func(m *dbus.Message) {
			vs, err := m.Values()
			if err != nil || len(vs) < 3 {
				return
			}
			if h, _ := vs[0].(string); h != s.Handle {
				return
			}
			id, _ := vs[1].(string)
			ts, _ := vs[2].(uint64)
			ev := ShortcutEvent{ID: id, Pressed: pressed, Time: time.UnixMilli(int64(ts))}
			if len(vs) > 3 {
				if o, ok := vs[3].(map[string]any); ok {
					ev.Token, _ = o["activation_token"].(string)
				}
			}
			select {
			case g.events <- ev:
			default: // the program isn't reading; drop
			}
		})
		if err != nil {
			s.Close()
			return nil, err
		}
		s.stops = append(s.stops, stop)
	}
	return g, nil
}

// Events delivers presses and releases of bound shortcuts. Events are
// dropped while its 32-entry buffer is full.
func (g *GlobalShortcuts) Events() <-chan ShortcutEvent { return g.events }

func shortcutsArg(list []Shortcut) []any {
	out := []any{}
	for _, s := range list {
		o := map[string]any{"description": s.Description}
		if s.PreferredTrigger != "" {
			o["preferred_trigger"] = s.PreferredTrigger
		}
		out = append(out, []any{s.ID, o})
	}
	return out
}

func shortcutsResult(res map[string]any) []Shortcut {
	var out []Shortcut
	list, _ := res["shortcuts"].([]any)
	for _, e := range list {
		f, ok := e.([]any)
		if !ok || len(f) != 2 {
			continue
		}
		id, _ := f[0].(string)
		o, _ := f[1].(map[string]any)
		s := Shortcut{ID: id}
		s.Description, _ = o["description"].(string)
		s.TriggerDescription, _ = o["trigger_description"].(string)
		out = append(out, s)
	}
	return out
}

// Bind asks for the shortcuts. The desktop may show a dialog where the
// user confirms or changes the keys; the result lists what was bound.
// parent identifies the program's window, as FileOptions.Parent does.
func (g *GlobalShortcuts) Bind(ctx context.Context, parent string, shortcuts []Shortcut) ([]Shortcut, error) {
	res, err := g.p.request(ctx, ifGlobalShortcuts, "BindShortcuts", "oa(sa{sv})sa{sv}", map[string]any{},
		g.Handle, shortcutsArg(shortcuts), parent)
	if err != nil {
		return nil, err
	}
	return shortcutsResult(res), nil
}

// List returns the session's bound shortcuts.
func (g *GlobalShortcuts) List(ctx context.Context) ([]Shortcut, error) {
	res, err := g.p.request(ctx, ifGlobalShortcuts, "ListShortcuts", "oa{sv}", map[string]any{}, g.Handle)
	if err != nil {
		return nil, err
	}
	return shortcutsResult(res), nil
}

// Configure opens the desktop's settings for the session's shortcuts
// (GlobalShortcuts version 2).
func (g *GlobalShortcuts) Configure(ctx context.Context, parent string) error {
	_, err := g.p.call(ctx, busName, objPath, ifGlobalShortcuts, "ConfigureShortcuts", "osa{sv}", g.Handle, parent, map[string]any{})
	return err
}
