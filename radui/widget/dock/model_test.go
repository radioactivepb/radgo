package dock

import (
	"errors"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/widget"
)

// str shows a tree compactly: a group as [a b*] with the selected panel
// starred (only when there are two or more), the center as C, a split
// as H(...) or V(...), a fixed-size area's size after a colon when it
// is not DefaultSize, and floats after a semicolon. A center area with
// documents has a C before its group or split: C[a], CH([a] [b]).
func str(m *model) string {
	var b strings.Builder
	var w func(n *node)
	w = func(n *node) {
		switch {
		case !n.leaf():
			if n.center {
				b.WriteString("C")
			}
			if n.axis == widget.Horizontal {
				b.WriteString("H(")
			} else {
				b.WriteString("V(")
			}
			for i, k := range n.kids {
				if i > 0 {
					b.WriteString(" ")
				}
				w(k)
			}
			b.WriteString(")")
		case n.center && len(n.panels) == 0:
			b.WriteString("C")
		default:
			if n.center {
				b.WriteString("C")
			}
			b.WriteString("[")
			for i, p := range n.panels {
				if i > 0 {
					b.WriteString(" ")
				}
				if n.hid(p) {
					b.WriteString("~") // auto-hidden
				}
				b.WriteString(p)
				// The first tab shown is selected when none is starred.
				if shown := n.pinned(); p == n.sel && len(shown) > 0 && p != shown[0] {
					b.WriteString("*")
				}
			}
			b.WriteString("]")
			if len(n.unpinned) > 0 {
				b.WriteString("@" + n.edge.String())
			}
		}
		if n.parent != nil && !n.fill && n.size != DefaultSize {
			b.WriteString(":" + ftoa(n.size))
		}
	}
	w(m.root)
	for _, f := range m.floats {
		b.WriteString("; ")
		w(f.root)
	}
	return b.String()
}

func ftoa(f float64) string {
	if f == math.Trunc(f) {
		return itoa(int(f))
	}
	return "x"
}

func itoa(i int) string {
	if i < 0 {
		return "-" + itoa(-i)
	}
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

// lay parses the compact form back into a Layout root, for tests:
// "H([a b] C [c])" etc. A star marks the selected panel.
func lay(t *testing.T, s string) Node {
	t.Helper()
	p := &parser{s: s}
	n := p.node()
	if p.i != len(p.s) {
		t.Fatalf("lay %q: junk at %d", s, p.i)
	}
	return n
}

type parser struct {
	s string
	i int
}

func (p *parser) skip() {
	for p.i < len(p.s) && p.s[p.i] == ' ' {
		p.i++
	}
}

func (p *parser) node() Node {
	n := p.node1()
	if p.i < len(p.s) && p.s[p.i] == ':' {
		p.i++
		j := p.i
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
		}
		for _, c := range p.s[j:p.i] {
			n.Size = n.Size*10 + float64(c-'0')
		}
	}
	return n
}

func (p *parser) node1() Node {
	p.skip()
	switch {
	case strings.HasPrefix(p.s[p.i:], "H(") || strings.HasPrefix(p.s[p.i:], "V("):
		n := Node{Axis: widget.Horizontal}
		if p.s[p.i] == 'V' {
			n.Axis = widget.Vertical
		}
		p.i += 2
		for {
			p.skip()
			if p.s[p.i] == ')' {
				p.i++
				break
			}
			n.Children = append(n.Children, p.node())
		}
		return n
	case p.s[p.i] == 'C':
		p.i++
		if p.i < len(p.s) && (p.s[p.i] == '[' || p.s[p.i] == 'H' || p.s[p.i] == 'V') {
			n := p.node1()
			n.Center, n.Fill = true, true
			return n
		}
		return Node{Center: true, Fill: true}
	case p.s[p.i] == '[':
		p.i++
		var n Node
		for {
			p.skip()
			if p.s[p.i] == ']' {
				p.i++
				return n
			}
			j := p.i
			for p.s[p.i] != ' ' && p.s[p.i] != ']' && p.s[p.i] != ':' {
				p.i++
			}
			id := p.s[j:p.i]
			if strings.HasSuffix(id, "*") {
				id = strings.TrimSuffix(id, "*")
				n.Selected = id
			}
			n.Panels = append(n.Panels, id)
		}
	}
	panic("lay: bad input at " + p.s[p.i:])
}

