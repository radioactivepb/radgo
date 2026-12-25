package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/droparea"
	"git.radon.win/radon/radgo/radui/window"
)

// zone273 takes drops where takes says so, and counts how often it is
// asked.
type zone273 struct {
	Label
	takes func(pos gfx.Point) bool
	asked int
}

func (z *zone273) AcceptDrop(mimes []string, pos gfx.Point) string {
	z.asked++
	if len(mimes) > 0 && z.takes(pos) {
		return mimes[0]
	}
	return ""
}

func (z *zone273) Drop(string, []byte, gfx.Point) {}

// place273 puts its children where at says.
type place273 struct {
	Base
	at []gfx.Rect
}

func (p *place273) Arrange() {
	for i, c := range p.Children() {
		c.WidgetBase().SetRect(p.at[i])
	}
}

// areas273 keeps what the Root says of where a drag may be dropped.
func areas273(t *testing.T) (may func(x, y float64) bool) {
	var last []droparea.Area
	old := droparea.Set
	droparea.Set = func(_ any, a []droparea.Area) { last = slices.Clone(a) }
	t.Cleanup(func() { droparea.Set = old })
	return func(x, y float64) bool {
		for _, a := range slices.Backward(last) {
			if contains(a.Rect, gfx.Point{X: x, Y: y}) {
				return a.Takes
			}
		}
		return false
	}
}

const text273 = "text/plain;charset=utf-8"

// #273: macOS is told where a drag may be dropped before the pointer gets
// there: on what may take it, and on nothing that is known to refuse it.
func TestDropAreas(t *testing.T) {
	may := areas273(t)
	never := func(gfx.Point) bool { return false }
	always := func(gfx.Point) bool { return true }
	var (
		label, field, ro, off = NewLabel("nothing"), NewTextField(""), NewTextField(""), NewTextField("")
		takes, refuses        = &zone273{takes: always}, &zone273{takes: never}
		plain, list           = NewList(3, nil), NewList(3, nil)
		all                   = []Widget{label, field, ro, off, takes, refuses, plain, list}
	)
	takes.SetText("takes")
	refuses.SetText("refuses")
	ro.SetReadOnly(true)
	off.SetDisabled(true)
	list.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
	host := &dragHost{testHost: newTestHost(400, 600)}
	r := NewRoot(host, testTheme(t, Light))
	content := &place273{}
	content.SetChildren(all...)
	for i := range all {
		content.at = append(content.at, gfx.Rect{X: 10, Y: 10 + 60*float64(i), W: 200, H: 50})
	}
	r.SetContent(content)
	r.Layout()
	mid := func(w Widget) (x, y float64) {
		rc := w.WidgetBase().WindowRect()
		return rc.X + rc.W/2, rc.Y + rc.H/2
	}
	check := func(when string, want map[string]bool) {
		t.Helper()
		for name, w := range map[string]Widget{"label": label, "field": field, "read-only field": ro, "disabled field": off,
			"target": takes, "refusing target": refuses, "list without OnDragOver": plain, "list": list} {
			if got := may(mid(w)); got != want[name] {
				t.Errorf("%s: may drop on the %s: %v, want %v", when, name, got, want[name])
			}
		}
	}
	move := func(kind window.DropKind, w Widget) {
		x, y := mid(w)
		r.Handle(window.DropEvent{Kind: kind, X: x, Y: y, Mimes: []string{text273}})
	}

	move(window.DropEnter, label)
	want := map[string]bool{"field": true, "target": true, "refusing target": true, "list": true}
	check("over the label", want)
	if takes.asked+refuses.asked != 0 {
		t.Errorf("widgets that the pointer is not on were asked")
	}

	// It is only known to refuse once asked. Then the pointer comes back
	// to it with no promise.
	move(window.DropMove, refuses)
	move(window.DropMove, label)
	want["refusing target"] = false
	check("after a refusal", want)

	// One that has changed its mind.
	refuses.takes = always
	move(window.DropMove, refuses)
	move(window.DropMove, label)
	want["refusing target"] = true
	check("after a yes", want)

	// The next drag starts afresh, and a new layout counts.
	refuses.takes = never
	move(window.DropMove, refuses)
	r.Handle(window.DropEvent{Kind: window.DropLeave})
	move(window.DropEnter, label)
	check("the next drag", want)
	content.at[4].X = 190
	content.Relayout()
	r.Frame()
	if x, y := mid(takes); !may(x, y) || may(150, y) {
		t.Errorf("the target that moved: %v where it is, %v where it was", may(x, y), may(150, y))
	}

	// Below a dialog nothing takes a drop; what is in it does.
	in := NewTextField("")
	l := &Layer{Widget: Column(NewLabel("dialog"), in).WithPadding(Pad(4)), Modal: true, Pos: gfx.Point{X: 250, Y: 300}}
	r.Push(l)
	r.Frame()
	if may(mid(takes)) || !may(mid(in)) {
		t.Errorf("under a dialog: %v, in it: %v", may(mid(takes)), may(mid(in)))
	}
	r.Pop(l)

	// A drag with types that a text field does not take.
	r.Handle(window.DropEvent{Kind: window.DropLeave})
	x, y := mid(label)
	r.Handle(window.DropEvent{Kind: window.DropEnter, X: x, Y: y, Mimes: []string{"image/png"}})
	if may(mid(field)) || !may(mid(takes)) {
		t.Errorf("with a picture: field %v, target %v", may(mid(field)), may(mid(takes)))
	}
}

// What covers a target is not taken for it, a target that refuses at one
// place is not promised there, and the UI scale counts.
func TestDropAreasCovered(t *testing.T) {
	may := areas273(t)
	canvas := &zone273{takes: func(p gfx.Point) bool { return p.X < 100 }}
	button := NewButton("x", nil)
	host := &dragHost{testHost: newTestHost(400, 300)}
	r := NewRoot(host, testTheme(t, Light))
	content := &place273{at: []gfx.Rect{{X: 10, Y: 10, W: 150, H: 150}, {X: 20, Y: 20, W: 60, H: 40}}}
	content.SetChildren(canvas, button)
	r.SetContent(content)
	r.SetUIScale(1.25)
	r.Layout()
	bc, cc := button.WindowRect(), canvas.WindowRect()
	at := func(kind window.DropKind, p gfx.Point) {
		h := r.toHost(gfx.Rect{X: p.X, Y: p.Y})
		r.Handle(window.DropEvent{Kind: kind, X: h.X, Y: h.Y, Mimes: []string{text273}})
	}
	mayAt := func(p gfx.Point) bool { h := r.toHost(gfx.Rect{X: p.X, Y: p.Y}); return may(h.X, h.Y) }
	outside := gfx.Point{X: 180, Y: 180}
	on := gfx.Point{X: bc.X + bc.W/2, Y: bc.Y + bc.H/2}
	free := gfx.Point{X: cc.X + 5, Y: cc.Y + cc.H - 5}
	if !contains(cc, on) || !contains(cc, free) || contains(bc, free) || contains(cc, outside) {
		t.Fatalf("button %v, canvas %v", bc, cc)
	}
	at(window.DropEnter, outside)
	if !mayAt(free) || mayAt(on) || mayAt(outside) {
		t.Errorf("canvas %v, button on it %v, beside it %v; want only the canvas", mayAt(free), mayAt(on), mayAt(outside))
	}
	at(window.DropMove, gfx.Point{X: cc.X + 120, Y: free.Y})
	if mayAt(free) || mayAt(gfx.Point{X: cc.X + 120, Y: free.Y}) {
		t.Error("a drop is promised where the canvas has refused it")
	}
}
