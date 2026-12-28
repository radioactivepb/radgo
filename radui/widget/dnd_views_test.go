package widget

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// dnd235Host is a test host that takes part in drag and drop, recording
// what it was asked to drag out.
type dnd235Host struct {
	*testHost
	accepted []string
	started  []map[string][]byte
	refuse   bool
}

func (h *dnd235Host) AcceptDrop(m string) { h.accepted = append(h.accepted, m) }
func (h *dnd235Host) StartDrag(d map[string][]byte) bool {
	if h.refuse {
		return false
	}
	h.started = append(h.started, d)
	return true
}

func dnd235Root(t *testing.T, w, h int, content Widget) (*Root, *dnd235Host) {
	t.Helper()
	host := &dnd235Host{testHost: newTestHost(w, h)}
	r := NewRoot(host, testTheme(t, Light))
	r.SetContent(content)
	r.Layout()
	return r, host
}

// dnd235Drag presses at from, moves to to in steps and, if release is
// set, lets go there.
func dnd235Drag(r *Root, from, to gfx.Point, mods window.Mods, release bool) {
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: from.X, Y: from.Y, Mods: mods})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: from.X, Y: from.Y, Mods: mods})
	for k := 1; k <= 8; k++ {
		f := float64(k) / 8
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: from.X + (to.X-from.X)*f, Y: from.Y + (to.Y-from.Y)*f, Mods: mods})
	}
	if release {
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y, Mods: mods})
	}
}

// dnd235Row returns the middle of row i of l, at fraction f of its
// height, in window coordinates.
func dnd235Row(l *List, i int, f float64) gfx.Point {
	wr := l.WindowRect()
	y, h := l.rowSpan(i)
	return gfx.Point{X: wr.X + 40, Y: wr.Y + y - l.s.off.Y + h*f}
}

func dnd235Select(sel map[int]bool, rows ...int) {
	clear(sel)
	for _, i := range rows {
		sel[i] = true
	}
}

// dnd235Snap writes the frame to $RADUI_SNAP/name.png when that
// variable is set, for looking at by eye.
func dnd235Snap(t *testing.T, r *Root, name string) {
	dir := os.Getenv("RADUI_SNAP")
	if dir == "" {
		return
	}
	fb := r.host.(*dnd235Host).Framebuffer()
	r.Paint(fb)
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, fb); err != nil {
		t.Fatal(err)
	}
}

type dnd235Drop struct {
	items  any
	at     DropAt
	action window.DragAction
	source Widget
}

func dnd235Lists(n int) (*List, *List) {
	a := NewList(n, func(i int) string { return fmt.Sprint("a", i) })
	b := NewList(n, func(i int) string { return fmt.Sprint("b", i) })
	a.Multi, b.Multi = true, true
	return a, b
}

func TestDnd235ListToList(t *testing.T) {
	a, b := dnd235Lists(10)
	var ended []window.DragAction
	a.OnDragStart = func(rows []int) *Drag {
		return &Drag{OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
	}
	var drops []dnd235Drop
	b.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if at.On {
			return window.DragNone // gaps only
		}
		if d.CopyKey() {
			return window.DragCopy
		}
		return window.DragMove
	}
	b.OnDrop = func(d *Drag, at DropAt, act window.DragAction) {
		drops = append(drops, dnd235Drop{d.Items, at, act, d.Source})
	}
	r, _ := dnd235Root(t, 500, 400, Row(a, b).WithPadding(Pad(10)))
	dnd235Select(a.selected, 2, 3, 5)
	// Over b's row 4, a quarter down: the gap before row 4.
	dnd235Drag(r, dnd235Row(a, 3, 0.5), dnd235Row(b, 4, 0.2), 0, false)
	if r.Dragging() == nil || r.DropTarget() != b || !b.dnd.show {
		t.Fatalf("drag %v target %v shown %v", r.Dragging(), r.DropTarget(), b.dnd.show)
	}
	if d := r.Dragging(); d.Count != 3 || d.Label != "a2" || d.Source != a {
		t.Errorf("drag count %d label %q source %v", d.Count, d.Label, d.Source)
	}
	r.Frame() // paints the drag image and the indicator
	dnd235Snap(t, r, "dnd235-list")
	p := dnd235Row(b, 4, 0.2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	if len(drops) != 1 {
		t.Fatalf("drops %v", drops)
	}
	if got := drops[0]; !slices.Equal(got.items.([]int), []int{2, 3, 5}) || got.at != (DropAt{Index: 4}) || got.action != window.DragMove || got.source != a {
		t.Errorf("drop %+v", got)
	}
	if !slices.Equal(ended, []window.DragAction{window.DragMove}) || r.Dragging() != nil || b.dnd.show {
		t.Errorf("ended %v dragging %v shown %v", ended, r.Dragging(), b.dnd.show)
	}
	if !slices.Equal(a.Selected(), []int{2, 3, 5}) {
		t.Errorf("source selection %v after the drag", a.Selected())
	}

	// With the copy key held the target copies; dropped past the last
	// row the gap is the end.
	end := b.WindowRect()
	to := gfx.Point{X: end.X + 40, Y: end.Y + end.H - 5}
	dnd235Drag(r, dnd235Row(a, 2, 0.5), to, dragCopyMod, true)
	if len(drops) != 2 || drops[1].action != window.DragCopy || drops[1].at != (DropAt{Index: 10}) {
		t.Errorf("copy drop %+v", drops[1:])
	}
}

func TestDnd235PickOnRelease(t *testing.T) {
	a, _ := dnd235Lists(10)
	a.OnDragStart = func([]int) *Drag { return &Drag{} }
	r, _ := dnd235Root(t, 300, 400, Column(a).WithPadding(Pad(10)))
	dnd235Select(a.selected, 1, 2, 3)
	p := dnd235Row(a, 2, 0.5)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: p.X, Y: p.Y})
	if !slices.Equal(a.Selected(), []int{1, 2, 3}) {
		t.Fatalf("press picked at once: %v", a.Selected())
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	if !slices.Equal(a.Selected(), []int{2}) {
		t.Errorf("release picked %v, want [2]", a.Selected())
	}
}

