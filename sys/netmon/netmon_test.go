//go:build linux

package netmon

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
	"git.radon.win/radon/radlib-go/sys/dbus"
)

func TestDefaultRoute(t *testing.T) {
	proc := t.TempDir()
	os.MkdirAll(proc+"/net", 0o755)
	write := func(v4, v6 string) {
		os.WriteFile(proc+"/net/route", []byte("Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\n"+v4), 0o644)
		os.WriteFile(proc+"/net/ipv6_route", []byte(v6), 0o644)
	}
	write("eth0\t0002A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\n", "")
	if hasDefaultRoute(proc) {
		t.Error("subnet route taken for default")
	}
	write("eth0\t00000000\t0102A8C0\t0003\t0\t0\t100\t00000000\n", "")
	if !hasDefaultRoute(proc) {
		t.Error("IPv4 default missed")
	}
	zero := "00000000000000000000000000000000"
	write("", zero+" 00 "+zero+" 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 wlan0\n")
	if !hasDefaultRoute(proc) {
		t.Error("IPv6 default missed")
	}
	write("", zero+" 00 "+zero+" 00 "+zero+" ffffffff 00000001 00000000 00200200 lo\n")
	if hasDefaultRoute(proc) {
		t.Error("loopback reject route taken for default")
	}
}

func startBus(t *testing.T, env string) {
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
			c.Close()
			return
		}
		if i == 100 {
			t.Fatal("dbus-daemon didn't come up")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func next(t *testing.T, m *Monitor) Status {
	t.Helper()
	select {
	case st := <-m.Changes():
		return st
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("no change")
	}
	return Status{}
}

func TestPortal(t *testing.T) {
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	bus, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	var mu sync.Mutex // status is read on the bus goroutine
	status := map[string]any{"available": true, "metered": false, "connectivity": uint32(4)}
	const path, iface = "/org/freedesktop/portal/desktop", "org.freedesktop.portal.NetworkMonitor"
	bus.Export(path, iface, &dbus.Interface{Methods: map[string]dbus.Method{
		"GetStatus": {Out: "a{sv}", Call: func(*dbus.Message, []any) ([]any, error) {
			mu.Lock()
			defer mu.Unlock()
			return []any{status}, nil
		}},
	}})
	bus.RequestName(context.Background(), "org.freedesktop.portal.Desktop", dbus.NameFlagDoNotQueue)
	m, err := New(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if st := m.Status(); st != (Status{Online: true, Connectivity: Full}) {
		t.Errorf("status %+v", st)
	}
	mu.Lock()
	status = map[string]any{"available": true, "metered": true, "connectivity": uint32(3)}
	mu.Unlock()
	bus.Emit(path, iface, "changed", "")
	if st := next(t, m); st != (Status{Online: true, Connectivity: Portal, Metered: true}) {
		t.Errorf("changed %+v", st)
	}
}

func TestNetworkManager(t *testing.T) {
	startBus(t, "DBUS_SESSION_BUS_ADDRESS") // no portal
	startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	bus, err := dbus.SystemClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	var state, conn atomic.Uint32 // read on the bus goroutine
	state.Store(70)
	conn.Store(4)
	bus.Export(nmPath, nmIface, &dbus.Interface{Props: map[string]dbus.Prop{
		"State":        {Sig: "u", Get: func() any { return state.Load() }},
		"Connectivity": {Sig: "u", Get: func() any { return conn.Load() }},
		"Metered":      {Sig: "u", Get: func() any { return uint32(4) }},
	}})
	bus.RequestName(context.Background(), nmName, dbus.NameFlagDoNotQueue)
	m, err := New(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if st := m.Status(); st != (Status{Online: true, Connectivity: Full}) {
		t.Errorf("status %+v", st)
	}
	state.Store(20)
	conn.Store(1)
	bus.EmitPropertiesChanged(nmPath, nmIface, map[string]any{"State": uint32(20)}, nil)
	if st := next(t, m); st != (Status{Connectivity: None}) {
		t.Errorf("offline %+v", st)
	}
}

func TestRouteSource(t *testing.T) {
	t.Setenv("DBUS_SESSION_BUS_ADDRESS", "unix:path=/nonexistent")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	m, err := New(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, ok := m.src.(*routeSource); !ok {
		t.Fatalf("source %T", m.src)
	}
	t.Logf("this machine: %+v", m.Status())
}
