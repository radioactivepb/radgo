//go:build unix && !darwin

package idle

import (
	"context"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

const (
	ssName   = "org.freedesktop.ScreenSaver"
	ssPath   = "/org/freedesktop/ScreenSaver"
	login    = "org.freedesktop.login1"
	session  = "/org/freedesktop/login1/session/auto"
	sessIfc  = "org.freedesktop.login1.Session"
	mutter   = "org.gnome.Mutter.IdleMonitor"
	mutterOb = "/org/gnome/Mutter/IdleMonitor/Core"
)

// Time returns how long the user has been idle.
func Time(ctx context.Context) (time.Duration, error) {
	var b buses
	defer b.close()
	return b.idleTime(ctx)
}

// Locked reports whether the screen is locked.
func Locked(ctx context.Context) (bool, error) {
	var b buses
	defer b.close()
	return b.locked(ctx)
}

func newSource() source { return &buses{} }

// buses holds the session and system bus clients for one caller, dialed
// when first needed and again only after the connection ended, so that
// Watch's polling does not open a connection per poll.
type buses struct{ sess, sys *dbus.Client }

func (b *buses) session() *dbus.Client { b.sess = redial(b.sess, dbus.SessionClient); return b.sess }
func (b *buses) system() *dbus.Client  { b.sys = redial(b.sys, dbus.SystemClient); return b.sys }

func redial(c *dbus.Client, dial func() (*dbus.Client, error)) *dbus.Client {
	if c != nil {
		select {
		case <-c.Done():
			c.Close()
		default:
			return c
		}
	}
	c, err := dial()
	if err != nil {
		return nil
	}
	return c
}

func (b *buses) close() {
	if b.sess != nil {
		b.sess.Close()
	}
	if b.sys != nil {
		b.sys.Close()
	}
}

func (b *buses) idleTime(ctx context.Context) (time.Duration, error) {
	if bus := b.session(); bus != nil {
		if vs, err := bus.Call(ctx, mutter, mutterOb, mutter, "GetIdletime", ""); err == nil && len(vs) == 1 {
			ms, _ := vs[0].(uint64)
			return time.Duration(ms) * time.Millisecond, nil
		}
		if vs, err := bus.Call(ctx, ssName, ssPath, ssName, "GetSessionIdleTime", ""); err == nil && len(vs) == 1 {
			s, _ := vs[0].(uint32)
			return time.Duration(s) * time.Second, nil
		}
	}
	if bus := b.system(); bus != nil {
		props, err := bus.GetAllProperties(ctx, login, session, sessIfc)
		if err == nil {
			if hint, _ := props["IdleHint"].(bool); !hint {
				return 0, nil
			}
			if since, ok := props["IdleSinceHint"].(uint64); ok && since > 0 {
				return max(0, time.Since(time.UnixMicro(int64(since)))), nil
			}
		}
	}
	return 0, ErrUnsupported
}

func (b *buses) locked(ctx context.Context) (bool, error) {
	if bus := b.session(); bus != nil {
		if vs, err := bus.Call(ctx, ssName, ssPath, ssName, "GetActive", ""); err == nil && len(vs) == 1 {
			l, _ := vs[0].(bool)
			return l, nil
		}
	}
	if bus := b.system(); bus != nil {
		if v, err := bus.GetProperty(ctx, login, session, sessIfc, "LockedHint"); err == nil {
			l, _ := v.(bool)
			return l, nil
		}
	}
	return false, ErrUnsupported
}

// lockEvents reports lock changes as the services announce them.
func lockEvents(ctx context.Context) (<-chan bool, func()) {
	ch := make(chan bool, 4)
	send := func(b bool) {
		select {
		case ch <- b:
		default:
		}
	}
	var stops []func()
	if bus, err := dbus.SessionClient(); err == nil {
		stop, err := bus.Subscribe(ctx, dbus.Match{Sender: ssName, Iface: ssName, Member: "ActiveChanged"}, func(m *dbus.Message) {
			if vs, err := m.Values(); err == nil && len(vs) == 1 {
				b, _ := vs[0].(bool)
				send(b)
			}
		})
		if err == nil {
			stops = append(stops, stop)
		}
		stops = append(stops, func() { bus.Close() })
	}
	if bus, err := dbus.SystemClient(); err == nil {
		// login1 emits Lock and Unlock from the session's real object
		// path (not .../session/auto), and for every session on the
		// machine: listen only on ours, and not at all if it is unknown.
		path := ownSessionPath(ctx, bus)
		for member, locked := range map[string]bool{"Lock": true, "Unlock": false} {
			if path == "" {
				break
			}
			locked := locked
			if stop, err := bus.Subscribe(ctx, dbus.Match{Sender: login, Path: path, Iface: sessIfc, Member: member}, func(*dbus.Message) { send(locked) }); err == nil {
				stops = append(stops, stop)
			}
		}
		stops = append(stops, func() { bus.Close() })
	}
	return ch, func() {
		for _, s := range stops {
			s()
		}
	}
}

// ownSessionPath returns the login1 object path of this process's session,
// or "" if it cannot be found.
func ownSessionPath(ctx context.Context, bus *dbus.Client) string {
	v, err := bus.GetProperty(ctx, login, session, sessIfc, "Id")
	id, _ := v.(string)
	if err != nil || id == "" {
		return ""
	}
	vs, err := bus.Call(ctx, login, "/org/freedesktop/login1", "org.freedesktop.login1.Manager", "GetSession", "s", id)
	if err != nil || len(vs) != 1 {
		return ""
	}
	p, _ := vs[0].(string)
	return p
}
