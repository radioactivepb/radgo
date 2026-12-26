package a11y

import (
	"slices"
	"testing"
)

// A tree item that offers Expand or Collapse takes VoiceOver's
// disclosure command (setAccessibilityDisclosed:) on macOS; the bit is
// the same either way, so expanding does not rebuild the element. An
// expander's header, a disclosure triangle, is pressed instead (issue #9).
func TestActionMaskDisclose(t *testing.T) {
	for _, c := range []struct {
		n    *Node
		want uint8
	}{
		{&Node{Role: RoleTreeItem, Actions: []Action{Click, Expand}}, axPress | axDisclose},
		{&Node{Role: RoleTreeItem, Actions: []Action{Click, Collapse}}, axPress | axDisclose},
		{&Node{Role: RoleTreeItem, Actions: []Action{Click}}, axPress},
		{&Node{Role: RoleButton, States: Expandable, Actions: []Action{Click, Expand}}, axPress},
		{&Node{Role: RoleSlider, Actions: []Action{Increment, Decrement}}, axIncrement | axDecrement},
		{&Node{Role: RoleButton, Actions: []Action{ShowMenu}}, axShowMenu},
		{&Node{Role: RoleTableRow, Level: 1, Pos: 3, Actions: []Action{Expand}}, axDisclose | axReveal},
		{&Node{Role: RoleTableRow, Pos: 3, Actions: []Action{Expand}}, axReveal},
		{&Node{Role: RoleTableCell, Cell: &Cell{Row: 2}, Actions: []Action{Click}}, axPress | axReveal},
		{&Node{Role: RoleTableCell}, 0}, // a calendar's
	} {
		if got := actionMask(c.n); got != c.want {
			t.Errorf("actionMask(%v %v) = %#b, want %#b", c.n.Role, c.n.Actions, got, c.want)
		}
	}
}

// The keyboard focus can be set on an element that takes it now, as on
// Windows and Linux; taking it away asks for nothing (#244).
func TestFocusRequest(t *testing.T) {
	area := &Node{Role: RoleTextArea, States: Focusable | Editable, Text: &Text{}}
	for _, c := range []struct {
		n    *Node
		arg  uintptr
		want bool
	}{
		{area, 1, true},
		{area, 0xff01, true}, // only the low byte counts
		{area, 0, false},
		{area, 0xff00, false},
		{&Node{Role: RoleButton, States: Focusable}, 1, true},
		{&Node{Role: RoleButton, States: Focusable | Disabled}, 1, false},
		{&Node{Role: RoleLabel}, 1, false},
		{nil, 1, false},
	} {
		if got := focusRequest(c.n, c.arg); got != c.want {
			t.Errorf("focusRequest(%+v, %#x) = %v, want %v", c.n, c.arg, got, c.want)
		}
	}
	if got, want := settableOf(area), (settable{focus: true, selection: true, text: true, mask: axText}); got != want {
		t.Errorf("text area: %+v, want %+v", got, want)
	}
	if got, want := settableOf(&Node{Role: RoleButton, States: Focusable}), (settable{focus: true}); got != want {
		t.Errorf("button: %+v, want %+v", got, want)
	}
}

func TestBareCells(t *testing.T) {
	tr := &Tree{Nodes: map[uint64]*Node{
		1: {Role: RoleTable, Children: []uint64{3, 4}}, // a calendar
		2: {Role: RoleTable, Children: []uint64{3, 5, 9}},
		3: {Role: RoleButton},
		4: {Role: RoleTableCell},
		5: {Role: RoleTableRow, Children: []uint64{4}},
	}}
	if !bareCells(tr, tr.Nodes[1]) || bareCells(tr, tr.Nodes[2]) {
		t.Error("want the table with a cell of its own only")
	}
}

func TestHasTreeRows(t *testing.T) {
	tree := func(level int) *Tree {
		return &Tree{Root: 1, Nodes: map[uint64]*Node{
			1: {ID: 1, Role: RoleTable, Children: []uint64{2, 3, 9}},
			2: {ID: 2, Role: RoleColumnHeader},
			3: {ID: 3, Role: RoleNone, Children: []uint64{4}},
			4: {ID: 4, Role: RoleTableRow, Level: level},
		}}
	}
	for level, want := range []bool{false, true} {
		tr := tree(level)
		if got := hasTreeRows(tr, tr.Nodes[1]); got != want {
			t.Errorf("rows of level %d: %v", level, got)
		}
	}
}

