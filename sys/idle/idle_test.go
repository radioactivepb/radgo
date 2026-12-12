//go:build unix && !darwin

package idle

import (
	"context"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
	"git.radon.win/radon/radlib-go/sys/dbus"
)

func startBus(t *testing.T, env string) *dbus.Client {
	t.Helper()
	if _, err := exec.LookPath("dbus-daemon"); err != nil {
		t.Skip("no dbus-daemon")
	}
	// The stock session configuration creates $XDG_RUNTIME_DIR/dbus-1, and
	// GLib tools on the bus may create $XDG_RUNTIME_DIR/dconf: keep both in
	// the test's own directory (#172).
	rt := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", rt)
	sock := filepath.Join(rt, "bus")
	daemon := exec.Command("dbus-daemon", "--session", "--nofork", "--address=unix:path="+sock)
	if err := daemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { daemon.Process.Kill(); daemon.Wait() })
	t.Setenv(env, "unix:path="+sock)
	for i := 0; ; i++ {
		if c, err := dbus.DialAddr("unix", sock); err == nil {
			bus := dbus.NewClient(c)
			t.Cleanup(func() { bus.Close() })
			return bus
		}
		if i == 100 {
			t.Fatal("dbus-daemon didn't come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestScreenSaver(t *testing.T) {
	ss := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	var idleSecs atomic.Uint32
	var active atomic.Bool
	ss.Export(ssPath, ssName, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetSessionIdleTime": {Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{idleSecs.Load()}, nil }},
		"GetActive":          {Out: "b", Call: func(*dbus.Message, []any) ([]any, error) { return []any{active.Load()}, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	ss.RequestName(ctx, ssName, dbus.NameFlagDoNotQueue)
	idleSecs.Store(42)
	if d, err := Time(ctx); err != nil || d != 42*time.Second {
		t.Errorf("Time %v %v", d, err)
	}
	if l, err := Locked(ctx); err != nil || l {
		t.Errorf("Locked %v %v", l, err)
	}

	idleSecs.Store(0)
	events, err := Watch(ctx, 10*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(want Event) {
		t.Helper()
		select {
		case ev := <-events:
			if ev.Idle != want.Idle || ev.Locked != want.Locked {
				t.Errorf("event %+v, want %+v", ev, want)
			}
		case <-time.After(testutil.Scale(8 * time.Second)):
			t.Fatalf("no event, want %+v", want)
		}
	}
	expect(Event{})
	time.Sleep(100 * time.Millisecond)
	active.Store(true)
	ss.Emit(ssPath, ssName, "ActiveChanged", "b", true)
	expect(Event{Locked: true})
	idleSecs.Store(15)
	expect(Event{Idle: true, Locked: true}) // found by polling
}

func TestMutterFirst(t *testing.T) {
	bus := startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	bus.Export(mutterOb, mutter, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetIdletime": {Out: "t", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint64(1500)}, nil }},
	}})
	bus.RequestName(context.Background(), mutter, dbus.NameFlagDoNotQueue)
	if d, err := Time(context.Background()); err != nil || d != 1500*time.Millisecond {
		t.Errorf("Time %v %v", d, err)
	}
}

func TestLogind(t *testing.T) {
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	sys := startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	since := uint64(time.Now().Add(-time.Minute).UnixMicro())
	sys.Export(session, sessIfc, &dbus.Interface{Props: map[string]dbus.Prop{
		"IdleHint":      {Sig: "b", Get: func() any { return true }},
		"IdleSinceHint": {Sig: "t", Get: func() any { return since }},
		"LockedHint":    {Sig: "b", Get: func() any { return true }},
	}})
	sys.RequestName(context.Background(), login, dbus.NameFlagDoNotQueue)
	if d, err := Time(context.Background()); err != nil || d < time.Minute || d > 2*time.Minute {
		t.Errorf("Time %v %v", d, err)
	}
	if l, err := Locked(context.Background()); err != nil || !l {
		t.Errorf("Locked %v %v", l, err)
	}
}

func TestNothing(t *testing.T) {
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	if _, err := Time(context.Background()); err != ErrUnsupported {
		t.Errorf("Time: %v", err)
	}
	if _, err := Watch(context.Background(), time.Minute); err == nil {
		t.Error("Watch without sources")
	}
}
