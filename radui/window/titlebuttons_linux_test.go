//go:build linux

package window

import (
	"os"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

func buttonLetters(l TitleButtonLayout) string {
	s := ""
	for _, b := range l.Left {
		s += string("mMx"[b])
	}
	s += ":"
	for _, b := range l.Right {
		s += string("mMx"[b])
	}
	return s
}

func TestKDETitleButtons(t *testing.T) {
	env := map[string]string{"HOME": "/h"}
	for _, c := range []struct{ user, system, want string }{
		{"", "", ":mMx"},
		{"[org.kde.kdecoration2]\nButtonsOnLeft=XIA\nButtonsOnRight=\n", "", "xmM:"},
		{"[org.kde.kdecoration2]\nButtonsOnLeft=X_MS\n", "", "x:mM"}, // the close button only once
		{"[org.kde.kdecoration2]\nButtonsOnRight=HX\n", "", ":x"},
		{"[Windows]\nButtonsOnLeft=X\n", "", ":mMx"},
		{"", "[org.kde.kdecoration2]\nButtonsOnLeft=X\nButtonsOnRight=IA\n", "x:mM"},
		{"[org.kde.kdecoration2]\nButtonsOnRight=IAX\n", "[org.kde.kdecoration2]\nButtonsOnLeft=M\nButtonsOnRight=X\n", ":mMx"},
	} {
		read := func(name string) ([]byte, error) {
			switch {
			case name == "/h/.config/kwinrc" && c.user != "":
				return []byte(c.user), nil
			case name == "/etc/xdg/kwinrc" && c.system != "":
				return []byte(c.system), nil
			}
			return nil, os.ErrNotExist
		}
		if got := buttonLetters(kdeTitleButtons(func(k string) string { return env[k] }, read)); got != c.want {
			t.Errorf("user %q, system %q: %s, want %s", c.user, c.system, got, c.want)
		}
	}
}

func TestGNOMETitleButtons(t *testing.T) {
	for _, c := range []struct {
		v    any
		want string
	}{
		{"appmenu:close", ":x"},
		{":minimize,maximize,close", ":mMx"},
		{"close,minimize,maximize:", "xmM:"},
		{"close", "x:"},
		{" close , icon,spacer:menu, minimize,close", "x:m"},
		{":", ":"},
		{"", ":"},
	} {
		l, ok := gnomeTitleButtons(c.v)
		if got := buttonLetters(l); !ok || got != c.want {
			t.Errorf("%q: %s %v, want %s", c.v, got, ok, c.want)
		}
	}
	if _, ok := gnomeTitleButtons(uint32(1)); ok {
		t.Error("a number was taken for a layout")
	}
}

// GNOME's setting arrives with the first look at the portal and at each
// change; other desktops keep their buttons whatever it says.
func TestTitleButtonsFollowPortal(t *testing.T) {
	for _, desk := range []string{"ubuntu:GNOME", "sway"} {
		t.Run(desk, func(t *testing.T) {
			testutil.StartBus(t, testutil.SessionBusEnv)
			t.Setenv("XDG_CURRENT_DESKTOP", desk)
			h := newHeldPortal(t)
			h.buttons = "appmenu:close"
			h.release()
			woke := make(chan struct{}, 1)
			a := &App{be: &wakeBackend{woke: woke}}
			a.desk = newDesktop(a)
			defer a.desk.close()
			if got := buttonLetters(a.TitleButtons()); got != ":mMx" && got != ":x" {
				t.Errorf("at the start: %s", got)
			}
			change := func(v string) {
				h.bus.EmitValues("/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings", "SettingChanged", "ssv",
					gnomeWM, buttonLayoutKey, dbus.Variant{Sig: "s", Value: v})
			}
			if desk == "sway" {
				nextPosted(a, woke, func(e Event) bool { _, ok := e.(AppearanceEvent); return ok })
				change("close:")
				h.bus.EmitValues("/org/freedesktop/portal/desktop", "org.freedesktop.portal.Settings", "SettingChanged", "ssv",
					appearanceNS, "color-scheme", dbus.Variant{Sig: "u", Value: uint32(2)})
				nextPosted(a, woke, func(e Event) bool {
					if _, ok := e.(TitleButtonsEvent); ok {
						t.Error("told of GNOME's buttons")
					}
					l, ok := e.(AppearanceEvent)
					return ok && l.Scheme == PreferLight
				})
				if got := buttonLetters(a.TitleButtons()); got != ":mMx" {
					t.Errorf("buttons %s", got)
				}
				return
			}
			next := func(want string) {
				t.Helper()
				e := nextPosted(a, woke, func(e Event) bool { _, ok := e.(TitleButtonsEvent); return ok }).(TitleButtonsEvent)
				if got := buttonLetters(e.Layout); got != want || buttonLetters(a.TitleButtons()) != want {
					t.Errorf("event %s, TitleButtons %s, want %s", got, buttonLetters(a.TitleButtons()), want)
				}
			}
			next(":x")
			change("close,minimize:")
			next("xm:")
			change("close,minimize:appmenu") // no news
			change(":minimize,maximize,close")
			next(":mMx")
		})
	}
}