var ids5 = []string{"a", "b", "c", "d", "e"}

// mk returns a model of ids5 with a center, laid out as root.
func mk(t *testing.T, root string) *model {
	t.Helper()
	m := newModel(ids5, true)
	l := Layout{Root: lay(t, root)}
	if err := m.apply(&l, (*Options)(nil).limits()); err != nil {
		t.Fatal(err)
	}
	m.def = &l
	return m
}

func TestApplyNormalizes(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"C", "C"},
		{"[]", "C"},
		{"H([a] C)", "H([a] C)"},
		{"H([a] [] C)", "H([a] C)"},                    // empty group dropped
		{"H([a])", "H([a] C)"},                         // one-child split collapses, center added
		{"H([a] H([b] C))", "H([a] [b] C)"},            // same-axis split flattened
		{"H([a] V([b]) C)", "H([a] [b] C)"},            // one-child split
		{"H([a] V([b] [c]) C)", "H([a] V([b] [c]) C)"}, // kept
		{"H([a x a] C)", "H([a] C)"},                   // unknown and repeated dropped
		{"H([a] [a b] C)", "H([a] [b] C)"},             // first of a repeat kept
		{"H([a b*] C)", "H([a b*] C)"},
		{"H([a] C [zz])", "H([a] C)"},
		{"H([a] [b])", "H([a] [b] C)"},    // center added to the split
		{"V([a] [b])", "H(V([a] [b]) C)"}, // center added beside it
		{"H([a] V([b] [c]))", "H([a] V([b] [c]) C)"},
	} {
		m := mk(t, tc.in)
		if got := str(m); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.in, got, tc.want)
		}
		// Exactly one area of each split fills; with a center at the
		// top, it is the center's area.
		walk(m.root, func(n *node) bool {
			fills := 0
			for _, k := range n.kids {
				if k.fill {
					fills++
				}
			}
			if !n.leaf() && fills != 1 {
				t.Errorf("%s: %d fill areas in a split", tc.in, fills)
			}
			return true
		})
		if slices.ContainsFunc(m.root.kids, func(k *node) bool { return k.fill && !firstLeafCenter(k) }) {
			t.Errorf("%s: a panel area fills beside the center", tc.in)
		}
	}
}

