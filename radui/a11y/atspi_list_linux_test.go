//go:build linux

package a11y

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// A document's list is a list, not a list box, and its items hold their
// text and say where in the list they are (#300).
func TestAtspiDocumentList300(t *testing.T) {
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
	a, err := Open(context.Background(), &Options{AppName: "test app"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")

	const s = "• item"
	a.Update(7, &Tree{Root: 1, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Children: []uint64{2, 4, 6, 8}},
		2: {ID: 2, Role: RoleList, Children: []uint64{3}}, // a document's
		3: {ID: 3, Role: RoleListItem, Name: s, Pos: 2, SetSize: 5, Text: &Text{Value: s, Runs: []TextRun{}}},
		4: {ID: 4, Role: RoleList, States: Focusable, Children: []uint64{5}}, // a list box
		5: {ID: 5, Role: RoleListItem, Name: "a", States: Selectable},
		6: {ID: 6, Role: RoleList, Children: []uint64{7}}, // choices with no focus of their own
		7: {ID: 7, Role: RoleListItem, Name: "b", States: Selectable},
		8: {ID: 8, Role: RoleList}, // empty: nothing says what it is
	}})
	<-cl.sig

	for id, want := range map[uint64]uint32{2: 31, 3: 32, 4: 98, 6: 98, 8: 98} {
		if got := cl.call(app, nodePath(7, id), ifAcc, "GetRole", "")[0]; got != want {
			t.Errorf("node %d: role %v, want %d", id, got, want)
		}
	}
	if got := cl.call(app, nodePath(7, 2), ifAcc, "GetRoleName", "")[0]; got != "list" {
		t.Errorf("role name %v", got)
	}
	item := nodePath(7, 3)
	attrs, _ := cl.call(app, item, ifAcc, "GetAttributes", "")[0].(map[string]any)
	if attrs["posinset"] != "2" || attrs["setsize"] != "5" {
		t.Errorf("attributes %v", attrs)
	}
	attrs, _ = cl.call(app, nodePath(7, 5), ifAcc, "GetAttributes", "")[0].(map[string]any)
	if attrs["posinset"] != nil || attrs["setsize"] != nil {
		t.Errorf("an item without a place: %v", attrs)
	}
	// The list's own length, not one that a parent item would give.
	attrs, _ = cl.call(app, nodePath(7, 2), ifAcc, "GetAttributes", "")[0].(map[string]any)
	if attrs["setsize"] != "5" || attrs["posinset"] != nil {
		t.Errorf("list attributes %v", attrs)
	}
	if got := cl.call(app, item, ifText, "GetText", "ii", int32(0), int32(-1))[0]; got != s {
		t.Errorf("text %q", got)
	}
}

// A list box with nodes for only some of its items is a list to AT-SPI, or
// Orca says how many of them are "available" in place of how many there are
// (#652). It is a list box again once every item has a node, and a
// multi-select one stays one.
func TestAtspiPartialList652(t *testing.T) {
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
	a, err := Open(context.Background(), &Options{AppName: "test app"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")

	tree := func(size int) *Tree {
		return &Tree{Root: 1, Nodes: map[uint64]*Node{
			1: {ID: 1, Role: RoleWindow, Children: []uint64{2, 4}},
			2: {ID: 2, Role: RoleList, States: Focusable, Children: []uint64{3}},
			3: {ID: 3, Role: RoleListItem, Name: "a", States: Selectable, Pos: 1, SetSize: size},
			4: {ID: 4, Role: RoleList, States: Focusable | MultiSelect, Children: []uint64{5}},
			5: {ID: 5, Role: RoleListItem, Name: "b", States: Selectable, Pos: 1, SetSize: size},
		}}
	}
	check := func(list, multi uint32) {
		t.Helper()
		for id, want := range map[uint64]uint32{2: list, 4: multi} {
			if got := cl.call(app, nodePath(7, id), ifAcc, "GetRole", "")[0]; got != want {
				t.Errorf("node %d: role %v, want %d", id, got, want)
			}
		}
	}
	a.Update(7, tree(5000))
	<-cl.sig
	check(31, 98)
	attrs, _ := cl.call(app, nodePath(7, 2), ifAcc, "GetAttributes", "")[0].(map[string]any)
	if attrs["setsize"] != "5000" {
		t.Errorf("list attributes %v", attrs)
	}
	a.Update(7, tree(1))
	select {
	case m := <-cl.sig:
		if vs, _ := m.Values(); m.Path != nodePath(7, 2) || m.Member != "PropertyChange" || vs[0] != "accessible-role" {
			t.Errorf("signal %s %v on %s", m.Member, vs, m.Path)
		}
	case <-time.After(5 * time.Second):
		t.Error("no role change")
	}
	check(98, 98)
}
