//go:build unix && !darwin

package idle

import (
	"context"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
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
	if bus, err := dbus.SessionClient(); err == nil {
		defer bus.Close()
		if vs, err := bus.Call(ctx, mutter, mutterOb, mutter, "GetIdletime", ""); err == nil {
			ms, _ := vs[0].(uint64)
			return time.Duration(ms) * time.Millisecond, nil
		}
		if vs, err := bus.Call(ctx, ssName, ssPath, ssName, "GetSessionIdleTime", ""); err == nil {
			s, _ := vs[0].(uint32)
			return time.Duration(s) * time.Second, nil
		}
	}
	if bus, err := dbus.SystemClient(); err == nil {
		defer bus.Close()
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

// Locked reports whether the screen is locked.
func Locked(ctx context.Context) (bool, error) {
	if bus, err := dbus.SessionClient(); err == nil {
		defer bus.Close()
		if vs, err := bus.Call(ctx, ssName, ssPath, ssName, "GetActive", ""); err == nil {
			b, _ := vs[0].(bool)
			return b, nil
		}
	}
	if bus, err := dbus.SystemClient(); err == nil {
		defer bus.Close()
		if v, err := bus.GetProperty(ctx, login, session, sessIfc, "LockedHint"); err == nil {
			b, _ := v.(bool)
			return b, nil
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
		for member, locked := range map[string]bool{"Lock": true, "Unlock": false} {
			locked := locked
			if stop, err := bus.Subscribe(ctx, dbus.Match{Sender: login, Iface: sessIfc, Member: member}, func(*dbus.Message) { send(locked) }); err == nil {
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
