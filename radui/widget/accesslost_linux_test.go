//go:build linux

package widget

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// TestAccessBusLost checks that once the accessibility bus is gone an
// Access with a real adapter builds no more trees (radgo #262).
func TestAccessBusLost(t *testing.T) {
	path, stop := testutil.StartStoppableBus(t, testutil.SessionBusEnv)
	t.Setenv("AT_SPI_BUS_ADDRESS", "unix:path="+path)
	t.Setenv("RADUI_A11Y", "1")
	// The registry, which takes the application.
	reg, err := dbus.DialAddr("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reg.Close() })
	serial, err := reg.CallValues("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", false, "org.a11y.atspi.Registry", uint32(4))
	if err != nil {
		t.Fatal(err)
	}
	for {
		m, err := reg.Read()
		if err != nil {
			t.Fatal(err)
		}
		if m.ReplySerial == serial {
			break
		}
	}
	go func() {
		for {
			m, err := reg.Read()
			if err != nil {
				return
			}
			if m.Type == dbus.MethodCall && m.Member == "Embed" {
				reg.ReplyValues(m, "(so)", []any{reg.Name, "/org/a11y/atspi/accessible/root"})
			}
		}
	}()

	acc, err := openAccess(context.Background(), newFakeApp().Post, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer acc.Close()
	label := NewLabel("one")
	r, _ := newTestRoot(t, 50, 50, label)
	acc.Add(r)
	step := func(text string) *a11y.Tree {
		t.Helper()
		label.SetText(text)
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
		return r.accTree
	}
	first := step("two")
	if first == nil || step("three") == first {
		t.Fatal("no new trees while the bus is there")
	}
	stop()
	select {
	case <-acc.ad.(*a11y.Adapter).Done():
	case <-time.After(10 * time.Second):
		t.Fatal("Done not closed")
	}
	last := r.accTree
	if step("four") != last {
		t.Error("built a tree after the bus was lost")
	}
}
