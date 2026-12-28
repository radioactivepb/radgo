package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// late342 lets go of a drag of files at p and returns the event that
// delivers them later.
func late342(r *Root, p gfx.Point) window.DropEvent {
	ev := window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{window.MimeURIList}}
	r.Handle(ev)
	ev.Kind, ev.Released = window.DropMove, true
	r.Handle(ev)
	ev.Kind, ev.Released, ev.Mime, ev.Data = window.DropDrop, false, window.MimeURIList, []byte("file:///tmp/a.eml\r\n")
	return ev
}

// #342: files that arrive late go to the item the drag was let go on,
// wherever it is by then, and nowhere when it is gone.
func TestLateDropFollowsItem342(t *testing.T) {
	items := []string{"inbox", "docs", "music", "trash"}
	for _, c := range []struct {
		name string
		row  int
		f    float64 // where in the row
		do   func(l *ListOf[string])
		want string // the drop, "" for none
	}{
		{"as it was", 1, 0.5, func(*ListOf[string]) {}, "on docs"},
		{"re-sorted", 1, 0.5, func(l *ListOf[string]) { l.SetItems([]string{"trash", "music", "inbox", "docs"}) }, "on docs"},
		{"gone", 1, 0.5, func(l *ListOf[string]) { l.SetItems([]string{"inbox", "music", "trash"}) }, ""},
		{"inserted above", 1, 0.5, func(l *ListOf[string]) { l.InsertItems(0, "new") }, "on docs"},
		{"removed above", 1, 0.5, func(l *ListOf[string]) { l.RemoveItems(0, 1) }, "on docs"},
		{"removed", 1, 0.5, func(l *ListOf[string]) { l.RemoveItems(1, 1) }, ""},
		{"more rows, unknown which", 1, 0.5, func(l *ListOf[string]) { l.List.SetCount(9) }, ""},
		{"scrolled", 1, 0.5, func(l *ListOf[string]) { l.InsertItems(4, make([]string, 50)...); l.ScrollToEnd() }, "on docs"},
		{"moved by the user", 1, 0.5, func(l *ListOf[string]) { l.move([]int{1}, 4) }, "on docs"},
		{"another moved past it", 1, 0.5, func(l *ListOf[string]) { l.move([]int{0}, 4) }, "on docs"},
		{"gap", 2, 0.05, func(l *ListOf[string]) { l.SetItems([]string{"music", "inbox", "docs", "trash"}) }, "before music"},
		{"gap, item gone", 2, 0.05, func(l *ListOf[string]) { l.RemoveItems(2, 1) }, ""},
		{"end gap, more rows", 3, 0.95, func(l *ListOf[string]) { l.InsertItems(4, "new") }, "at end"},
		{"end gap, fewer rows", 3, 0.95, func(l *ListOf[string]) { l.RemoveItems(0, 2) }, "at end"},
		{"end gap, count set", 3, 0.95, func(l *ListOf[string]) { l.SetItems(nil) }, "at end"},
	} {
		l := NewListOf(slices.Clone(items), func(s string) string { return s })
		l.Reorderable = true
		var got []string
		l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
		l.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) {
			switch {
			case at.On:
				got = append(got, "on "+l.Items()[at.Index])
			case at.Index == l.Count():
				got = append(got, "at end")
			default:
				got = append(got, "before "+l.Items()[at.Index])
			}
		}
		r, _ := dnd235Root(t, 300, 200, l)
		ev := late342(r, dnd235Row(l.List, c.row, c.f))
		c.do(l)
		r.Layout()
		r.Handle(ev)
		var want []string
		if c.want != "" {
			want = []string{c.want}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: dropped %v, want %v", c.name, got, want)
		}
		if _, shown := l.dnd.held.shown(r, l.dnd.at, l.dnd.show); shown || l.dnd.held.d != nil {
			t.Errorf("%s: the place is still held", c.name)
		}
	}
}

