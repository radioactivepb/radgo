//go:build linux

package power

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// A tiny reported draw must not give a negative or wrapped estimate:
// converting an out-of-range float to a Duration is implementation-defined.
func TestTinyRate(t *testing.T) {
	root := t.TempDir()
	writeSupply(t, root, "BAT0", "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_STATUS=Discharging\nPOWER_SUPPLY_PRESENT=1\n"+
		"POWER_SUPPLY_ENERGY_NOW=50000000\nPOWER_SUPPLY_ENERGY_FULL=60000000\nPOWER_SUPPLY_POWER_NOW=1\n")
	writeSupply(t, root, "BAT1", "POWER_SUPPLY_TYPE=Battery\nPOWER_SUPPLY_STATUS=Charging\nPOWER_SUPPLY_PRESENT=1\n"+
		"POWER_SUPPLY_ENERGY_NOW=NaN\nPOWER_SUPPLY_ENERGY_FULL=60000000\nPOWER_SUPPLY_POWER_NOW=5\n")
	st, _ := readSysfs(root)
	if len(st.Batteries) != 2 {
		t.Fatalf("batteries %+v", st.Batteries)
	}
	for _, b := range st.Batteries {
		if b.TimeToEmpty != 0 || b.TimeToFull != 0 {
			t.Errorf("%s: TimeToEmpty %v TimeToFull %v, want 0 (unknown)", b.Name, b.TimeToEmpty, b.TimeToFull)
		}
	}
}

// A screen saver service that answers Inhibit with an empty body must not
// panic Inhibit; it falls through to logind (absent here).
func TestScreenSaverEmptyReply(t *testing.T) {
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
	ss, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	ss.Export("/org/freedesktop/ScreenSaver", "org.freedesktop.ScreenSaver", &dbus.Interface{Methods: map[string]dbus.Method{
		"Inhibit": {In: "ss", Call: func(*dbus.Message, []any) ([]any, error) { return nil, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := ss.RequestName(ctx, "org.freedesktop.ScreenSaver", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if _, err := Inhibit(ctx, InhibitIdle, "Playing a video"); err != ErrUnsupported {
		t.Errorf("Inhibit: %v, want ErrUnsupported", err)
	}
}

// The same for logind's Inhibit on the system bus.
func TestLogindEmptyReply(t *testing.T) {
	startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
	startBus(t, "DBUS_SESSION_BUS_ADDRESS")
	logind, err := dbus.SystemClient()
	if err != nil {
		t.Fatal(err)
	}
	defer logind.Close()
	logind.Export("/org/freedesktop/login1", "org.freedesktop.login1.Manager", &dbus.Interface{Methods: map[string]dbus.Method{
		"Inhibit": {In: "ssss", Call: func(*dbus.Message, []any) ([]any, error) { return nil, nil }},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := logind.RequestName(ctx, "org.freedesktop.login1", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}
	if _, err := Inhibit(ctx, InhibitSleep, "Backing up"); err != ErrUnsupported {
		t.Errorf("Inhibit: %v, want ErrUnsupported", err)
	}
}
