//go:build unix && !darwin

package idle

import (
	"context"
	"errors"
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

func newSource(threshold time.Duration) source {
	return &buses{threshold: threshold, changed: make(chan struct{}, 1)}
}

// buses holds the session and system bus clients for one caller, dialed
// when first needed and again only after the connection ended, so that
// Watch's polling does not open a connection per poll. For Watch it also
// holds the compositor's idle notification.
type buses struct {
	sess, sys *dbus.Client

	threshold time.Duration // Watch's; 0 in Time and Locked
	changed   chan struct{}
	wl        *waylandIdle
	noWayland bool      // the compositor has no idle notifications
	dialed    time.Time // when the compositor was last dialed
}

// waylandRedial is the least time between two connections to the
// compositor, so that one which keeps dropping them is not hammered.
const waylandRedial = 5 * time.Second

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
	if b.wl != nil {
		b.wl.close()
	}
	if b.sess != nil {
		b.sess.Close()
	}
	if b.sys != nil {
		b.sys.Close()
	}
}

// changes returns a channel that receives when the idle or lock state
// may have changed: the compositor's idle notification, and logind's
// LockedHint.
func (b *buses) changes(ctx context.Context) (<-chan struct{}, func()) {
	stop := func() {}
	if bus := b.system(); bus != nil {
		// Only our session's object; the signals of every session on the
		// machine come by here.
		if path := ownSessionPath(ctx, bus); path != "" {
			if s, err := bus.Subscribe(ctx, dbus.Match{Sender: login, Path: path,
				Iface: "org.freedesktop.DBus.Properties", Member: "PropertiesChanged", Arg0: sessIfc},
				func(*dbus.Message) {
					select {
					case b.changed <- struct{}{}:
					default:
					}
				}); err == nil {
				stop = s
			}
		}
	}
	return b.changed, stop
}

// compositor returns the idle time as the Wayland compositor's
// notification gives it, and false where there is none.
func (b *buses) compositor(ctx context.Context) (time.Duration, bool) {
	if b.threshold <= 0 || b.noWayland {
		return 0, false
	}
	if b.wl != nil {
		past, idle, ok := b.wl.state()
		if ok {
			if !idle {
				return 0, true
			}
			return b.threshold + past, true
		}
		b.wl = nil // the compositor went away: connect again
	}
	if time.Since(b.dialed) < waylandRedial {
		return 0, false // a later poll connects
	}
	b.dialed = time.Now()
	wl, err := dialWaylandIdle(ctx, b.threshold, b.changed)
	if err != nil {
		b.noWayland = errors.Is(err, ErrUnsupported)
		return 0, false
	}
	b.wl = wl
	past, idle, _ := wl.state()
	if !idle {
		return 0, true
	}
	return b.threshold + past, true
}

func (b *buses) idleTime(ctx context.Context) (time.Duration, error) {
	bus := b.session()
	if bus != nil {
		if vs, err := bus.Call(ctx, mutter, mutterOb, mutter, "GetIdletime", ""); err == nil && len(vs) == 1 {
			ms, _ := vs[0].(uint64)
			return time.Duration(ms) * time.Millisecond, nil
		}
	}
	// Under Wayland the compositor knows best, and on most desktops it is
	// the only one that knows.
	if d, ok := b.compositor(ctx); ok {
		return d, nil
	}
	if bus != nil {
		if vs, err := bus.Call(ctx, ssName, ssPath, ssName, "GetSessionIdleTime", ""); err == nil && len(vs) == 1 {
			n, _ := vs[0].(uint32)
			unit := time.Second
			if kdeScreenSaver(ctx, bus) {
				// KDE (on X11; under Wayland it answers NotSupported)
				// counts in milliseconds, against the interface's own
				// seconds.
				unit = time.Millisecond
			}
			return time.Duration(n) * unit, nil
		}
	}
	if bus := b.system(); bus != nil {
		props, err := bus.GetAllProperties(ctx, login, session, sessIfc)
		if err == nil {
			return hintIdle(props)
		}
	}
	return 0, ErrUnsupported
}

// kdeScreenSaver reports whether KDE's screen locker is the screen saver
// service: it owns org.kde.screensaver too.
func kdeScreenSaver(ctx context.Context, bus *dbus.Client) bool {
	owner := func(name string) string {
		vs, err := bus.Call(ctx, "org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "GetNameOwner", "s", name)
		if err != nil || len(vs) != 1 {
			return ""
		}
		s, _ := vs[0].(string)
		return s
	}
	kde := owner("org.kde.screensaver")
	return kde != "" && kde == owner(ssName)
}

// hintIdle reads the idle time from a logind session's properties. A
// graphical session's hint is what its desktop last set: a session whose
// desktop never set it (IdleSinceHint 0) says nothing, which is not the
// same as a user who is there. A terminal's session gets the time of the
// terminal's last input.
func hintIdle(props map[string]any) (time.Duration, error) {
	since, _ := props["IdleSinceHint"].(uint64)
	if since == 0 {
		return 0, ErrUnsupported
	}
	hint, _ := props["IdleHint"].(bool)
	if kind, _ := props["Type"].(string); !hint && kind != "tty" {
		return 0, nil
	}
	return max(0, time.Since(time.UnixMicro(int64(since)))), nil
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

// lockEvents reports lock changes as the screen saver service announces
// them. logind's Lock and Unlock signals ask a locker to act and say
// nothing about the screen; what it did shows in LockedHint (changes).
func lockEvents(ctx context.Context) (<-chan bool, func()) {
	bus, err := dbus.SessionClient()
	if err != nil {
		return nil, func() {}
	}
	ch := make(chan bool, 4)
	stop, err := bus.Subscribe(ctx, dbus.Match{Sender: ssName, Iface: ssName, Member: "ActiveChanged"}, func(m *dbus.Message) {
		if vs, err := m.Values(); err == nil && len(vs) == 1 {
			b, _ := vs[0].(bool)
			select {
			case ch <- b:
			default:
			}
		}
	})
	if err != nil {
		bus.Close()
		return nil, func() {}
	}
	return ch, func() { stop(); bus.Close() }
}

// ownSessionPath returns the login1 object path of this process's session,
// or "" if it cannot be found. For a program outside a session's own
// processes (started by systemd's user manager, as GNOME and KDE start
// applications) logind's "auto" is the user's graphical session.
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