func TestAllRows(t *testing.T) {
	if got := allRows([]int{1, 4, 5}, []int{0, 3, 4}, 6, 9); !slices.Equal(got, []int{1, 9, 9, 4, 5, 9}) {
		t.Errorf("%v", got)
	}
	if got := allRows([]int{1, 2}, []int{0, 1}, 2, 9); !slices.Equal(got, []int{1, 2}) {
		t.Errorf("all there: %v", got)
	}
	if got := allRows([]int{1, 3, 4, 2}, []int{0, 2, 3, 1}, 4, 9); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Errorf("a pinned header last: %v", got)
	}
	if got := allRows([]int{1, 2}, []int{7, 8}, maxAllRows+1, 9); len(got) != 2 {
		t.Errorf("too many: %d", len(got))
	}
}

func TestRowParents(t *testing.T) {
	for _, c := range []struct{ levels, places, want []int }{
		{nil, nil, []int{}},
		{[]int{0, 0}, []int{0, 1}, []int{-1, -1}}, // a table
		{[]int{1, 2, 3, 2, 1, 2}, []int{0, 1, 2, 3, 4, 5}, []int{-1, 0, 1, 0, -1, 4}},
		{[]int{3, 3, 2, 3, 1, 2}, []int{7, 8, 9, 10, 11, 12}, []int{-1, -1, -1, 2, -1, 4}}, // scrolled down
		{[]int{1, 2, 2, 3, 2}, []int{0, 50, 51, 52, 90}, []int{-1, -1, -1, 2, -1}},         // with the first and last row
		{[]int{1, 3, 2}, []int{0, 2, 1}, []int{-1, 2, 0}},                                  // out of order
	} {
		if got := rowParents(c.levels, c.places); !slices.Equal(got, c.want) {
			t.Errorf("rowParents(%v) = %v, want %v", c.levels, got, c.want)
		}
	}
}

