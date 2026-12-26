package widget

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// dialogLines returns n lines of text.
func dialogLines(n int) string {
	var s []string
	for i := range n {
		s = append(s, fmt.Sprintf("01.%02d: the drive refused the value (NAK)", i))
	}
	return strings.Join(s, "\n")
}

// labelColumn returns a Column of n labels.
func labelColumn(n int) *Flex {
	c := Column()
	for i := range n {
		c.Add(NewLabel(fmt.Sprintf("step %d", i)))
	}
	return c
}

// checkDialogFits checks that d's panel is in the window, w by h, and its
// title, body view and buttons are inside the panel, one below the other.
func checkDialogFits(t *testing.T, d *Dialog, w, h float64) {
	t.Helper()
	inside := func(what string, r, in gfx.Rect) {
		t.Helper()
		if r.X < in.X-0.5 || r.Y < in.Y-0.5 || r.X+r.W > in.X+in.W+0.5 || r.Y+r.H > in.Y+in.H+0.5 {
			t.Errorf("%s at %+v is not inside %+v", what, r, in)
		}
	}
	panel := d.WindowRect()
	inside("panel", panel, gfx.Rect{W: w, H: h})
	title := d.children[0].WidgetBase().children[0].WidgetBase().WindowRect()
	body, row := d.body.WindowRect(), d.row.WindowRect()
	inside("title", title, panel)
	for _, b := range d.row.children[1:] {
		inside("button", b.WidgetBase().WindowRect(), panel)
	}
	if body.Y < title.Y+title.H || body.Y+body.H > row.Y {
		t.Errorf("body at %+v covers the title %+v or the buttons %+v", body, title, row)
	}
}

// TestDialogLongMessages: the buttons of an Alert, a Confirm and a Prompt
// with a long message stay in the window, and the message scrolls.
func TestDialogLongMessages(t *testing.T) {
	for _, dir := range []Direction{DirLTR, DirRTL} {
		for name, show := range map[string]func(r *Root) *Dialog{
			"alert":   func(r *Root) *Dialog { return r.Alert("Not written", dialogLines(60), nil) },
			"confirm": func(r *Root) *Dialog { return r.Confirm("Write?", dialogLines(60), "Write", "", nil) },
			"prompt":  func(r *Root) *Dialog { return r.Prompt("Name", dialogLines(60), "old", "", nil) },
		} {
			t.Run(fmt.Sprint(name, dir), func(t *testing.T) {
				r, _ := newTestRoot(t, 900, 600, NewLabel("page"))
				r.ReduceMotion = true
				r.SetDirection(dir)
				d := show(r)
				r.Layout()
				checkDialogFits(t, d, 900, 600)
				if name == "prompt" { // focusing the field showed it
					f := r.Focus().WidgetBase().WindowRect()
					if v := d.body.WindowRect(); f.Y < v.Y || f.Y+f.H > v.Y+v.H {
						t.Errorf("focused field at %+v is out of the view %+v", f, v)
					}
					return
				}
				press(r, window.KeyEnd, 0)
				if off := d.body.Offset().Y; off < 300 || off != d.body.s.max().Y {
					t.Errorf("End scrolled to %v, want the end, %v", off, d.body.s.max().Y)
				}
			})
		}
	}
}

// TestDialogBodyScrolls: a tall body scrolls with the wheel, also over the
// title, with the keys, by its bar, and to a field that gets the focus.
func TestDialogBodyScrolls(t *testing.T) {
	first, last := NewTextField("first"), NewTextField("last")
	body := labelColumn(40)
	body.Insert(0, first)
	body.Add(last)
	r, _ := newTestRoot(t, 900, 600, NewLabel("page"))
	r.ReduceMotion = true
	d := NewDialog("Autotune", body)
	ok := d.AddButton("OK", ButtonPrimary, nil)
	r.ShowDialog(d)
	r.Layout()
	checkDialogFits(t, d, 900, 600)
	if r.Focus() != first || d.body.Offset().Y != 0 {
		t.Fatalf("shown with the focus on %T, offset %v", r.Focus(), d.body.Offset())
	}
	v := d.body.WindowRect()
	r.Handle(window.ScrollEvent{X: v.X + 50, Y: v.Y + 50, DY: 2})
	if off := d.body.Offset().Y; off != 96 {
		t.Errorf("the wheel over the body scrolled to %v, want 96", off)
	}
	r.Handle(window.ScrollEvent{X: v.X + 50, Y: d.WindowRect().Y + 5, DY: -2})
	if off := d.body.Offset().Y; off != 0 {
		t.Errorf("the wheel over the title scrolled to %v, want 0", off)
	}
	r.SetFocus(ok)
	press(r, window.KeyDown, 0)
	if off := d.body.Offset().Y; off != 40 {
		t.Errorf("Down on the button scrolled to %v, want 40", off)
	}
	press(r, window.KeyPageDown, 0)
	if off := d.body.Offset().Y; off < 200 {
		t.Errorf("Page Down scrolled to %v", off)
	}
	press(r, window.KeyHome, 0)
	r.SetFocus(first)
	press(r, window.KeyTab, 0)
	if r.Focus() != last {
		t.Fatalf("Tab moved the focus to %T", r.Focus())
	}
	if f := last.WindowRect(); f.Y < v.Y || f.Y+f.H > v.Y+v.H {
		t.Errorf("focused field at %+v is out of the view %+v", f, v)
	}
	// The buttons are clicked where they show.
	b := ok.WindowRect()
	click(r, b.X+b.W/2, b.Y+b.H/2)
	if d.Root() != nil {
		t.Error("a click on OK did not close the dialog")
	}
}

