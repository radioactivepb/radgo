package widget

import (
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// The types another program using this package offers a drag of Items as:
// an older one, and one of this version.
var foreign313 = []string{"application/x-radui-drag", "x-radui/drag-0other"}

// #313: our drag was dropped on a program that never answers (Wayland),
// so its end is still open. A drag from another program using this package
// is not taken for it: its text arrives, not our Items.
func TestForeignDragWhileOursIsOpen313(t *testing.T) {
	for _, theirs := range foreign313 {
		a, b := dnd235Lists(10)
		var ended []window.DragAction
		a.OnDragStart = func([]int) *Drag {
			return &Drag{Text: "ours", OnEnd: func(act window.DragAction) { ended = append(ended, act) }}
		}
		b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragCopy }
		var got []*Drag
		b.OnDrop = func(d *Drag, _ DropAt, _ window.DragAction) { got = append(got, d) }
		r, host := dnd235Root(t, 300, 300, Row(a, b))
		from := dnd235Row(a, 3, 0.5)
		out := from
		out.X = 600
		dnd235Drag(r, from, out, 0, false) // handed to the desktop; no DragEndEvent follows
		p := dnd235Row(b, 2, 0.2)
		const text = "text/plain;charset=utf-8"
		ev := window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{theirs, text}}
		r.Handle(ev)
		if d := r.Dragging(); d == nil || d.Source != nil || d.Items != nil || !slices.Equal(d.Mimes(), []string{text}) {
			t.Fatalf("%s: dragging %+v, want another program's text", theirs, d)
		}
		if len(host.accepted) == 0 || host.accepted[len(host.accepted)-1] != text {
			t.Fatalf("%s: accepted %q, want the text", theirs, host.accepted)
		}
		ev.Kind, ev.Mime, ev.Data = window.DropDrop, text, []byte("theirs")
		r.Handle(ev)
		if len(got) != 1 || got[0].Source != nil || got[0].Text != "theirs" {
			t.Errorf("%s: drops %+v, want their text", theirs, got)
		}
		// Ours is still the drag that ends.
		r.Handle(window.DragEndEvent{Action: window.DragNone})
		if !slices.Equal(ended, []window.DragAction{window.DragNone}) {
			t.Errorf("%s: our drag ended %v", theirs, ended)
		}
	}
}

// greedy313 takes whatever it is offered first.
type greedy313 struct {
	Label
	dropped []string
}

func (g *greedy313) AcceptDrop(mimes []string, _ gfx.Point) string {
	if len(mimes) == 0 {
		return ""
	}
	return mimes[0]
}

func (g *greedy313) Drop(mime string, _ []byte, _ gfx.Point) { g.dropped = append(g.dropped, mime) }

// #313: a drag of nothing but Items from another program is accepted by no
// target, so its source is told it was refused. That holds while a drag of
// ours is open and while none is.
func TestForeignItemsDragRefused313(t *testing.T) {
	for _, theirs := range foreign313 {
		for _, open := range []bool{true, false} {
			a, b := dnd235Lists(10)
			a.OnDragStart = func([]int) *Drag { return &Drag{} }
			b.OnDragOver = func(*Drag, DropAt) window.DragAction { return window.DragMove }
			drops := 0
			b.OnDrop = func(*Drag, DropAt, window.DragAction) { drops++ }
			g := &greedy313{}
			g.SetText(strings.Repeat("greedy ", 4))
			r, host := dnd235Root(t, 600, 300, Row(a, b, g))
			if open {
				from := dnd235Row(a, 3, 0.5)
				out := from
				out.X = 900
				dnd235Drag(r, from, out, 0, false)
			}
			gr := g.WindowRect()
			for _, p := range []gfx.Point{dnd235Row(b, 2, 0.2), {X: gr.X + 2, Y: gr.Y + 2}} {
				ev := window.DropEvent{Kind: window.DropEnter, X: p.X, Y: p.Y, Mimes: []string{theirs}}
				r.Handle(ev)
				if r.DropTarget() != nil || b.dnd.show || slices.ContainsFunc(host.accepted, func(m string) bool { return m != "" }) {
					t.Errorf("%s, ours open %v: target %T, accepted %q; want a refusal", theirs, open, r.DropTarget(), host.accepted)
				}
				ev.Kind = window.DropLeave
				r.Handle(ev)
			}
			if drops != 0 || len(g.dropped) != 0 {
				t.Errorf("%s, ours open %v: dropped %d, %q", theirs, open, drops, g.dropped)
			}
		}
	}
}

// #313: the type a drag of ours offers is this process's, not one that
// other programs use, and sorts after ordinary types, so that an older
// version of this package takes the data.
func TestOwnDragType313(t *testing.T) {
	d := &Drag{Data: map[string][]byte{"image/png": nil, "video/mp4": nil}}
	var types []string
	for m := range d.osData() {
		types = append(types, m)
	}
	slices.Sort(types)
	if len(types) != 3 {
		t.Fatalf("types %q", types)
	}
	own := types[2]
	if !strings.HasPrefix(own, "x-radui/drag-") || own == "x-radui/drag-" || own != strings.ToLower(own) {
		t.Errorf("types %q: want the process's own type last", types)
	}
}

// A drag of ours that comes back through the desktop offers a DropTarget
// what it offers inside the window: its Files, Text and Data, not the
// private type. A widget that takes anything would get the session number
// as its data, and the source would be told of a copy.
func TestOwnDragBackHidesItsType313(t *testing.T) {
	const text = "text/plain;charset=utf-8"
	for _, tc := range []struct{ text, want string }{{"", ""}, {"ours", text}} {
		a, _ := dnd235Lists(10)
		a.OnDragStart = func([]int) *Drag { return &Drag{Text: tc.text} }
		g := &greedy313{}
		g.SetText(strings.Repeat("greedy ", 4))
		r, host := dnd235Root(t, 600, 300, Row(a, g))
		from := dnd235Row(a, 3, 0.5)
		out := from
		out.X = 900
		dnd235Drag(r, from, out, 0, false)
		if len(host.started) != 1 {
			t.Fatalf("%q: started %d drags with the desktop", tc.text, len(host.started))
		}
		mimes := []string{ownDragMime} // first, as any order may come
		if tc.text != "" {
			mimes = append(mimes, text)
		}
		gr := g.WindowRect()
		r.Handle(window.DropEvent{Kind: window.DropEnter, X: gr.X + 2, Y: gr.Y + 2, Mimes: mimes})
		if r.dropMime != tc.want {
			t.Errorf("%q: accepted %q, want %q", tc.text, r.dropMime, tc.want)
		}
		if r.Dragging() == nil || r.Dragging().Source == nil {
			t.Errorf("%q: not known as our own drag", tc.text)
		}
	}
}