// Setting a row's disclosed attribute asks for Expand (YES) or Collapse
// (NO), but only when the row offers that action now: disclosing an
// expanded row, or a row without children, asks for nothing.
func TestDiscloseAction(t *testing.T) {
	collapsed := &Node{Role: RoleTreeItem, States: Expandable, Actions: []Action{Click, Expand}}
	expanded := &Node{Role: RoleTreeItem, States: Expandable | Expanded, Actions: []Action{Click, Collapse}}
	leaf := &Node{Role: RoleTreeItem, Actions: []Action{Click}}
	for _, c := range []struct {
		name string
		n    *Node
		arg  uintptr
		want Action
		ok   bool
	}{
		{"expand collapsed", collapsed, 1, Expand, true},
		{"collapse expanded", expanded, 1 << 8, Collapse, true}, // only the low byte is the BOOL
		{"expand expanded", expanded, 1, 0, false},
		{"collapse collapsed", collapsed, 0, 0, false},
		{"leaf", leaf, 1, 0, false},
		{"gone", nil, 1, 0, false},
	} {
		got, ok := discloseAction(c.n, c.arg)
		if got != c.want || ok != c.ok {
			t.Errorf("%s: got %v %v, want %v %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

// What is said when a dialog opens (issue #110): its title, that it is a
// dialog, and its message, as AppKit's alerts are read. A form is only
// named.
func TestDialogText(t *testing.T) {
	nodes := func(d *Node, kids ...*Node) *Tree {
		tr := &Tree{Root: 1, Nodes: map[uint64]*Node{1: {ID: 1, Role: RoleWindow, Children: []uint64{2}}, 2: d}}
		d.ID = 2
		for i, k := range kids {
			k.ID = uint64(i + 3)
			tr.Nodes[k.ID] = k
			d.Children = append(d.Children, k.ID)
		}
		return tr
	}
	label := func(s string) *Node { return &Node{Role: RoleLabel, Name: s} }
	button := func(s string) *Node { return &Node{Role: RoleButton, Name: s, States: Focusable} }
	for _, c := range []struct {
		name string
		d    *Node
		kids []*Node
		want string
	}{
		{"confirm", &Node{Name: "Delete note?"}, []*Node{{Role: RoleHeading, Name: "Delete note?"}, label("This cannot be undone."), button("Cancel"), button("Delete")},
			"Delete note? dialog. This cannot be undone."},
		{"form", &Node{Name: "Sign in"}, []*Node{label("Password"), {Role: RolePassword, States: Focusable, Text: &Text{Value: "hunter2"}}, button("OK")},
			"Sign in dialog"},
		{"described", &Node{Name: "Sign in", Description: "To the test server"}, []*Node{{Role: RoleTextField, States: Focusable}}, "Sign in dialog. To the test server"},
		{"no name", &Node{}, []*Node{label("Really?"), button("Yes")}, "dialog. Really?"},
		{"nothing to say", &Node{}, []*Node{button("Yes")}, ""},
	} {
		c.d.Role = RoleDialog
		if got := dialogText(nodes(c.d, c.kids...), c.d, "dialog"); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
	// The pieces of a list item's text are not said again after it.
	list := &Node{Name: "Note", Role: RoleDialog}
	items := nodes(list, &Node{Role: RoleList}, &Node{Role: RoleListItem, Name: "• read the guide first", Text: &Text{}},
		label("• read the"), label("first"))
	list.Children = []uint64{3}
	items.Nodes[3].Children = []uint64{4}
	items.Nodes[4].Children = []uint64{5, 6}
	if got := dialogText(items, list, "dialog"); got != "Note dialog. • read the guide first" {
		t.Errorf("list item pieces: %q", got)
	}
	// A tree that goes round is walked once.
	d := &Node{Name: "Loop"}
	l := label("x")
	tr := nodes(d, l)
	l.Children = []uint64{2, 3}
	if got := dialogText(tr, d, "dialog"); got != "Loop dialog. x" {
		t.Errorf("loop: %q", got)
	}
}

// A list's selected child is the item the arrow keys are on, selected or
// not. A list that selects several says nothing.
func TestPickedItem(t *testing.T) {
	tree := func(focus uint64, s State) *Tree {
		return &Tree{Root: 1, Focus: focus, Nodes: map[uint64]*Node{
			1: {ID: 1, Role: RoleWindow, Children: []uint64{2, 5}},
			2: {ID: 2, Role: RoleList, States: s, Children: []uint64{3, 4}},
			3: {ID: 3, Role: RoleListItem, States: Selected},
			4: {ID: 4, Role: RoleListItem},
			5: {ID: 5, Role: RoleGroup, Children: []uint64{6}},
			6: {ID: 6, Role: RoleListItem},
		}}
	}
	parent := func(n *Node) uint64 { return map[uint64]uint64{3: 2, 4: 2, 6: 5}[n.ID] }
	for _, c := range []struct {
		name       string
		t          *Tree
		list, item uint64
	}{
		{"selected", tree(3, 0), 2, 3},
		{"cursor off the selection", tree(4, 0), 2, 4},
		{"several", tree(4, MultiSelect), 0, 0},
		{"the list itself", tree(2, 0), 0, 0},
		{"no focus", tree(0, 0), 0, 0},
		{"not in a list", tree(6, 0), 0, 0},
	} {
		if list, item := pickedItem(c.t, parent); list != c.list || item != c.item {
			t.Errorf("%s: %d %d, want %d %d", c.name, list, item, c.list, c.item)
		}
	}
}

// On macOS a list whose rows say how many they are is a table (#272);
// others stay lists.
func TestListTable(t *testing.T) {
	list := func(items ...*Node) *Tree {
		tr := &Tree{Root: 1, Nodes: map[uint64]*Node{1: {ID: 1, Role: RoleList}}}
		for i, n := range items {
			n.ID = uint64(i + 2)
			tr.Nodes[n.ID] = n
			tr.Nodes[1].Children = append(tr.Nodes[1].Children, n.ID)
		}
		return tr
	}
	for _, c := range []struct {
		name string
		t    *Tree
		want bool
	}{
		{"rows", list(&Node{Role: RoleListItem, Pos: 3, SetSize: 500}), true},
		{"a header first", list(&Node{Role: RoleHeading, Pos: 1, SetSize: 500}, &Node{Role: RoleListItem, Pos: 2, SetSize: 500}), true},
		{"tiles", list(&Node{Role: RoleListItem}, &Node{Role: RoleListItem}), false},
		{"a menu", list(&Node{Role: RoleListItem, Pos: 1}, &Node{Role: RoleListItem, Pos: 2}), false},
		{"empty", list(), false},
		{"widgets", list(&Node{Role: RoleButton}), false},
	} {
		if got := listTable(c.t, c.t.Nodes[1]); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	tr := list(&Node{Role: RoleNone, Children: []uint64{3}}, &Node{Role: RoleListItem, Pos: 1, SetSize: 1})
	tr.Nodes[1].Children = []uint64{2}
	if !listTable(tr, tr.Nodes[1]) {
		t.Error("rows in a node without a role do not count")
	}
}

// The rows of such a table are its items and its sections' headers.
func TestTableRow(t *testing.T) {
	for _, c := range []struct {
		n    Node
		want Role
	}{
		{Node{Role: RoleListItem, Pos: 1}, RoleTableRow},
		{Node{Role: RoleHeading, Level: 2, Pos: 1}, RoleTableRow},
		{Node{Role: RoleHeading, Level: 2}, RoleHeading},
		{Node{Role: RoleListItem}, RoleListItem},
		{Node{Role: RoleTreeItem, Level: 2, Pos: 1}, RoleTreeItem},
		{Node{Role: RoleTextField}, RoleTextField},
	} {
		was := c.n
		got := tableRow(&c.n)
		if got.Role != c.want || got.Role == RoleTableRow && treeRow(got) {
			t.Errorf("%+v is shown as %+v, want role %v", was, got, c.want)
		}
		if c.n.Role != was.Role {
			t.Errorf("the tree's node was changed to %+v", c.n)
		}
	}
	if m := partMask(actionMask(&Node{Role: RoleTableRow, Pos: 1, Actions: []Action{Click, ShowMenu}})); m != axReveal|axPress {
		t.Errorf("a row's cell offers %b, want press and scroll", m)
	}
}

// A row with widgets in it needs a cell for them; one with cells does not.
func TestBareRow(t *testing.T) {
	tr := &Tree{Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleCheckBox}, 2: {ID: 2, Role: RoleTableCell},
		3: {ID: 3, Role: RoleNone, Children: []uint64{2}}, 4: {ID: 4, Role: RoleNone, Children: []uint64{1}},
		5: {ID: 5, Role: RoleTreeItem}, 6: {ID: 6, Role: RoleNone},
	}}
	for _, c := range []struct {
		kids []uint64
		want bool
	}{
		{nil, false}, {[]uint64{1}, true}, {[]uint64{2}, false}, {[]uint64{3}, false},
		{[]uint64{4}, true}, {[]uint64{5}, false}, {[]uint64{6, 1}, true}, {[]uint64{99}, true},
	} {
		if got := bareRow(tr, &Node{Role: RoleTableRow, Children: c.kids}); got != c.want {
			t.Errorf("children %v: %v, want %v", c.kids, got, c.want)
		}
	}
}

// A row's description, such as a command's keys or a setting's value, is in
// the text of its cell.
func TestCellText(t *testing.T) {
	for _, c := range []struct {
		n    *Node
		want string
	}{
		{&Node{Role: RoleTableRow, Name: "Size", Description: "12.5"}, "Size, 12.5"},
		{tableRow(&Node{Role: RoleListItem, Pos: 1, Name: "New Tab", Description: "Ctrl+T"}), "New Tab, Ctrl+T"},
		{&Node{Role: RoleTreeItem, Name: "src"}, "src"},
		{&Node{Role: RoleTableCell, Name: "12.5", Description: "points"}, "12.5"}, // its help
	} {
		if got := cellText(c.n); got != c.want {
			t.Errorf("cellText(%q, %q) = %q, want %q", c.n.Name, c.n.Description, got, c.want)
		}
	}
}