// TestDialogFittingBodyUntouched: around the body of a dialog that fits,
// the view does not clip, take part in the focus order, use input or show
// to screen readers, and the body has the place it asked for.
func TestDialogFittingBodyUntouched(t *testing.T) {
	r, _ := newTestRoot(t, 900, 600, NewLabel("page"))
	field := WithMargin(NewTextField("name"), Insets{Left: 3, Top: 5, Right: 7, Bottom: 11})
	d := NewDialog("Rename", field)
	ok := d.AddButton("OK", ButtonPrimary, nil)
	r.ShowDialog(d)
	r.Layout()
	p, f, b := d.WindowRect(), field.WindowRect(), ok.WindowRect()
	if f.X != p.X+dialogPad+3 || f.W != p.W-2*dialogPad-10 {
		t.Errorf("field at %+v in the panel %+v", f, p)
	}
	if got := b.Y - (f.Y + f.H); math.Abs(got-dialogGap-11) > 1e-6 {
		t.Errorf("the buttons are %v below the field, want %v", got, dialogGap+11)
	}
	if d.body.clip || d.body.Event(&KeyEvent{Key: window.KeyEnd, Pressed: true}) || d.Event(&KeyEvent{Key: window.KeyDown, Pressed: true}) {
		t.Error("the body of a dialog that fits clips or scrolls")
	}
	if got := r.FocusOrder(); !slices.Equal(got, []Widget{field, ok}) {
		t.Errorf("focus order %v", got)
	}
	for _, n := range r.AccessTree("").Nodes {
		if n.Role == a11y.RoleScrollView {
			t.Error("a dialog that fits has a scroll view for screen readers")
		}
	}
	// A hidden body leaves no gap.
	field.SetHidden(true)
	r.Layout()
	if got := d.row.rect.Y - d.children[0].WidgetBase().children[0].WidgetBase().rect.H; got != dialogPad+dialogGap {
		t.Errorf("with the body hidden the buttons are at %v, want %v", got, dialogPad+dialogGap)
	}
}

