//go:build linux

package tray

import (
	"context"
	"errors"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radlib/sys/launcher"
	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// TestBadgeLauncherEntry shows a Badge through radlib's real
// LauncherEntry backend on a private bus and checks the Update signals
// a launcher would get.
func TestBadgeLauncherEntry(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dock, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer dock.Close()
	got := make(chan map[string]any, 8)
	if _, err := dock.Subscribe(ctx, dbus.Match{Iface: "com.canonical.Unity.LauncherEntry", Member: "Update"}, func(m *dbus.Message) {
		vs, err := m.Values()
		if err != nil || len(vs) != 2 || vs[0] != "application://org.example.Badge.desktop" {
			t.Errorf("Update %v %v", vs, err)
			return
		}
		got <- vs[1].(map[string]any)
	}); err != nil {
		t.Fatal(err)
	}
	next := func() map[string]any {
		t.Helper()
		select {
		case p := <-got:
			return p
		case <-ctx.Done():
			t.Fatal("no Update signal")
			return nil
		}
	}

	h := widgettest.New(t, widget.NewLabel("x"), nil)
	b, err := NewBadge(ctx, h.Root(), &BadgeOptions{DesktopID: "org.example.Badge"})
	if err != nil {
		t.Fatal(err)
	}
	if err := b.SetCount(4); err != nil {
		t.Fatal(err)
	}
	if p := next(); p["count"] != int64(4) || p["count-visible"] != true {
		t.Errorf("after SetCount(4): %v", p)
	}
	b.SetProgress(0.5)
	if p := next(); p["progress"] != 0.5 || p["progress-visible"] != true {
		t.Errorf("after SetProgress(0.5): %v", p)
	}
	b.SetUrgent(true)
	if p := next(); p["urgent"] != true {
		t.Errorf("after SetUrgent(true): %v", p)
	}
	if err := b.Close(); err != nil {
		t.Fatal(err)
	}
	if p := next(); p["count-visible"] != false || p["progress-visible"] != false || p["urgent"] != false {
		t.Errorf("after Close: %v", p)
	}
	if err := b.SetCount(1); !errors.Is(err, launcher.ErrClosed) {
		t.Errorf("SetCount after Close: %v", err)
	}
}

func TestBadgeErrors(t *testing.T) {
	ctx := context.Background()
	if _, err := NewBadge(ctx, nil, &BadgeOptions{DesktopID: "org.example.Badge"}); err == nil {
		t.Error("NewBadge(nil Root) succeeded")
	}
	h := widgettest.New(t, widget.NewLabel("x"), nil)
	if _, err := NewBadge(ctx, h.Root(), nil); err == nil || errors.Is(err, launcher.ErrUnavailable) {
		t.Errorf("NewBadge without a DesktopID: %v, want an Options error", err)
	}
	// TestMain leaves no session bus.
	if _, err := NewBadge(ctx, h.Root(), &BadgeOptions{DesktopID: "org.example.Badge"}); !errors.Is(err, launcher.ErrUnavailable) {
		t.Errorf("NewBadge without a session bus: %v, want launcher.ErrUnavailable", err)
	}
}
