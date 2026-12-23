package widget

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// ScrollIntoView on a part of a widget shows that part: a link of a
// RichEditor that scrolls or stands in a ScrollView, a link of
// a long RichText, a destination of a long NavView, and a row of a List
// that is taller than the ScrollView around it. None moves the caret, the
// focus or the choice.
func TestAccessScrollPartIntoView(t *testing.T) {
	links := func(e *RichEditor) {
		t.Helper()
		var md strings.Builder
		for i := range 60 {
			fmt.Fprintf(&md, "line %d\n\n", i)
			if i%20 == 10 {
				fmt.Fprintf(&md, "[link %d](https://example.com/%d)\n\n", i, i)
			}
		}
		if err := e.SetMarkdown(md.String()); err != nil {
			t.Fatal(err)
		}
	}
	// into asks for each node of the role with each name in turn and
	// checks that it is then inside view, in window coordinates.
	into := func(what string, r *Root, role a11y.Role, view gfx.Rect, names ...string) {
		t.Helper()
		find := func(name string) *a11y.Node {
			for _, n := range r.AccessTree("w").Nodes {
				if n.Role == role && n.Name == name {
					return n
				}
			}
			t.Fatalf("%s: no node %q", what, name)
			return nil
		}
		for _, name := range names {
			r.HandleAccess(a11y.Request{Node: find(name).ID, Kind: a11y.ScrollIntoView})
			r.Frame()
			n := find(name)
			if b := n.Bounds; n.States&a11y.Offscreen != 0 || b.Y < view.Y || b.Y+b.H > view.Y+view.H {
				t.Errorf("%s: %q is at %v, outside %v", what, name, b, view)
			}
		}
	}

	e := NewRichEditor(nil)
	r, _ := newTestRoot(t, 400, 200, e)
	links(e)
	r.Frame()
	into("scrolling editor", r, a11y.RoleLink, gfx.Rect{W: 400, H: 200}, "link 50", "link 10", "link 30")
	if a, b := e.Selection(); a != 0 || b != 0 || r.focus != nil {
		t.Errorf("selection %d to %d, focus %v", a, b, r.focus)
	}

	// Grown to its whole text, in a ScrollView that is less tall.
	e = NewRichEditor(nil)
	e.MaxLines = 1000
	links(e)
	r, _ = newTestRoot(t, 400, 200, NewScrollView(Column(e)))
	r.Frame()
	into("editor in a ScrollView", r, a11y.RoleLink, gfx.Rect{W: 400, H: 200}, "link 50", "link 10", "link 30")

	nav := NewNavView()
	for i := range 40 {
		nav.AddItem(nil, fmt.Sprint("page ", i), NewLabel("x"))
	}
	r, _ = newTestRoot(t, 900, 300, nav)
	r.Frame()
	into("NavView", r, a11y.RoleListItem, gfx.Rect{W: 900, H: 300}, "page 38", "page 0", "page 20")
	if nav.Selected() != 0 {
		t.Errorf("page %d chosen", nav.Selected())
	}

	// A paragraph taller than the view, alone and in a ScrollView that is
	// itself scrolled out of another one.
	para := func() *RichText {
		spans := []Span{{Text: strings.Repeat("word ", 400)}, Link("middle", "m"), {Text: strings.Repeat(" word", 400)}, Link("end", "e")}
		return NewRichText(spans...)
	}
	r, _ = newTestRoot(t, 300, 200, NewScrollView(para()))
	r.Frame()
	into("RichText", r, a11y.RoleLink, gfx.Rect{W: 300, H: 200}, "end", "middle")

	inner := NewScrollView(para())
	r, _ = newTestRoot(t, 300, 200, NewScrollView(Column(highBox(900, NewLabel("above")), highBox(150, inner))))
	r.Frame()
	into("RichText in two ScrollViews", r, a11y.RoleLink, gfx.Rect{W: 300, H: 200}, "end", "middle")

	list := NewList(60, func(i int) string { return fmt.Sprint("row ", i) })
	list.RowHeight = 24
	r, _ = newTestRoot(t, 300, 200, NewScrollView(Column(highBox(60*24, list))))
	r.Frame()
	into("List in a ScrollView", r, a11y.RoleListItem, gfx.Rect{W: 300, H: 200}, "row 58", "row 0", "row 30")
	if s := list.Selected(); len(s) != 0 {
		t.Errorf("rows %v chosen", s)
	}
}

// highWidget gives its child a height of its own.
type highWidget struct {
	Base
	h float64
}

func highBox(h float64, w Widget) *highWidget {
	b := &highWidget{h: h}
	b.Add(w)
	return b
}

func (b *highWidget) Measure(c Constraints) Size {
	b.Children()[0].Measure(Constraints{MaxW: c.MaxW, MaxH: b.h})
	return c.Clamp(Size{c.MaxW, b.h})
}

func (b *highWidget) Arrange() {
	b.Children()[0].WidgetBase().SetRect(gfx.Rect{W: b.Size().W, H: b.h})
}
