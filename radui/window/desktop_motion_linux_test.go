//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// motionPortal is a fake xdg-desktop-portal on a private session bus
// that answers Settings reads from a table, so the test reads no real
// desktop's settings.
type motionPortal struct {
	bus      *dbus.Conn
	settings map[[2]string]dbus.Variant
	// onRead, if not nil, is called before a read of ns/key is answered.
	onRead func(ns, key string)
}

// newMotionPortal makes the portal; start serve to have it answer.
func newMotionPortal(t *testing.T, settings map[[2]string]dbus.Variant) *motionPortal {
	t.Helper()
	bus, err := dbus.Dial()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { bus.Close() })
	if _, err := bus.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, "org.freedesktop.portal.Desktop", uint32(4)); err != nil {
		t.Fatal(err)
	}
	return &motionPortal{bus: bus, settings: settings}
}

func (p *motionPortal) serve() {
	for {
		m, err := p.bus.Read()
		if err != nil {
			return
		}
		if m.Type != dbus.MethodCall {
			continue
		}
		vs, _ := m.Values()
		if m.Member == "ReadOne" && len(vs) == 2 {
			ns, _ := vs[0].(string)
			key, _ := vs[1].(string)
			if p.onRead != nil {
				p.onRead(ns, key)
			}
			if v, ok := p.settings[[2]string{ns, key}]; ok {
				p.bus.ReplyValues(m, "v", v)
				continue
			}
			p.bus.ReplyError(m, "org.freedesktop.portal.Error.NotFound")
			continue
		}
		p.bus.ReplyError(m, "org.freedesktop.DBus.Error.UnknownMethod")
	}
}

// change emits SettingChanged as the portal does.
func (p *motionPortal) change(ns, key string, v dbus.Variant) {
	p.bus.EmitValues("/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings", "SettingChanged", "ssv", ns, key, v)
}

// nextLook waits up to 10 s for an AppearanceEvent that ok accepts.
func motionNextLook(t *testing.T, a *App, woke chan struct{}, ok func(AppearanceEvent) bool) AppearanceEvent {
	t.Helper()
	got := make(chan AppearanceEvent, 1)
	go func() {
		got <- nextPosted(a, woke, func(e Event) bool {
			l, isLook := e.(AppearanceEvent)
			return isLook && ok(l)
		}).(AppearanceEvent)
	}()
	select {
	case l := <-got:
		return l
	case <-time.After(10 * time.Second):
		t.Fatal("no matching AppearanceEvent")
		return AppearanceEvent{}
	}
}

// The reduce-motion setting is read through the settings portal at
// start (GNOME's enable-animations) and followed when it changes
// (GNOME's, and KDE's AnimationDurationFactor), on a private bus.
func TestReduceMotionFromPortal(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	p := newMotionPortal(t, map[[2]string]dbus.Variant{
		{"org.freedesktop.appearance", "color-scheme"}:       {Sig: "u", Value: uint32(1)},
		{"org.gnome.desktop.interface", "enable-animations"}: {Sig: "b", Value: false},
	})
	go p.serve()
	be := &wakeBackend{woke: make(chan struct{}, 1)}
	a := &App{be: be}
	d := newDesktop(a).(*portalDesktop)
	a.desk = d
	defer d.close()

	look := motionNextLook(t, a, be.woke, func(AppearanceEvent) bool { return true })
	if !look.ReduceMotion || look.Scheme != PreferDark {
		t.Fatalf("first look %+v, want ReduceMotion and dark", look)
	}
	if !a.Appearance().ReduceMotion {
		t.Error("App.Appearance lost ReduceMotion")
	}

	p.change("org.gnome.desktop.interface", "enable-animations", dbus.Variant{Sig: "b", Value: true})
	look = motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return !l.ReduceMotion })
	if look.Scheme != PreferDark {
		t.Errorf("scheme lost on a motion change: %+v", look)
	}

	// KDE's animation speed set to instant also asks for it.
	p.change("org.kde.kdeglobals.KDE", "AnimationDurationFactor", dbus.Variant{Sig: "d", Value: 0.0})
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return l.ReduceMotion })
	p.change("org.kde.kdeglobals.KDE", "AnimationDurationFactor", dbus.Variant{Sig: "d", Value: 1.0})
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return !l.ReduceMotion })
}