func TestDnd235EscapeCancels(t *testing.T) {
	a, b := dnd235Lists(5)
	var ended []window.DragAction
	a.OnDragStart = func([]int) *Drag {
		return &Drag{OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
	}
	dropped := 0
	b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
	b.OnDrop = func(*Drag, DropAt, window.DragAction) { dropped++ }
	r, _ := dnd235Root(t, 500, 300, Row(a, b).WithPadding(Pad(10)))
	to := dnd235Row(b, 1, 0.5)
	dnd235Drag(r, dnd235Row(a, 0, 0.5), to, 0, false)
	r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	if r.Dragging() != nil || b.dnd.show || !slices.Equal(ended, []window.DragAction{window.DragNone}) {
		t.Fatalf("after Escape: dragging %v shown %v ended %v", r.Dragging(), b.dnd.show, ended)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
	if dropped != 0 || len(ended) != 1 {
		t.Errorf("release after Escape dropped %d, ended %v", dropped, ended)
	}
	// The next click works as a click again.
	click(r, to.X, to.Y)
	if !slices.Equal(b.Selected(), []int{1}) {
		t.Errorf("click after the drag selected %v", b.Selected())
	}
}

func TestDnd235OntoRowAndReorder(t *testing.T) {
	items := []string{"dir0", "f1", "f2", "dir3", "f4", "f5"}
	l := NewList(len(items), func(i int) string { return items[i] })
	l.Multi, l.Reorderable = true, true
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	l.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if at.On && strings.HasPrefix(items[at.Index], "dir") {
			return window.DragMove
		}
		return window.DragNone
	}
	var into []DropAt
	l.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) { into = append(into, at) }
	var moves [][]int
	l.OnMove = func(rows []int, to int) { moves = append(moves, append(slices.Clone(rows), to)) }
	r, _ := dnd235Root(t, 300, 400, Column(l).WithPadding(Pad(10)))
	// Onto the middle of a folder row: into it.
	dnd235Drag(r, dnd235Row(l, 1, 0.5), dnd235Row(l, 3, 0.5), 0, true)
	if !slices.Equal(into, []DropAt{{Index: 3, On: true}}) || len(moves) != 0 {
		t.Fatalf("onto the folder: drops %v moves %v", into, moves)
	}
	// Onto the middle of a file row: a reorder into the nearest gap.
	dnd235Drag(r, dnd235Row(l, 1, 0.5), dnd235Row(l, 4, 0.6), 0, true)
	if len(into) != 1 || len(moves) != 1 || !slices.Equal(moves[0], []int{1, 5}) {
		t.Errorf("onto a file: drops %v moves %v", into, moves)
	}
	if !slices.Equal(l.Selected(), []int{4}) {
		t.Errorf("selection after the move %v, want [4]", l.Selected())
	}
}

// dnd235Path is a local file path on this host and the file URI that
// stands for it: Windows paths have a drive letter.
func dnd235Path(unix, win, uri, winURI string) (string, string) {
	if runtime.GOOS == "windows" {
		return win, winURI
	}
	return unix, uri
}

func TestDnd235OutAndBack(t *testing.T) {
	file, fileURI := dnd235Path("/tmp/My File.txt", `C:\tmp\My File.txt`, "file:///tmp/My%20File.txt", "file:///C:/tmp/My%20File.txt")
	a, b := dnd235Lists(5)
	var ended []window.DragAction
	a.OnDragStart = func(rows []int) *Drag {
		return &Drag{Items: []string{"x"}, Files: []string{file}, Text: "x",
			OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
	}
	var drops []dnd235Drop
	b.OnDragOver = func(d *Drag, at DropAt) window.DragAction { return window.DragCopy }
	b.OnDrop = func(d *Drag, at DropAt, act window.DragAction) {
		drops = append(drops, dnd235Drop{d.Items, at, act, d.Source})
	}
	r, host := dnd235Root(t, 500, 300, Row(a, b).WithPadding(Pad(10)))
	dnd235Drag(r, dnd235Row(a, 0, 0.5), gfx.Point{X: 600, Y: 100}, 0, false)
	if len(host.started) != 1 {
		t.Fatalf("started %d drags with the desktop", len(host.started))
	}
	data := host.started[0]
	if string(data["text/uri-list"]) != fileURI+"\r\n" || string(data["text/plain;charset=utf-8"]) != "x" || len(data[ownDragMime]) == 0 {
		t.Errorf("drag data %q", data)
	}
	if r.drag == nil || !r.drag.out {
		t.Fatal("drag not handed out")
	}
	// It comes back into the window and drops on b.
	p := dnd235Row(b, 2, 0.5)
	mimes := []string{ownDragMime, "text/uri-list", "text/plain;charset=utf-8"}
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: mimes})
	if r.DropTarget() != b || host.accepted[len(host.accepted)-1] != ownDragMime {
		t.Fatalf("target %v accepted %q", r.DropTarget(), host.accepted)
	}
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: ownDragMime, Data: data[ownDragMime]})
	if len(drops) != 1 || !slices.Equal(drops[0].items.([]string), []string{"x"}) || drops[0].source != a || drops[0].action != window.DragCopy {
		t.Fatalf("drops %+v", drops)
	}
	// The desktop reports a move; the drop in this process copied.
	r.Handle(window.DragEndEvent{Action: window.DragMove})
	if !slices.Equal(ended, []window.DragAction{window.DragCopy}) || r.drag != nil {
		t.Errorf("ended %v", ended)
	}
	// A stale session is a drag from elsewhere: its number is not
	// taken as data.
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: mimes})
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: ownDragMime, Data: data[ownDragMime]})
	if len(drops) != 1 {
		t.Errorf("stale drop delivered: %+v", drops)
	}
}

