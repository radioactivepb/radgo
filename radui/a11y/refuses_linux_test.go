package a11y

import (
	"context"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/gfx"
)

// A client that asks for what a node refuses is told so, and OnRequest is
// not called (radgo #257).
func TestRefusedRequests(t *testing.T) {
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
	reqs := make(chan Request, 16)
	a, err := Open(context.Background(), &Options{AppName: "test app", OnRequest: func(r Request) { reqs <- r }})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)

	edits := KindsOf(SetText, InsertText, DeleteText)
	tree := sampleTree("OK", "hello", 0)
	field := *tree.Nodes[3]
	node := func(id uint64, change func(n *Node)) {
		n := field
		n.ID = id
		n.Bounds = gfx.Rect{W: 10, H: 10}
		change(&n)
		tree.Nodes[id] = &n
		tree.Nodes[1].Children = append(tree.Nodes[1].Children, id)
	}
	node(5, func(n *Node) { n.Role = RoleTerminal; n.Refuses = edits | KindsOf(SetSelection) })
	node(6, func(n *Node) { n.Refuses = KindsOf(InsertText) })
	node(7, func(n *Node) { n.States |= ReadOnly })
	node(8, func(n *Node) { n.States |= Disabled })
	tree.Nodes[4].Refuses = KindsOf(SetValue)
	a.Update(7, tree)

	for id, want := range map[uint64]bool{3: true, 5: false, 6: true} {
		ifs := cl.call(app, nodePath(7, id), ifAcc, "GetInterfaces", "")[0].([]string)
		if got := slices.Contains(ifs, ifEdit); got != want {
			t.Errorf("node %d has EditableText: %v, want %v", id, got, want)
		}
	}
	for _, c := range []struct {
		id            uint64
		iface, member string
		sig           string
		args          []any
		want          bool
	}{
		{3, ifText, "SetSelection", "iii", []any{int32(0), int32(1), int32(2)}, true},
		{5, ifText, "SetSelection", "iii", []any{int32(0), int32(1), int32(2)}, false},
		{5, ifText, "SetCaretOffset", "i", []any{int32(1)}, false},
		{7, ifText, "SetCaretOffset", "i", []any{int32(1)}, true},
		{8, ifText, "SetCaretOffset", "i", []any{int32(1)}, false},
		{5, ifComp, "GrabFocus", "", nil, true},
		{8, ifComp, "GrabFocus", "", nil, false},
		{6, ifEdit, "SetTextContents", "s", []any{"x"}, true},
		{6, ifEdit, "InsertText", "isi", []any{int32(0), "x", int32(1)}, false},
		{7, ifEdit, "SetTextContents", "s", []any{"x"}, false},
		{8, ifEdit, "SetTextContents", "s", []any{"x"}, false},
		{6, ifEdit, "DeleteText", "ii", []any{int32(0), int32(1)}, true},
	} {
		got := cl.call(app, nodePath(7, c.id), c.iface, c.member, c.sig, c.args...)[0]
		if got != c.want {
			t.Errorf("%s on node %d: %v, want %v", c.member, c.id, got, c.want)
		}
		if c.want {
			if r := <-reqs; r.Node != c.id {
				t.Errorf("%s on node %d: request %+v", c.member, c.id, r)
			}
		}
	}
	// Setting a property has no answer, so a refusal is an error.
	if _, err := cl.k.call(app, nodePath(7, 4), ifProps, "Set", "ssv", ifValue, "CurrentValue", dbus.Variant{Sig: "d", Value: 6.0}); err == nil {
		t.Error("refused CurrentValue was accepted")
	}
	a.Close()
	select {
	case r := <-reqs:
		t.Errorf("a refused request arrived: %+v", r)
	default:
	}
}