// TestDialogScrollingBodies: a body that scrolls by itself, or holds a
// growing widget that does, is made lower and does not scroll twice; the
// rest scrolls, also when it grows.
func TestDialogScrollingBodies(t *testing.T) {
	sv := func() *ScrollView { return NewScrollView(labelColumn(40)) }
	list := func() *List { return NewList(100, func(i int) string { return fmt.Sprint(i) }) }
	tabs := func() Widget { return NewTabs().AddTab("One", sv()).AddTab("Two", NewLabel("two")) }
	for name, tc := range map[string]struct {
		h    int
		body Widget
		want bodyMode
	}{
		"scrollview":        {600, sv(), bodySqueeze},
		"growing view":      {600, Grow(sv(), 1), bodySqueeze},
		"list":              {300, list(), bodySqueeze},
		"nested":            {600, Column(NewLabel("Steps"), Grow(sv(), 1)), bodySqueeze},
		"nested padded":     {600, Padded(Pad(4), Column(NewLabel("Steps"), Grow(sv(), 1))), bodySqueeze},
		"growing tabs":      {600, Grow(tabs(), 1), bodySqueeze},
		"list and text":     {500, Column(labelColumn(30), Grow(list(), 1)), bodyScroll},
		"two shares":        {500, Column(Grow(labelColumn(15), 1), Grow(sv(), 1)), bodyScroll},
		"growing picture":   {300, Grow(NewImage(image.NewRGBA(image.Rect(0, 0, 500, 500))), 1), bodySqueeze},
		"captioned picture": {300, Grow(Column(NewLabel("Pump"), Grow(NewImage(image.NewRGBA(image.Rect(0, 0, 500, 500))), 1)), 1), bodySqueeze},
		"growing column":    {600, Grow(labelColumn(40), 1), bodyScroll},
		"growing paragraph": {600, Grow(NewParagraph(dialogLines(60)), 1), bodyScroll},
		"form":              {600, Form("Steps", labelColumn(40), "View", sv()), bodyScroll},
		"sideways view": {600, func() Widget {
			v := sv()
			v.SetAxes(true, false)
			return v
		}(), bodyScroll},
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := newTestRoot(t, 900, tc.h, NewLabel("page"))
			r.ReduceMotion = true
			d := NewDialog("Steps", tc.body)
			d.AddButton("OK", ButtonPrimary, nil)
			r.ShowDialog(d)
			r.Layout()
			checkDialogFits(t, d, 900, float64(tc.h))
			if d.bodyMode != tc.want {
				t.Errorf("body mode %v, want %v", d.bodyMode, tc.want)
			}
			// Its bar shows only when nothing in it scrolls.
			if _, _, bar := d.body.s.thumb(1); bar != (tc.want == bodyScroll) {
				t.Errorf("the dialog's own bar shows: %v", bar)
			}
			if tc.want == bodySqueeze {
				if b, v := tc.body.WidgetBase().WindowRect(), d.row.WindowRect(); b.Y+b.H > v.Y {
					t.Errorf("body at %+v runs into the buttons %+v", b, v)
				}
				if v, ok := tc.body.(*ScrollView); ok {
					press(r, window.KeyEnd, 0) // on the OK button
					if v.Offset().Y != v.s.max().Y {
						t.Errorf("End scrolled the body to %v, want %v", v.Offset().Y, v.s.max().Y)
					}
				}
			}
		})
	}
}

// TestDialogExpanderOpens: opening an Expander that makes the dialog too
// tall makes the body scroll, and closing it puts everything back.
func TestDialogExpanderOpens(t *testing.T) {
	x := NewExpander("Details", labelColumn(40))
	r, _ := newTestRoot(t, 900, 600, NewLabel("page"))
	r.ReduceMotion = true
	d := NewDialog("Failed", Column(NewLabel("It failed."), x))
	d.AddButton("OK", ButtonPrimary, nil)
	r.ShowDialog(d)
	r.Layout()
	small := d.WindowRect()
	for range 2 {
		h := x.header.WindowRect()
		click(r, h.X+20, h.Y+h.H/2)
		r.Layout()
		checkDialogFits(t, d, 900, 600)
		if !x.Expanded() || d.bodyMode != bodyScroll {
			t.Fatalf("expanded %v, body mode %v", x.Expanded(), d.bodyMode)
		}
		d.body.ScrollTo(gfx.Point{Y: 1e9})
		if d.body.Offset().Y < 100 {
			t.Errorf("scrolled to %v", d.body.Offset())
		}
		x.SetExpanded(false)
		r.Layout()
		if got := d.WindowRect(); got != small || d.bodyMode != bodyFits || d.body.Offset() != (gfx.Point{}) {
			t.Errorf("closed: dialog %+v, want %+v; body mode %v, offset %v", got, small, d.bodyMode, d.body.Offset())
		}
	}
}

// TestDialogWindowShrinks: a dialog follows its window's size in and out
// of scrolling.
func TestDialogWindowShrinks(t *testing.T) {
	r, host := newTestRoot(t, 900, 900, NewLabel("page"))
	d := r.Alert("Notes", dialogLines(20), nil)
	r.Layout()
	was := d.WindowRect()
	for _, h := range []int{300, 900} {
		host.w, host.h = 900, h
		r.Handle(window.ResizeEvent{Width: 900, Height: h})
		r.Layout()
		checkDialogFits(t, d, 900, float64(h))
		if (d.bodyMode == bodyScroll) != (h == 300) {
			t.Errorf("at %d: body mode %v", h, d.bodyMode)
		}
	}
	if got := d.WindowRect(); got != was {
		t.Errorf("dialog at %+v after the window grew back, want %+v", got, was)
	}
}

// TestDialogOwnWindowScrolls: a dialog in a window of its own scrolls when
// it is taller than the screen's work area.
func TestDialogOwnWindowScrolls(t *testing.T) {
	owner := &monitorTestHost{testHost: newTestHost(400, 300), work: gfx.Rect{W: 1200, H: 400}}
	r := NewRoot(owner, testTheme(t, Light))
	r.SetContent(NewLabel("main"))
	f, made := dialogFactory(nil)
	r.newDialogHost = f
	d := NewDialog("Notes", NewParagraph(dialogLines(60)))
	d.AddButton("OK", ButtonPrimary, nil)
	if err := r.ShowDialogWindow(d); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := r.Step(nil); err != nil {
			t.Fatal(err)
		}
		w, h := (*made)[0].Size()
		checkDialogFits(t, d, float64(w), float64(h))
	}
	d.child.ReduceMotion = true
	press(d.child, window.KeyEnd, 0)
	if d.body.Offset().Y < 300 {
		t.Errorf("End scrolled to %v", d.body.Offset())
	}
}