// The standard org.freedesktop.appearance reduced-motion key is read at
// start and followed, and KDE's factor may come as a string.
func TestReduceMotionStandardKey(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	p := newMotionPortal(t, map[[2]string]dbus.Variant{
		{"org.freedesktop.appearance", "color-scheme"}:   {Sig: "u", Value: uint32(2)},
		{"org.freedesktop.appearance", "reduced-motion"}: {Sig: "u", Value: uint32(1)},
	})
	go p.serve()
	be := &wakeBackend{woke: make(chan struct{}, 1)}
	a := &App{be: be}
	d := newDesktop(a).(*portalDesktop)
	a.desk = d
	defer d.close()

	look := motionNextLook(t, a, be.woke, func(AppearanceEvent) bool { return true })
	if !look.ReduceMotion || look.Scheme != PreferLight {
		t.Fatalf("first look %+v, want ReduceMotion and light", look)
	}
	p.change("org.freedesktop.appearance", "reduced-motion", dbus.Variant{Sig: "u", Value: uint32(0)})
	look = motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return !l.ReduceMotion })
	if look.Scheme != PreferLight {
		t.Errorf("scheme lost on a motion change: %+v", look)
	}
	p.change("org.freedesktop.appearance", "reduced-motion", dbus.Variant{Sig: "u", Value: uint32(1)})
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return l.ReduceMotion })
	p.change("org.freedesktop.appearance", "reduced-motion", dbus.Variant{Sig: "u", Value: uint32(0)})
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return !l.ReduceMotion })

	// xdg-desktop-portal-kde may send AnimationDurationFactor as text.
	p.change("org.kde.kdeglobals.KDE", "AnimationDurationFactor", dbus.Variant{Sig: "s", Value: "0"})
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return l.ReduceMotion })
	p.change("org.kde.kdeglobals.KDE", "AnimationDurationFactor", dbus.Variant{Sig: "s", Value: "1"})
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return !l.ReduceMotion })
}

// A KDE factor read as a string at start asks for reduced motion where
// the portal has no standard key.
func TestReduceMotionKDEString(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	p := newMotionPortal(t, map[[2]string]dbus.Variant{
		{"org.freedesktop.appearance", "color-scheme"}:        {Sig: "u", Value: uint32(0)},
		{"org.kde.kdeglobals.KDE", "AnimationDurationFactor"}: {Sig: "s", Value: "0"},
	})
	go p.serve()
	be := &wakeBackend{woke: make(chan struct{}, 1)}
	a := &App{be: be}
	d := newDesktop(a).(*portalDesktop)
	a.desk = d
	defer d.close()
	if look := motionNextLook(t, a, be.woke, func(AppearanceEvent) bool { return true }); !look.ReduceMotion {
		t.Fatalf("first look %+v, want ReduceMotion", look)
	}
}

// A setting that changes while the app reads them at start is not lost
// (#378).
func TestSettingChangesDuringStart(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	p := newMotionPortal(t, map[[2]string]dbus.Variant{
		{"org.freedesktop.appearance", "color-scheme"}: {Sig: "u", Value: uint32(1)},
	})
	p.onRead = func(ns, key string) {
		if key == motionKeys[len(motionKeys)-1][1] { // the last one read
			p.change("org.freedesktop.appearance", "color-scheme", dbus.Variant{Sig: "u", Value: uint32(2)})
			p.change("org.gnome.desktop.interface", "enable-animations", dbus.Variant{Sig: "b", Value: false})
		}
	}
	go p.serve()
	be := &wakeBackend{woke: make(chan struct{}, 1)}
	a := &App{be: be}
	d := newDesktop(a).(*portalDesktop)
	a.desk = d
	defer d.close()
	motionNextLook(t, a, be.woke, func(l AppearanceEvent) bool { return l.Scheme == PreferLight && l.ReduceMotion })
}
