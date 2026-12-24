package dock

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// A dialog or a popover that a panel that is out opens leaves it out,
// and gives the focus back to it.
func TestAutoHideStaysUnderLayers(t *testing.T) {
	d, h, fields := autoDock(t, "H([a] C [b])", false)
	r := h.Root()
	d.AutoHide("a")
	d.Show("a")
	h.Frame()
	for name, open := range map[string]func() (close func()){
		"dialog": func() func() {
			dl := widget.NewDialog("Rename", widget.NewTextField(""))
			r.ShowDialog(dl)
			return dl.Close
		},
		"dialog with nothing to focus": func() func() {
			dl := widget.NewDialog("Wait", widget.NewLabel("working"))
			r.ShowDialog(dl)
			return dl.Close
		},
		"popover": func() func() {
			return fields["a"].ShowPopover(widget.NewTextField(""), window.PopupBelow, nil)
		},
	} {
		closeIt := open()
		h.Frame()
		h.Frame()
		if out(d) != "a" || r.Focus() == fields["a"] {
			t.Fatalf("%s open: %q out, focus %T", name, out(d), r.Focus())
		}
		closeIt()
		h.Frame()
		h.Frame()
		if out(d) != "a" || r.Focus() != fields["a"] {
			t.Fatalf("%s closed: %q out, focus %T", name, out(d), r.Focus())
		}
	}
	// Show from a menu, or from a dialog before it closes, is not undone
	// by the focus going back.
	r.SetFocus(d.opt.Center)
	h.Frame()
	r.PopupMenu([]*widget.MenuItem{{Label: "Files", Action: func() { d.Show("a") }}}, winCenter(d.opt.Center), nil)
	h.Frame()
	h.Find(a11y.RoleMenuItem, "Files").Click()
	h.Frame()
	if out(d) != "a" || r.Focus() != fields["a"] {
		t.Errorf("Show from a menu: %q out, focus %T", out(d), r.Focus())
	}
	r.SetFocus(d.opt.Center)
	h.Frame()
	dl := widget.NewDialog("Open", widget.NewTextField(""))
	r.ShowDialog(dl)
	h.Frame()
	d.Show("a")
	dl.Close()
	h.Frame()
	if out(d) != "a" || r.Focus() != fields["a"] {
		t.Errorf("Show from a dialog: %q out, focus %T", out(d), r.Focus())
	}
}

// When the focused widget of a panel that is out is removed, the
// flyout takes the focus, so that Escape still puts it away.
func TestAutoHideFocusedWidgetRemoved(t *testing.T) {
	other := widget.NewButton("other", nil)
	del := widget.NewButton("delete me", nil)
	col := widget.Column(del, other)
	del.OnClick = func() { col.SetChildren(other) }
	center := widget.NewTextField("")
	d := New([]*Panel{{ID: "a", Title: "A", Content: col}}, Layout{Root: Node{Axis: widget.Horizontal,
		Children: []Node{{Panels: []string{"a"}, Unpinned: []string{"a"}}, {Center: true}}}}, &Options{Center: center, AutoHide: true})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	r := h.Root()
	remove := map[string]func(){
		"its own button": func() { clickOn(h, del) },
		"a confirmed dialog": func() {
			r.Confirm("Delete?", "", "Delete", "Keep", func(bool) { col.SetChildren(other) })
			h.Frame()
			h.Find(a11y.RoleButton, "Delete").Click()
		},
	}
	for name, fn := range remove {
		col.SetChildren(del, other)
		d.Show("a")
		h.Frame()
		if r.Focus() != widget.Widget(del) {
			t.Fatalf("focus %T", r.Focus())
		}
		fn()
		h.Frame()
		h.Frame()
		if out(d) != "a" || r.Focus() != widget.Widget(d.fly) {
			t.Fatalf("%s: %q out, focus %T", name, out(d), r.Focus())
		}
		h.Press(window.KeyEscape, 0)
		if out(d) != "" || r.Focus() != widget.Widget(tabOf(t, d, "a")) {
			t.Errorf("%s: after Escape %q out, focus %T", name, out(d), r.Focus())
		}
	}
	// Cleared on purpose, the focus is not taken back.
	d.Show("a")
	h.Frame()
	r.SetFocus(nil)
	h.Frame()
	h.Frame()
	if out(d) != "" || r.Focus() != nil {
		t.Errorf("after SetFocus(nil): %q out, focus %T", out(d), r.Focus())
	}
	if !h.Settle(20) {
		t.Error("the window keeps drawing")
	}
}

// A new layout keeps the focus: with the content of a panel it pins,
// or on the strip tab of one it hides.
func TestAutoHideSetLayoutKeepsFocus(t *testing.T) {
	d, h, fields := autoDock(t, "H([a b] C)", false)
	r := h.Root()
	pinned := d.Layout()
	d.AutoHide("a")
	hidden := d.Layout()
	d.Show("a")
	h.Frame()
	set := func(l Layout) {
		t.Helper()
		if err := d.SetLayout(l); err != nil {
			t.Fatal(err)
		}
		h.Frame()
		if out(d) != "" {
			t.Fatalf("%q out", out(d))
		}
	}
	set(hidden)
	if r.Focus() != widget.Widget(tabOf(t, d, "a")) {
		t.Errorf("put away by SetLayout: focus %T", r.Focus())
	}
	d.Show("a")
	h.Frame()
	set(pinned)
	if r.Focus() != fields["a"] {
		t.Errorf("pinned by SetLayout: focus %T", r.Focus())
	}
	set(hidden)
	if r.Focus() != widget.Widget(tabOf(t, d, "a")) {
		t.Errorf("hidden by SetLayout: focus %T", r.Focus())
	}
}