func TestDnd235NoDesktopStaysInApp(t *testing.T) {
	a, b := dnd235Lists(5)
	a.OnDragStart = func([]int) *Drag { return &Drag{} }
	dropped := 0
	b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
	b.OnDrop = func(*Drag, DropAt, window.DragAction) { dropped++ }
	r, host := dnd235Root(t, 500, 300, Row(a, b).WithPadding(Pad(10)))
	host.refuse = true
	dnd235Drag(r, dnd235Row(a, 0, 0.5), gfx.Point{X: 600, Y: 100}, 0, false)
	to := dnd235Row(b, 1, 0.5)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: to.X, Y: to.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
	if dropped != 1 {
		t.Errorf("dropped %d after coming back, want 1", dropped)
	}
}

func TestDnd235ExternalFiles(t *testing.T) {
	file, fileURI := dnd235Path("/tmp/a.txt", `C:\tmp\a.txt`, "file:///tmp/a.txt", "file:///C:/tmp/a.txt")
	_, b := dnd235Lists(5)
	var got *Drag
	b.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if d.Source == nil && slices.Contains(d.Mimes(), "text/uri-list") && at.On {
			return window.DragCopy
		}
		return window.DragNone
	}
	b.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) { got = d }
	r, host := dnd235Root(t, 300, 300, Column(b).WithPadding(Pad(10)))
	p := dnd235Row(b, 1, 0.5)
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{"text/plain", "text/uri-list"}})
	if host.accepted[len(host.accepted)-1] != "text/uri-list" {
		t.Fatalf("accepted %q", host.accepted)
	}
	r.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: "text/uri-list",
		Data: []byte("# c\r\n" + fileURI + "\r\nhttps://example.com/\r\n")})
	if got == nil || !slices.Equal(got.Files, []string{file}) || got.Items != nil {
		t.Fatalf("dropped %+v", got)
	}
}

func TestDnd235GridView(t *testing.T) {
	g := NewGridView(20, func(i int) string { return fmt.Sprint("t", i) })
	g.Multi = true
	g.OnDragStart = func([]int) *Drag { return &Drag{} }
	l := NewList(5, func(i int) string { return fmt.Sprint("p", i) })
	var drops []dnd235Drop
	l.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if at.On {
			return window.DragCopy
		}
		return window.DragNone
	}
	l.OnDrop = func(d *Drag, at DropAt, act window.DragAction) {
		drops = append(drops, dnd235Drop{d.Items, at, act, d.Source})
	}
	r, _ := dnd235Root(t, 700, 400, Row(g, l).WithPadding(Pad(10)))
	dnd235Select(g.selected, 1, 4)
	tr := g.tileRect(4)
	wr := g.WindowRect()
	from := gfx.Point{X: wr.X + tr.X + tr.W/2, Y: wr.Y + tr.Y + tr.H/2}
	// A click on a tile of the selection picks on release.
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: from.X, Y: from.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: from.X, Y: from.Y})
	if !slices.Equal(g.Selected(), []int{1, 4}) {
		t.Fatalf("press picked at once: %v", g.Selected())
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: from.X, Y: from.Y})
	if !slices.Equal(g.Selected(), []int{4}) {
		t.Fatalf("release picked %v", g.Selected())
	}
	dnd235Select(g.selected, 1, 4)
	dnd235Drag(r, from, dnd235Row(l, 2, 0.5), 0, true)
	if len(drops) != 1 || !slices.Equal(drops[0].items.([]int), []int{1, 4}) || drops[0].at != (DropAt{Index: 2, On: true}) || drops[0].source != g {
		t.Fatalf("drops %+v", drops)
	}
}

