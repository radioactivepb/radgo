package a11y

import (
	"math"
	"reflect"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// linkTree is a window holding one label, "see the docs, too 😀", with
// "docs" a link and a picture whose alternative text is the face.
func linkTree() *Tree {
	const s = "see the docs, too 😀"
	nan := math.NaN()
	x := []float64{0, 10, 20, 30, 40, 50, 60, 70, 80, 90, 100, 110, 120, 130, 140, 150, 160, 170, 180, nan, nan, nan, 200}
	return &Tree{Root: 1, Nodes: map[uint64]*Node{
		1: {ID: 1, Role: RoleWindow, Children: []uint64{2}},
		2: {ID: 2, Role: RoleLabel, Name: s, Bounds: gfx.Rect{W: 200, H: 16}, Children: []uint64{3, 4},
			Text: &Text{Value: s, Caret: 5, SelStart: 5, SelEnd: 10,
				Runs:  []TextRun{{Start: 0, End: 3, Attrs: TextBold}, {Start: 8, End: 12, Link: 3}},
				Lines: []TextLine{{Start: 0, End: len(s), Bounds: gfx.Rect{W: 200, H: 16}, X: x}}}},
		3: {ID: 3, Role: RoleLink, Name: "docs", Actions: []Action{Click}},
		4: {ID: 4, Role: RoleImage, Name: "😀"},
	}}
}

// A label with a link is taken apart at it (#467), and the same stretch
// of text keeps its ID, and so its element.
func TestAXSplitLinks(t *testing.T) {
	var p axPieces
	in := linkTree()
	out := p.split(in)
	label := out.Nodes[2]
	if label.Role != RoleNone || len(label.Children) != 3 || label.Children[1] != 3 {
		t.Fatalf("label: role %v, children %v, want none holding text, link 3, text", label.Role, label.Children)
	}
	if in.Nodes[2].Role != RoleLabel || len(in.Nodes) != 4 {
		t.Error("the tree given was changed")
	}
	before, after := out.Nodes[label.Children[0]], out.Nodes[label.Children[2]]
	for _, c := range []struct {
		n           *Node
		text        string
		box         gfx.Rect
		caret, s, e int
		runs        []TextRun
	}{
		{before, "see the", gfx.Rect{W: 70, H: 16}, 5, 5, 7, []TextRun{{Start: 0, End: 3, Attrs: TextBold}}},
		{after, ", too 😀", gfx.Rect{X: 120, W: 80, H: 16}, 0, 0, 0, []TextRun{}},
	} {
		n := c.n
		if n.Role != RoleLabel || n.Name != c.text || n.Text == nil || n.Text.Value != c.text {
			t.Errorf("piece %q: %+v", c.text, n)
			continue
		}
		if n.Bounds != c.box || n.Text.Caret != c.caret || n.Text.SelStart != c.s || n.Text.SelEnd != c.e {
			t.Errorf("piece %q: bounds %v, caret %d, selection %d to %d", c.text, n.Bounds, n.Text.Caret, n.Text.SelStart, n.Text.SelEnd)
		}
		if !reflect.DeepEqual(n.Text.Runs, c.runs) {
			t.Errorf("piece %q: runs %+v, want %+v", c.text, n.Text.Runs, c.runs)
		}
		if !n.Refuses.Has(SetSelection) {
			t.Errorf("piece %q takes a selection, which the app would not know it for", c.text)
		}
		if r, ok := axBounds(n.Text, axRange{0, 1}); !ok || r.X != c.box.X {
			t.Errorf("piece %q: first character at %v, %v", c.text, r, ok)
		}
	}

	again := p.split(linkTree())
	if !slices.Equal(again.Nodes[2].Children, label.Children) {
		t.Errorf("IDs %v, then %v", label.Children, again.Nodes[2].Children)
	}
	// The application's own IDs come first.
	clash := linkTree()
	clash.Nodes[label.Children[0]] = &Node{ID: label.Children[0], Role: RoleButton}
	if got := p.split(clash); got.Nodes[got.Nodes[2].Children[0]].Name != "see the" || got.Nodes[label.Children[0]].Role != RoleButton {
		t.Errorf("a piece took the ID of a node of the tree: %v", got.Nodes[2].Children)
	}
}

// A label that the pieces cannot stand for stays as a group around them,
// and other text is left alone.
func TestAXSplitLinksKeeps(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(*Tree)
		want Role
	}{
		{"plain", func(*Tree) {}, RoleNone},
		{"focusable", func(t *Tree) { t.Nodes[2].States = Focusable }, RoleGroup},
		{"focused", func(t *Tree) { t.Focus = 2 }, RoleGroup},
		{"described", func(t *Tree) { t.Nodes[2].Description = "d" }, RoleGroup},
		{"heading", func(t *Tree) { t.Nodes[2].Role = RoleHeading }, RoleHeading},
		{"text area", func(t *Tree) { t.Nodes[2].Role = RoleTextArea }, RoleTextArea},
		{"named otherwise", func(t *Tree) { t.Nodes[2].Name = "Notes" }, RoleLabel},
		{"no link node", func(t *Tree) { delete(t.Nodes, 3) }, RoleLabel},
	} {
		var p axPieces
		tr := linkTree()
		c.edit(tr)
		out := p.split(tr)
		n := out.Nodes[2]
		if n.Role != c.want {
			t.Errorf("%s: role %v, want %v", c.name, n.Role, c.want)
		}
		split := c.want == RoleNone || c.want == RoleGroup
		if split != (len(n.Children) == 3) || !split && out != tr {
			t.Errorf("%s: children %v", c.name, n.Children)
		}
		if c.want == RoleGroup && (n.Name != "see the docs, too 😀" || n.Text != nil) {
			t.Errorf("%s: group %+v", c.name, n)
		}
	}
}
