package widget

import (
	"image"
	"math"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// runText lists a text's runs as "text:what".
func runText(n *a11y.Node) (out []string) {
	for _, r := range n.Text.Runs {
		s := n.Text.Value[r.Start:r.End] + ":"
		for _, a := range []struct {
			on   bool
			name string
		}{
			{r.Attrs&a11y.TextBold != 0, "b"}, {r.Attrs&a11y.TextItalic != 0, "i"},
			{r.Attrs&a11y.TextStrikethrough != 0, "s"}, {r.Attrs&a11y.TextCode != 0, "c"},
			{r.Heading > 0, "h" + string(rune('0'+r.Heading))}, {r.Link != 0, "L"},
			{r.Block == a11y.TextBlockCode, "C"}, {r.Block == a11y.TextBlockQuote, "Q"},
		} {
			if a.on {
				s += a.name
			}
		}
		out = append(out, s)
	}
	return out
}

// Read-only formatted text tells screen readers its formatting (radgo
// #185).
func TestMarkdownAccessRuns(t *testing.T) {
	v := NewMarkdownView("# Big *day*\n\nPlain **bold** _it_ ~~no~~ `go`, [a **new** link](https://x.org).\n\n" +
		"> Quoted **q**\n\n```\nx := 1\ny\n```\n\nplain\n")
	r, _ := newTestRoot(t, 600, 600, v)
	tr := r.AccessTree("doc")
	for _, c := range []struct {
		role a11y.Role
		name string
		want []string
	}{
		{a11y.RoleHeading, "Big day", []string{"Big :bh1", "day:bih1"}},
		{a11y.RoleLabel, "Plain bold it no go, a new link.", []string{"bold:b", "it:i", "no:s", "go:c", "a :L", "new:bL", " link:L"}},
		{a11y.RoleLabel, "Quoted q", []string{"Quoted :Q", "q:bQ"}},
		{a11y.RoleLabel, "x := 1\ny", []string{"x := 1\ny:cC"}},
		{a11y.RoleLabel, "plain", nil},
	} {
		n := find(tr, c.role, c.name)
		if n == nil || n.Text == nil || n.Text.Value != c.name {
			t.Errorf("%q: %+v", c.name, n)
			continue
		}
		if got := runText(n); !reflect.DeepEqual(got, c.want) || n.Text.Runs == nil {
			t.Errorf("%q: runs %q, want %q", c.name, got, c.want)
		}
		if n.Refuses != 0 || n.States&a11y.Editable != 0 {
			t.Errorf("%q: refuses %b, states %b", c.name, n.Refuses, n.States)
		}
	}
	// The link with a bold word is one node, and the runs point at it.
	p := find(tr, a11y.RoleLabel, "Plain bold it no go, a new link.")
	l := find(tr, a11y.RoleLink, "a new link")
	if l == nil || len(p.Children) != 1 || p.Children[0] != l.ID || p.Text.Runs[5].Link != l.ID {
		t.Fatalf("link %+v, children %v", l, p.Children)
	}
	var got any
	v.OnLink = func(target any) { got = target }
	r.HandleAccess(a11y.Request{Node: l.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if got != "https://x.org" {
		t.Errorf("followed %v", got)
	}
	// A screen reader can select, as the mouse can.
	r.HandleAccess(a11y.Request{Node: p.ID, Kind: a11y.SetSelection, Start: 6, End: 10})
	p = find(r.AccessTree("doc"), a11y.RoleLabel, p.Name)
	if p.Text.SelStart != 6 || p.Text.SelEnd != 10 || p.Text.Caret != 10 {
		t.Errorf("selection %+v", p.Text)
	}
}

// In the text a picture is its alternative text, and offsets count that.
func TestRichTextAccessPicture(t *testing.T) {
	pic := &InlineImage{Image: image.NewRGBA(image.Rect(0, 0, 20, 10))}
	rt := NewRichText(Plain("see "), Span{Text: "a cat", Image: pic}, Plain(" and "), Span{Image: pic}, Span{Text: "bold", Style: Bold})
	rt.Selectable = true
	r, _ := newTestRoot(t, 400, 200, rt)
	node := func() *a11y.Node { return find(r.AccessTree("x"), a11y.RoleLabel, "see a cat and bold") }
	n := node()
	if got := runText(n); !reflect.DeepEqual(got, []string{"bold:b"}) {
		t.Errorf("runs %q", got)
	}
	if len(n.Text.Lines) != 1 {
		t.Fatalf("%d lines", len(n.Text.Lines))
	}
	ln := n.Text.Lines[0]
	if ln.Start != 0 || ln.End != len(n.Name) || len(ln.X) != len(n.Name)+1 {
		t.Fatalf("line %d to %d, %d places, for %d bytes", ln.Start, ln.End, len(ln.X), len(n.Name))
	}
	for i, x := range ln.X {
		if inside := i > 4 && i < 9; math.IsNaN(x) != inside {
			t.Errorf("place of byte %d: %v", i, x)
		}
	}
	if w := ln.X[9] - ln.X[4]; w < 19 || w > 21 {
		t.Errorf("the picture is %v wide", w)
	}
	// From inside the picture's text to inside "bold".
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetSelection, Start: 0, End: 6})
	if got := rt.SelectedText(); got != "see a cat" {
		t.Errorf("selected %q", got)
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetSelection, Start: 10, End: 16})
	if tx := node().Text; rt.SelectedText() != "and bo" || tx.SelStart != 10 || tx.SelEnd != 16 {
		t.Errorf("selected %q, %d to %d", rt.SelectedText(), tx.SelStart, tx.SelEnd)
	}
	rt.Selectable = false
	rt.Invalidate()
	if n := node(); !n.Refuses.Has(a11y.SetSelection) {
		t.Error("text that can't be selected takes a selection")
	}
}