func TestApplyNoCenter(t *testing.T) {
	m := newModel(ids5, false)
	l := Layout{Root: lay(t, "H([a] C [b])")}
	if err := m.apply(&l, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if got := str(m); got != "H([a] [b])" {
		t.Errorf("got %s", got)
	}
	// Every split keeps one Fill area: the last, without a center.
	if !m.root.kids[1].fill || m.root.kids[0].fill {
		t.Errorf("fill: %v %v", m.root.kids[0].fill, m.root.kids[1].fill)
	}
	m = newModel(ids5, false)
	if err := m.apply(&Layout{}, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if got := str(m); got != "[]" || len(m.closed) != 5 {
		t.Errorf("zero layout: %s, closed %v", got, m.closed)
	}
}

func TestApplyUnnamedPanels(t *testing.T) {
	m := newModel(ids5, true)
	def := Layout{Root: lay(t, "H([a b] C V([c d] [e]))")}
	if err := m.apply(&def, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	m.def = &def
	// A layout that names only a and c: b joins a (they share a group
	// in def), d joins c, e goes to the End.
	l := Layout{Root: lay(t, "H(C [c] [a])")}
	if err := m.apply(&l, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if got, want := str(m), "H(C [c d*] [a b*] [e])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// A closed panel stays closed; one def does not show starts closed.
	def2 := Layout{Root: lay(t, "H([a] C)"), Closed: []string{"b"}}
	m = newModel(ids5, true)
	if err := m.apply(&def2, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if got := str(m); got != "H([a] C)" {
		t.Errorf("got %s", got)
	}
	for _, id := range []string{"b", "c", "d", "e"} {
		if !m.closed[id] {
			t.Errorf("%s not closed", id)
		}
	}
}

func TestApplySizes(t *testing.T) {
	m := newModel(ids5, true)
	l := Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{
		{Panels: []string{"a"}, Size: math.NaN()},
		{Panels: []string{"b"}, Size: -5},
		{Panels: []string{"c"}, Size: math.Inf(1)},
		{Panels: []string{"d"}, Size: 100},
		{Center: true, Fill: true},
	}}}
	if err := m.apply(&l, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if got, want := str(m), "H([a] [b] [c] [d]:100 C)"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestApplyRefuses(t *testing.T) {
	lim := limits{depth: 4, nodes: 10, floats: 2}
	deep := Node{Panels: []string{"a"}}
	for range 5 {
		deep = Node{Axis: widget.Horizontal, Children: []Node{deep, {Panels: []string{"b"}}}}
	}
	wide := Node{Axis: widget.Horizontal}
	for range 10 {
		wide.Children = append(wide.Children, Node{})
	}
	for _, tc := range []struct {
		name string
		l    Layout
		err  error
	}{
		{"version", Layout{Version: 2}, ErrBadLayout},
		{"negative version", Layout{Version: -1}, ErrBadLayout},
		{"two centers", Layout{Root: Node{Children: []Node{{Center: true}, {Center: true}}}}, ErrBadLayout},
		{"center with panels", Layout{Root: Node{Center: true, Panels: []string{"a"}}}, ErrBadLayout},
		{"split with panels", Layout{Root: Node{Panels: []string{"a"}, Children: []Node{{}}}}, ErrBadLayout},
		{"axis", Layout{Root: Node{Axis: 7}}, ErrBadLayout},
		{"float split with panels", Layout{Floating: []Float{{Group: Node{Panels: []string{"a"}, Children: []Node{{}}}}}}, ErrBadLayout},
		{"float center below", Layout{Floating: []Float{{Group: Node{Children: []Node{{Center: true}}}}}}, ErrBadLayout},
		{"float axis", Layout{Floating: []Float{{Group: Node{Children: []Node{{Axis: 9}}}}}}, ErrBadLayout},
		{"deep float", Layout{Floating: []Float{{Group: deep}}}, ErrTooLarge},
		{"wide float", Layout{Floating: []Float{{Group: wide}}}, ErrTooLarge},
		{"float center", Layout{Floating: []Float{{Group: Node{Center: true}}}}, ErrBadLayout},
		{"two centers across floats", Layout{Root: Node{Center: true}, Floating: []Float{{Group: Node{Center: true}}}}, ErrBadLayout},
		{"deep", Layout{Root: deep}, ErrTooLarge},
		{"wide", Layout{Root: wide}, ErrTooLarge},
		{"floats", Layout{Floating: make([]Float, 3)}, ErrTooLarge},
	} {
		m := mk(t, "H([a] C [b])")
		before := str(m)
		err := m.apply(&tc.l, lim)
		if !errors.Is(err, tc.err) {
			t.Errorf("%s: err %v, want %v", tc.name, err, tc.err)
		}
		if !errors.Is(err, ErrBadLayout) {
			t.Errorf("%s: %v does not match ErrBadLayout", tc.name, err)
		}
		if got := str(m); got != before {
			t.Errorf("%s: changed to %s", tc.name, got)
		}
	}
	// Exactly at the limits is fine.
	ok := Node{Panels: []string{"a"}}
	for range 3 {
		ok = Node{Axis: widget.Horizontal, Children: []Node{ok}}
	}
	m := mk(t, "C")
	if err := m.apply(&Layout{Root: ok, Floating: make([]Float, 2)}, lim); err != nil {
		t.Errorf("at the limits: %v", err)
	}
}

func TestMoves(t *testing.T) {
	const start = "H(V([a b] [c]) C [d])"
	for _, tc := range []struct {
		name       string
		id, next   string
		side       Side
		want       string
		wantChange bool
	}{
		{"tab into other group", "c", "a", Tab, "H([a c* b] C [d])", true},
		{"tab after last", "d", "b", Tab, "H(V([a b d*] [c]) C)", true},
		{"split end", "a", "d", End, "H(V([b] [c]) C [d] [a])", true},
		{"split start", "a", "d", Start, "H(V([b] [c]) C [a] [d])", true},
		{"split bottom", "a", "d", Bottom, "H(V([b] [c]) C V([d] [a]))", true},
		{"split top of center", "d", "", Tab, start, false},
		{"edge bottom", "d", "", Bottom, "V(H(V([a b] [c]) C) [d])", true},
		{"edge start", "d", "", Start, "H([d] V([a b] [c]) C)", true},
		{"edge end", "a", "", End, "H(V([b] [c]) C [d] [a])", true},
		{"beside own group", "a", "b", Bottom, "H(V([b] [a] [c]) C [d])", true},
		{"beside itself alone", "c", "c", Top, start, false},
		{"beside itself in group", "a", "a", End, "H(V(H([b] [a]) [c]) C [d])", true},
		{"tab onto itself", "a", "a", Tab, start, false},
		{"unknown", "z", "a", Tab, start, false},
		{"next closed", "a", "e", Tab, start, false},
		{"bad side", "a", "b", Side(9), start, false},
		{"reorder", "a", "b", Tab, "H(V([b a*] [c]) C [d])", true},
		{"closed panel moves in", "e", "d", Top, "H(V([a b] [c]) C V([e] [d]))", true},
	} {
		m := mk(t, start)
		m.closed["e"] = true
		changed := m.move(tc.id, tc.next, tc.side)
		if got := str(m); got != tc.want || changed != tc.wantChange {
			t.Errorf("%s: got %s %v, want %s %v", tc.name, got, changed, tc.want, tc.wantChange)
		}
		if m.closed["e"] == (tc.id == "e" && tc.wantChange) {
			t.Errorf("%s: closed e %v", tc.name, m.closed["e"])
		}
	}
}

func TestMoveCenterSides(t *testing.T) {
	for side, want := range map[Side]string{
		Start:  "H([a] [b] C)",
		End:    "H([a] C [b])",
		Top:    "H([a] V([b] C))",
		Bottom: "H([a] V(C [b]))",
	} {
		m := mk(t, "H([a b] C)")
		g := m.centerNode()
		if !m.drop([]string{"b"}, "b", target{group: g, side: side}) {
			t.Errorf("%v: no change", side)
		}
		if got := str(m); got != want {
			t.Errorf("%v: got %s, want %s", side, got, want)
		}
	}
	m := mk(t, "H([a b] C)")
	if m.drop([]string{"b"}, "b", target{group: m.centerNode(), side: Tab}) {
		t.Errorf("a tab into the center")
	}
}

func TestDropTabIndex(t *testing.T) {
	for _, tc := range []struct {
		ids   []string
		index int
		want  string
	}{
		{[]string{"d"}, 0, "H([d a b c] C)"},
		{[]string{"d"}, 2, "H([a b d* c] C)"},
		{[]string{"d"}, 9, "H([a b c d*] C)"},
		{[]string{"a"}, 3, "H([b c a*] C [d])"}, // reorder: counted before the move
		{[]string{"a"}, 2, "H([b a* c] C [d])"},
		{[]string{"c"}, 0, "H([c a b] C [d])"},
		{[]string{"a"}, 1, "H([a b c] C [d])"},
	} {
		m := mk(t, "H([a b c] C [d])")
		g := m.group("a")
		m.drop(tc.ids, tc.ids[0], target{group: g, side: Tab, index: tc.index})
		if got := str(m); got != tc.want {
			t.Errorf("%v at %d: got %s, want %s", tc.ids, tc.index, got, tc.want)
		}
	}
}

func TestDropGroup(t *testing.T) {
	m := mk(t, "H([a b c*] C [d])")
	// The whole group goes below d, keeping its order, selection and
	// size.
	m.root.kids[0].size = 300
	if !m.drop([]string{"a", "b", "c"}, "c", target{group: m.group("d"), side: Bottom}) {
		t.Fatal("no change")
	}
	if got, want := str(m), "H(C V([d] [a b c*]:300))"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	// Beside itself: nothing.
	if m.drop([]string{"a", "b", "c"}, "c", target{group: m.group("a"), side: Top}) {
		t.Error("moved beside itself")
	}
	// Into another group as tabs at an index.
	if !m.drop([]string{"a", "b", "c"}, "b", target{group: m.group("d"), side: Tab, index: 0}) {
		t.Fatal("no change")
	}
	if got, want := str(m), "H(C [a b* c d])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestCloseShow(t *testing.T) {
	for _, tc := range []struct {
		start, id, closed string
	}{
		{"H(V([a b] [c]) C [d])", "a", "H(V([b] [c]) C [d])"},
		{"H(V([a b] [c]) C [d])", "c", "H([a b] C [d])"},
		{"H(V([a b] [c]) C [d])", "d", "H(V([a b] [c]) C)"},
		{"V(H([a] C [b]:300) [c]:120)", "c", "H([a] C [b]:300)"},
		{"V(H([a] C [b]:300) [c]:120)", "b", "V(H([a] C) [c]:120)"},
		{"H([a] V([b] C [c]))", "b", "H([a] V(C [c]))"},
		{"H([a] V([b] C [c]))", "c", "H([a] V([b] C))"},
		{"H([a] C)", "a", "C"},
	} {
		m := mk(t, tc.start)
		want := str(m)
		if !m.close(tc.id) {
			t.Fatalf("%s: close %s failed", tc.start, tc.id)
		}
		if got := str(m); got != tc.closed {
			t.Errorf("%s: closed %s: got %s, want %s", tc.start, tc.id, got, tc.closed)
		}
		if m.close(tc.id) {
			t.Errorf("closed twice")
		}
		if !m.show(tc.id) {
			t.Fatalf("show %s failed", tc.id)
		}
		if got := str(m); got != want {
			t.Errorf("%s: shown %s: got %s, want %s", tc.start, tc.id, got, want)
		}
		if m.show(tc.id) {
			t.Errorf("shown twice")
		}
	}
}

func TestShowNeighbourGone(t *testing.T) {
	// a was tabbed with b; b closes after a: a comes back beside where
	// b's group was (b's neighbour), not at a random place.
	m := mk(t, "H([a b] C [d])")
	m.close("a")
	m.close("b")
	if got := str(m); got != "H(C [d])" {
		t.Fatalf("got %s", got)
	}
	m.show("a")
	if got, want := str(m), "H([a] C [d])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	m.show("b")
	if got, want := str(m), "H([a] [b] C [d])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestShowBesideMergedArea(t *testing.T) {
	// The area next to a's group merges into its parent when a closes;
	// a comes back beside that whole area, not beside one group of it.
	for _, tc := range []struct{ start, id, closed string }{
		{"H([d] V([a] H([b] [c])) C)", "a", "H([d] [b] [c] C)"},
		{"H([d] V(H([b] [c]) [a]) C)", "a", "H([d] [b] [c] C)"},
		{"V(H([a] V([b] [c])) C)", "a", "V([b] [c] C)"},
		{"H([a] V([b] [c]) C)", "a", "H(V([b] [c]) C)"},
	} {
		m := mk(t, tc.start)
		want := str(m)
		m.close(tc.id)
		if got := str(m); got != tc.closed {
			t.Errorf("%s: closed: got %s, want %s", tc.start, got, tc.closed)
		}
		m.show(tc.id)
		if got := str(m); got != want {
			t.Errorf("%s: shown: got %s, want %s", tc.start, got, want)
		}
	}
}

func TestFloatGroupRedock(t *testing.T) {
	// A whole group floats; its panels redock into one group again, in
	// any order.
	for _, order := range [][]string{{"b", "c"}, {"c", "b"}} {
		m := mk(t, "V(H([a] C) [b c*])")
		want := str(m)
		m.float([]string{"b", "c"}, "c", widget.SavedWindow{})
		if got := str(m); got != "H([a] C); [b c*]" {
			t.Fatalf("floated: %s", got)
		}
		for _, id := range order {
			m.redock(id)
		}
		got := str(m)
		if order[0] == "c" {
			want = "V(H([a] C) [b c])" // the tab order comes back; b is selected last
		}
		if got != want {
			t.Errorf("redock %v: got %s, want %s", order, got, want)
		}
		if len(m.home) != 0 {
			t.Errorf("home left: %v", m.home)
		}
	}
}

func TestDropIntoFloatOfMovedPanels(t *testing.T) {
	// Dropping a float's only panel plus a docked one into that float
	// keeps the docked one's home, so it can redock.
	m := mk(t, "H([a] C [b])")
	m.float([]string{"a"}, "a", widget.SavedWindow{})
	if !m.drop([]string{"a", "b"}, "b", target{group: m.group("a"), side: Tab, index: 0}) {
		t.Fatal("drop failed")
	}
	if got, want := str(m), "C; [a b*]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	m.redock("b")
	m.redock("a")
	if got, want := str(m), "H([a] C [b])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestFloatRedock(t *testing.T) {
	m := mk(t, "V(H([a] C [b c]) [d])")
	win := widget.SavedWindow{Width: 300, Height: 200}
	m.float([]string{"d"}, "d", win)
	m.float([]string{"c"}, "c", win)
	if got, want := str(m), "H([a] C [b]); [d]; [c]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	// A panel dropped into d's float keeps its own home.
	m.drop([]string{"a"}, "a", target{group: m.group("d"), side: Tab, index: 1})
	if got, want := str(m), "H(C [b]); [d a*]; [c]"; got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
	for _, id := range []string{"a", "c", "d"} {
		if !m.redock(id) {
			t.Fatalf("redock %s", id)
		}
	}
	if got, want := str(m), "V(H([a] C [b c*]) [d])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if m.redock("a") {
		t.Error("redocked a docked panel")
	}
	// Closing a floating panel and showing it floats it again.
	m.float([]string{"b"}, "b", win)
	m.close("b")
	m.show("b")
	if len(m.floats) != 1 || m.floats[0].win != win || m.floatOf(m.group("b")) == nil {
		t.Errorf("b did not float again: %s", str(m))
	}
	// Unless floating is off.
	m.close("b")
	m.noFloat = true
	m.show("b")
	if len(m.floats) != 0 || !m.shown("b") {
		t.Errorf("noFloat: %s", str(m))
	}
}

func TestLayoutRoundTrip(t *testing.T) {
	m := mk(t, "V(H([a b*] C [c]) [d])")
	m.float([]string{"e"}, "e", widget.SavedWindow{Width: 10, Height: 20, Positioned: true, X: 5, Y: 6, Monitor: "m"})
	m.close("c")
	l := m.layout()
	if l.Version != LayoutVersion {
		t.Errorf("version %d", l.Version)
	}
	if len(l.Closed) != 1 || l.Closed[0] != "c" || len(l.Floating) != 1 {
		t.Fatalf("layout %+v", l)
	}
	m2 := newModel(ids5, true)
	if err := m2.apply(&l, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if l2 := m2.layout(); !reflect.DeepEqual(l, l2) {
		t.Errorf("round trip:\n%+v\n%+v", l, l2)
	}
	if str(m) != str(m2) {
		t.Errorf("trees %s, %s", str(m), str(m2))
	}
}

func TestApplyNoFloatDocksFloats(t *testing.T) {
	m := newModel(ids5, true)
	m.noFloat = true
	l := Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b", "c"}, Selected: "c"}}, {Group: Node{Panels: []string{"d"}}}}}
	if err := m.apply(&l, limits{depth: 16, nodes: 256, floats: 32}); err != nil {
		t.Fatal(err)
	}
	if got, want := str(m), "H([a] C [b c*] [d])"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestSideString(t *testing.T) {
	if Bottom.String() != "Bottom" || Side(9).String() != "Side(9)" {
		t.Error(Bottom.String(), Side(9).String())
	}
}
