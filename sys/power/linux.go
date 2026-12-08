//go:build linux

package power

import (
	"context"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radlib-go/sys/dbus"
	"git.radon.win/radon/radlib-go/sys/portal"
)

// sysfsRoot is /sys/class/power_supply, changed by tests.
var sysfsRoot = "/sys/class/power_supply"

// Read returns the power status.
func Read(ctx context.Context) (Status, error) {
	st, caps := readSysfs(sysfsRoot)
	combine(&st, caps)
	st.PowerSaver = powerSaver(ctx)
	return st, nil
}

func readUevent(path string) map[string]string {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	m := map[string]string{}
	for _, line := range strings.Split(string(b), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			m[strings.TrimPrefix(k, "POWER_SUPPLY_")] = v
		}
	}
	return m
}

func readSysfs(root string) (Status, []float64) {
	var st Status
	var caps []float64
	entries, _ := os.ReadDir(root)
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		names = append(names, e.Name())
	}
	sort.Strings(names)
	mains, mainsOnline := false, false
	discharging := false
	for _, name := range names {
		u := readUevent(filepath.Join(root, name, "uevent"))
		if u == nil {
			continue
		}
		num := func(k string) float64 {
			f, err := strconv.ParseFloat(u[k], 64)
			if err != nil {
				return 0
			}
			return f
		}
		switch u["TYPE"] {
		case "Mains", "USB", "USB_C", "USB_PD":
			if u["SCOPE"] == "Device" {
				continue
			}
			mains = true
			if u["ONLINE"] == "1" {
				mainsOnline = true
			}
		case "Battery":
			if u["SCOPE"] == "Device" || u["PRESENT"] == "0" {
				continue // a peripheral's battery, or an empty bay
			}
			b := Battery{Name: name}
			now, full, rate := num("ENERGY_NOW"), num("ENERGY_FULL"), num("POWER_NOW")
			if full == 0 {
				now, full, rate = num("CHARGE_NOW"), num("CHARGE_FULL"), num("CURRENT_NOW")
			}
			if c, ok := u["CAPACITY"]; ok {
				b.Percent, _ = strconv.ParseFloat(c, 64)
			} else if full > 0 {
				b.Percent = 100 * now / full
			}
			b.Percent = min(max(b.Percent, 0), 100)
			switch u["STATUS"] {
			case "Charging":
				b.State = Charging
			case "Discharging":
				b.State = Discharging
				discharging = true
			case "Full":
				b.State = Full
			case "Not charging":
				b.State = NotCharging
			}
			if rate < 0 {
				rate = -rate
			}
			if rate > 0 && full > 0 {
				switch b.State {
				case Discharging:
					b.TimeToEmpty = time.Duration(now / rate * float64(time.Hour))
				case Charging:
					b.TimeToFull = time.Duration((full - now) / rate * float64(time.Hour))
				}
			}
			st.Batteries = append(st.Batteries, b)
			caps = append(caps, full)
		}
	}
	st.OnBattery = discharging || (mains && !mainsOnline && len(st.Batteries) > 0)
	return st, caps
}

func powerSaver(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if p, err := portal.Open(); err == nil {
		on, err := p.PowerSaver(ctx)
		p.Close()
		if err == nil {
			return on
		}
	}
	bus, err := dbus.SystemClient()
	if err != nil {
		return false
	}
	defer bus.Close()
	for _, svc := range [][2]string{
		{"org.freedesktop.UPower.PowerProfiles", "/org/freedesktop/UPower/PowerProfiles"},
		{"net.hadess.PowerProfiles", "/net/hadess/PowerProfiles"},
	} {
		if v, err := bus.GetProperty(ctx, svc[0], svc[1], svc[0], "ActiveProfile"); err == nil {
			return v == "power-saver"
		}
	}
	return false
}

func sandboxed() bool {
	if _, err := os.Stat("/.flatpak-info"); err == nil {
		return true
	}
	return os.Getenv("SNAP") != ""
}

// Inhibit keeps the system from going idle or sleeping until release
// is called. reason is shown to the user (in the desktop's power
// settings or a logout dialog).
func Inhibit(ctx context.Context, what Inhibition, reason string) (release func(), err error) {
	app := filepath.Base(os.Args[0])
	if sandboxed() {
		p, err := portal.Open()
		if err != nil {
			return nil, err
		}
		flags := uint32(portal.InhibitIdle)
		if what == InhibitSleep {
			flags = portal.InhibitSuspend
		}
		rel, err := p.Inhibit(ctx, "", flags, reason)
		if err != nil {
			p.Close()
			return nil, err
		}
		return func() { rel(); p.Close() }, nil
	}
	if what == InhibitIdle {
		// The session's screen saver service blanks the screen and
		// locks; KDE, GNOME and others implement it.
		if bus, err := dbus.SessionClient(); err == nil {
			vs, err := bus.Call(ctx, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver",
				"org.freedesktop.ScreenSaver", "Inhibit", "ss", app, reason)
			if err == nil {
				cookie, _ := vs[0].(uint32)
				return func() {
					bus.Call(context.Background(), "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver",
						"org.freedesktop.ScreenSaver", "UnInhibit", "u", cookie)
					bus.Close()
				}, nil
			}
			bus.Close()
		}
	}
	// logind: the inhibitor lasts as long as the file descriptor.
	bus, err := dbus.SystemClient()
	if err != nil {
		return nil, ErrUnsupported
	}
	defer bus.Close()
	kind := "idle"
	if what == InhibitSleep {
		kind = "sleep"
	}
	vs, err := bus.Call(ctx, "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager",
		"Inhibit", "ssss", kind, app, reason, "block")
	if err != nil {
		return nil, err
	}
	f, _ := vs[0].(*os.File)
	if f == nil {
		return nil, ErrUnsupported
	}
	return func() { f.Close() }, nil
}

// sleepEvents reports logind's PrepareForSleep: true before suspending,
// false after waking.
func sleepEvents(ctx context.Context) (<-chan bool, func()) {
	bus, err := dbus.SystemClient()
	if err != nil {
		return nil, func() {}
	}
	ch := make(chan bool, 4)
	stop, err := bus.Subscribe(ctx, dbus.Match{Sender: "org.freedesktop.login1", Path: "/org/freedesktop/login1",
		Iface: "org.freedesktop.login1.Manager", Member: "PrepareForSleep"}, func(m *dbus.Message) {
		vs, err := m.Values()
		if err != nil || len(vs) != 1 {
			return
		}
		b, _ := vs[0].(bool)
		select {
		case ch <- b:
		default:
		}
	})
	if err != nil {
		bus.Close()
		return nil, func() {}
	}
	return ch, func() { stop(); bus.Close() }
}
