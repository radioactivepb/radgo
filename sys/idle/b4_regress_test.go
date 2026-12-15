//go:build unix && !darwin

package idle

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

// lockEvents subscribes to login1 Session.Lock/Unlock with no Path, so a
// Lock signal for any session on the machine (another user's, a greeter's)
// is reported by Watch as this session locking.
func TestB4WatchOtherSessionLock(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	sys := startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint32(0)}, nil }},
		"GetActive":          {Out: "b", Call: func(*dbus.Message, []any) ([]any, error) { return []any{false}, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(20*time.Second, 80*time.Second))
	defer cancel()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	sys.Export(session, sessIfc, &dbus.Interface{Props: map[string]dbus.Prop{
		"Id": {Sig: "s", Get: func() any { return "c1" }},
	}})
	sys.Export("/org/freedesktop/login1", "org.freedesktop.login1.Manager", &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSession": {In: "s", Out: "o", Call: func(*dbus.Message, []any) ([]any, error) { return []any{"/org/freedesktop/login1/session/c1"}, nil }},
	}})
	sys.RequestName(ctx, login, dbus.NameFlagDoNotQueue)

	events, err := Watch(ctx, time.Hour)
	if err != nil {
		t.Fatal(err)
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
	// Another session (not ours) is locked.
	sys.Emit("/org/freedesktop/login1/session/c99", sessIfc, "Lock", "")
	select {
	case ev := <-events:
		if ev.Locked {
			t.Errorf("Watch reported %+v after another session's Lock; this session's screen saver says unlocked", ev)
		}
	case <-time.After(time.Second):
	}
	// Our own session is locked.
	sys.Emit("/org/freedesktop/login1/session/c1", sessIfc, "Lock", "")
	select {
	case ev := <-events:
		if !ev.Locked {
			t.Errorf("got %+v after our session's Lock", ev)
		}
	case <-time.After(testutil.Scale(8 * time.Second)):
		t.Error("no event after our session's Lock")
	}
}
