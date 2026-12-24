package dock

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/widget"
)

// checkModel fails t unless the model's tree is in normal form: parent
// links right, no empty or one-area splits, no split in a split of the
// same axis, a Fill area in each split, one center (with the center
// option), every panel in exactly one place, and valid selections.
func checkModel(t *testing.T, m *model) {
	t.Helper()
	where := map[string]int{}
	centers := 0
	var w func(n *node, parent *node)
	w = func(n *node, parent *node) {
		if n.parent != parent {
			t.Fatalf("bad parent link in %s", str(m))
		}
		if n.center {
			centers++
		}
		if n.leaf() {
			checkUnpinned(t, m, n)
			if len(n.panels) == 0 && !n.center && parent != nil {
				t.Fatalf("empty group in %s", str(m))
			}
			for _, p := range n.panels {
				where[p]++
			}
			if len(n.panels) > 0 && !slicesContains(n.panels, n.sel) {
				t.Fatalf("bad selection %q in %s", n.sel, str(m))
			}
			return
		}
		if len(n.unpinned) > 0 || n.edge != 0 {
			t.Fatalf("an auto-hidden split in %s", str(m))
		}
		if len(n.kids) < 2 {
			t.Fatalf("split with %d areas in %s", len(n.kids), str(m))
		}
		fill := false
		for _, k := range n.kids {
			if !k.leaf() && k.axis == n.axis {
				t.Fatalf("nested split of one axis in %s", str(m))
			}
			fill = fill || k.fill
			w(k, n)
		}
		if !fill {
			t.Fatalf("split with no fill in %s", str(m))
		}
	}
	w(m.root, nil)
	for _, f := range m.floats {
		if f.group.float != f || len(f.group.panels) == 0 {
			t.Fatalf("bad float in %s", str(m))
		}
		w(f.group, nil)
	}
	if want := map[bool]int{true: 1, false: 0}[m.center]; centers != want {
		t.Fatalf("%d centers in %s", centers, str(m))
	}
	for _, id := range m.ids {
		n := where[id]
		if m.closed[id] {
			n++
		}
		if n != 1 {
			t.Fatalf("panel %s in %d places in %s (closed %v)", id, n, str(m), m.closed[id])
		}
	}
}

// checkUnpinned fails t unless group n's auto-hidden panels are its
// own, in tab order, on a strip, and its selection is not one of them
// while another is pinned.
func checkUnpinned(t *testing.T, m *model, n *node) {
	t.Helper()
	var in []string
	for _, p := range n.panels {
		if n.hid(p) {
			in = append(in, p)
		}
	}
	if !reflect.DeepEqual(in, n.unpinned) {
		t.Fatalf("unpinned %v of %v in %s", n.unpinned, n.panels, str(m))
	}
	switch {
	case len(n.unpinned) == 0:
		if n.edge != 0 {
			t.Fatalf("an edge with nothing hidden in %s", str(m))
		}
		return
	case !m.autoHide || n.center || n.float != nil:
		t.Fatalf("auto-hidden where it cannot be in %s", str(m))
	case n.edge != Start && n.edge != End && n.edge != Bottom:
		t.Fatalf("edge %v in %s", n.edge, str(m))
	case n.hid(n.sel) && len(n.pinned()) > 0:
		t.Fatalf("selected %s is hidden in %s", n.sel, str(m))
	}
}

func slicesContains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}

func fuzzSeeds(f *testing.F) {
	for _, l := range []Layout{
		{},
		{Root: Node{Axis: widget.Horizontal, Children: []Node{{Panels: []string{"a", "b"}, Selected: "b", Size: 200}, {Center: true, Fill: true}, {Axis: widget.Vertical, Children: []Node{{Panels: []string{"c"}}, {Panels: []string{"d"}}}}}}},
		{Root: Node{Center: true}, Floating: []Float{{Group: Node{Panels: []string{"e", "a"}}, Window: widget.SavedWindow{Width: 300, Height: 200}}}, Closed: []string{"b"}},
	} {
		b, err := toml.Marshal(l)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("[root]\naxis = 0\n[[root.children]]\npanels = [\"a\", \"b\"]\nunpinned = [\"b\", \"zz\", \"b\"]\n[[root.children]]\ncenter = true\n[[root.children]]\npanels = [\"c\"]\nunpinned = [\"c\"]\nedge = 4\n"))
	f.Add([]byte("[root]\npanels = [\"a\"]\nunpinned = [\"a\"]\nedge = 3\n"))
	f.Add([]byte("[root]\n[[root.children]]\npanels = [\"a\"]\n[[root.children]]\npanels = [\"b\"]\nsize = 1e999\n"))
	f.Add([]byte("version = 1\n[root]\naxis = 1\n[[root.children]]\npanels = [\"a\", \"a\", \"zz\"]\nsize = -1e999\n[[root.children]]\ncenter = true\n"))
}

