//go:build linux

package power

import (
	"context"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// GNOME Shell 46's idle suspend asks only gnome-session (logind lets a
// user's Suspend past that user's own block locks), so InhibitSleep asks
// gnome-session too; Xfce has org.freedesktop.PowerManagement.Inhibit.
// KDE's PowerDevil takes logind's lock for its own, so is asked once.
func TestInhibitSleepDesktop(t *testing.T) {
	const (
		gnome = "org.gnome.SessionManager"
		fdo   = "org.freedesktop.PowerManagement.Inhibit"
	)
	for _, c := range []struct {
		name   string
		names  []string // the services running
		logind bool
		asked  string
	}{
		{"GNOME", []string{gnome}, true, gnome},
		{"GNOME, no logind", []string{gnome}, false, gnome},
		{"Xfce", []string{fdo}, true, fdo},
		{"KDE", []string{fdo, "org.kde.Solid.PowerManagement"}, true, ""},
		{"neither", nil, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			startBus(t, "DBUS_SESSION_BUS_ADDRESS")
			session, err := dbus.SessionClient()
			if err != nil {
				t.Fatal(err)
			}
			defer session.Close()
			ctx, cancel := context.WithTimeout(context.Background(), testutil.ScaleMax(10*time.Second, 40*time.Second))
			defer cancel()
			calls := make(chan string, 8)
			session.Export("/org/gnome/SessionManager", gnome, &dbus.Interface{Methods: map[string]dbus.Method{
				"Inhibit": {In: "susu", Out: "u", Call: func(_ *dbus.Message, a []any) ([]any, error) {
					if a[2] != "Backing up" || a[3] != uint32(4) {
						t.Errorf("Inhibit%v", a)
					}
					calls <- gnome
					return []any{uint32(5)}, nil
				}},
				"Uninhibit": {In: "u", Call: func(_ *dbus.Message, a []any) ([]any, error) {
					if a[0] != uint32(5) {
						t.Errorf("Uninhibit%v", a)
					}
					calls <- "undo " + gnome
					return nil, nil
				}},
			}})
			session.Export("/org/freedesktop/PowerManagement/Inhibit", fdo, &dbus.Interface{Methods: map[string]dbus.Method{
				"Inhibit": {In: "ss", Out: "u", Call: func(*dbus.Message, []any) ([]any, error) {
					calls <- fdo
					return []any{uint32(6)}, nil
				}},
				"UnInhibit": {In: "u", Call: func(*dbus.Message, []any) ([]any, error) {
					calls <- "undo " + fdo
					return nil, nil
				}},
			}})
			for _, n := range c.names {
				if _, err := session.RequestName(ctx, n, dbus.NameFlagDoNotQueue); err != nil {
					t.Fatal(err)
				}
			}
			if c.logind {
				startBus(t, "DBUS_SYSTEM_BUS_ADDRESS")
				logind, err := dbus.SystemClient()
				if err != nil {
					t.Fatal(err)
				}
				defer logind.Close()
				logind.Export("/org/freedesktop/login1", "org.freedesktop.login1.Manager", &dbus.Interface{Methods: map[string]dbus.Method{
					"Inhibit": {In: "ssss", Out: "h", Call: func(*dbus.Message, []any) ([]any, error) {
						r, w, _ := os.Pipe()
						r.Close()
						return []any{w}, nil
					}},
				}})
				logind.RequestName(ctx, "org.freedesktop.login1", dbus.NameFlagDoNotQueue)
			} else {
				t.Setenv("DBUS_SYSTEM_BUS_ADDRESS", "unix:path=/nonexistent")
			}
			release, err := Inhibit(ctx, InhibitSleep, "Backing up")
			if err != nil {
				t.Fatal(err)
			}
			release()
			release()
			var got []string
			for len(calls) > 0 {
				got = append(got, <-calls)
			}
			if c.asked == "" && len(got) != 0 {
				t.Errorf("calls %v, want none", got)
			}
			if c.asked != "" && (len(got) != 2 || got[0] != c.asked || got[1] != "undo "+c.asked) {
				t.Errorf("calls %v", got)
			}
		})
	}
}
