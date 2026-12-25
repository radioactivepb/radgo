//go:build linux

package a11y

import (
	"context"
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// A link in a text, and the text of a check box, as Orca needs them: the
// link's words once in flat review, "link" in object navigation and the
// box named by its task once (#468).
func TestLinkAndCheckBoxRelations(t *testing.T) {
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
	reqs := make(chan Request, 8)
	a, err := Open(context.Background(), &Options{AppName: "test app", OnRequest: func(r Request) { reqs <- r }})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")

	text := func(value string, link uint64, a, b int) *Text {
		return &Text{Value: value, Runs: []TextRun{{Start: a, End: b, Link: link}}}
	}
	link := func(id uint64, name string, acts ...Action) *Node {
		return &Node{ID: id, Role: RoleLink, Name: name, Actions: acts}
	}
	nodes := []*Node{
		{ID: 1, Role: RoleWindow, Name: "Window", Children: []uint64{2, 3, 5, 6, 8, 10, 12, 13, 14, 15, 16}},
		// A paragraph.
		{ID: 2, Role: RoleLabel, Name: "see docs", Text: text("see docs", 20, 4, 8), Children: []uint64{20}},
		link(20, "docs", Click),
		// A list item, a heading and a text area that can't follow links.
		{ID: 3, Role: RoleListItem, Name: "• see docs", Text: text("• see docs", 30, 8, 12), Children: []uint64{30}},
		link(30, "docs", Click),
		{ID: 5, Role: RoleHeading, Name: "see docs", Level: 2, Text: text("see docs", 50, 4, 8), Children: []uint64{50}},
		link(50, "docs", Click),
		{ID: 6, Role: RoleTextArea, Name: "Notes", Text: text("see docs", 60, 4, 8), Children: []uint64{60}},
		link(60, "docs"),
		// A linked picture, which the text has as U+FFFC only.
		{ID: 8, Role: RoleTextArea, Name: "Page", Text: text("a \uFFFC", 80, 2, 5), Children: []uint64{80}},
		link(80, "cat", Click),
		// A link outside any text.
		link(10, "home", Click),
		// A task as DocView has it: the box, then its text.
		{ID: 12, Role: RoleCheckBox, Name: "finished task", Actions: []Action{Click}},
		{ID: 13, Role: RoleLabel, Name: "finished task", Text: &Text{Value: "finished task"}},
		// A box with its own name, before another text.
		{ID: 14, Role: RoleCheckBox, Name: "Notify me", Actions: []Action{Click}},
		{ID: 15, Role: RoleLabel, Name: "Elsewhere", Text: &Text{Value: "Elsewhere"}},
		// A task whose text is its list item's.
		{ID: 16, Role: RoleListItem, Name: "open task docs", Text: text("open task docs", 18, 10, 14), Children: []uint64{17, 18}},
		{ID: 17, Role: RoleCheckBox, Name: "open task docs", Actions: []Action{Click}},
		link(18, "docs", Click),
	}
	tr := &Tree{Root: 1, Nodes: map[uint64]*Node{}}
	for _, n := range nodes {
		tr.Nodes[n.ID] = n
	}
	a.Update(7, tr)
	<-cl.sig

	const labelFor, labelledBy = uint32(1), uint32(2)
	for id, want := range map[uint64][2]uint64{ // relation and its target; 0 is none
		20: {}, 30: {1, 3}, 50: {1, 5}, 60: {1, 6}, 80: {}, 10: {},
		12: {2, 13}, 13: {1, 12}, 14: {}, 15: {}, 16: {1, 17}, 17: {2, 16}, 18: {1, 17},
		2: {}, 3: {},
	} {
		got := cl.call(app, nodePath(7, id), ifAcc, "GetRelationSet", "")[0].([]any)
		if want[0] == 0 {
			if len(got) != 0 {
				t.Errorf("node %d: relations %v, want none", id, got)
			}
			continue
		}
		kind := labelFor
		if want[0] == 2 {
			kind = labelledBy
		}
		if len(got) != 1 {
			t.Errorf("node %d: relations %v", id, got)
			continue
		}
		rel := got[0].([]any)
		targets := rel[1].([]any)
		if rel[0] != kind || len(targets) != 1 || fmt.Sprint(targets[0].([]any)[1]) != nodePath(7, want[1]) {
			t.Errorf("node %d: relation %v, want %d to node %d", id, rel, kind, want[1])
		}
	}

	// A link's action is jump, the only one, also when it does nothing.
	for _, id := range []uint64{20, 30, 60, 10} {
		p := nodePath(7, id)
		if n := cl.prop(app, p, ifAction, "NActions"); n != int32(1) {
			t.Errorf("link %d: %v actions", id, n)
		}
		if name := cl.call(app, p, ifAction, "GetName", "i", int32(0))[0]; name != "jump" {
			t.Errorf("link %d: action %q", id, name)
		}
	}
	if name := cl.call(app, nodePath(7, 12), ifAction, "GetName", "i", int32(0))[0]; name != "click" {
		t.Errorf("check box action %q", name)
	}
	if ok := cl.call(app, nodePath(7, 60), ifAction, "DoAction", "i", int32(0))[0]; ok != false {
		t.Errorf("a link that can't be followed: DoAction %v", ok)
	}
	if ok := cl.call(app, nodePath(7, 30), ifAction, "DoAction", "i", int32(0))[0]; ok != true {
		t.Errorf("DoAction %v", ok)
	}
	if r := <-reqs; r.Node != 30 || r.Action != Click {
		t.Errorf("request %+v", r)
	}
	if len(reqs) != 0 {
		t.Errorf("more requests: %+v", <-reqs)
	}
}
