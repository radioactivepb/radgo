package a11y

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
	"git.radon.win/radon/radgo/radui/gfx"
)

// A terminal is one node with the terminal role (60, as VTE terminals
// expose) and a multi-line Text that Orca reads.
func TestTerminalRole(t *testing.T) {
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
	a, err := Open(context.Background(), &Options{AppName: "term"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	screen := "$ ls\nfile\n$ "
	a.Update(1, &Tree{Root: 1, Focus: 2, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Name: "Terminal", States: Active, Bounds: gfx.Rect{W: 640, H: 480}, Children: []uint64{2}},
		2: {ID: 2, Role: RoleTerminal, Name: "Terminal", States: Focusable | Focused | Editable | Multiline,
			Bounds: gfx.Rect{W: 640, H: 480}, Text: &Text{Value: screen, Caret: len(screen), SelStart: len(screen), SelEnd: len(screen)}},
	}})
	cl.skipWindow()

	term := nodePath(1, 2)
	if v := cl.call(app, term, ifAcc, "GetRole", "")[0]; v != uint32(60) {
		t.Errorf("terminal role %v, want 60", v)
	}
	if v := cl.call(app, term, ifAcc, "GetRoleName", "")[0]; v != "terminal" {
		t.Errorf("terminal role name %v", v)
	}
	if v := cl.call(app, term, ifAcc, "GetInterfaces", "")[0]; !reflect.DeepEqual(v, []string{ifAcc, ifComp, ifText, ifEdit}) {
		t.Errorf("interfaces %v", v)
	}
	st := cl.call(app, term, ifAcc, "GetState", "")[0].([]any)
	lo := st[0].(uint32)
	for _, b := range []int{sFocusable, sFocused, sEditable, sMultiLine} {
		if lo&(1<<b) == 0 {
			t.Errorf("terminal lacks state %d (%b)", b, lo)
		}
	}
	if lo&(1<<sSingleLine) != 0 {
		t.Errorf("terminal is single-line (%b)", lo)
	}
	if v := cl.prop(app, term, ifText, "CharacterCount"); v != int32(len(screen)) {
		t.Errorf("character count %v", v)
	}
	if v := cl.prop(app, term, ifText, "CaretOffset"); v != int32(len(screen)) {
		t.Errorf("caret %v", v)
	}
	if v := cl.call(app, term, ifText, "GetText", "ii", int32(0), int32(-1))[0]; v != screen {
		t.Errorf("GetText %q", v)
	}
	// Line 1 ("file\n") by offset, as Orca reads a row.
	if v := cl.call(app, term, ifText, "GetStringAtOffset", "iu", int32(6), uint32(3)); !reflect.DeepEqual(v, []any{"file\n", int32(5), int32(10)}) {
		t.Errorf("line at 6: %v", v)
	}
}

