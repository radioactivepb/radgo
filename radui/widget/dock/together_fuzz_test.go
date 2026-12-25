package dock

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/internal/treehook"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// linkedFuzz is linked docks with every option on, and what is known of
// their panels.
type linkedFuzz struct {
	t       *testing.T
	docks   []*Dock
	roots   []*widget.Root // nil: the window is closed
	alive   map[*Panel]bool
	saved   []Layout
	log     []string
	newID   int
	gone    map[string]bool // IDs the current step may remove
	changes int
}

func (z *linkedFuzz) fatalf(format string, args ...any) {
	z.t.Helper()
	var s strings.Builder
	for i, d := range z.docks {
		b, _ := json.Marshal(d.Layout())
		fmt.Fprintf(&s, "\n%d: %s\n   %s", i, layStr(d), b)
	}
	z.t.Fatalf(format+"\nafter %s%s", append(args, strings.Join(z.log, " "), s.String())...)
}

func (z *linkedFuzz) panel(id string, doc bool) *Panel {
	p := &Panel{ID: id, Title: "P " + id, Document: doc, Content: widget.NewTextField(id)}
	z.alive[p] = true
	return p
}

func (z *linkedFuzz) open(i int) {
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		z.t.Fatal(err)
	}
	h := &closeHost{deskHost{w: 500, h: 400}}
	r := widget.NewRoot(h, th)
	r.FollowSystem = false
	titles[r] = fmt.Sprintf("W%d", i)
	r.SetContent(z.docks[i])
	z.roots[i] = r
	if err := r.Frame(); err != nil {
		z.t.Fatal(err)
	}
}

// check verifies what must hold after every step.
func (z *linkedFuzz) check() {
	z.t.Helper()
	for p := range z.alive {
		holders := 0
		for _, d := range z.docks {
			if d.panels[p.ID] == p {
				holders++
			}
		}
		if holders == 0 && z.gone[p.ID] {
			delete(z.alive, p)
			for i, d := range z.docks {
				if d.own[p.ID] == p {
					z.fatalf("%s is removed, but still %d's own", p.ID, i)
				}
			}
			continue
		}
		if holders != 1 {
			z.fatalf("%s is in %d docks", p.ID, holders)
		}
	}
	for i, d := range z.docks {
		checkModel(z.t, d.m)
		if z.t.Failed() {
			z.fatalf("dock %d", i)
		}
		if len(d.m.ids) != len(d.panels) || len(d.order) != len(d.panels) {
			z.fatalf("dock %d has %d panels, %d in order, %d in the model", i, len(d.panels), len(d.order), len(d.m.ids))
		}
		for id, p := range d.panels {
			if !z.alive[p] {
				z.fatalf("dock %d has the removed panel %s", i, id)
			}
			if (d.m.group(id) == nil) != d.m.closed[id] {
				z.fatalf("%s in dock %d is neither open nor closed", id, i)
			}
			if d.m.docs[id] != (p.Document && d.opt.Documents) {
				z.fatalf("%s in dock %d: documents mixed up", id, i)
			}
			if o := d.link.lastHolder(p); o != d {
				z.fatalf("%s in dock %d: its holder is another", id, i)
			}
		}
		for id, p := range d.own {
			if d.panels[id] == p {
				if _, ok := d.lent[id]; ok {
					z.fatalf("%s in its own dock %d is still noted as lent", id, i)
				}
				continue
			}
			if _, ok := d.lent[id]; !ok {
				z.fatalf("%s of dock %d is away, but not lent", id, i)
			}
			if z.roots[i] != nil && d.lentTo(id) == nil {
				z.fatalf("%s is lost to its own dock %d", id, i)
			}
		}
		l := d.Layout()
		if err := check(&l, d.lim); err != nil {
			z.fatalf("dock %d: its Layout fails the check: %v", i, err)
		}
		if err := d.m.trial(&l, d.lim, nil); err != nil {
			z.fatalf("dock %d refuses its own Layout: %v", i, err)
		}
		if z.roots[i] == nil {
			continue
		}
		if d.Root() != z.roots[i] {
			z.fatalf("dock %d is in another window", i)
		}
		for id, p := range d.panels {
			// In the tree, or parked for the window it is in.
			b := p.Content.WidgetBase()
			on, _ := treehook.WorkRoot(p.Content).(*widget.Root)
			var want *widget.Root
			if n := d.m.group(id); n != nil {
				if want = d.rootOf(n); want == nil {
					want = d.Root()
				}
			}
			switch {
			case b.Root() == nil && b.Parent() != nil:
				z.fatalf("%s in dock %d is out of the tree, but in a %T", id, i, b.Parent())
			case on != want:
				z.fatalf("%s in dock %d works on the wrong window (closed: %v)", id, i, d.m.closed[id])
			}
		}
		for n, g := range d.groups {
			if g.tabs == nil || d.m.group(n.sel) != n {
				continue
			}
			for k, id := range g.ids {
				if d.panels[id].Modified != g.tabs.Modified(k) {
					z.fatalf("%s in dock %d: its tab's modified mark is wrong", id, i)
				}
			}
			if d.m.floatOf(n) == nil && len(n.panels) > 0 && !n.hid(n.sel) && d.panels[n.sel].Content.WidgetBase().Root() != z.roots[i] {
				z.fatalf("%s in dock %d is not shown", n.sel, i)
			}
		}
	}
}

