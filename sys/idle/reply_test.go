//go:build unix && !darwin

package idle

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
)

// A screen saver service whose methods answer with an empty body (a void
// method, as a stub or another implementation may) must not panic Time or
// Locked; they fall through to the next source.
func TestEmptyReply(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	void := dbus.Method{Call: func(*dbus.Message, []any) ([]any, error) { return nil, nil }}
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetActive": void, "GetSessionIdleTime": void,
	}})
	ss.Export(mutterOb, mutter, &dbus.Interface{Methods: map[string]dbus.Method{"GetIdletime": void}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	for _, n := range []string{ssName, mutter} {
		if _, err := ss.RequestName(ctx, n, dbus.NameFlagDoNotQueue); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := Locked(ctx); err != ErrUnsupported {
		t.Errorf("Locked: %v, want ErrUnsupported", err)
	}
	if _, err := Time(ctx); err != ErrUnsupported {
		t.Errorf("Time: %v, want ErrUnsupported", err)
	}
}

// Watch keeps its bus connection between polls instead of dialing the
// bus for every Time and Locked call.
func TestWatchReusesConnection(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	polled := make(chan struct{}, 100)
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) {
			select {
			case polled <- struct{}{}:
			default:
			}
			return []any{uint32(0)}, nil
		}},
		"GetActive": {Out: "b", Call: func(*dbus.Message, []any) ([]any, error) { return []any{false}, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var conns atomic.Int32
	if _, err := ss.Subscribe(ctx, dbus.Match{Sender: "org.freedesktop.DBus", Iface: "org.freedesktop.DBus", Member: "NameOwnerChanged"}, func(m *dbus.Message) {
		if vs, _ := m.Values(); len(vs) == 3 && vs[1] == "" { // a name appeared
			if n, _ := vs[0].(string); len(n) > 0 && n[0] == ':' {
				conns.Add(1)
			}
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	wctx, wcancel := context.WithCancel(ctx)
	if _, err := Watch(wctx, time.Second); err != nil {
		t.Fatal(err)
	}
	// The first check in Watch, the first in its goroutine, then 3 polls.
	for range 5 {
		select {
		case <-polled:
		case <-ctx.Done():
			t.Fatal("Watch stopped polling")
		}
	}
	wcancel()
	// A round trip on ss makes sure the bus has sent it every
	// NameOwnerChanged signal from before.
	if _, err := ss.NameHasOwner(ctx, ssName); err != nil {
		t.Fatal(err)
	}
	// One connection for the polls and one for lockEvents' subscription.
	if n := conns.Load(); n > 2 {
		t.Errorf("Watch opened %d bus connections in 5 polls, want at most 2", n)
	}
}
