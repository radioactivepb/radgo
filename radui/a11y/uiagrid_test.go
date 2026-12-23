package a11y

// The scroll, grid and table patterns (radgo #65) on the fake UIA.

import (
	"fmt"
	"math"
	"slices"
	"testing"
)

// gridTree is a table of 100 rows and 3 columns with three rows in view
// (the second spanning two columns), next to a view that scrolls both
// ways.
func gridTree() *Tree {
	t := &Tree{Root: 1, Nodes: map[uint64]*Node{}}
	add := func(id uint64, n Node, kids ...uint64) {
		n.ID, n.Children = id, kids
		t.Nodes[id] = &n
	}
	add(1, Node{Role: RoleWindow, Name: "App"}, 2, 40, 50)
	add(2, Node{Role: RoleTable, Name: "Files", Grid: &Grid{Rows: 100, Cols: 3},
		Scroll: &Scroll{Y: 200, ViewW: 300, ViewH: 100, ContentW: 300, ContentH: 2100, Step: 25}},
		3, 4, 5, 6)
	// The headers, out of column order: they are served in it.
	add(5, Node{Role: RoleColumnHeader, Name: "C", Cell: &Cell{Row: -1, Col: 2}})
	add(3, Node{Role: RoleColumnHeader, Name: "A", Cell: &Cell{Row: -1, Col: 0}, Actions: []Action{Click}})
	add(4, Node{Role: RoleColumnHeader, Name: "B", Cell: &Cell{Row: -1, Col: 1}})
	add(6, Node{Role: RoleNone}, 10, 20) // the list of a table's rows
	add(10, Node{Role: RoleTableRow, Name: "a8, b8, c8", States: Selectable}, 11, 12, 13)
	add(20, Node{Role: RoleTableRow, Name: "wide, c9", States: Selectable}, 21, 23)
	cell := func(id uint64, name string, c Cell) {
		add(id, Node{Role: RoleTableCell, Name: name, Cell: &c, Actions: []Action{Click}})
	}
	cell(11, "a8", Cell{Row: 8, Col: 0})
	cell(12, "b8", Cell{Row: 8, Col: 1})
	cell(13, "c8", Cell{Row: 8, Col: 2})
	cell(21, "wide", Cell{Row: 9, Col: 0, ColSpan: 2})
	cell(23, "c9", Cell{Row: 9, Col: 2, RowSpan: -4})
	add(40, Node{Role: RoleScrollView, Name: "Both",
		Scroll: &Scroll{X: 50, Y: 0, ViewW: 100, ViewH: 100, ContentW: 300, ContentH: 500}}, 41)
	add(41, Node{Role: RoleButton, Name: "deep", Actions: []Action{Click}})
	// A cell with no grid above it.
	cell(50, "stray", Cell{Row: 0, Col: 0})
	return t
}

func (r *uiaRig) i4(p uintptr, slot int) (int32, hresult) {
	out := testMem.alloc(8)
	hr := hresult(comCall(p, slot, out))
	return *(*int32)(ptrAt(out)), hr
}

func (r *uiaRig) f64(p uintptr, slot int) (float64, hresult) {
	out := testMem.alloc(8)
	hr := hresult(comCall(p, slot, out))
	return *(*float64)(ptrAt(out)), hr
}

// ids calls a method that gives a SAFEARRAY of elements.
func (r *uiaRig) ids(p uintptr, slot int) []uint64 {
	r.t.Helper()
	out := testMem.alloc(ptrSize)
	if hr := hresult(comCall(p, slot, out)); hr != sOK {
		r.t.Fatalf("slot %d: %#x", slot, hr)
	}
	sa := readWord(out)
	ids := []uint64{}
	for _, e := range arrayWords(sa) {
		ids = append(ids, r.nodeID(e))
	}
	outside.destroyArray(sa)
	return ids
}

func gridRig(t *testing.T) (*uiaRig, uintptr) {
	r := newRig(t)
	r.ad.Update(1, gridTree())
	r.flush()
	return r, r.root(rigHWND)
}