// TestDialogScrollRepaint: scrolling the body, and the dialog starting and
// ending to scroll, give the pixels of a full repaint.
func TestDialogScrollRepaint(t *testing.T) {
	for _, scale := range []float64{1, 1.5} {
		for _, dir := range []Direction{DirLTR, DirRTL} {
			host := newAgedHost(420, 300, 2)
			host.scale = scale
			r := NewRoot(host, testTheme(t, Dark))
			r.ReduceMotion = true
			r.SetDirection(dir)
			r.SetContent(NewLabel("page"))
			x := NewExpander("Details", labelColumn(20))
			fields := []*TextField{NewTextField("one"), NewTextField("two")}
			d := NewDialog("Failed", Column(fields[0], x, fields[1]))
			ok := d.AddButton("OK", ButtonPrimary, nil)
			r.ShowDialog(d)
			check := func(what string) {
				t.Helper()
				if err := r.Frame(); err != nil {
					t.Fatal(err)
				}
				full := gfx.NewSurface(host.shown.W, host.shown.H)
				r.Paint(full)
				if n, at := diffPixels(full, host.shown); n > 0 {
					t.Errorf("scale %v, %v, %s: %d pixels differ from a full repaint, first at %s", scale, dir, what, n, at)
				}
			}
			check("shown")
			v := d.WindowRect()
			for i, do := range []func(){
				func() { x.SetExpanded(true) },
				func() { r.Handle(window.ScrollEvent{X: v.X + 50, Y: 150, DY: 1}) },
				func() { r.SetFocus(fields[1]) },
				func() { r.SetFocus(ok) },
				func() { press(r, window.KeyHome, 0) },
				func() { r.SetFocus(fields[0]) },
				func() { press(r, window.KeyPageDown, 0) },
				func() { x.SetExpanded(false) },
			} {
				do()
				check(fmt.Sprint("step ", i))
			}
		}
	}
}

// TestDialogBodyShrinks: in a dialog taller than its window, a ScrollView
// with Shrink gives way as one with Grow does (#654), and the body scrolls
// instead when a child with Shrink cannot.
func TestDialogBodyShrinks(t *testing.T) {
	try := func(name string, set func(top, scroll *Base)) (list, at float64, mode bodyMode) {
		t.Helper()
		rows := Column()
		for range 20 {
			rows.Add(NewLabel("row"))
		}
		scroll := NewScrollView(rows)
		ok := NewButton("Close", nil)
		top := NewLabel("Banner")
		top.MinH = 60
		set(top.WidgetBase(), scroll.WidgetBase())
		body := Column(top, scroll, Row(NewSpacer(), ok))
		body.Shrink = 1
		d := NewDialog("Title", body)
		r, _ := newTestRoot(t, 600, 360, NewLabel(""))
		r.ShowDialog(d)
		r.Layout()
		checkDialogFits(t, d, 600, 360)
		if b := ok.WindowRect(); d.bodyMode == bodySqueeze && b.Y+b.H > d.row.WindowRect().Y {
			t.Errorf("%s: the body's button %+v is cut off", name, b)
		}
		return scroll.WindowRect().H, top.WindowRect().Y, d.bodyMode
	}
	list, at, _ := try("grow", func(_, s *Base) { s.Grow = 1 })
	for name, set := range map[string]func(top, scroll *Base){
		"shrink":           func(_, s *Base) { s.Shrink = 1 },
		"shrink, weighted": func(_, s *Base) { s.Shrink = 3 },
		"shrink and grow":  func(_, s *Base) { s.Grow, s.Shrink = 1, 1 },
	} {
		if l, y, m := try(name, set); m != bodySqueeze || math.Abs(l-list) > 0.5 || math.Abs(y-at) > 0.5 {
			t.Errorf("%s: mode %d, list %.0f high, top at %.0f; with Grow %.0f and %.0f", name, m, l, y, list, at)
		}
	}
	// A label with Shrink would be cut off, so the body scrolls.
	if _, _, m := try("shrinking label", func(top, s *Base) { s.Shrink, top.Shrink = 1, 1 }); m != bodyScroll {
		t.Errorf("shrinking label: mode %d, want the body to scroll", m)
	}
}