// #342: another drag over the list while the files are fetched leaves
// their place alone, and OnDragOver can still refuse them.
func TestLateDropSecondDrag342(t *testing.T) {
	for _, refuse := range []bool{false, true} {
		a, b := dnd235Lists(10)
		full := false
		var got []DropAt
		a.OnDragStart = func([]int) *Drag { return &Drag{} }
		b.OnDragOver = func(d *Drag, _ DropAt) window.DragAction {
			if full && d.Source == nil {
				return window.DragNone
			}
			return window.DragCopy
		}
		b.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) {
			if d.Source == nil {
				got = append(got, at)
			}
		}
		r, _ := dnd235Root(t, 500, 400, Row(a, b))
		ev := late342(r, dnd235Row(b, 2, 0.5))
		dnd235Drag(r, dnd235Row(a, 3, 0.5), dnd235Row(b, 6, 0.5), 0, false)
		if at, _ := b.dnd.held.shown(r, b.dnd.at, b.dnd.show); at != (DropAt{Index: 6, On: true}) {
			t.Errorf("during the second drag the list shows %+v", at)
		}
		b.InsertRows(0, 1)
		r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
		if at, shown := b.dnd.held.shown(r, b.dnd.at, b.dnd.show); !shown || at != (DropAt{Index: 3, On: true}) {
			t.Errorf("after it the list shows %+v %v, want the waiting drop", at, shown)
		}
		r.Frame()
		full = refuse
		r.Handle(ev)
		want := []DropAt{{Index: 3, On: true}}
		if refuse {
			want = nil
		}
		if !slices.Equal(got, want) {
			t.Errorf("refuse %v: dropped %v, want %v", refuse, got, want)
		}
	}
}

