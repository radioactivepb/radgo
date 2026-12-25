//go:build linux

package a11y

import (
	"context"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// Attribute runs and links over the bus. Offsets are characters there
// and bytes in the tree: an emoji and a combining accent come first.
func TestTextAttributesAndLinks(t *testing.T) {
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

	const value = "\U0001F600 e\u0301 bold link end \ufffc"
	// Bytes: emoji 0-4, space, e + accent 5-8, space, "bold" 9-13,
	// space, "link" 14-18, " end " and the picture's U+FFFC 23-26.
	tree := func(bold TextAttr) *Tree {
		tr := sampleTree("OK", value, 2)
		tr.Nodes[3].Children = []uint64{9, 10}
		tr.Nodes[3].Text.Runs = []TextRun{{Start: 9, End: 13, Attrs: bold}, {Start: 14, End: 18, Link: 9}, {Start: 23, End: 26, Image: 10}}
		tr.Nodes[10] = &Node{ID: 10, Role: RoleImage, Name: "A red kite", Description: "not an address"}
		tr.Nodes[9] = &Node{ID: 9, Role: RoleLink, Name: "link", Description: "https://x.org"}
		return tr
	}
	a.Update(7, tree(TextBold))
	<-cl.sig
	field, link, pic := nodePath(7, 3), nodePath(7, 9), nodePath(7, 10)

	// Character 7 is in "bold": characters 5 to 9.
	got := cl.call(app, field, ifText, "GetAttributeRun", "ib", int32(7), true)
	if m, _ := got[0].(map[any]any); len(got) != 3 || got[1] != int32(5) || got[2] != int32(9) {
		t.Errorf("run at 7: %v %v", m, got[1:])
	}
	if v := cl.call(app, field, ifText, "GetAttributeValue", "is", int32(7), "weight")[0]; v != "700" {
		t.Errorf("weight %v", v)
	}
	// The plain text before it, and offsets out of range.
	got = cl.call(app, field, ifText, "GetAttributeRun", "ib", int32(0), true)
	if got[1] != int32(0) || got[2] != int32(5) {
		t.Errorf("run at 0: %v", got[1:])
	}
	for _, o := range []int32{-1, 1000} {
		cl.call(app, field, ifText, "GetAttributeRun", "ib", o, true)
	}

	if n := cl.call(app, field, ifHyper, "GetNLinks", "")[0]; n != int32(1) {
		t.Errorf("links %v", n)
	}
	for i, want := range map[int32]int32{10: 0, 13: 0, 9: -1, 14: -1, 19: -1} {
		if got := cl.call(app, field, ifHyper, "GetLinkIndex", "i", i)[0]; got != want {
			t.Errorf("link at %d = %v, want %d", i, got, want)
		}
	}
	cl.call(app, field, ifHyper, "GetLink", "i", int32(0))
	// Past the last link, and past a Hyperlink's one anchor, is no object,
	// under this program's name: libatspi aborts on an empty one.
	for _, c := range [][]any{
		cl.call(app, field, ifHyper, "GetLink", "i", int32(1)),
		cl.call(app, pic, ifLink, "GetObject", "i", int32(1)),
	} {
		if v, _ := c[0].([]any); len(v) != 2 || v[0] != app || v[1] != nullPath {
			t.Errorf("no object is %v, want %s %s", v, app, nullPath)
		}
	}
	if s, e := cl.prop(app, link, ifLink, "StartIndex"), cl.prop(app, link, ifLink, "EndIndex"); s != int32(10) || e != int32(14) {
		t.Errorf("link range %v to %v", s, e)
	}
	if r := cl.call(app, link, ifLink, "GetIndexRange", ""); len(r) != 2 || r[0] != int32(10) || r[1] != int32(14) {
		t.Errorf("index range %v", r)
	}
	if n := cl.prop(app, link, ifLink, "NAnchors"); n != int32(1) {
		t.Errorf("NAnchors %T %v", n, n)
	}
	if u := cl.call(app, link, ifLink, "GetURI", "i", int32(0))[0]; u != "https://x.org" {
		t.Errorf("URI %v", u)
	}

	// The picture has its place as a Hyperlink, with no address. The text
	// does not list it above: Orca would say "link" after it. Nor has it
	// a link's action.
	if v, _ := cl.call(app, pic, ifLink, "GetObject", "i", int32(0))[0].([]any); len(v) != 2 || v[1] != pic {
		t.Errorf("its object is %v", v)
	}
	if s, e := cl.prop(app, pic, ifLink, "StartIndex"), cl.prop(app, pic, ifLink, "EndIndex"); s != int32(19) || e != int32(20) {
		t.Errorf("picture range %v to %v", s, e)
	}
	if u := cl.call(app, pic, ifLink, "GetURI", "i", int32(0))[0]; u != "" {
		t.Errorf("picture URI %q", u)
	}
	if v, _ := cl.call(app, pic, ifAcc, "GetInterfaces", "")[0].([]string); !slices.Contains(v, ifLink) || slices.Contains(v, ifAction) {
		t.Errorf("picture interfaces %v", v)
	}

	// The format alone changes: an event says so.
	a.Update(7, tree(TextItalic))
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m := <-cl.sig:
			if m.Member == "TextAttributesChanged" {
				return
			}
		case <-deadline:
			t.Fatal("no TextAttributesChanged")
		}
	}
}
