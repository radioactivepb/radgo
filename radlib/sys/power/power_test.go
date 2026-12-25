//go:build linux

package power

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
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

// OnBattery is as UPower 1.90.3 has it over the same supplies: no while
// any supply is connected.
func TestOnBattery(t *testing.T) {
	const bat = "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_PRESENT=1\nPOWER_SUPPLY_CAPACITY=60\nPOWER_SUPPLY_STATUS="
	const ac = "POWER_SUPPLY_TYPE=Mains\nPOWER_SUPPLY_ONLINE="
	for _, c := range []struct {
		name     string
		supplies map[string]string
		want     bool
	}{
		{"unplugged", map[string]string{"AC": ac + "0\n", "BAT0": bat + "Discharging\n"}, true},
		// Too weak a charger: UPower says on-battery no.
		{"draining on mains", map[string]string{"AC": ac + "1\n", "BAT0": bat + "Discharging\n"}, false},
		// USB Power Delivery's programmable supply is online "2".
		{"USB PD", map[string]string{"ucsi-source-psy-USBC000:001": "POWER_SUPPLY_TYPE=USB\nPOWER_SUPPLY_ONLINE=2\n",
			"BAT0": bat + "Charging\n"}, false},
		{"mains 2, held", map[string]string{"AC": ac + "2\n", "BAT0": bat + "Not charging\n"}, false},
		{"unplugged, held", map[string]string{"AC": ac + "0\n", "BAT0": bat + "Not charging\n"}, true},
		{"battery only", map[string]string{"BAT0": bat + "Discharging\n"}, true},
		{"desktop with a USB port", map[string]string{"ucsi": "POWER_SUPPLY_TYPE=USB\nPOWER_SUPPLY_ONLINE=0\n"}, false},
	} {
		root := t.TempDir()
		for name, uevent := range c.supplies {
			writeSupply(t, root, name, uevent)
		}
		if st, _ := readSysfs(root); st.OnBattery != c.want {
			t.Errorf("%s: OnBattery %v, want %v", c.name, st.OnBattery, c.want)
		}
	}
}

// startBus runs a private bus for the test, one that starts no services
// (#187), and points env at it.
func startBus(t *testing.T, env string) {
	t.Helper()
	testutil.StartBus(t, env)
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
	ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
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
	t.Setenv("SNAP", "/snap/term/3") // inherited from a Snap terminal: no sandbox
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
