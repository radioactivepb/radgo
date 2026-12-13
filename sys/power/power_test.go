//go:build linux

package power

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
	"git.radon.win/radon/radlib-go/sys/dbus"
)

func writeSupply(t *testing.T, root, name, uevent string) {
	dir := filepath.Join(root, name)
	os.MkdirAll(dir, 0o755)
	if err := os.WriteFile(filepath.Join(dir, "uevent"), []byte(uevent), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestSysfs(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "AC", "POWER_SUPPLY_NAME=AC\nPOWER_SUPPLY_TYPE=Mains\nPOWER_SUPPLY_ONLINE=0\n")
	writeSupply(t, root, "BAT0", "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_STATUS=Discharging\nPOWER_SUPPLY_PRESENT=1\n"+
		"POWER_SUPPLY_ENERGY_FULL=50000000\nPOWER_SUPPLY_ENERGY_NOW=25000000\nPOWER_SUPPLY_POWER_NOW=10000000\nPOWER_SUPPLY_CAPACITY=50\n")
	writeSupply(t, root, "BAT1", "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_STATUS=Charging\n"+
		"POWER_SUPPLY_CHARGE_FULL=4000000\nPOWER_SUPPLY_CHARGE_NOW=3000000\nPOWER_SUPPLY_CURRENT_NOW=-2000000\n")
	writeSupply(t, root, "hidpp_battery_0", "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_SCOPE=Device\nPOWER_SUPPLY_CAPACITY=5\n")
	st, caps := readSysfs(root)
	combine(&st, caps)
	if !st.OnBattery || len(st.Batteries) != 2 {
		t.Fatalf("status %+v", st)
	}
	b0, b1 := st.Batteries[0], st.Batteries[1]
	if b0.Percent != 50 || b0.State != Discharging || b0.TimeToEmpty != 150*time.Minute {
		t.Errorf("BAT0 %+v", b0)
	}
	if b1.Percent != 75 || b1.State != Charging || b1.TimeToFull != 30*time.Minute {
		t.Errorf("BAT1 %+v", b1)
	}
	// Weighted by capacity: (50*50e6 + 75*4e6) / 54e6.
	if want := (50*50e6 + 75*4e6) / 54e6; st.Percent != want {
		t.Errorf("percent %v, want %v", st.Percent, want)
	}

	empty, _ := readSysfs(t.TempDir())
	combine(&empty, nil)
	if empty.OnBattery || empty.Percent != -1 {
		t.Errorf("desktop %+v", empty)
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

func TestLogind(t *testing.T) {
	startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	startBus(t, "DBUS_SESSION_BUS_ADDRESS") // with no screen saver
	sysfsRoot = t.TempDir()
	logind, err := dbus.SystemClient()
	if err != nil {
		t.Fatal(err)
	}
	defer logind.Close()
	held := make(chan *os.File, 1)
	logind.Export("/org/freedesktop/login1", "org.freedesktop.login1.Manager", &dbus.Interface{Methods: map[string]dbus.Method{
		"Inhibit": {In: "ssss", Out: "h", Call: func(_ *dbus.Message, a []any) ([]any, error) {
			if a[0] != "sleep" || a[2] != "Backing up" || a[3] != "block" {
				t.Errorf("Inhibit%v", a)
			}
			r, w, _ := os.Pipe()
			held <- r
			return []any{w}, nil
		}},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	logind.RequestName(ctx, "org.freedesktop.login1", dbus.NameFlagDoNotQueue)

	release, err := Inhibit(ctx, InhibitSleep, "Backing up")
	if err != nil {
		t.Fatal(err)
	}
	r := <-held
	release()
	// The inhibitor ends when the client closes its descriptor: the
	// pipe's read end sees EOF.
	done := make(chan bool)
	go func() { io.ReadAll(r); done <- true }()
	select {
	case <-done:
	case <-time.After(testutil.Scale(5 * time.Second)):
		t.Fatal("inhibitor still held")
	}

	events, err := Watch(ctx, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // let Watch subscribe
	logind.Emit("/org/freedesktop/login1", "org.freedesktop.login1.Manager", "PrepareForSleep", "b", true)
	logind.Emit("/org/freedesktop/login1", "org.freedesktop.login1.Manager", "PrepareForSleep", "b", false)
	for _, want := range []EventKind{Sleeping, Resumed} {
		select {
		case ev := <-events:
			if ev.Kind != want {
				t.Errorf("event %v, want %v", ev.Kind, want)
			}
		case <-time.After(testutil.Scale(5 * time.Second)):
			t.Fatal("no event")
		}
	}
}

func TestScreenSaverInhibit(t *testing.T) {
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	ss, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	un := make(chan uint32, 1)
	ss.Export("/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver", &dbus.Interface{Methods: map[string]dbus.Method{
		"Inhibit":   {In: "ss", Out: "u", Call: func(*dbus.Message, []any) ([]any, error) { return []any{uint32(77)}, nil }},
		"UnInhibit": {In: "u", Call: func(_ *dbus.Message, a []any) ([]any, error) { un <- a[0].(uint32); return nil, nil }},
	}})
	ss.RequestName(context.Background(), "org.freedesktop.ScreenSaver", dbus.NameFlagDoNotQueue)
	release, err := Inhibit(context.Background(), InhibitIdle, "Playing a video")
	if err != nil {
		t.Fatal(err)
	}
	release()
	if c := <-un; c != 77 {
		t.Errorf("cookie %d", c)
	}
}
