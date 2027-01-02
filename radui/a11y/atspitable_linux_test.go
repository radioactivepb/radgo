package a11y

import (
	"context"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/dbus"
)

// tableTree is a window with a table of rows rows and 2 columns, of
// which the third and fourth rows are in view.
func tableTree(rows int, expanded State, off State) *Tree {
	return &Tree{Root: 1, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Children: []uint64{2}},
		2: {ID: 2, Role: RoleTable, Name: "Files", Grid: &Grid{Rows: rows, Cols: 2}, Children: []uint64{3, 4, 10, 20}},
		3: {ID: 3, Role: RoleColumnHeader, Name: "Name", Cell: &Cell{Row: -1, Col: 0}},
		4: {ID: 4, Role: RoleColumnHeader, Name: "Size", Cell: &Cell{Row: -1, Col: 1}},
		10: {ID: 10, Role: RoleTableRow, Name: "a, 1", States: Selectable | Expandable | expanded, Pos: 3, SetSize: rows,
			Children: []uint64{11, 12}},
		11: {ID: 11, Role: RoleTableCell, Name: "a", Cell: &Cell{Row: 2, Col: 0}},
		12: {ID: 12, Role: RoleTableCell, Name: "1", States: off, Cell: &Cell{Row: 2, Col: 1}},
		20: {ID: 20, Role: RoleTableRow, Name: "b, 2", States: Selectable | Selected, Pos: 4, SetSize: rows,
			Children: []uint64{21, 22}},
		21: {ID: 21, Role: RoleTableCell, Name: "b", Cell: &Cell{Row: 3, Col: 0}},
		22: {ID: 22, Role: RoleTableCell, Name: "2", Cell: &Cell{Row: 3, Col: 1}},
	}}
}

func TestAtspiTable(t *testing.T) {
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
	a, err := Open(context.Background(), &Options{AppName: "table"})
	if err != nil {
		t.Fatal(err)
	}
	defer a.Close()
	app := a.bus.c.Name
	cl := newClient(t, nil)
	cl.call("org.freedesktop.DBus", "/org/freedesktop/DBus", "org.freedesktop.DBus", "AddMatch", "s", "type='signal',sender='"+app+"'")
	a.Update(1, tableTree(100000, 0, 0))
	<-cl.sig

	table := nodePath(1, 2)
	ref := func(id uint64) []any { return []any{app, nodePath(1, id)} }
	null := []any{app, nullPath}
	has := func(id uint64, iface string) bool {
		vs := cl.call(app, nodePath(1, id), ifAcc, "GetInterfaces", "")[0]
		return strings.Contains(fmtArgs([]any{vs}), iface+" ") || strings.Contains(fmtArgs([]any{vs}), iface+"]")
	}
	for id, want := range map[uint64][2]bool{1: {false, false}, 2: {true, false}, 3: {false, false}, 10: {false, false}, 11: {false, true}} {
		if got := [2]bool{has(id, ifTable), has(id, ifTableCell)}; got != want {
			t.Errorf("node %d: Table and TableCell %v, want %v", id, got, want)
		}
	}

	check := func(what string, got, want any) {
		t.Helper()
		if fmtArgs([]any{got}) != fmtArgs([]any{want}) {
			t.Errorf("%s: %v, want %v", what, got, want)
		}
	}
	for name, want := range map[string]any{"NRows": 100000, "NColumns": 2, "NSelectedRows": 1, "NSelectedColumns": 0} {
		check(name, cl.prop(app, table, ifTable, name), want)
	}
	ask := func(member, sig string, args ...any) []any {
		t.Helper()
		return cl.call(app, table, ifTable, member, sig, args...)
	}
	cell := func(row, col int32, want []any) {
		t.Helper()
		check("cell", ask("GetAccessibleAt", "ii", row, col)[0], want)
	}
	cell(2, 0, ref(11))
	cell(3, 1, ref(22))
	cell(0, 0, null) // out of view
	cell(100000, 0, null)
	cell(-1, 0, null)
	cell(2, 2, null)
	cell(math.MaxInt32, math.MinInt32, null)
	check("header", ask("GetColumnHeader", "i", int32(1))[0], ref(4))
	check("no header", ask("GetColumnHeader", "i", int32(2))[0], null)
	check("column name", ask("GetColumnDescription", "i", int32(0))[0], "Name")
	check("no column name", ask("GetColumnDescription", "i", int32(-5))[0], "")
	check("index", ask("GetIndexAt", "ii", int32(3), int32(1))[0], 7)
	check("no index", ask("GetIndexAt", "ii", int32(-1), int32(0))[0], -1)
	check("row at", ask("GetRowAtIndex", "i", int32(7))[0], 3)
	check("column at", ask("GetColumnAtIndex", "i", int32(7))[0], 1)
	check("row past the end", ask("GetRowAtIndex", "i", int32(200000))[0], -1)
	check("extents", ask("GetRowColumnExtentsAtIndex", "i", int32(7)), []any{true, 3, 1, 1, 1, true})
	check("selected rows", ask("GetSelectedRows", "")[0], []any{int32(3)})
	check("row selected", ask("IsRowSelected", "i", int32(3))[0], true)
	check("row not selected", ask("IsRowSelected", "i", int32(2))[0], false)
	check("add selection", ask("AddRowSelection", "i", int32(2))[0], false)

	c22 := nodePath(1, 22)
	check("position", cl.prop(app, c22, ifTableCell, "Position"), []any{int32(3), int32(1)})
	check("row span", cl.prop(app, c22, ifTableCell, "RowSpan"), 1)
	check("table", cl.prop(app, c22, ifTableCell, "Table"), ref(2))
	check("span", cl.call(app, c22, ifTableCell, "GetRowColumnSpan", ""), []any{3, 1, 1, 1})
	check("header cells", cl.call(app, c22, ifTableCell, "GetColumnHeaderCells", "")[0], []any{ref(4)})

	// A filter, a row opened and a cell scrolled out sideways.
	a.Update(1, tableTree(5, Expanded, Offscreen))
	var got []string
	deadline := time.After(5 * time.Second)
	for len(got) == 0 || !strings.Contains(got[len(got)-1], "expanded") {
		select {
		case m := <-cl.sig:
			vs, _ := m.Values()
			got = append(got, strings.TrimPrefix(m.Path, pathPrefix)+" "+m.Member+":"+vs[0].(string)+":"+fmtArgs(vs[1:2]))
		case <-deadline:
			t.Fatalf("events so far: %q", got)
		}
	}
	// Nothing follows for the cell: wait for a call's answer, which
	// comes after the signals sent before it.
	check("rows now", cl.prop(app, table, ifTable, "NRows"), 5)
	for len(cl.sig) > 0 {
		m := <-cl.sig
		got = append(got, strings.TrimPrefix(m.Path, pathPrefix)+" "+m.Member)
	}
	want := []string{"1_2 ModelChanged::0", "1_2 RowReordered::0",
		"1_10 StateChanged:collapsed:0", "1_10 StateChanged:expanded:1"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("events\n got %q\nwant %q", got, want)
	}
	if slices.ContainsFunc(got, func(s string) bool { return strings.HasPrefix(s, "1_12 ") }) {
		t.Errorf("events for a cell out of view: %q", got)
	}
}

