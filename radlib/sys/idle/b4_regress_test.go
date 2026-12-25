//go:build unix && !darwin

package idle

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// Only this session's lock counts: logind's objects for other sessions
// (another user's, a greeter's) send the same signals. And logind's Lock
// signal only asks a locker to act, so the lock is reported when
// LockedHint says so: taking the signal for the state reported locked,
// unlocked and locked again while KDE was still putting its locker up.
// The screen saver service answers as GNOME's does (no GetActive).
func TestB4WatchOtherSessionLock(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	sys := startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint32(0)}, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
	defer cancel()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	var locked atomic.Bool
	sys.Export(session, sessIfc, &dbus.Interface{Props: map[string]dbus.Prop{
		"Id":         {Sig: "s", Get: func() any { return "c1" }},
		"LockedHint": {Sig: "b", Get: func() any { return locked.Load() }},
	}})
	sys.Export("/org/freedesktop/login1", "org.freedesktop.login1.Manager", &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSession": {In: "s", Out: "o", Call: func(*dbus.Message, []any) ([]any, error) { return []any{"/org/freedesktop/login1/session/c1"}, nil }},
	}})
	sys.RequestName(ctx, login, dbus.NameFlagDoNotQueue)

	// A threshold of an hour polls every 5 seconds: what comes sooner
	// comes of a signal.
	events, err := Watch(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	quiet := func(what string) {
		t.Helper()
		select {
		case ev := <-events:
			t.Errorf("%s: event %+v", what, ev)
		case <-time.After(time.Second):
		}
	}
	select {
	case ev := <-events:
		if ev.Locked {
			t.Fatalf("first event %+v", ev)
		}
	case <-time.After(testutil.Scale(8 * time.Second)):
		t.Fatal("no first event")
	}
	time.Sleep(200 * time.Millisecond) // let the subscriptions settle
	sys.Emit("/org/freedesktop/login1/session/c99", sessIfc, "Lock", "")
	sys.EmitPropertiesChanged("/org/freedesktop/login1/session/c99", sessIfc, map[string]any{"LockedHint": true}, nil)
	quiet("another session's lock")
	sys.Emit("/org/freedesktop/login1/session/c1", sessIfc, "Lock", "")
	quiet("a request to lock, not yet acted on")
	locked.Store(true)
	sys.EmitPropertiesChanged("/org/freedesktop/login1/session/c1", sessIfc, map[string]any{"LockedHint": true}, nil)
	select {
	case ev := <-events:
		if !ev.Locked {
			t.Errorf("got %+v after our session's LockedHint", ev)
		}
	case <-time.After(testutil.ScaleMax(2*time.Second, 4*time.Second)):
		t.Error("no event after our session's LockedHint changed")
	}
}
