package dock

import (
	"errors"
	"fmt"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// restorable fails t unless SetLayout takes what d.Layout returns, and
// gives it back.
func restorable(t *testing.T, d *Dock) {
	t.Helper()
	l := d.Layout()
	if err := d.SetLayout(l); err != nil {
		t.Fatalf("SetLayout refuses the dock's own layout: %v\n%s", err, layStr(d))
	}
	if got := d.Layout(); !reflect.DeepEqual(got, l) {
		t.Fatalf("restored as\n%+v, was\n%+v", got, l)
	}
}

// Floating one panel more than MaxFloats does nothing, so the layout can
// still be restored.
func TestLimitFloats(t *testing.T) {
	fakeTools(t)
	ps := []*Panel{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	d := New(ps, Layout{Root: Node{Panels: []string{"a", "b", "c"}}}, &Options{MaxFloats: 1})
	widgettest.New(t, d, nil)
	changes := 0
	d.OnChange = func() { changes++ }
	if !d.Float("a") {
		t.Fatal("Float(a)")
	}
	before := d.Layout()
	if d.Float("b") || d.Floating("b") {
		t.Fatalf("floated past MaxFloats: %s", layStr(d))
	}
	d.floatByUser([]string{"b"}, "b", nil)
	if got := d.Layout(); !reflect.DeepEqual(got, before) || changes != 0 {
		t.Errorf("a refused Float changed the layout to %+v (%d changes)", got, changes)
	}
	if d.floatItem("b") != nil {
		t.Error("the menu offers Float")
	}
	restorable(t, d)
	// Into the window there is still room; out of it again there is not.
	if !d.Move("b", "a", End) || d.Float("b") {
		t.Fatalf("got %s", layStr(d))
	}
	restorable(t, d)
	// A closed panel whose window is gone, with the others taken, docks.
	d.Redock("b")
	d.Close("a")
	if !d.Float("b") || !d.Show("a") || d.Floating("a") || !d.Shown("a") {
		t.Fatalf("Show past MaxFloats: %s", layStr(d))
	}
	checkModel(t, d.m)
	restorable(t, d)
}

// Moves nest no deeper than MaxDepth and make no more than MaxNodes, in
// the dock and in a floating window.
func TestLimitDepthNodes(t *testing.T) {
	var ps []*Panel
	var ids []string
	for i := range 40 {
		id := fmt.Sprint("p", i)
		ids = append(ids, id)
		ps = append(ps, &Panel{ID: id})
	}
	for _, opt := range []Options{{MaxDepth: 5}, {MaxNodes: 12}, {MaxDepth: 2}} {
		for _, float := range []bool{false, true} {
			fakeTools(t)
			d := New(ps, Layout{Root: Node{Panels: ids}}, &opt)
			widgettest.New(t, d, nil)
			if float && !d.Float(ids[0]) {
				t.Fatal("Float")
			}
			refused := 0
			for i := 1; i < len(ids); i++ {
				before := d.Layout()
				if !d.Move(ids[i], ids[i-1], []Side{End, Bottom}[i%2]) {
					refused++
					if got := d.Layout(); !reflect.DeepEqual(got, before) {
						t.Fatalf("a refused Move changed the layout to %+v", got)
					}
				}
				checkModel(t, d.m)
			}
			if refused == 0 {
				t.Errorf("%+v: every move worked", opt)
			}
			restorable(t, d)
		}
	}
}

// A panel shown or docked again where its place would go over a limit
// becomes a tab.
func TestLimitShowAsTab(t *testing.T) {
	m := mk(t, "H([a] C [b c])")
	m.close("a")
	m.move("c", "b", Bottom) // H(C V([b] [c]))
	m.lim = m.measure()
	if !m.show("a") {
		t.Fatal("show")
	}
	checkModel(t, m)
	if n := m.measure(); n.over(m.lim) || len(m.group("a").panels) != 2 {
		t.Fatalf("%+v over %+v: %s", n, m.lim, str(m))
	}

	m = mk(t, "H([a] C [b c])")
	m.float([]string{"a"}, "a", widget.SavedWindow{})
	m.move("c", "b", Bottom)
	m.lim = limits{depth: 3, nodes: 5, floats: 1}
	if !m.redock("a") || m.floatOf(m.group("a")) != nil || len(m.home) != 0 {
		t.Fatalf("redock: %s", str(m))
	}
	checkModel(t, m)
	if n := m.measure(); n.over(m.lim) {
		t.Fatalf("%+v over %+v: %s", n, m.lim, str(m))
	}
}

// SetLayout counts the center and the panels a layout leaves out; the
// default layout given to New always fits.
func TestLimitLeftOut(t *testing.T) {
	ps := []*Panel{{ID: "a"}, {ID: "b"}, {ID: "c"}}
	d := New(ps, Layout{Root: Node{Panels: []string{"a", "b", "c"}}}, &Options{Center: widget.NewSpacer(), MaxDepth: 1})
	restorable(t, d)
	d.ResetLayout()
	restorable(t, d)

	d = New(ps, Layout{Root: Node{Center: true}, Closed: []string{"a", "b", "c"}}, &Options{Center: widget.NewSpacer(), MaxDepth: 2})
	before := d.Layout()
	l := Layout{Root: Node{Axis: widget.Vertical, Children: []Node{{Panels: []string{"a"}}, {Panels: []string{"b"}}}}}
	if err := d.SetLayout(l); !errors.Is(err, ErrTooLarge) {
		t.Errorf("depth 3 with the center: %v", err)
	}
	if got := d.Layout(); !reflect.DeepEqual(got, before) {
		t.Errorf("a refused layout changed the dock to %+v", got)
	}

	// A panel new since the layout was saved finds a tab.
	d = New(ps, Layout{Root: Node{Children: []Node{{Panels: []string{"a"}}, {Panels: []string{"b"}}, {Panels: []string{"c"}}}}}, &Options{MaxNodes: 4})
	l = Layout{Root: Node{Children: []Node{{Panels: []string{"a"}}, {Axis: widget.Vertical, Children: []Node{{Panels: []string{"b"}}}}}}}
	if err := d.SetLayout(l); err != nil || !d.Shown("c") {
		t.Fatalf("%v: %s", err, layStr(d))
	}
	restorable(t, d)
	d.lim = limits{depth: 2, nodes: 3, floats: 1}
	d.m.lim = d.lim
	if err := d.SetLayout(Layout{Root: Node{Children: []Node{{Panels: []string{"a"}}, {Panels: []string{"b"}}}}}); err != nil || !d.Shown("c") {
		t.Fatalf("%v: %s", err, layStr(d))
	}
	restorable(t, d)
}
