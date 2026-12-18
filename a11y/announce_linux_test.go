//go:build linux

package a11y

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/v2/sys/dbus"
	"git.radon.win/radon/radui-go/v2/gfx"
)

// Announce sends object:announcement from the window's root node with
// the politeness in detail1 and the text as the event's data, as GTK 4
// does and Orca reads.
func TestAnnounceEvent(t *testing.T) {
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
	a, err := Open(context.Background(), &Options{AppName: "announce"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	a.Update(1, sampleTree("OK", "", 2))
	<-cl.sig // the window is added

	a.Announce(1, "   ", Assertive) // nothing to say
	a.Announce(1, " 3 files copied ", Polite)
	a.Announce(7, "Disk full", Assertive) // unknown window: from the application
	type ev struct {
		path, member string
		live         int32
		text         any
	}
	want := []ev{
		{nodePath(1, 1), "Announcement", atspiLivePolite, "3 files copied"},
		{rootPath, "Announcement", atspiLiveAssertive, "Disk full"},
	}
	for i, w := range want {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			got := ev{m.Path, m.Member, vs[1].(int32), vs[3]}
			if m.Iface != evObject || got != w {
				t.Errorf("event %d: %s %+v, want %+v", i, m.Iface, got, w)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("no event %d", i)
		}
	}
}

// Invalid is AT-SPI's invalid-entry, both as a state and as a
// StateChanged event; Busy is indeterminate only on a progress bar.
func TestInvalidBusyStates(t *testing.T) {
	has := func(n *Node, b int) bool {
		lo, hi := atspiStates(target{n: n})
		if b < 32 {
			return lo&(1<<b) != 0
		}
		return hi&(1<<(b-32)) != 0
	}
	if !has(&Node{Role: RoleTextField, States: Invalid}, sInvalidEntry) || has(&Node{Role: RoleTextField}, sInvalidEntry) {
		t.Error("invalid-entry")
	}
	if !has(&Node{Role: RoleList, States: Busy}, sBusy) || has(&Node{Role: RoleList, States: Busy}, sIndeterminate) {
		t.Error("busy list")
	}
	if !has(&Node{Role: RoleProgressBar, States: Busy}, sIndeterminate) {
		t.Error("busy progress bar is indeterminate")
	}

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
	a, err := Open(context.Background(), &Options{AppName: "invalid"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+a.bus.c.Name+"'")
	a.Update(1, sampleTree("OK", "", 2))
	<-cl.sig
	next := sampleTree("OK", "", 2)
	next.Nodes[3].States |= Invalid
	next.Nodes[3].Bounds = gfx.Rect{X: 10, Y: 50, W: 200, H: 30}
	a.Update(1, next)
	select {
	case m := <-cl.sig:
		vs, _ := m.Values()
		if m.Path != nodePath(1, 3) || m.Member != "StateChanged" || vs[0] != "invalid-entry" || vs[1] != int32(1) {
			t.Errorf("event %s %s %v", m.Path, m.Member, vs[:2])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no invalid-entry event")
	}
}