func TestDnd235GridViewTarget(t *testing.T) {
	g := NewGridView(10, func(i int) string { return fmt.Sprint("t", i) })
	l := NewList(5, func(i int) string { return fmt.Sprint("p", i) })
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	var drops []DropAt
	g.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if at.On && at.Index%2 == 1 {
			return window.DragNone // only gaps by odd tiles
		}
		return window.DragMove
	}
	g.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) { drops = append(drops, at) }
	r, _ := dnd235Root(t, 700, 400, Row(l, g).WithPadding(Pad(10)))
	wr := g.WindowRect()
	at := func(i int, f float64) gfx.Point {
		tr := g.tileRect(i)
		return gfx.Point{X: wr.X + tr.X + tr.W*f, Y: wr.Y + tr.Y + tr.H/2}
	}
	dnd235Drag(r, dnd235Row(l, 0, 0.5), at(2, 0.1), dragCopyMod, false)
	r.Frame()
	dnd235Snap(t, r, "dnd235-grid")
	r.Handle(window.KeyEvent{Key: window.KeyEscape, Pressed: true})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft})
	for _, c := range []struct {
		to   gfx.Point
		want DropAt
	}{
		{at(2, 0.5), DropAt{Index: 2, On: true}},
		{at(2, 0.1), DropAt{Index: 2}},
		{at(2, 0.9), DropAt{Index: 3}},
		{at(3, 0.4), DropAt{Index: 3}}, // refused onto: the nearest gap
		{at(3, 0.6), DropAt{Index: 4}},
		{gfx.Point{X: wr.X + wr.W - 20, Y: wr.Y + wr.H - 10}, DropAt{Index: 10}}, // empty space at the end
	} {
		drops = nil
		dnd235Drag(r, dnd235Row(l, 0, 0.5), c.to, 0, true)
		if len(drops) != 1 || drops[0] != c.want {
			t.Errorf("drop at %v: %v, want %v", c.to, drops, c.want)
		}
	}
}