// FuzzApply: any TOML that decodes into a Layout either is refused
// with ErrBadLayout, leaving the model as it was, or gives a model in
// normal form whose Layout reads back to itself; nothing panics.
func FuzzApply(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		var l Layout
		if toml.Unmarshal(data, &l) != nil {
			return
		}
		for i := range 4 {
			center := i&1 != 0
			m := newModel(ids5, center)
			m.autoHide = i&2 != 0
			def := Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{{Panels: []string{"a", "b"}}, {Center: true}, {Panels: []string{"c", "d"}}}}}
			if err := m.apply(&def, (*Options)(nil).limits()); err != nil {
				t.Fatal(err)
			}
			m.def = &def
			before := m.layout()
			if err := m.apply(&l, (*Options)(nil).limits()); err != nil {
				if !errors.Is(err, ErrBadLayout) {
					t.Fatalf("error %v is not ErrBadLayout", err)
				}
				if !reflect.DeepEqual(before, m.layout()) {
					t.Fatal("a refused layout changed the model")
				}
				continue
			}
			checkModel(t, m)
			out := m.layout()
			if err := check(&out, (*Options)(nil).limits()); err != nil {
				t.Fatalf("Layout fails its own check: %v", err)
			}
			m2 := newModel(ids5, center)
			m2.autoHide = m.autoHide
			m2.def = &def
			if err := m2.apply(&out, (*Options)(nil).limits()); err != nil {
				t.Fatalf("Layout refused: %v", err)
			}
			if out2 := m2.layout(); !reflect.DeepEqual(out, out2) {
				a, _ := json.Marshal(out)
				b, _ := json.Marshal(out2)
				t.Fatalf("round trip:\n%s\n%s", a, b)
			}
		}
	})
}

// FuzzMoves: any sequence of moves, closes, shows, floats, redocks,
// auto-hides and pins keeps the model in normal form, and its Layout
// reads back to itself.
func FuzzMoves(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15})
	f.Add([]byte{5, 0, 0, 6, 1, 1, 7, 2, 2, 8, 3, 3, 9, 4, 4})
	f.Add([]byte{8, 0, 0, 9, 2, 0, 2, 0, 0, 3, 0, 0, 4, 2, 0, 5, 2, 0, 0, 1, 0, 10, 2, 0})
	f.Fuzz(func(t *testing.T, ops []byte) {
		m := mk(t, "H([a b] C V([c] [d]))")
		m.autoHide = true
		for i := 0; i+2 < len(ops); i += 3 {
			id := ids5[int(ops[i+1])%5]
			next := ids5[int(ops[i+2])%5]
			side := Side(ops[i+2] / 5 % 5)
			switch ops[i] % 11 {
			case 0:
				m.move(id, next, side)
			case 1:
				m.move(id, "", side)
			case 2:
				m.close(id)
			case 3:
				m.show(id)
			case 4:
				if m.shown(id) {
					m.float([]string{id}, id, widget.SavedWindow{})
				}
			case 5:
				m.redock(id)
			case 6:
				if g := m.group(next); g != nil {
					m.drop(append([]string(nil), g.panels...), g.sel, target{group: m.group(id), side: side, index: int(ops[i+2])})
				}
			case 7:
				if c := m.centerNode(); c != nil {
					m.drop([]string{id}, id, target{group: c, side: side})
				}
			case 8:
				m.hide([]string{id})
			case 9:
				m.hide(append([]string{id}, m.groupIDs(id)...))
			case 10:
				m.pin([]string{id})
			}
			checkModel(t, m)
		}
		l := m.layout()
		if err := check(&l, (*Options)(nil).limits()); err != nil {
			t.Fatal(err)
		}
		// Read back, it is the same, the auto-hidden panels included.
		m2 := newModel(ids5, true)
		m2.autoHide = true
		if err := m2.apply(&l, (*Options)(nil).limits()); err != nil {
			t.Fatal(err)
		}
		if out := m2.layout(); !reflect.DeepEqual(l, out) {
			t.Fatalf("round trip of %s gave %s", str(m), str(m2))
		}
	})
}
