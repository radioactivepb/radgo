//go:build linux

package power

import (
	"context"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/portal"
	"git.radon.win/radon/radgo/radlib/sys/sandbox"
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
	mains, plugged := false, false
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
			// 1, or 2 for USB Power Delivery's programmable supply.
			if num("ONLINE") != 0 {
				plugged = true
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
					b.TimeToEmpty = hours(now / rate)
				case Charging:
					b.TimeToFull = hours((full - now) / rate)
				}
			}
			st.Batteries = append(st.Batteries, b)
			caps = append(caps, full)
		}
	}
	// As UPower has it: a battery that drains while a supply is connected
	// (too weak a charger, or one of two batteries) does not put the
	// system on battery.
	st.OnBattery = !plugged && (discharging || (mains && len(st.Batteries) > 0))
	return st, caps
}

func powerSaver(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	if p, err := portal.Open(ctx); err == nil {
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

// Inhibit keeps the system from going idle or sleeping until release
// is called. reason is shown to the user (in the desktop's power
// settings or a logout dialog). ctx bounds only the call; the inhibition
// lasts until release.
func Inhibit(ctx context.Context, what Inhibition, reason string) (release func(), err error) {
	app := filepath.Base(os.Args[0])
	if sandbox.Any() {
		// A bus that accepts and never answers is given 2 seconds, as before.
		cctx, cancel := context.WithTimeout(ctx, 2*time.Second)
		p, err := portal.Open(cctx)
		cancel()
		if err != nil {
			return nil, err
		}
		flags := portal.InhibitIdle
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
			if err == nil && len(vs) == 1 {
				cookie, _ := vs[0].(uint32)
				return func() {
					uninhibit(bus, "org.freedesktop.ScreenSaver", "/org/freedesktop/ScreenSaver", "UnInhibit", cookie)
				}, nil
			}
			bus.Close()
		}
	}
	kind := "idle"
	if what == InhibitSleep {
		kind = "sleep"
	}
	release, err = logindInhibit(ctx, kind, app, reason)
	if what == InhibitSleep {
		// Some desktops suspend an idle machine whatever logind's locks
		// say (logind lets a user's own suspend past the user's own
		// locks), so their own inhibitor is taken too.
		if desktop := desktopSleepInhibit(ctx, app, reason); desktop != nil {
			if err != nil {
				return desktop, nil
			}
			logind := release
			return func() { desktop(); logind() }, nil
		}
	}
	return release, err
}

// releaseTimeout is how long release waits for a service that does not
// answer. Closing the connection ends the inhibitor as well.
const releaseTimeout = 2 * time.Second

// uninhibit gives cookie back to the service name, and closes bus.
func uninhibit(bus *dbus.Client, name, path, member string, cookie uint32) {
	ctx, cancel := context.WithTimeout(context.Background(), releaseTimeout)
	defer cancel()
	bus.Call(ctx, name, path, name, member, "u", cookie)
	bus.Close()
}

// logindInhibit takes a block lock of logind's, which lasts as long as
// the file descriptor it gives.
func logindInhibit(ctx context.Context, kind, app, reason string) (func(), error) {
	bus, err := dbus.SystemClient()
	if err != nil {
		return nil, ErrUnsupported
	}
	defer bus.Close()
	vs, err := bus.Call(ctx, "org.freedesktop.login1", "/org/freedesktop/login1", "org.freedesktop.login1.Manager",
		"Inhibit", "ssss", kind, app, reason, "block")
	if err != nil {
		if dbus.NoService(err) {
			return nil, fmt.Errorf("%w: %w", ErrUnsupported, err) // no logind
		}
		return nil, err
	}
	var f *os.File
	if len(vs) == 1 {
		f, _ = vs[0].(*os.File)
	}
	if f == nil {
		for _, v := range vs {
			if c, ok := v.(io.Closer); ok {
				c.Close()
			}
		}
		return nil, ErrUnsupported
	}
	return func() { f.Close() }, nil
}

// desktopSleepInhibit keeps the desktop's own power manager from
// suspending: GNOME's asks its session manager only, and Xfce's and
// others have org.freedesktop.PowerManagement.Inhibit. It returns nil
// where there is neither. KDE's takes logind's locks as its own, so it
// is not asked a second time. The inhibitor ends with the connection.
func desktopSleepInhibit(ctx context.Context, app, reason string) func() {
	bus, err := dbus.SessionClient()
	if err != nil {
		return nil
	}
	// Only a service that is running: a call must not start one.
	running := func(name string) bool {
		ok, err := bus.NameHasOwner(ctx, name)
		return err == nil && ok
	}
	inhibit := func(name, path, undo, sig string, args ...any) func() {
		vs, err := bus.Call(ctx, name, path, name, "Inhibit", sig, args...)
		if err != nil || len(vs) != 1 {
			return nil
		}
		cookie, ok := vs[0].(uint32)
		if !ok {
			return nil
		}
		return func() {
			uninhibit(bus, name, path, undo, cookie)
		}
	}
	var release func()
	const suspend = uint32(4) // GNOME's flag for "the session is not to be suspended"
	switch {
	case running("org.gnome.SessionManager"):
		release = inhibit("org.gnome.SessionManager", "/org/gnome/SessionManager", "Uninhibit",
			"susu", app, uint32(0), reason, suspend)
	case running("org.freedesktop.PowerManagement.Inhibit") && !running("org.kde.Solid.PowerManagement"):
		release = inhibit("org.freedesktop.PowerManagement.Inhibit", "/org/freedesktop/PowerManagement/Inhibit", "UnInhibit",
			"ss", app, reason)
	}
	if release == nil {
		bus.Close()
	}
	return release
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

// hours converts an estimate in hours to a Duration, or 0 (unknown) when
// it is negative, not a number or too long for a Duration, as a tiny
// reported power draw gives. Converting such a float is
// implementation-defined in Go.
func hours(h float64) time.Duration {
	d := h * float64(time.Hour)
	if !(d >= 0 && d < float64(math.MaxInt64)) {
		return 0
	}
	return time.Duration(d)
}