// #342: a Tree's place follows its node, and goes with a collapse.
func TestLateDropTree342(t *testing.T) {
	kids := map[string][]string{"a": {"a1", "a2"}}
	for _, c := range []struct {
		name string
		do   func(tr *Tree[string])
		want []string
	}{
		{"re-sorted", func(tr *Tree[string]) { tr.SetRoots([]string{"c", "b", "a"}) }, []string{"a2"}},
		{"collapsed", func(tr *Tree[string]) { tr.SetExpanded("a", false) }, nil},
		{"removed", func(tr *Tree[string]) { tr.SetRoots([]string{"b", "c"}) }, nil},
	} {
		tr := NewTree([]string{"a", "b", "c"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
		tr.SetExpanded("a", true)
		var got []string
		tr.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
		tr.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { got = append(got, tr.Node(at.Index)) }
		r, _ := dnd235Root(t, 300, 300, tr)
		ev := late342(r, dnd235Row(&tr.List, 2, 0.5))
		c.do(tr)
		r.Layout()
		r.Handle(ev)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: dropped on %v, want %v", c.name, got, c.want)
		}
	}
}

// #342: a Table sorted by its header loses the row, as OnSort reorders
// the rows unseen; without a sort it keeps it.
func TestLateDropTableSorted342(t *testing.T) {
	for _, sort := range []bool{false, true} {
		tb := NewTable([]TableColumn{{Title: "Name"}}, 5, func(i, _ int) string { return fmt.Sprint(i) })
		tb.OnSort = func(int, bool) {}
		drops := 0
		l := tb.List()
		l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
		l.OnDrop = func(*Drag, DropAt, window.DragAction) { drops++ }
		r, _ := dnd235Root(t, 300, 300, tb)
		ev := late342(r, dnd235Row(l, 2, 0.5))
		if sort {
			tb.sortBy(0)
		}
		r.Handle(ev)
		if want := map[bool]int{false: 1, true: 0}[sort]; drops != want {
			t.Errorf("sorted %v: %d drops, want %d", sort, drops, want)
		}
	}
}

// #342: the same for a GridView, which only knows the count.
func TestLateDropGridView342(t *testing.T) {
	for _, n := range []int{20, 19} {
		g := NewGridView(20, func(i int) string { return fmt.Sprint(i) })
		var got []DropAt
		g.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
		g.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { got = append(got, at) }
		r, _ := dnd235Root(t, 400, 300, g)
		wr, tile := g.WindowRect(), g.tileRect(1)
		ev := late342(r, gfx.Point{X: wr.X + tile.X + tile.W/2, Y: wr.Y + tile.Y + tile.H/2})
		ev.Y += 500 // the place held counts, not the position
		g.SetCount(n)
		r.Handle(ev)
		var want []DropAt
		if n == 20 {
			want = []DropAt{{Index: 1, On: true}}
		}
		if !slices.Equal(got, want) {
			t.Errorf("count %d: dropped %v, want %v", n, got, want)
		}
	}
}

// #342: a TabBar's place follows its tab, and goes when it closes.
func TestLateDropTabBar342(t *testing.T) {
	for _, c := range []struct {
		name string
		do   func(tb *TabBar)
		want []string
	}{
		{"one closed before it", func(tb *TabBar) { tb.Remove(0) }, []string{"docs"}},
		{"one opened before it", func(tb *TabBar) { tb.Insert(0, "new") }, []string{"docs"}},
		{"closed", func(tb *TabBar) { tb.Remove(1) }, nil},
	} {
		tb := NewTabBar()
		for _, s := range []string{"inbox", "docs", "trash"} {
			tb.Add(s)
		}
		var got []string
		tb.OnDragOver = func(*Drag, int) window.DragAction { return window.DragCopy }
		tb.OnDrop = func(_ *Drag, i int, _ window.DragAction) { got = append(got, tb.Title(i)) }
		r, _ := dnd235Root(t, 500, 40, tb)
		wr, tab := tb.WindowRect(), tb.TabRect(1)
		ev := late342(r, gfx.Point{X: wr.X + tab.X + tab.W/2, Y: wr.Y + tab.H/2})
		c.do(tb)
		r.Layout()
		r.Handle(ev)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: dropped on %v, want %v", c.name, got, c.want)
		}
		if tb.dnd.held != nil || tb.heldTab() >= 0 {
			t.Errorf("%s: the tab is still held", c.name)
		}
	}
}

// #686: a widget that moves to another Root while a drop waits does not
// show the place there, as the drop is not for that window. Back in its own
// it shows it again.
func TestLateDropOtherRoot686(t *testing.T) {
	l := NewList(5, func(int) string { return "row" })
	l.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	g := NewGridView(5, func(int) string { return "tile" })
	g.OnDragOver = l.OnDragOver
	tb := NewTabBar()
	tb.Add("one")
	tb.Add("two")
	tb.OnDragOver = func(*Drag, int) window.DragAction { return window.DragCopy }
	tb.OnDrop = func(*Drag, int, window.DragAction) {}
	for _, w := range []Widget{l, g, tb} {
		pix := func(host *dnd235Host, r *Root) []uint8 {
			r.Frame()
			return slices.Clone(host.fb.Pix)
		}
		other, host2 := dnd235Root(t, 300, 200, w)
		clean := pix(host2, other)
		other.SetContent(nil)
		r, host := dnd235Root(t, 300, 200, w)
		plain := pix(host, r)
		late342(r, gfx.Point{X: 30, Y: 15})
		if slices.Equal(pix(host, r), plain) {
			t.Fatalf("%T: a waiting drop shows nothing", w)
		}
		r.SetContent(nil)
		other.SetContent(w)
		if !slices.Equal(pix(host2, other), clean) {
			t.Errorf("%T: the place shows in the other window", w)
		}
		other.SetContent(nil)
		r.SetContent(w)
		if slices.Equal(pix(host, r), plain) {
			t.Errorf("%T: the place is gone after the way back", w)
		}
	}
}