func TestDnd235TreeSpringAndPlace(t *testing.T) {
	kids := map[string][]string{"A": {"A1", "A2"}, "B": {"B1"}}
	tr := NewTree([]string{"A", "B", "C"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.OnDragStart = func([]int) *Drag { return &Drag{} }
	tr.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		if at.On && len(kids[tr.Node(at.Index)]) == 0 {
			return window.DragNone
		}
		return window.DragMove
	}
	var place []string
	tr.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) {
		p, top, i := tr.DropPlace(at)
		place = append(place, fmt.Sprintf("%v %v %v", p, top, i))
	}
	r, _ := dnd235Root(t, 300, 400, Column(tr).WithPadding(Pad(10)))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	// Hover over B: after a moment it opens.
	dnd235Drag(r, dnd235Row(&tr.List, 2, 0.5), dnd235Row(&tr.List, 1, 0.5), 0, false)
	if tr.Expanded("B") {
		t.Fatal("opened at once")
	}
	now = now.Add(springDelay + time.Millisecond)
	r.Frame()
	if !tr.Expanded("B") {
		t.Fatal("B did not open under the drag")
	}
	// Drop into the gap before B1 (row 2 now: A, B, B1, C).
	p := dnd235Row(&tr.List, 2, 0.1)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
	if !tr.dnd.show || tr.dnd.indent != tr.indent {
		t.Errorf("gap line shown %v indent %v", tr.dnd.show, tr.dnd.indent)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	if !slices.Equal(place, []string{"B false 0"}) {
		t.Errorf("place %q", place)
	}
	tr.SetExpanded("A", true) // A, A1, A2, B, B1, C
	for _, c := range []struct {
		at   DropAt
		want string
	}{
		{DropAt{Index: 0}, " true 0"},
		{DropAt{Index: 2}, "A false 1"},
		{DropAt{Index: 3}, " true 1"},
		{DropAt{Index: 5}, " true 2"},
		{DropAt{Index: 6}, " true 3"},
		{DropAt{Index: 3, On: true}, "B false -1"},
	} {
		p, top, i := tr.DropPlace(c.at)
		if got := fmt.Sprintf("%v %v %v", p, top, i); got != c.want {
			t.Errorf("DropPlace(%v) = %q, want %q", c.at, got, c.want)
		}
	}
}

func TestDnd235TabBar(t *testing.T) {
	tb := NewTabBar()
	tb.Add("one")
	tb.Add("two")
	tb.Add("three")
	var picked []int
	tb.OnSelect = func(i int) { picked = append(picked, i) }
	tb.OnDragOver = func(d *Drag, i int) window.DragAction {
		if i == 2 {
			return window.DragMove
		}
		return window.DragNone
	}
	var onto []int
	tb.OnDrop = func(d *Drag, i int, _ window.DragAction) { onto = append(onto, i) }
	l := NewList(3, func(i int) string { return fmt.Sprint("r", i) })
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	r, _ := dnd235Root(t, 500, 300, Column(tb, l).WithPadding(Pad(10)))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	wr := tb.WindowRect()
	tab := func(i int) gfx.Point {
		rr := tb.tabRect(i)
		return gfx.Point{X: wr.X + rr.X + 10, Y: wr.Y + rr.H/2}
	}
	// Hovering over tab 1 (which takes no drop) selects it.
	dnd235Drag(r, dnd235Row(l, 0, 0.5), tab(1), 0, false)
	now = now.Add(springDelay + time.Millisecond)
	r.Frame()
	if !slices.Equal(picked, []int{1}) {
		t.Fatalf("spring picked %v", picked)
	}
	p := tab(2)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
	if r.DropTarget() != tb || tb.dnd.over != 2 {
		t.Fatalf("target %v over %d", r.DropTarget(), tb.dnd.over)
	}
	r.Frame()
	dnd235Snap(t, r, "dnd235-tab")
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	if !slices.Equal(onto, []int{2}) || tb.dnd.over != -1 {
		t.Errorf("onto %v over %d", onto, tb.dnd.over)
	}
}

func TestDnd235AutoScroll(t *testing.T) {
	a, b := dnd235Lists(200)
	a.OnDragStart = func([]int) *Drag { return &Drag{} }
	b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
	r, _ := dnd235Root(t, 500, 300, Row(a, b).WithPadding(Pad(10)))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	wr := b.WindowRect()
	dnd235Drag(r, dnd235Row(a, 0, 0.5), gfx.Point{X: wr.X + 40, Y: wr.Y + wr.H - 3}, 0, false)
	for k := 0; k < 20; k++ {
		now = now.Add(16 * time.Millisecond)
		r.Frame()
	}
	if b.s.off.Y <= 0 {
		t.Fatalf("no scroll at the bottom edge: %v", b.s.off.Y)
	}
	if b.dnd.at.Index <= 5 {
		t.Errorf("gap %d did not follow the scroll", b.dnd.at.Index)
	}
}

func TestDnd235ListOfItems(t *testing.T) {
	src := NewListOf([]string{"x", "y", "z"}, nil)
	src.Multi = true
	src.OnDragStart = func([]int) *Drag { return &Drag{} }
	dst := NewList(2, func(i int) string { return "d" })
	dst.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	var got any
	dst.OnDrop = func(d *Drag, _ DropAt, _ window.DragAction) { got = d.Items }
	r, _ := dnd235Root(t, 500, 300, Row(src, dst).WithPadding(Pad(10)))
	dnd235Select(src.selected, 0, 2)
	dnd235Drag(r, dnd235Row(src.List, 2, 0.5), dnd235Row(dst, 0, 0.5), 0, true)
	if s, ok := got.([]string); !ok || !slices.Equal(s, []string{"x", "z"}) {
		t.Errorf("items %#v", got)
	}
}

func TestDnd235IntoTextField(t *testing.T) {
	a, _ := dnd235Lists(3)
	a.OnDragStart = func([]int) *Drag { return &Drag{Text: "hello"} }
	f := NewTextField("")
	r, _ := dnd235Root(t, 500, 300, Row(a, f).WithPadding(Pad(10)).WithAlign(AlignStart))
	fr := f.WindowRect()
	to := gfx.Point{X: fr.X + fr.W - 5, Y: fr.Y + fr.H/2}
	dnd235Drag(r, dnd235Row(a, 0, 0.5), to, 0, false)
	if r.DropTarget() != f {
		t.Fatalf("target %v", r.DropTarget())
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
	if f.Text() != "hello" {
		t.Errorf("field %q", f.Text())
	}
}

// TestTreeDragItemsAfterSpring: a Tree drag's default Items are the
// dragged nodes, which stay right when a node springs open above the
// dragged rows during the drag (#298).
func TestTreeDragItemsAfterSpring(t *testing.T) {
	kids := map[string][]string{"A": {"A1", "A2"}, "B": {"B1"}}
	tr := NewTree([]string{"A", "B", "C"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.OnDragStart = func([]int) *Drag { return &Drag{} }
	tr.OnDragOver = func(d *Drag, at DropAt) window.DragAction { return window.DragMove }
	var got []string
	tr.OnDrop = func(d *Drag, at DropAt, _ window.DragAction) {
		got, _ = d.Items.([]string)
	}
	r, _ := dnd235Root(t, 300, 400, Column(tr).WithPadding(Pad(10)))
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	// Drag C (row 2) and rest on B: it springs open.
	dnd235Drag(r, dnd235Row(&tr.List, 2, 0.5), dnd235Row(&tr.List, 1, 0.5), 0, false)
	now = now.Add(springDelay + time.Millisecond)
	r.Frame()
	p := dnd235Row(&tr.List, 2, 0.1)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
	if fmt.Sprint(got) != "[C]" {
		t.Errorf("dropped items name %v, want [C]", got)
	}
}

// TestDropReleasedStandsStill: between the release of a drag and the
// arrival of its files (#241) a list under it neither scrolls nor opens
// nodes, so the drop goes to the row it was released on.
func TestDropReleasedStandsStill(t *testing.T) {
	_, b := dnd235Lists(200)
	b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	var got []DropAt
	b.OnDrop = func(_ *Drag, at DropAt, _ window.DragAction) { got = append(got, at) }
	opened := false
	b.springHook = func(int) func() { return func() { opened = true } }
	r, _ := dnd235Root(t, 500, 300, b)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	wr := b.WindowRect()
	ev := window.DropEvent{Kind: window.DropEnter, X: wr.X + 40, Y: wr.Y + wr.H - 3, Mimes: []string{window.MimeURIList}}
	r.Handle(ev)
	want := b.dnd.at
	ev.Kind, ev.Released = window.DropMove, true
	r.Handle(ev)
	for range 100 {
		now = now.Add(16 * time.Millisecond)
		r.Frame()
	}
	if b.s.off.Y != 0 || opened {
		t.Errorf("after the release the list scrolled to %v, opened a node: %v", b.s.off.Y, opened)
	}
	if r.DropTarget() != Widget(b) {
		t.Errorf("the target is %v until the files come, want the list", r.DropTarget())
	}
	ev.Kind, ev.Released, ev.Mime, ev.Data = window.DropDrop, false, window.MimeURIList, []byte("file:///tmp/a.eml\r\n")
	r.Handle(ev)
	if !slices.Equal(got, []DropAt{want}) {
		t.Errorf("dropped at %+v, want once at %+v", got, want)
	}
}

// #304: our own drag that comes through the desktop (another window, or
// out and back) and is dropped on a text widget was only copied, so
// OnEnd says copy whatever the desktop says it did (a move with Shift on
// X11), and a source that deletes what was moved keeps its rows.
func TestDropOwnDragOnTextWidgetIsCopy304(t *testing.T) {
	ta, re := NewTextArea(), NewRichEditor(nil)
	tf := NewTextField("")
	for _, c := range []struct {
		name string
		w    Widget
		text func() string
	}{
		{"TextField", tf, tf.Text},
		{"TextArea", ta, ta.Text},
		{"RichEditor", re, re.PlainText},
	} {
		a, _ := dnd235Lists(10)
		var ended []window.DragAction
		a.OnDragStart = func(rows []int) *Drag {
			return &Drag{Text: "photo.png", OnEnd: func(act window.DragAction) {
				ended = append(ended, act)
				if act == window.DragMove {
					a.RemoveRows(rows[0], len(rows))
				}
			}}
		}
		r, _ := dnd235Root(t, 600, 300, Row(a, c.w))
		from := dnd235Row(a, 3, 0.5)
		dnd235Drag(r, from, gfx.Point{X: 900, Y: from.Y}, 0, false)
		wr := c.w.WidgetBase().WindowRect()
		ev := window.DropEvent{Kind: window.DropEnter, X: wr.X + 5, Y: wr.Y + 10,
			Mimes: []string{ownDragMime, "text/plain;charset=utf-8"}}
		r.Handle(ev)
		ev.Kind, ev.Mime, ev.Data = window.DropDrop, r.dropMime, []byte("photo.png")
		r.Handle(ev)
		r.Handle(window.DragEndEvent{Action: window.DragMove, Kind: window.DragEndDropped})
		if c.text() != "photo.png" {
			t.Errorf("%s: inserted %q", c.name, c.text())
		}
		if !slices.Equal(ended, []window.DragAction{window.DragCopy}) || a.Count() != 10 {
			t.Errorf("%s: OnEnd %v, %d rows; want a copy and all 10", c.name, ended, a.Count())
		}
	}
}

// lateDrop305 is two lists and a drop from another application on row 2
// of the second that was let go and waits for its files.
func lateDrop305(t *testing.T) (r *Root, host *dnd235Host, a, b *List, files *int, ev window.DropEvent) {
	a, b = dnd235Lists(10)
	files = new(int)
	b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	b.OnDrop = func(d *Drag, _ DropAt, _ window.DragAction) {
		if d.Source == nil {
			*files++
		}
	}
	a.OnDragStart = func([]int) *Drag { return &Drag{} }
	a.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	a.OnDrop = func(d *Drag, _ DropAt, _ window.DragAction) {
		if d.Source == nil {
			t.Error("the files reached the other list")
		}
	}
	r, host = dnd235Root(t, 500, 400, Row(a, b).WithPadding(Pad(10)))
	p := dnd235Row(b, 2, 0.5)
	ev = window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{window.MimeURIList}}
	r.Handle(ev)
	ev.Kind, ev.Released = window.DropMove, true
	r.Handle(ev)
	ev.Kind, ev.Released, ev.Mime, ev.Data = window.DropDrop, false, window.MimeURIList, []byte("file:///tmp/a.eml\r\n")
	return
}

// #305: files that are still to come reach the list they were dropped
// on, whatever drags inside the window run or end until they are there.
func TestLateDropKeepsItsTarget305(t *testing.T) {
	for _, c := range []struct {
		name    string
		to      int // the list the drag inside goes to, 0 or 1
		release bool
	}{
		{"ended", 0, true}, {"running", 0, false},
		{"ended on the waiting list", 1, true}, {"running on the waiting list", 1, false},
	} {
		r, _, a, b, files, drop := lateDrop305(t)
		to := dnd235Row([]*List{a, b}[c.to], 6, 0.8)
		dnd235Drag(r, dnd235Row(a, 3, 0.5), to, 0, c.release)
		if !c.release && r.DropTarget() != Widget([]*List{a, b}[c.to]) {
			t.Errorf("%s: target %v, want the running drag's", c.name, r.DropTarget())
		}
		r.Handle(drop)
		if *files != 1 {
			t.Errorf("%s: the files reached their list %d times", c.name, *files)
		}
		if c.release {
			if r.DropTarget() != nil || a.dnd.show || b.dnd.show {
				t.Errorf("%s: a highlight stayed", c.name)
			}
			continue
		}
		// The running drag goes on as it was.
		l := []*List{a, b}[c.to]
		if r.drag == nil || r.DropTarget() != Widget(l) || !l.dnd.show || r.pointer != to {
			t.Errorf("%s: drag %v target %v shown %v pointer %v", c.name, r.drag, r.DropTarget(), l.dnd.show, r.pointer)
		}
	}
}

// #305: files that don't come end only their own wait.
func TestLateDropThatFails305(t *testing.T) {
	r, _, a, b, files, drop := lateDrop305(t)
	dnd235Drag(r, dnd235Row(a, 3, 0.5), dnd235Row(a, 6, 0.8), 0, false)
	if _, shown := b.dnd.held.shown(r, b.dnd.at, b.dnd.show); !shown {
		t.Error("the waiting list lost its highlight to a drag elsewhere")
	}
	r.Handle(window.DropEvent{Kind: window.DropLeave, X: drop.X, Y: drop.Y})
	if b.dnd.show || r.DropTarget() != Widget(a) || !a.dnd.show {
		t.Errorf("waiting list shown %v; target %v shown %v, want the running drag's", b.dnd.show, r.DropTarget(), a.dnd.show)
	}
	r.Handle(drop) // nothing waits for it
	if *files != 0 {
		t.Errorf("delivered %d times after the leave", *files)
	}
}

// #305: a list that left the tree or was disabled while it waited gets
// no files.
func TestLateDropTargetGone305(t *testing.T) {
	for _, gone := range []string{"removed", "disabled"} {
		r, _, a, b, files, drop := lateDrop305(t)
		if gone == "removed" {
			r.SetContent(a)
		} else {
			b.SetDisabled(true)
		}
		r.Layout()
		r.Handle(drop)
		if *files != 0 || r.DropTarget() != nil || b.dnd.show {
			t.Errorf("%s: delivered %d times, target %v, highlight %v", gone, *files, r.DropTarget(), b.dnd.show)
		}
	}
}

// #305: after its 30 seconds the window gives up a waiting drop (a
// DropLeave) for a new drag from outside, which the host is told of
// again though it takes the same type. A new drag without that leave
// ends the wait as well.
func TestLateDropNewDragFromOutside305(t *testing.T) {
	for _, leave := range []bool{true, false} {
		r, host, a, b, files, drop := lateDrop305(t)
		if leave {
			r.Handle(window.DropEvent{Kind: window.DropLeave, X: drop.X, Y: drop.Y})
		}
		n := len(host.accepted)
		ev := window.DropEvent{Kind: window.DropEnter, X: drop.X, Y: drop.Y, Mimes: []string{window.MimeURIList}}
		r.Handle(ev)
		if len(host.accepted) != n+1 || host.accepted[n] != window.MimeURIList {
			t.Errorf("leave %v: the new drag's type was not accepted: %q", leave, host.accepted[n:])
		}
		ev.Kind, ev.Mime, ev.Data = window.DropDrop, window.MimeURIList, drop.Data
		r.Handle(ev)
		r.Handle(drop) // the old files: nothing waits
		if *files != 1 || b.dnd.show || a.dnd.show || r.DropTarget() != nil {
			t.Errorf("leave %v: delivered %d times, want once; target %v", leave, *files, r.DropTarget())
		}
	}
}

// #306: SetItems while rows are dragged (re-sorted, or more of them):
// the drag goes on with the same items, wherever they are now. Both a
// plain reorder and a drag of OnDragStart.
func TestSetItemsDuringDragFollowsItems306(t *testing.T) {
	for _, dragStart := range []bool{false, true} {
		for _, c := range []struct {
			name      string
			set, want []string // "b" is dragged to the end
		}{
			{"same items", []string{"a", "b", "c", "d", "e"}, []string{"a", "c", "d", "e", "b"}},
			{"re-sorted", []string{"e", "d", "c", "b", "a"}, []string{"e", "d", "c", "a", "b"}},
			{"one more", []string{"z", "a", "b", "c", "d", "e"}, []string{"z", "a", "c", "d", "e", "b"}},
			{"one fewer", []string{"b", "c", "d", "e"}, []string{"c", "d", "e", "b"}},
			{"dragged one gone", []string{"a", "c", "d", "e", "f"}, []string{"a", "c", "d", "e", "f"}},
		} {
			l := NewListOf([]string{"a", "b", "c", "d", "e"}, nil)
			l.Reorderable = true
			if dragStart {
				l.OnDragStart = func([]int) *Drag { return &Drag{} }
			}
			r, _ := dnd235Root(t, 300, 400, l)
			from, to := dnd235Row(l.List, 1, 0.5), dnd235Row(l.List, 4, 0.9)
			dnd235Drag(r, from, to, 0, false)
			l.SetItems(c.set)
			r.Layout()
			// The end of the list, as long as it is now.
			to = dnd235Row(l.List, len(c.set)-1, 0.9)
			r.Handle(window.PointerEvent{Kind: window.PointerMove, X: to.X, Y: to.Y})
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
			if got := l.Items(); !slices.Equal(got, c.want) {
				t.Errorf("OnDragStart %v, %s: %q, want %q", dragStart, c.name, got, c.want)
			}
		}
	}
}

// #306: a press that is not a drag yet follows its item too, and so do
// the rows of a drag that went out through the desktop, two of them in
// an order that changed. BindItems is SetItems.
func TestSetItemsBeforeAndOutsideDrag306(t *testing.T) {
	for _, dragStart := range []bool{false, true} {
		l := NewListOf([]string{"a", "b", "c", "d", "e"}, nil)
		l.Reorderable = true
		var items any
		if dragStart {
			l.OnDragStart = func([]int) *Drag { d := &Drag{}; items = nil; return d }
		}
		r, _ := dnd235Root(t, 300, 400, l)
		v := NewValueFunc(l.Items(), slices.Equal[[]string])
		l.BindItems(v)
		from, to := dnd235Row(l.List, 1, 0.5), dnd235Row(l.List, 4, 0.9)
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: from.X, Y: from.Y})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: from.X, Y: from.Y})
		v.Set([]string{"e", "d", "c", "b", "a"})
		r.Layout()
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: to.X, Y: to.Y})
		if d := r.Dragging(); d != nil {
			items = d.Items
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
		if got, want := l.Items(), []string{"e", "d", "c", "a", "b"}; !slices.Equal(got, want) {
			t.Errorf("OnDragStart %v: %q, want %q", dragStart, got, want)
		}
		if s, ok := items.([]string); dragStart && (!ok || !slices.Equal(s, []string{"b"})) {
			t.Errorf("the drag carries %v, want b", items)
		}
	}

	l := NewListOf([]string{"a", "b", "c", "d", "e"}, nil)
	l.Multi, l.Reorderable = true, true
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	r, _ := dnd235Root(t, 300, 400, l)
	dnd235Select(l.List.selected, 1, 2)
	from := dnd235Row(l.List, 1, 0.5)
	out := from
	out.X = 900
	dnd235Drag(r, from, out, 0, false) // handed to the desktop
	l.SetItems([]string{"a", "c", "d", "b", "e"})
	r.Layout()
	p := dnd235Row(l.List, 0, 0.1) // back, onto the top
	ev := window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{ownDragMime}}
	r.Handle(ev)
	ev.Kind, ev.Mime, ev.Data = window.DropDrop, ownDragMime, []byte(sessionDrag(nil).sessionID())
	r.Handle(ev)
	if got, want := l.Items(), []string{"c", "b", "a", "d", "e"}; !slices.Equal(got, want) {
		t.Errorf("after the drag out and back: %q, want %q", got, want)
	}
}