// #310: a screen reader's selection of a part of a picture's
// alternative text has the picture, in either direction and also when it
// begins there; a caret put there goes after it.
func TestRichTextAccessSelectInAlt310(t *testing.T) {
	pic := &InlineImage{Image: image.NewRGBA(image.Rect(0, 0, 20, 10))}
	rt := NewRichText(Plain("see "), Span{Text: "a cat", Image: pic}, Plain(" and"))
	rt.Selectable = true
	r, _ := newTestRoot(t, 400, 200, rt)
	n := find(r.AccessTree("x"), a11y.RoleLabel, "see a cat and")
	for _, c := range []struct {
		start, end int    // in "see a cat and"
		want       string // SelectedText
		a, b       int    // the ends in Text, where the picture is 3 bytes
	}{
		{6, 9, "a cat", 4, 7},       // "cat", to the alt text's end
		{6, 8, "a cat", 4, 7},       // wholly inside it
		{8, 6, "a cat", 7, 4},       // the same, backwards
		{6, 13, "a cat and", 4, 11}, // from inside it
		{13, 6, "a cat and", 11, 4},
		{0, 6, "see a cat", 0, 7}, // to inside it
		{6, 6, "", 7, 7},          // a caret
	} {
		r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetSelection, Start: c.start, End: c.end})
		if a, b := rt.Selection(); rt.SelectedText() != c.want || a != min(c.a, c.b) || b != max(c.a, c.b) {
			t.Errorf("select %d to %d: %q (%d to %d), want %q", c.start, c.end, rt.SelectedText(), a, b, c.want)
		}
	}
}

// A linked picture with no alternative text reads as its address, where
// its link is.
func TestRichTextAccessLinkedPicture(t *testing.T) {
	pic := &InlineImage{Image: image.NewRGBA(image.Rect(0, 0, 20, 10))}
	rt := NewRichText(Plain("x "), Span{Image: pic, Link: "http://q"}, Plain(" y"))
	r, _ := newTestRoot(t, 400, 200, rt)
	tr := r.AccessTree("x")
	n, l := find(tr, a11y.RoleLabel, "x http://q y"), find(tr, a11y.RoleLink, "http://q")
	if n == nil || l == nil {
		t.Fatal("no text or no link")
	}
	if got := runText(n); !reflect.DeepEqual(got, []string{"http://q:L"}) || n.Text.Runs[0].Link != l.ID {
		t.Errorf("runs %q", got)
	}
}

// Only the lines in view have places, so that a long text costs little.
func TestRichTextAccessLinesInView(t *testing.T) {
	rt := NewRichText(Plain(strings.Repeat("line\n", 2000)))
	sv := NewScrollView(rt)
	r, _ := newTestRoot(t, 300, 200, sv)
	if n := len(Inspect(rt).Access.Text.Lines); n == 0 || n > 20 {
		t.Errorf("Inspect has %d lines", n)
	}
	for _, y := range []float64{0, 5000} {
		sv.ScrollTo(gfx.Point{Y: y})
		var tx *a11y.Text
		for _, n := range r.AccessTree("x").Nodes {
			if n.Role == a11y.RoleLabel && n.Text != nil {
				tx = n.Text
			}
		}
		if tx == nil || len(tx.Lines) == 0 || len(tx.Lines) > 20 {
			t.Fatalf("at %v: %+v", y, tx)
		}
		view := gfx.Rect{W: 300, H: 200}
		for _, l := range tx.Lines {
			if l.Bounds.Intersect(view).Empty() || tx.Value[l.Start:l.End] != "line" {
				t.Errorf("at %v: line %d to %d at %v", y, l.Start, l.End, l.Bounds)
			}
		}
	}
}