// TestAtspiTableHuge keeps an app's numbers within AT-SPI's.
func TestAtspiTableHuge(t *testing.T) {
	a := &Adapter{}
	w := &window{tree: tableTree(math.MaxInt, 0, 0), parent: map[uint64]uint64{}}
	tg := target{win: 1, w: w, n: w.tree.Nodes[2]}
	if v, _ := a.tableProperty(tg, "NRows"); v != int32(math.MaxInt32) {
		t.Errorf("rows %v", v)
	}
	w.tree.Nodes[2].Grid.Cols = math.MaxInt
	if _, out, _ := a.table(tg, "GetIndexAt", []any{int32(math.MaxInt32 - 1), int32(math.MaxInt32 - 1)}); out[0] != int32(-1) {
		t.Errorf("index %v", out[0])
	}
}

// A slider that steps by parts of one says its value with them.
func TestValueText(t *testing.T) {
	for _, c := range []struct {
		role Role
		v    Value
		want string
	}{
		{RoleSlider, Value{Step: 0.1, Now: 3.1000000000000001}, "3.1"},
		{RoleSlider, Value{Step: 0.1, Now: 3}, "3"},
		{RoleSlider, Value{Step: 0.25, Now: 3.25}, "3.25"},
		{RoleSlider, Value{Step: 0.1, Now: 2.5, Text: "2:30"}, "2:30"},
		{RoleSlider, Value{Step: 1, Now: 3}, ""},
		{RoleSlider, Value{Now: 3}, ""},
		{RoleSlider, Value{Step: 0.1, Now: math.NaN()}, ""},
		{RoleProgressBar, Value{Step: 0.01, Now: 0.5}, ""},
	} {
		if got := valueText(&Node{Role: c.role, Value: &c.v}); got != c.want {
			t.Errorf("%v %+v: %q, want %q", c.role, c.v, got, c.want)
		}
	}
}
