package a11y

import (
	"context"
	"reflect"
	"testing"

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
	<-cl.sig // the window is added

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