// #306: a Tree whose nodes are sorted anew during a drag of its rows
// (Refresh, as TreeTable's OnSort does) moves the dragged node.
func TestTreeRefreshDuringDragFollowsNode306(t *testing.T) {
	for _, c := range []struct {
		dragStart bool
		roots     []string // sorted anew, or more of them
	}{
		{false, []string{"e", "d", "c", "b", "a"}}, {true, []string{"e", "d", "c", "b", "a"}},
		{false, []string{"z", "a", "b", "c", "d", "e"}}, {true, []string{"z", "a", "b", "c", "d", "e"}},
	} {
		roots := []string{"a", "b", "c", "d", "e"}
		tr := NewTree(roots, func(string) []string { return nil }, func(s string) string { return s })
		tr.Reorderable = true
		if c.dragStart {
			tr.OnDragStart = func([]int) *Drag { return &Drag{} }
		}
		var moved []string
		tr.OnMove = func(rows []int, _ int) {
			for _, i := range rows {
				moved = append(moved, tr.Node(i))
			}
		}
		r, _ := dnd235Root(t, 300, 400, tr)
		from, to := dnd235Row(&tr.List, 1, 0.5), dnd235Row(&tr.List, 4, 0.9)
		dnd235Drag(r, from, to, 0, false)
		tr.SetRoots(c.roots)
		r.Layout()
		r.Handle(window.PointerEvent{Kind: window.PointerMove, X: to.X, Y: to.Y})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: to.X, Y: to.Y})
		if !slices.Equal(moved, []string{"b"}) {
			t.Errorf("OnDragStart %v, %q: moved %q, want b", c.dragStart, c.roots, moved)
		}
	}
}