// restorable applies dock i's own Layout, which must change nothing.
func (z *linkedFuzz) restorable(i int) {
	z.t.Helper()
	d := z.docks[i]
	l := d.Layout()
	if err := d.SetLayout(l); err != nil {
		z.fatalf("SetLayout on dock %d refuses its own Layout: %v", i, err)
	}
	if got := d.Layout(); !reflect.DeepEqual(got, l) {
		a, _ := json.Marshal(l)
		b, _ := json.Marshal(got)
		z.fatalf("dock %d: its own Layout\n%s came back as\n%s", i, a, b)
	}
}

func (z *linkedFuzz) step(op, a, b, c byte) {
	i := int(c) % len(z.docks)
	d, r := z.docks[i], z.roots[i]
	c /= byte(len(z.docks))
	all := map[string]bool{}
	for p := range z.alive {
		all[p.ID] = true
	}
	ids := []string{"a", "b", "c", "x", "y", "z", "p", "q"}
	for id := range all {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	id, next := ids[int(a)%len(ids)], ids[int(b)%len(ids)]
	if b >= 200 {
		next = ""
	}
	z.gone = map[string]bool{}
	op %= 24
	z.log = append(z.log, fmt.Sprintf("%d:%d(%s,%s,%d)", i, op, id, next, c))
	changed := false
	switch op {
	case 0, 1, 2:
		changed = d.Move(id, next, Side(c%5))
	case 3:
		d.MoveToCenter(id)
	case 4:
		z.gone[id] = true
		d.Close(id)
	case 5:
		d.Show(id)
	case 6:
		d.Float(id)
	case 7:
		d.Redock(id)
	case 8:
		d.AutoHide(id)
	case 9:
		d.AutoHideGroup(id)
	case 10:
		d.Pin(id)
	case 11:
		d.PinGroup(id)
	case 12: // a new panel, or one with another's ID
		if b < 100 {
			z.newID++
			id = fmt.Sprintf("n%d", z.newID)
		}
		p := z.panel(id, c%4 != 0)
		if err := d.AddPanel(p); err != nil {
			delete(z.alive, p)
			if !errors.Is(err, ErrBadPanel) {
				z.fatalf("AddPanel: %v", err)
			}
		}
	case 13:
		z.gone[id] = true
		if d.Panel(id) != nil && !d.RemovePanel(id) && z.roots[i] != nil {
			z.fatalf("RemovePanel(%s) of dock %d did nothing", id, i)
		}
	case 14:
		d.SetModified(id, c%2 == 0)
	case 15:
		z.saved[i] = d.Layout()
	case 16:
		d.SetLayout(z.saved[(i+int(b%2))%len(z.saved)])
	case 17:
		z.restorable(i)
	case 18:
		d.ResetLayout()
	case 19: // the window closes, or another opens
		if r == nil {
			z.open(i)
		} else {
			r.Close()
			z.roots[i] = nil
		}
	case 20: // "Move to <window>"
		if items := d.linkItems(id); r != nil && len(items) > 1 {
			items[1+int(b)%(len(items)-1)].Action()
		}
	case 21, 22: // a drag of a tab or a group from any dock
		src := z.docks[int(a>>4)%len(z.docks)]
		g := src.m.group(id)
		if r == nil || g == nil {
			return
		}
		drag := []string{id}
		if op == 22 {
			drag = slices.Clone(g.panels)
		}
		dr := src.newDrag(drag, id)
		var to interface {
			widget.Widget
			DragOver(*widget.Drag, gfx.Point) window.DragAction
			DragDrop(*widget.Drag, gfx.Point, window.DragAction)
		} = d
		if len(d.m.floats) > 0 && c%2 == 1 {
			if fv := d.floats[d.m.floats[int(c/2)%len(d.m.floats)]]; fv != nil && fv.box != nil && fv.box.Root() != nil {
				to = fv.box
			}
		}
		b0 := to.WidgetBase().Bounds()
		at := gfx.Point{X: b0.W * float64(b%16) / 15, Y: b0.H * float64(b/16) / 15}
		if to.DragOver(dr, at) != window.DragNone {
			to.DragDrop(dr, at, window.DragMove)
		}
	case 23: // the keyboard
		if r != nil {
			key := []window.Key{window.KeyF6, window.KeyTab, window.KeyEnter, window.KeyEscape, window.KeyRight, window.KeySpace}[a%6]
			r.Handle(window.KeyEvent{Key: key, Pressed: true})
			if key == window.KeyEnter || key == window.KeySpace {
				for p := range z.alive {
					z.gone[p.ID] = true // a close button may have the focus
				}
			}
		}
	}
	if _ = changed; r != nil && z.roots[i] != nil && c%3 == 0 {
		if err := r.Frame(); err != nil {
			z.t.Fatal(err)
		}
	}
}

// newLinkedFuzz links three docks: bits 0 to 2 of cfg make each float in
// real windows rather than inside its own, bit 3 leaves the third without
// documents, bits 4 to 6 give each low limits and bit 7 keeps the second
// from floating.
func newLinkedFuzz(t *testing.T, cfg byte) *linkedFuzz {
	z := &linkedFuzz{t: t, alive: map[*Panel]bool{}, roots: make([]*widget.Root, 3)}
	g := &Link{}
	for i, s := range []struct {
		root string
		ids  []string
	}{
		{"V(H([a b] C) [c])", []string{"a", "b", "c"}},
		{"H(C V([x y] [z]))", []string{"x", "y", "z"}},
		{"H([p] C)", []string{"p", "q"}}, // q starts closed
	} {
		var ps []*Panel
		for _, id := range s.ids {
			ps = append(ps, z.panel(id, false))
		}
		opt := &Options{Link: g, Documents: true, AutoHide: true}
		if cfg&(1<<i) == 0 {
			opt.Floating = FloatWindowsOrInside
		}
		opt.NewPanel = func(id string) *Panel {
			if id == "n3" {
				return nil
			}
			return z.panel(id, true)
		}
		if i == 2 && cfg&8 != 0 { // one that takes no documents
			opt.Documents, opt.Center = false, widget.NewSpacer()
		}
		if cfg&(16<<i) != 0 {
			opt.MaxDepth, opt.MaxNodes, opt.MaxFloats = 3, 7, 1
		}
		if i == 1 && cfg&128 != 0 {
			opt.Floating = FloatNone
		}
		z.docks = append(z.docks, New(ps, Layout{Root: lay(t, s.root)}, opt))
		z.saved = append(z.saved, z.docks[i].Layout())
		z.open(i)
	}
	return z
}

// plain puts l's closed panels in order, and writes out the share that a
// Fill area has without one.
func plain(l Layout) Layout {
	slices.Sort(l.Closed)
	share := func(n *Node) bool {
		if n.Fill && n.Size == 0 {
			n.Size = 1
		}
		return true
	}
	walkLayout(&l.Root, share)
	for i := range l.Floating {
		walkLayout(&l.Floating[i].Group, share)
	}
	return l
}

// restart restores the docks' layouts in new docks, as the app's next
// start does, in one order or another: they must come back as they are.
func (z *linkedFuzz) restart(cfg byte) {
	z.t.Helper()
	// Not with what an app would have to add itself first: tools removed
	// or added while it ran.
	tools := map[string]bool{}
	for p := range z.alive {
		if p.Document != strings.HasPrefix(p.ID, "n") || p.ID == "n3" || tools[p.ID] {
			return
		}
		if !p.Document {
			tools[p.ID] = true
		}
	}
	if len(tools) != 8 || slices.Contains(z.roots, nil) {
		return
	}
	want := make([]Layout, len(z.docks))
	for i, d := range z.docks {
		for id := range d.m.closed {
			if d.panels[id].Document {
				return // NewPanel is not called for what is closed
			}
		}
		want[i] = plain(d.Layout())
	}
	order := [][]int{{0, 1, 2}, {0, 2, 1}, {1, 0, 2}, {1, 2, 0}, {2, 0, 1}, {2, 1, 0}}[len(z.log)%6]
	n := newLinkedFuzz(z.t, cfg)
	n.log = append(slices.Clone(z.log), fmt.Sprintf("restart%v", order))
	for _, i := range order {
		if err := n.docks[i].SetLayout(want[i]); err != nil {
			n.fatalf("dock %d refuses the Layout of the last start: %v", i, err)
		}
	}
	n.check()
	for i, d := range n.docks {
		got := plain(d.Layout())
		if !reflect.DeepEqual(got, want[i]) {
			a, _ := json.Marshal(want[i])
			b, _ := json.Marshal(got)
			n.fatalf("dock %d: \n%s came back as\n%s", i, a, b)
		}
	}
}

// FuzzLinkedDocks takes three linked docks with every option on through
// whatever an app and its user can do: no panel may be lost or doubled,
// and every Dock takes its own Layout.
func FuzzLinkedDocks(f *testing.F) {
	for op := range byte(24) {
		f.Add([]byte{0, op, 0, 201, 1, op, 3, 1, 4, op, 20, 9, 0, 19, 0, 0, 1, op, 1, 2, 2})
		f.Add([]byte{255, 12, 0, 0, 3, op, 1, 201, 7, 6, 2, 0, 1, 8, 3, 0, 1, op, 33, 77, 4, 17, 0, 0, 0})
		f.Add([]byte{85, 6, 0, 0, 0, op, 1, 0, 0, 21, 0, 119, 3, op, 0, 0, 1, 18, 0, 0, 1, op, 0, 3, 5})
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) < 5 || len(data) > 1+4*40 {
			return
		}
		fakeTools(t)
		fakeWindows(t)
		z := newLinkedFuzz(t, data[0])
		steps := data[1:]
		z.check()
		for ; len(steps) >= 4; steps = steps[4:] {
			z.step(steps[0], steps[1], steps[2], steps[3])
			z.check()
		}
		for i := range z.docks {
			z.log = append(z.log, fmt.Sprintf("%d:own", i))
			z.restorable(i)
			z.check()
		}
		z.restart(data[0])
		for i := range z.docks {
			z.log = append(z.log, fmt.Sprintf("%d:reset", i))
			z.docks[i].ResetLayout()
			z.check()
		}
	})
}
