package dock

import (
	"encoding/json"
	"errors"
	"reflect"
	"slices"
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
			if !k.leaf() && k.axis == n.axis && !k.center {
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
	docked := centers
	for _, f := range m.floats {
		if m.floatOf(f.root) != f || len(panelsIn(f.root)) == 0 || f.root.size != 0 || f.root.fill {
			t.Fatalf("bad float in %s", str(m))
		}
		w(f.root, nil)
	}
	if centers != docked {
		t.Fatalf("a center floats in %s", str(m))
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
	case !m.autoHide || m.inCenter(n) || m.floatOf(n) != nil || slices.ContainsFunc(n.unpinned, func(id string) bool { return m.docs[id] }):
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
		{Root: Node{Center: true}, Floating: []Float{{Group: Node{Axis: widget.Vertical, Children: []Node{
			{Panels: []string{"a"}, Size: 1, Fill: true},
			{Children: []Node{{Panels: []string{"b", "c"}, Selected: "c"}, {Panels: []string{"d"}, Size: 90}}},
		}}}}},
		{Root: Node{Center: true}, Floating: []Float{{Group: Node{Panels: []string{"a"}}, Inside: FloatRect{X: 5, Y: 6, Width: 300, Height: 200}}}},
	} {
		b, err := toml.Marshal(l)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(b)
	}
	f.Add([]byte("[[floating]]\n[floating.group]\npanels = [\"a\"]\n[floating.inside]\nx = nan\ny = -inf\nwidth = 1e999\nheight = 4.0\n"))
	f.Add([]byte("[root]\naxis = 0\n[[root.children]]\npanels = [\"a\", \"b\"]\nunpinned = [\"b\", \"zz\", \"b\"]\n[[root.children]]\ncenter = true\n[[root.children]]\npanels = [\"c\"]\nunpinned = [\"c\"]\nedge = 4\n"))
	f.Add([]byte("[root]\npanels = [\"a\"]\nunpinned = [\"a\"]\nedge = 3\n"))
	f.Add([]byte("[root]\n[[root.children]]\npanels = [\"a\"]\n[[root.children]]\npanels = [\"b\"]\nsize = 1e999\n"))
	// The forms of Options.Documents: panels in the center, and a split
	// center.
	f.Add([]byte("[root]\ncenter = true\npanels = [\"d\", \"a\", \"new\"]\nselected = \"a\"\n"))
	f.Add([]byte("[root]\n[[root.children]]\npanels = [\"a\"]\n[[root.children]]\ncenter = true\naxis = 1\n[[root.children.children]]\npanels = [\"d\"]\n[[root.children.children]]\n[[root.children.children.children]]\npanels = [\"e\", \"new\"]\n[[root.children.children.children]]\n"))
	f.Add([]byte("[root]\ncenter = true\n[[root.children]]\n[[root.children]]\n[[floating]]\n[floating.group]\npanels = [\"d\", \"c\"]\n"))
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
		for _, cfg := range []struct{ center, documents, autoHide bool }{
			{false, false, false}, {true, false, false}, {true, true, false},
			{false, false, true}, {true, false, true}, {true, true, true},
		} {
			lim := (&Options{Documents: cfg.documents}).limits()
			newM := func() *model {
				m := newModel(slices.Clone(ids5), cfg.center)
				m.autoHide = cfg.autoHide
				if cfg.documents {
					m.tabbed, m.lim = true, lim
					m.docs["d"], m.docs["e"] = true, true
				}
				return m
			}
			m := newM()
			def := Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{{Panels: []string{"a", "b"}}, {Center: true}, {Panels: []string{"c", "d"}}}}}
			if err := m.apply(&def, lim); err != nil {
				t.Fatal(err)
			}
			m.def = &def
			before := m.layout()
			if err := m.apply(&l, lim); err != nil {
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
			// Adding the center and the panels the layout lacks can add
			// nodes to one that was at a limit.
			atLimit := check(&out, limits{depth: lim.depth - 2, nodes: lim.nodes - 8, floats: lim.floats, documents: cfg.documents}) != nil
			if err := check(&out, lim); err != nil {
				if atLimit {
					continue
				}
				t.Fatalf("Layout fails its own check: %v", err)
			}
			m2 := newM()
			m2.def = &def
			if err := m2.apply(&out, lim); err != nil {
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
// auto-hides and pins keeps the model in normal form and within its
// limits, and its Layout reads back to itself.
func FuzzMoves(f *testing.F) {
	f.Add([]byte{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15})
	f.Add([]byte{5, 0, 0, 6, 1, 1, 7, 2, 2, 8, 3, 3, 9, 4, 4})
	f.Add([]byte{10, 0, 0, 11, 2, 0, 2, 0, 0, 3, 0, 0, 4, 2, 0, 5, 2, 0, 0, 1, 0, 12, 2, 0})
	f.Fuzz(func(t *testing.T, ops []byte) {
		m := mk(t, "H([a b] C V([c] [d]))")
		m.lim = limits{depth: 3, nodes: 6 + len(ops)%4, floats: 1 + len(ops)%3}
		m.autoHide = true
		for i := 0; i+2 < len(ops); i += 3 {
			id := ids5[int(ops[i+1])%5]
			next := ids5[int(ops[i+2])%5]
			side := Side(ops[i+2] / 5 % 5)
			switch ops[i] % 13 {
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
				if f := m.floatOf(m.group(next)); f != nil {
					m.drop([]string{id}, id, target{float: f, side: side})
				}
			case 9:
				if f := m.floatOf(m.group(next)); f != nil && side != Tab {
					m.drop([]string{id}, id, target{group: m.group(next), side: side})
				}
			case 10:
				m.hide([]string{id})
			case 11:
				m.hide(append([]string{id}, m.groupIDs(id)...))
			case 12:
				m.pin([]string{id})
			}
			checkModel(t, m)
			l := m.layout()
			if err := check(&l, m.lim); err != nil {
				t.Fatalf("%v: %s", err, str(m))
			}
		}
		l := m.layout()
		// Read back, it is the same, the auto-hidden panels included.
		m2 := newModel(ids5, true)
		m2.autoHide = true
		if err := m2.apply(&l, m.lim); err != nil {
			t.Fatal(err)
		}
		if out := m2.layout(); !reflect.DeepEqual(l, out) {
			t.Fatalf("round trip of %s gave %s", str(m), str(m2))
		}
	})
}

// FuzzDocumentMoves: any sequence of moves with documents that come and
// go keeps the model in normal form and within the limits, so its Layout
// can be restored as it is.
func FuzzDocumentMoves(f *testing.F) {
	f.Add([]byte{9, 0, 0, 9, 1, 1, 0, 5, 18, 0, 6, 23, 8, 0, 0, 10, 5, 0, 7, 1, 9})
	f.Add([]byte{9, 0, 0, 9, 0, 0, 9, 0, 0, 0, 5, 14, 0, 6, 19, 0, 7, 24, 2, 0, 0, 3, 0, 0, 4, 5, 0, 5, 5, 0})
	f.Add([]byte{8, 0, 0, 9, 0, 0, 6, 5, 16, 7, 2, 7, 1, 5, 4, 10, 5, 0, 11, 1, 0})
	f.Fuzz(func(t *testing.T, ops []byte) {
		lim := limits{depth: 5, nodes: 64, floats: 3, documents: true}
		m := newModel(slices.Clone(ids5), true)
		m.tabbed, m.lim = true, lim
		def := Layout{Root: lay(t, "H([a b] C V([c] [d]))")}
		if err := m.apply(&def, lim); err != nil {
			t.Fatal(err)
		}
		m.def = &def
		added := 0
		for i := 0; i+2 < len(ops) && i < 600; i += 3 {
			pick := func(b byte) string { return m.ids[int(b)%len(m.ids)] }
			id, next := pick(ops[i+1]), pick(ops[i+2])
			side := Side(ops[i+2] / 5 % 5)
			switch ops[i] % 12 {
			case 0:
				m.move(id, next, side)
			case 1:
				m.move(id, "", side)
			case 2:
				if !m.docs[id] {
					m.close(id)
				}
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
					if h := m.group(id); h != nil {
						inside := m.inCenter(h) && ops[i+2]&1 == 0
						m.drop(slices.Clone(g.panels), g.sel, target{group: h, side: side, index: int(ops[i+2]), inside: inside})
					}
				}
			case 7:
				if c := m.centerNode(); c != nil {
					m.drop([]string{id}, id, target{group: c, side: side})
				}
			case 8:
				m.moveToCenter(id)
			case 9:
				if len(m.ids) < 12 {
					added++
					n := "n" + itoa(added)
					m.add(n, ops[i+1]&1 == 0)
					m.open(n)
				}
			case 10:
				if len(m.ids) > 1 {
					m.forget(id)
				}
			case 11:
				m.recent = id
				if ops[i] >= 128 { // a saved layout without some panels
					l := m.layout()
					drop := func(n *Node) bool {
						n.Panels = slices.DeleteFunc(n.Panels, func(s string) bool { return s == id || s == next })
						return true
					}
					walkLayout(&l.Root, drop)
					for i := range l.Floating {
						walkLayout(&l.Floating[i].Group, drop)
					}
					if err := m.apply(&l, lim); err != nil {
						t.Fatal(err)
					}
				}
			}
			checkModel(t, m)
			l := m.layout()
			if err := check(&l, lim); err != nil {
				t.Fatalf("op %d: %v: %s", ops[i]%12, err, str(m))
			}
		}
		l := m.layout()
		if err := m.apply(&l, lim); err != nil {
			t.Fatal(err)
		}
		if again := m.layout(); !reflect.DeepEqual(l, again) {
			a, _ := json.Marshal(l)
			b, _ := json.Marshal(again)
			t.Fatalf("round trip:\n%s\n%s", a, b)
		}
	})
}

// FuzzSetLayoutDocuments: any TOML that decodes into a Layout, given to a
// Dock with documents and a NewPanel, is refused or shown; nothing
// panics, and the Dock's Layout restores.
func FuzzSetLayoutDocuments(f *testing.F) {
	fuzzSeeds(f)
	f.Fuzz(func(t *testing.T, data []byte) {
		var l Layout
		if toml.Unmarshal(data, &l) != nil {
			return
		}
		made := 0
		d := New([]*Panel{{ID: "a"}, {ID: "b"}, {ID: "c"}},
			Layout{Root: lay(t, "H([a b] C [c])")},
			&Options{Documents: true, MaxPanels: 16, NewPanel: func(id string) *Panel {
				made++
				if id == "no" {
					return nil
				}
				return &Panel{ID: id, Title: id, Document: id != "e"}
			}})
		if err := d.SetLayout(l); err != nil {
			if !errors.Is(err, ErrBadLayout) {
				t.Fatalf("error %v is not ErrBadLayout", err)
			}
			if made != 0 {
				t.Fatalf("NewPanel ran %d times for a refused layout", made)
			}
			return
		}
		if made > 16 {
			t.Fatalf("NewPanel ran %d times", made)
		}
		checkModel(t, d.m)
		out := d.Layout()
		if check(&out, limits{depth: 14, nodes: 240, floats: 32, documents: true}) != nil {
			return // at a limit before the Dock added to it
		}
		if err := d.SetLayout(out); err != nil {
			t.Fatalf("own Layout refused: %v", err)
		}
		checkModel(t, d.m)
	})
}