func TestUIAGridPatternsServed(t *testing.T) {
	r, root := gridRig(t)
	all := []int32{uiaInvokePatternID, uiaSelectionPatternID, uiaSelectionItemPatternID,
		uiaScrollPatternID, uiaScrollItemPatternID, uiaGridPatternID, uiaGridItemPatternID,
		uiaTablePatternID, uiaTableItemPatternID}
	for id, want := range map[uint64][]int32{
		2:  {uiaSelectionPatternID, uiaScrollPatternID, uiaGridPatternID, uiaTablePatternID},
		3:  {uiaInvokePatternID, uiaScrollItemPatternID},
		10: {uiaSelectionItemPatternID, uiaScrollItemPatternID},
		11: {uiaInvokePatternID, uiaScrollItemPatternID, uiaGridItemPatternID, uiaTableItemPatternID},
		40: {uiaScrollPatternID},
		41: {uiaInvokePatternID, uiaScrollItemPatternID},
		50: {uiaInvokePatternID},
	} {
		e := r.element(root, id)
		var got []int32
		for _, p := range all {
			if r.pattern(e, p) != 0 {
				got = append(got, p)
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("node %d serves %v, want %v", id, got, want)
		}
	}
	if v, _ := prop(r.element(root, 3), uiaIsContentElementPropertyID); v != false {
		t.Errorf("a header item is content: %v", v)
	}
}

// Slots, after IUnknown's three, in vtable order.
const (
	slotScroll, slotSetPercent, slotHPercent, slotVPercent = 3, 4, 5, 6
	slotHView, slotVView, slotHCan, slotVCan               = 7, 8, 9, 10
)

func TestUIAScroll(t *testing.T) {
	r, root := gridRig(t)
	table := r.pattern(r.element(root, 2), uiaScrollPatternID)
	both := r.pattern(r.element(root, 40), uiaScrollPatternID)
	for _, tc := range []struct {
		p              uintptr
		hp, vp, hv, vv float64
		hcan, vcan     int32
	}{
		{table, -1, 10, 100, 100.0 / 21, 0, 1},
		{both, 25, 0, 100.0 / 3, 20, 1, 1},
	} {
		for slot, want := range map[int]float64{slotHPercent: tc.hp, slotVPercent: tc.vp, slotHView: tc.hv, slotVView: tc.vv} {
			if got, hr := r.f64(tc.p, slot); hr != sOK || math.Abs(got-want) > 1e-9 {
				t.Errorf("slot %d = %v %#x, want %v", slot, got, hr, want)
			}
		}
		for slot, want := range map[int]int32{slotHCan: tc.hcan, slotVCan: tc.vcan} {
			if got, hr := r.i4(tc.p, slot); hr != sOK || got != want {
				t.Errorf("slot %d = %v %#x, want %v", slot, got, hr, want)
			}
		}
	}

	nan := math.NaN() // leaves an axis alone
	same := func(a, b Request) bool {
		eq := func(x, y float64) bool { return x == y || math.IsNaN(x) && math.IsNaN(y) }
		ok := eq(a.X, b.X) && eq(a.Y, b.Y)
		a.X, a.Y, b.X, b.Y = 0, 0, 0, 0
		return ok && a == b
	}
	scroll := func(p uintptr, h, v int32) hresult { return hresult(comCall(p, slotScroll, uintptr(h), uintptr(v))) }
	const none = scrollAmountNoAmount
	for _, tc := range []struct {
		p    uintptr
		h, v int32
		node uint64
		x, y float64
	}{
		{table, none, scrollAmountSmallIncrement, 2, 0, 25},
		{table, none, scrollAmountSmallDecrement, 2, 0, -25},
		{table, none, scrollAmountLargeIncrement, 2, 0, 75}, // a view less a line
		{table, none, scrollAmountLargeDecrement, 2, 0, -75},
		{both, scrollAmountSmallIncrement, none, 40, 40, 0}, // the default step
		{both, scrollAmountLargeDecrement, scrollAmountLargeIncrement, 40, -60, 60},
	} {
		if hr := scroll(tc.p, tc.h, tc.v); hr != sOK {
			t.Fatalf("Scroll(%d, %d): %#x", tc.h, tc.v, hr)
		}
		if q := r.request(); q != (Request{Window: 1, Node: tc.node, Kind: ScrollBy, X: tc.x, Y: tc.y}) {
			t.Errorf("Scroll(%d, %d) queued %+v", tc.h, tc.v, q)
		}
	}
	if hr := scroll(table, none, none); hr != sOK {
		t.Errorf("Scroll of nothing: %#x", hr)
	}
	for _, bad := range []int32{-1, 5, math.MinInt32} {
		if hr := scroll(both, bad, none); hr != eInvalidArg {
			t.Errorf("Scroll(%d): %#x", bad, hr)
		}
		if hr := scroll(both, none, bad); hr != eInvalidArg {
			t.Errorf("Scroll(_, %d): %#x", bad, hr)
		}
	}
	if hr := scroll(table, scrollAmountSmallIncrement, none); hr != uiaEInvalidOperation {
		t.Errorf("sideways on a list: %#x", hr)
	}
	r.noRequest()

	set := func(p uintptr, h, v float64) hresult {
		return hresult(comCall(p, slotSetPercent, append(f64Args(h), f64Args(v)...)...))
	}
	for _, tc := range []struct {
		p    uintptr
		h, v float64
		node uint64
		x, y float64
	}{
		{table, -1, 50, 2, nan, 1000},
		{table, -1, 100, 2, nan, 2000},
		{both, 100, -1, 40, 200, nan},
		{both, 0, 25, 40, 0, 100},
	} {
		if hr := set(tc.p, tc.h, tc.v); hr != sOK {
			t.Fatalf("SetScrollPercent(%v, %v): %#x", tc.h, tc.v, hr)
		}
		if q := r.request(); !same(q, Request{Window: 1, Node: tc.node, Kind: ScrollTo, X: tc.x, Y: tc.y}) {
			t.Errorf("SetScrollPercent(%v, %v) queued %+v", tc.h, tc.v, q)
		}
	}
	if hr := set(table, -1, -1); hr != sOK {
		t.Errorf("SetScrollPercent of nothing: %#x", hr)
	}
	for _, bad := range []float64{math.NaN(), math.Inf(1), math.Inf(-1), -0.5, -2, 100.001} {
		if hr := set(both, bad, 0); hr != eInvalidArg {
			t.Errorf("SetScrollPercent(%v, 0): %#x", bad, hr)
		}
		if hr := set(both, 0, bad); hr != eInvalidArg {
			t.Errorf("SetScrollPercent(0, %v): %#x", bad, hr)
		}
	}
	if hr := set(table, 10, 10); hr != uiaEInvalidOperation {
		t.Errorf("SetScrollPercent sideways on a list: %#x", hr)
	}
	r.noRequest()

	item := r.pattern(r.element(root, 11), uiaScrollItemPatternID)
	if hr := hresult(comCall(item, 3)); hr != sOK {
		t.Fatalf("ScrollIntoView: %#x", hr)
	}
	if q := r.request(); q != (Request{Window: 1, Node: 11, Kind: ScrollIntoView}) {
		t.Errorf("ScrollIntoView queued %+v", q)
	}
}

func TestUIAGridAndTable(t *testing.T) {
	r, root := gridRig(t)
	e := r.element(root, 2)
	grid, table := r.pattern(e, uiaGridPatternID), r.pattern(e, uiaTablePatternID)
	for slot, want := range map[int]int32{4: 100, 5: 3} {
		if got, hr := r.i4(grid, slot); hr != sOK || got != want {
			t.Errorf("grid slot %d = %d %#x, want %d", slot, got, hr, want)
		}
	}
	item := func(row, col int32) (uint64, hresult) {
		out := testMem.alloc(ptrSize)
		hr := hresult(comCall(grid, 3, uintptr(row), uintptr(col), out))
		return r.nodeID(r.keep(readWord(out))), hr
	}
	for _, tc := range []struct {
		row, col int32
		id       uint64
		hr       hresult
	}{
		{8, 0, 11, sOK}, {8, 2, 13, sOK}, {9, 0, 21, sOK}, {9, 1, 21, sOK}, {9, 2, 23, sOK},
		{0, 0, 0, sOK}, {99, 2, 0, sOK}, // out of view
		{100, 0, 0, eInvalidArg}, {0, 3, 0, eInvalidArg}, {-1, 0, 0, eInvalidArg},
		{0, -1, 0, eInvalidArg}, {math.MinInt32, 0, 0, eInvalidArg}, {math.MaxInt32, math.MaxInt32, 0, eInvalidArg},
	} {
		if id, hr := item(tc.row, tc.col); id != tc.id || hr != tc.hr {
			t.Errorf("GetItem(%d, %d) = %d %#x, want %d %#x", tc.row, tc.col, id, hr, tc.id, tc.hr)
		}
	}

	if got := r.ids(table, 3); len(got) != 0 {
		t.Errorf("row headers %v", got)
	}
	if got := r.ids(table, 4); !slices.Equal(got, []uint64{3, 4, 5}) {
		t.Errorf("column headers %v", got)
	}
	if got, hr := r.i4(table, 5); got != rowOrColumnMajorRow || hr != sOK {
		t.Errorf("RowOrColumnMajor %d %#x", got, hr)
	}

	for _, tc := range []struct {
		id      uint64
		want    [4]int32 // row, column, row span, column span
		headers []uint64
	}{
		{13, [4]int32{8, 2, 1, 1}, []uint64{5}},
		{21, [4]int32{9, 0, 1, 2}, []uint64{3, 4}},
		{23, [4]int32{9, 2, 1, 1}, []uint64{5}},
	} {
		c := r.element(root, tc.id)
		gi, ti := r.pattern(c, uiaGridItemPatternID), r.pattern(c, uiaTableItemPatternID)
		var got [4]int32
		for k := range got {
			got[k], _ = r.i4(gi, 3+k)
		}
		if got != tc.want {
			t.Errorf("cell %d at %v, want %v", tc.id, got, tc.want)
		}
		out := testMem.alloc(ptrSize)
		if hr := hresult(comCall(gi, 7, out)); hr != sOK || r.nodeID(r.keep(readWord(out))) != 2 {
			t.Errorf("cell %d: containing grid %#x", tc.id, hr)
		}
		if h := r.ids(ti, 3); len(h) != 0 {
			t.Errorf("cell %d: row header items %v", tc.id, h)
		}
		if h := r.ids(ti, 4); !slices.Equal(h, tc.headers) {
			t.Errorf("cell %d: column header items %v, want %v", tc.id, h, tc.headers)
		}
	}
}

// A client keeps its pattern pointers while the tree changes under them.
func TestUIAGridStale(t *testing.T) {
	r := newRig(t)
	t1 := gridTree()
	r.ad.Update(1, t1)
	r.flush()
	root := r.root(rigHWND)
	table := r.element(root, 2)
	scroll, grid := r.pattern(table, uiaScrollPatternID), r.pattern(table, uiaGridPatternID)
	cell := r.element(root, 11)
	item, gi := r.pattern(cell, uiaScrollItemPatternID), r.pattern(cell, uiaGridItemPatternID)

	// Disabled: reads go on, actions are refused.
	t2 := change(t1, func(n Node) Node { n.States |= Disabled; return n }, 2, 11)
	r.ad.Update(1, t2)
	r.flush()
	if hr := hresult(comCall(scroll, slotScroll, scrollAmountNoAmount, scrollAmountSmallIncrement)); hr != uiaEElementNotEnabled {
		t.Errorf("Scroll while disabled: %#x", hr)
	}
	if hr := hresult(comCall(item, 3)); hr != uiaEElementNotEnabled {
		t.Errorf("ScrollIntoView while disabled: %#x", hr)
	}
	if _, hr := r.f64(scroll, slotVPercent); hr != sOK {
		t.Errorf("read while disabled: %#x", hr)
	}

	// The patterns no longer apply.
	t3 := change(t2, func(n Node) Node { n.States &^= Disabled; n.Scroll, n.Grid = nil, nil; return n }, 2)
	t3.Nodes[11] = t1.Nodes[11]
	t3.Changed = append(t3.Changed, 11)
	r.ad.Update(1, t3)
	r.flush()
	for name, hr := range map[string]hresult{
		"percent":   second(r.f64(scroll, slotVPercent)),
		"Scroll":    hresult(comCall(scroll, slotScroll, scrollAmountNoAmount, scrollAmountSmallIncrement)),
		"set":       hresult(comCall(scroll, slotSetPercent, append(f64Args(-1), f64Args(1)...)...)),
		"rows":      second(r.i4(grid, 4)),
		"row":       second(r.i4(gi, 3)),
		"into view": hresult(comCall(item, 3)),
	} {
		if hr != uiaEInvalidOperation {
			t.Errorf("%s: %#x", name, hr)
		}
	}

	// The cell is gone.
	t4 := change(t3, func(n Node) Node { n.Children = []uint64{12, 13}; return n }, 10)
	delete(t4.Nodes, 11)
	t4.Removed = []uint64{11}
	r.ad.Update(1, t4)
	r.flush()
	if _, hr := r.i4(gi, 3); hr != uiaEElementNotAvailable {
		t.Errorf("a gone cell: %#x", hr)
	}
	if hr := hresult(comCall(item, 3)); hr != uiaEElementNotAvailable {
		t.Errorf("a gone cell's ScrollIntoView: %#x", hr)
	}
	r.noRequest()
}

func second[T any](_ T, hr hresult) hresult { return hr }

// A model with numbers that make no sense answers, and nothing scrolls.
func TestUIAScrollBadModel(t *testing.T) {
	for _, s := range []Scroll{
		{},
		{X: math.NaN(), Y: math.Inf(1), ViewW: math.NaN(), ViewH: -1, ContentW: math.Inf(1), ContentH: math.NaN()},
		{X: -5, Y: 1e308, ViewW: 10, ViewH: 10, ContentW: math.Inf(1), ContentH: 20, Step: math.NaN()},
		{ViewW: -math.MaxFloat64, ContentW: math.MaxFloat64, ViewH: 100, ContentH: 10, Step: -1},
	} {
		h, v := axes(&s)
		for _, a := range []scrollAxis{h, v} {
			for _, got := range []float64{a.percent(), a.viewSize(), a.offset(100), a.at()} {
				if math.IsNaN(got) || math.IsInf(got, 0) || got < -1 {
					t.Errorf("%+v: %v", a, got)
				}
			}
			if d := a.by(scrollAmountLargeIncrement); math.IsNaN(d) || math.IsInf(d, 0) || !a.can() && d != 0 {
				t.Errorf("%+v moves by %v", a, d)
			}
		}
	}
}

func TestUIAGridEvents(t *testing.T) {
	r := newRig(t)
	t1 := gridTree()
	r.ad.Update(1, t1)
	r.flush()
	root := r.root(rigHWND)
	r.element(root, 2) // a client has seen the table
	r.u.events, r.u.structs, r.u.props = nil, nil, nil

	t2 := change(t1, func(n Node) Node {
		n.Grid = &Grid{Rows: 101, Cols: 2}
		n.Scroll = &Scroll{Y: 400, ViewW: 300, ViewH: 100, ContentW: 600, ContentH: 2100}
		return n
	}, 2)
	r.ad.Update(1, t2)
	r.flush()
	want := []string{
		fmt.Sprint(uiaScrollHorizontalScrollPercentPropertyID, " ", float64(0)),
		fmt.Sprint(uiaScrollHorizontallyScrollablePropertyID, " ", true),
		fmt.Sprint(uiaScrollVerticalScrollPercentPropertyID, " ", float64(20)),
		fmt.Sprint(uiaGridRowCountPropertyID, " ", 101),
		fmt.Sprint(uiaGridColumnCountPropertyID, " ", 2),
	}
	if !slices.Equal(r.u.props, want) {
		t.Errorf("property events %q, want %q", r.u.props, want)
	}
}

// Content that starts at the right is at 0 percent there and at 100 at
// the left edge, as Microsoft's Scroll pattern page asks; an increment
// goes to the left.
func TestUIAScrollRightToLeft(t *testing.T) {
	at := func(x float64) scrollAxis {
		h, _ := axes(&Scroll{X: x, ViewW: 100, ContentW: 300, RightToLeft: true})
		return h
	}
	for x, want := range map[float64]float64{200: 0, 150: 25, 0: 100} {
		if got := at(x).percent(); got != want {
			t.Errorf("percent at %v = %v, want %v", x, got, want)
		}
		if got := at(x).offset(want); got != x {
			t.Errorf("offset of %v = %v, want %v", want, got, x)
		}
	}
	if d := at(200).by(scrollAmountSmallIncrement); d != -defaultScrollStep {
		t.Errorf("an increment moves by %v", d)
	}
}

// Rounding does not keep a view at its end from saying 100.
func TestUIAScrollEnd(t *testing.T) {
	for _, m := range []float64{0.1, 33.6, 1234.4, 1e6 / 3} {
		for _, view := range []float64{0.7, 100.1, 777.7} {
			_, v := axes(&Scroll{Y: m, ViewH: view, ContentH: view + m})
			if p := v.percent(); p != 100 {
				t.Errorf("view %v, range %v: %v", view, m, p)
			}
		}
	}
}
