//go:build linux

package netmon

import (
	"context"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

func TestDefaultRoute(t *testing.T) {
	old := linkRunning
	t.Cleanup(func() { linkRunning = old })
	down := map[string]bool{}
	linkRunning = func(name string) bool { return !down[name] }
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
	// A cable out: the kernel keeps the route.
	write("eth0\t00000000\t0102A8C0\t0003\t0\t0\t100\t00000000\n", zero+" 00 "+zero+" 00 fe800000000000000000000000000001 00000400 00000001 00000000 00000003 wlan0\n")
	down["eth0"] = true
	if !hasDefaultRoute(proc) {
		t.Error("IPv6 default beside a dead IPv4 one missed")
	}
	down["wlan0"] = true
	if hasDefaultRoute(proc) {
		t.Error("routes of interfaces without a link taken for defaults")
	}
	down = map[string]bool{}
	write("", zero+" 00 "+zero+" 00 "+zero+" ffffffff 00000001 00000000 00200200 lo\n")
	if hasDefaultRoute(proc) {
		t.Error("loopback reject route taken for default")
	}
}

// startBus runs a private bus for the test, one that starts no services
// (#187), and points env at it.
func startBus(t *testing.T, env string) {
	t.Helper()
	testutil.StartBus(t, env)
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

// The pairs of State and Connectivity that NetworkManager 1.46.0 gave,
// and what GLib's network monitor (and so the portal) said at the same
// moment.
func TestNetworkManagerStates(t *testing.T) {
	startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	bus, err := dbus.SystemClient()
	if err != nil {
		t.Fatal(err)
	}
	defer bus.Close()
	var state, conn, metered atomic.Uint32
	bus.Export(nmPath, nmIface, &dbus.Interface{Props: map[string]dbus.Prop{
		"State":        {Sig: "u", Get: func() any { return state.Load() }},
		"Connectivity": {Sig: "u", Get: func() any { return conn.Load() }},
		"Metered":      {Sig: "u", Get: func() any { return metered.Load() }},
	}})
	bus.RequestName(context.Background(), nmName, dbus.NameFlagDoNotQueue)
	for _, c := range []struct {
		name                 string
		state, conn, metered uint32
		want                 Status
	}{
		{"nothing connected", 20, 1, 0, Status{Connectivity: None}},
		{"address, no gateway", 50, 3, 4, Status{Connectivity: Local}},
		{"online", 70, 4, 4, Status{Online: true, Connectivity: Full}},
		{"captive portal", 60, 2, 4, Status{Online: true, Connectivity: Portal}},
		{"check's server gone", 60, 3, 4, Status{Online: true, Connectivity: Limited}},
		{"cable just pulled", 60, 1, 4, Status{Online: true, Connectivity: Limited}},
		{"marked metered", 70, 4, 1, Status{Online: true, Connectivity: Full, Metered: true}},
	} {
		state.Store(c.state)
		conn.Store(c.conn)
		metered.Store(c.metered)
		src := &nmSource{bus: bus}
		if st, err := src.status(context.Background()); err != nil || st != c.want {
			t.Errorf("%s: %+v %v, want %+v", c.name, st, err, c.want)
		}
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
