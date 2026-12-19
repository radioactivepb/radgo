//go:build linux

package tray

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
	"git.radon.win/radon/radui-go/v2/internal/testutil"
	"git.radon.win/radon/radui-go/v2/widget"
	"git.radon.win/radon/radui-go/v2/widget/widgettest"
)

// TestTraySNI shows a Tray through radlib's real StatusNotifierItem
// backend on a private bus, with a fake watcher standing in for the
// panel, and clicks its menu as a panel does: the action runs on the
// UI goroutine and the new check state reaches the menu host.
func TestTraySNI(t *testing.T) {
	testutil.StartBus(t, testutil.SessionBusEnv)
	host, err := dbus.SessionClient()
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	reg := make(chan string, 4)
	host.Export("/StatusNotifierWatcher", "org.kde.StatusNotifierWatcher", &dbus.Interface{Methods: map[string]dbus.Method{
		"RegisterStatusNotifierItem": {In: "s", Call: func(m *dbus.Message, a []any) ([]any, error) {
			reg <- a[0].(string)
			return nil, nil
		}},
	}})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if _, err := host.RequestName(ctx, "org.kde.StatusNotifierWatcher", dbus.NameFlagDoNotQueue); err != nil {
		t.Fatal(err)
	}

	h := widgettest.New(t, widget.NewLabel("x"), nil)
	runs := 0
	mute := widget.NewAction("mute", "Mute", func() { runs++ })
	mute.SetCheckable(true)
	tr, err := New(ctx, h.Root(), &Options{ID: "org.example.Test", Title: "Test", Menu: []*widget.MenuItem{mute.MenuItem()}, PollEvery: -1})
	if err != nil {
		t.Fatal(err)
	}
	defer tr.Close()
	var svc string
	select {
	case svc = <-reg:
	case <-ctx.Done():
		t.Fatal("not registered")
	}

	layouts := make(chan struct{}, 4)
	host.Subscribe(ctx, dbus.Match{Iface: "com.canonical.dbusmenu", Member: "LayoutUpdated"}, func(*dbus.Message) { layouts <- struct{}{} })
	if _, err := host.Call(ctx, svc, "/MenuBar", "com.canonical.dbusmenu", "Event", "isvu", int32(1), "clicked", int32(0), uint32(0)); err != nil {
		t.Fatal(err)
	}
	trayFrames(t, h, func() bool { return runs == 1 })
	if !mute.Checked() {
		t.Error("action not checked")
	}
	select {
	case <-layouts:
	case <-ctx.Done():
		t.Fatal("menu not sent again")
	}
	vs, err := host.Call(ctx, svc, "/MenuBar", "com.canonical.dbusmenu", "GetLayout", "iias", int32(0), int32(-1), []string{})
	if err != nil {
		t.Fatal(err)
	}
	items := vs[1].([]any)[2].([]any)
	props := items[0].([]any)[1].(map[string]any)
	if props["label"] != "Mute" || props["toggle-state"] != int32(1) {
		t.Errorf("props %v", props)
	}
}