// Scrolled output reaches listeners as the line gone and the new lines,
// and an app without OnRequest says no to requests (radgo #250).
func TestTerminalScrollEvents(t *testing.T) {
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
	a, err := Open(context.Background(), &Options{AppName: "term"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	screen := func(role Role, text string) *Tree {
		return &Tree{Root: 1, Focus: 2, Nodes: map[uint64]*Node{
			1: {ID: 1, Role: RoleWindow, Name: "Terminal", States: Active, Children: []uint64{2}},
			2: {ID: 2, Role: role, Name: "Terminal", States: Focusable | Focused | Editable | Multiline,
				Text: &Text{Value: text, Caret: len(text), SelStart: len(text), SelEnd: len(text)}},
		}}
	}
	// events are the changes of the text up to the caret's move, which
	// comes last.
	events := func() (out []string) {
		for {
			select {
			case m := <-cl.sig:
				vs, err := m.Values()
				if err != nil {
					t.Fatal(err)
				}
				switch m.Member {
				case "TextChanged":
					out = append(out, fmt.Sprintf("%v %v %v %q", vs[0], vs[1], vs[2], vs[3]))
				case "TextCaretMoved":
					return out
				}
			case <-time.After(10 * time.Second):
				t.Fatalf("no caret event after %q", out)
			}
		}
	}
	before, after := "one\ntwo\n$ ls", "two\n$ ls\nfile\n$ "
	a.Update(1, screen(RoleTerminal, before))
	a.Update(1, screen(RoleTerminal, after))
	if got, want := events(), []string{`delete 0 4 "one\n"`, `insert 8 8 "\nfile\n$ "`}; !reflect.DeepEqual(got, want) {
		t.Errorf("terminal: %q, want %q", got, want)
	}
	// Output above a prompt that is drawn again reaches the caret, which
	// Orca looks at (radgo #259).
	a.Update(1, screen(RoleTerminal, "$ \nfile\n$ "))
	events()
	a.Update(1, screen(RoleTerminal, "file\nout\n$ "))
	if got, want := events(), []string{`delete 0 3 "$ \n"`, `delete 5 2 "$ "`, `insert 5 6 "out\n$ "`}; !reflect.DeepEqual(got, want) {
		t.Errorf("output above the prompt: %q, want %q", got, want)
	}
	// A prompt that comes just after the output is told of with it: Orca
	// asks for the caret too late to see it between the two.
	a.Update(1, screen(RoleTerminal, "$ run\n"))
	events()
	a.Update(1, screen(RoleTerminal, "$ run\ndone\n"))
	a.Update(1, screen(RoleTerminal, "$ run\ndone\n$ "))
	if got, want := events(), []string{`insert 6 7 "done\n$ "`}; !reflect.DeepEqual(got, want) {
		t.Errorf("output and prompt: %q, want %q", got, want)
	}
	// Typed letters don't wait, however fast they come.
	a.Update(1, screen(RoleTerminal, "$ run\ndone\n$ l"))
	a.Update(1, screen(RoleTerminal, "$ run\ndone\n$ ls"))
	for _, want := range [][]string{{`insert 13 1 "l"`}, {`insert 14 1 "s"`}} {
		if got := events(); !reflect.DeepEqual(got, want) {
			t.Errorf("typed: %q, want %q", got, want)
		}
	}
	// What waits goes out before the keyboard leaves, and not after the
	// window is gone.
	a.Update(1, screen(RoleTerminal, "$ run\ndone\n$ ls\nx"))
	away := screen(RoleTerminal, "$ run\ndone\n$ ls\nx")
	away.Focus = 1
	a.Update(1, away)
	if got, want := events(), []string{`insert 15 2 "\nx"`}; !reflect.DeepEqual(got, want) {
		t.Errorf("before the focus moves: %q, want %q", got, want)
	}
	a.events.Lock()
	if len(a.held) != 0 || a.timer != nil {
		t.Error("events still wait after they were sent")
	}
	a.events.Unlock()
	a.Update(1, screen(RoleTerminal, "$ gone\n$ "))
	a.Remove(1)
	a.events.Lock()
	if len(a.held) != 0 || a.timer != nil {
		t.Error("events wait for a removed window")
	}
	a.events.Unlock()
	a.Update(1, screen(RoleTerminal, before))
	// Any other text has no top that lines go off.
	a.Update(2, screen(RoleTextArea, before))
	a.Update(2, screen(RoleTextArea, after))
	if got, want := events(), []string{`delete 0 12 "one\ntwo\n$ ls"`, `insert 0 16 "two\n$ ls\nfile\n$ "`}; !reflect.DeepEqual(got, want) {
		t.Errorf("text area: %q, want %q", got, want)
	}

	term := nodePath(1, 2)
	for _, c := range []struct {
		iface, member, sig string
		args               []any
	}{
		{ifText, "SetCaretOffset", "i", []any{int32(1)}},
		{ifText, "SetSelection", "iii", []any{int32(0), int32(0), int32(1)}},
		{ifComp, "GrabFocus", "", nil},
		{ifEdit, "InsertText", "isi", []any{int32(0), "x", int32(1)}},
	} {
		if v := cl.call(app, term, c.iface, c.member, c.sig, c.args...)[0]; v != false {
			t.Errorf("%s without OnRequest: %v, want false", c.member, v)
		}
	}
}

// Every role maps to an AT-SPI role with a name.
func TestRoleMapComplete(t *testing.T) {
	for r := RoleNone; r <= RoleTerminal; r++ {
		if int(r) >= len(roleMap) {
			t.Fatalf("role %d has no AT-SPI role", r)
		}
		if _, ok := roleNames[roleMap[r]]; !ok {
			t.Errorf("role %d: AT-SPI role %d has no name", r, roleMap[r])
		}
	}
}
