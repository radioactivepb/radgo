//go:build linux

package launcher

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

func TestLauncherUnityNoBus(t *testing.T) {
	// TestMain leaves no session bus.
	if _, err := New(context.Background(), &Options{DesktopID: "org.example.App"}); !errors.Is(err, ErrUnavailable) {
		t.Errorf("New without a session bus: %v, want ErrUnavailable", err)
	}
	if _, err := New(context.Background(), nil); err == nil || errors.Is(err, ErrUnavailable) {
		t.Errorf("New without a DesktopID: %v, want an Options error", err)
	}
}

// TestLauncherUnitySignal listens on a private session bus, as a
// launcher would, and checks the Update signals an Entry sends.
func TestLauncherUnitySignal(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	ctx, cancel := context.WithTimeout(context.Background(), testutil.Scale(10*time.Second))
	defer cancel()
	dock, err := dbus.SessionClientContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer dock.Close()
	type update struct {
		path, uri string
		props     map[string]any
	}
	got := make(chan update, 16)
	stop, err := dock.Subscribe(ctx, dbus.Match{Iface: unityIface, Member: "Update"}, func(m *dbus.Message) {
		vs, err := m.Values()
		if err != nil || m.Sig != "sa{sv}" || len(vs) != 2 {
			t.Errorf("Update signal: %v, sig %q, %d values", err, m.Sig, len(vs))
			return
		}
		got <- update{m.Path, vs[0].(string), vs[1].(map[string]any)}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	e, err := New(ctx, &Options{DesktopID: "org.example.Chat.desktop"})
	if err != nil {
		t.Fatal(err)
	}
	next := func(want map[string]any) {
		t.Helper()
		select {
		case u := <-got:
			if u.uri != "application://org.example.Chat.desktop" {
				t.Errorf("app_uri %q", u.uri)
			}
			if len(u.path) <= len(unityPath) || u.path[:len(unityPath)] != unityPath {
				t.Errorf("path %q", u.path)
			}
			if len(u.props) != len(want) {
				t.Errorf("properties %v, want %v", u.props, want)
			}
			for k, v := range want {
				if u.props[k] != v {
					t.Errorf("%s = %#v, want %#v", k, u.props[k], v)
				}
			}
		case <-ctx.Done():
			t.Fatal("no Update signal")
		}
	}
	all := func(count int64, progress float64, urgent bool) map[string]any {
		return map[string]any{
			"count": count, "count-visible": count > 0,
			"progress": max(progress, 0), "progress-visible": progress >= 0,
			"urgent": urgent,
		}
	}
	if err := e.SetCount(3); err != nil {
		t.Fatal(err)
	}
	next(all(3, -1, false))
	e.SetProgress(0.25)
	next(all(3, 0.25, false))
	e.SetUrgent(true)
	next(all(3, 0.25, true))
	e.SetProgress(0)
	next(all(3, 0, true)) // an empty bar still shows
	e.SetProgress(-1)
	next(all(3, -1, true))
	e.SetCount(0)
	next(all(0, -1, true))
	e.SetCount(5)
	next(all(5, -1, true))
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	next(all(0, -1, false)) // Close clears the entry

	// Two Entries of one ID: the launcher has one icon, so each signal
	// holds what both set.
	opt := &Options{DesktopID: "org.example.Chat"}
	mail, err := New(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	load, err := New(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	mail.SetCount(2)
	next(all(2, -1, false))
	load.SetProgress(0.5)
	next(all(2, 0.5, false))
	mail.SetUrgent(true)
	next(all(2, 0.5, true))
	load.SetUrgent(false) // the last to set it
	next(all(2, 0.5, false))
	load.SetUrgent(true)
	next(all(2, 0.5, true))
	// Closing takes away only what that one set last: not mail's
	// count, and not the urgency load set after it.
	if err := mail.Close(); err != nil {
		t.Fatal(err)
	}
	next(all(0, 0.5, true))
	// A new Entry joins the icon as it is.
	again, err := New(ctx, opt)
	if err != nil {
		t.Fatal(err)
	}
	again.SetCount(7)
	next(all(7, 0.5, true))
	if err := load.Close(); err != nil {
		t.Fatal(err)
	}
	next(all(7, -1, false))
	if err := again.Close(); err != nil {
		t.Fatal(err)
	}
	next(all(0, -1, false))
	if n := len(unityIcons.m); n != 0 {
		t.Errorf("%d icons left", n)
	}
}