// Any mix of commands, clicks, keys, drags and window sizes keeps every
// open panel in the window exactly once, and the focus where it can be.
func TestAutoHideRandom(t *testing.T) {
	seeds := int64(8)
	if testing.Short() {
		seeds = 2
	}
	keys := []window.Key{window.KeyTab, window.KeyF6, window.KeyEscape, window.KeyEnter, window.KeySpace, window.KeyMenu, window.KeyDown, window.KeyUp}
	sizes := [][2]int{{800, 600}, {400, 300}, {120, 90}, {30, 20}, {1, 1}}
	for seed := range seeds {
		rnd := rand.New(rand.NewSource(seed))
		d, h, fields := autoDock(t, []string{"H([a b] C V([c] [d e]))", "V(H([a b] C [d]) [c e])"}[seed%2], seed%3 == 0)
		r := h.Root()
		r.Transitions = seed%4 == 0
		var log []string
		do := func(format string, args ...any) { log = append(log, fmt.Sprintf(format, args...)) }
		for range 120 {
			id, next := ids5[rnd.Intn(5)], ids5[rnd.Intn(5)]
			at := func() (x, y float64) { return rnd.Float64() * d.Size().W, rnd.Float64() * d.Size().H }
			switch rnd.Intn(16) {
			case 0:
				do("hide %s: %v", id, d.AutoHide(id))
			case 1:
				do("hide group %s: %v", id, d.AutoHideGroup(id))
			case 2:
				do("pin %s: %v", id, d.Pin(id))
			case 3:
				do("pin group %s: %v", id, d.PinGroup(id))
			case 4, 5:
				do("show %s: %v", id, d.Show(id))
			case 6:
				do("close %s: %v", id, d.Close(id))
			case 7:
				side := Side(rnd.Intn(5))
				do("move %s %s %v: %v", id, next, side, d.Move(id, next, side))
			case 8, 9:
				x, y := at()
				do("click %v %v", x, y)
				h.Advance(time.Second)
				h.Click(x, y)
			case 10:
				x, y := at()
				do("right click %v %v", x, y)
				h.RightClick(x, y)
			case 11, 12:
				k, m := keys[rnd.Intn(len(keys))], window.Mods(rnd.Intn(2))*window.ModShift
				do("key %v %v", m, k)
				h.Press(k, m)
			case 13:
				do("set layout")
				if err := d.SetLayout(d.Layout()); err != nil {
					t.Fatal(err)
				}
			case 14:
				s := sizes[max(0, rnd.Intn(8)-3)]
				do("resize %v", s)
				h.Resize(s[0], s[1])
			case 15:
				x0, y0 := at()
				x1, y1 := at()
				do("drag %v %v to %v %v", x0, y0, x1, y1)
				h.Advance(time.Second)
				h.Drag(x0, y0, x1, y1, 4)
			}
			h.Frame()
			checkModel(t, d.m)
			bad := ""
			for _, id := range ids5 {
				g := d.m.group(id)
				hid := g != nil && g.hid(id)
				want := hid && out(d) == id || g != nil && !hid && g.sel == id
				if in := fields[id].Root() != nil; in != want {
					bad += fmt.Sprintf("panel %s in the window: %v; ", id, in)
				}
				if hid != (d.stripTab(id) != nil) {
					bad += "strip tab of " + id + "; "
				}
			}
			switch f := r.Focus(); {
			case f != nil && f.WidgetBase().Root() != r:
				bad += "the focus is outside the window; "
			case d.fly != nil && len(r.Layers()) == 0 && f != nil && !isIn(f, d.fly):
				bad += fmt.Sprintf("%s out with the focus on %T; ", out(d), f)
			}
			if bad != "" {
				t.Fatalf("seed %d: %s%s\n%s", seed, bad, layStr(d), strings.Join(log, "\n"))
			}
		}
	}
}

// A panel a layout leaves out goes to the strip the default layout has
// it on, also when none of its group's other panels is docked.
func TestAutoHideDefaultAlone(t *testing.T) {
	d := New([]*Panel{{ID: "a"}, {ID: "b"}}, Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{
		{Panels: []string{"a"}, Unpinned: []string{"a"}, Edge: Bottom}, {Panels: []string{"b"}},
	}}}, &Options{AutoHide: true})
	if err := d.SetLayout(Layout{Root: Node{Panels: []string{"b"}}}); err != nil {
		t.Fatal(err)
	}
	if g := d.m.group("a"); g == nil || !g.hid("a") || g.edge != Bottom {
		t.Errorf("%s", layStr(d))
	}
}

// In a small window the flyout leaves some of the content in reach.
func TestAutoHideSmallWindow(t *testing.T) {
	d, h, _ := autoDock(t, "H([a] C)", false)
	d.AutoHide("a")
	h.Resize(240, 200)
	d.Show("a")
	h.Frame()
	content := d.contentRect()
	if w := d.fly.Size().W; w <= 0 || w > content.W-2*paneMin {
		t.Errorf("%v wide of %v", w, content.W)
	}
	h.Click(content.X+content.W-10, 100)
	h.Frame()
	if out(d) != "" {
		t.Error("a click beside it did not put it away")
	}
}
