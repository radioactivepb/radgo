//go:build linux

package a11y

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// TestModalWindowRootIsDialog checks that a RoleWindow root with the
// Modal state (a dialog in a window of its own) is served with AT-SPI's
// dialog role, while a plain window stays a frame, and that it still
// gets the window Activate event.
func TestModalWindowRootIsDialog(t *testing.T) {
	privateBus(t)
	t.Setenv("RADUI_A11Y", "1")
	reg := newClient(t, func(c *dbus.Conn, m *dbus.Message) {
		if m.Member == "Embed" {
			c.ReplyValues(m, "(so)", []any{c.Name, rootPath})
		} else {
			c.ReplyValues(m, "")
		}
	})
	reg.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "RequestName", "su", "org.a11y.atspi.Registry", uint32(4))
	a, err := Open(context.Background(), &Options{AppName: "dialogs"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")

	a.Update(1, sampleTree("OK", "", 2))
	<-cl.sig // the window is added
	dlg := sampleTree("Delete", "", 2)
	dlg.Nodes[1].Name = "Delete file?"
	dlg.Nodes[1].States = Modal // not yet active
	a.Update(2, dlg)
	<-cl.sig // the dialog window is added

	if v := cl.call(app, nodePath(1, 1), ifAcc, "GetRole", "")[0]; v != uint32(23) {
		t.Errorf("plain window role %v, want 23 (frame)", v)
	}
	if v := cl.call(app, nodePath(2, 1), ifAcc, "GetRole", "")[0]; v != uint32(16) {
		t.Errorf("modal window role %v, want 16 (dialog)", v)
	}
	if v := cl.call(app, nodePath(2, 1), ifAcc, "GetRoleName", "")[0]; v != "dialog" {
		t.Errorf("modal window role name %v, want dialog", v)
	}

	// Turning Modal on for a plain window root changes its role: a
	// modal StateChanged and an accessible-role PropertyChange follow.
	plain := sampleTree("OK", "", 2)
	plain.Nodes[1].States |= Modal
	a.Update(1, plain)
	var sawModal, sawRole bool
	for deadline := time.After(5 * time.Second); !sawModal || !sawRole; {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			if m.Path != nodePath(1, 1) || len(vs) < 2 {
				continue
			}
			switch {
			case m.Member == "StateChanged" && vs[0] == "modal" && vs[1] == int32(1):
				sawModal = true
			case m.Member == "PropertyChange" && vs[0] == "accessible-role":
				sawRole = true
			}
		case <-deadline:
			t.Fatalf("modal %v, role change %v", sawModal, sawRole)
		}
	}

	next := sampleTree("Delete", "", 2)
	next.Nodes[1].Name = "Delete file?"
	next.Nodes[1].States = Modal | Active
	a.Update(2, next)
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m := <-cl.sig:
			if m.Member == "Activate" && m.Path == nodePath(2, 1) {
				return
			}
		case <-deadline:
			t.Fatal("no window Activate event for the dialog window")
		}
	}
}