// The target of a drop that came through the desktop is asked once more,
// since its rows can change while the pointer rests: the source of a move
// that it refuses keeps its rows (#341).
func TestDropThroughDesktopAsksAgain(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(b *List, refuse *bool)
		drops  int
		end    window.DragAction
	}{
		{"unchanged", func(*List, *bool) {}, 1, window.DragMove},
		{"refused", func(_ *List, refuse *bool) { *refuse = true }, 0, window.DragNone},
		{"disabled", func(b *List, _ *bool) { b.SetDisabled(true) }, 0, window.DragNone},
		{"removed", func(b *List, _ *bool) { b.WidgetBase().root.SetContent(nil) }, 0, window.DragNone},
	} {
		a, b := dnd235Lists(5)
		var ended []window.DragAction
		a.OnDragStart = func(rows []int) *Drag {
			return &Drag{Items: rows, OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
		}
		refuse, drops := false, 0
		b.OnDragOver = func(*Drag, DropAt) window.DragAction {
			if refuse {
				return window.DragNone
			}
			return window.DragMove
		}
		b.OnDrop = func(*Drag, DropAt, window.DragAction) { drops++ }
		r, host := dnd235Root(t, 500, 300, Row(a, b).WithPadding(Pad(10)))
		dnd235Drag(r, dnd235Row(a, 0, 0.5), gfx.Point{X: 600, Y: 100}, 0, false)
		p := dnd235Row(b, 2, 0.5)
		r.Handle(window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{ownDragMime}})
		tc.change(b, &refuse)
		r.Handle(window.DropEvent{Kind: window.DropDrop, X: p.X, Y: p.Y, Mime: ownDragMime, Data: host.started[0][ownDragMime]})
		if b.dnd.show && b.WidgetBase().root == r {
			t.Errorf("%s: still shows where the drop would go", tc.name)
		}
		r.Handle(window.DragEndEvent{Action: window.DragMove})
		if drops != tc.drops || !slices.Equal(ended, []window.DragAction{tc.end}) {
			t.Errorf("%s: %d drops, ended %v, want %d and %v", tc.name, drops, ended, tc.drops, tc.end)
		}
	}
}
