package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// swipeTouch puts finger id down at (x0, y0), takes it to (x1, y1) in
// ten steps and lifts it.
func swipeTouch(f *fingers, id int, x0, y0, x1, y1 float64) {
	f.down_(id, x0, y0)
	for i := 1; i <= 10; i++ {
		f.move(id, x0+(x1-x0)*float64(i)/10, y0+(y1-y0)*float64(i)/10)
	}
	f.up(id, x1, y1)
}

func tapTouch(f *fingers, id int, x, y float64) {
	f.down_(id, x, y)
	f.up(id, x, y)
}

// scrollPage is a scroll view of w with enough under it to scroll.
func scrollPage(w Widget) *ScrollView {
	col := Column(w)
	for range 20 {
		col.Add(WithSize(NewLabel("x"), 100, 50))
	}
	return NewScrollView(col.WithGap(0))
}

// pointIn is the point of w a fraction fx across and fy down.
func pointIn(w Widget, fx, fy float64) (float64, float64) {
	r := w.WidgetBase().WindowRect()
	return r.X + r.W*fx, r.Y + r.H*fy
}

// A swipe that scrolls a list, grid or table selects nothing and calls
// nothing; a tap still does.
func TestTouchSwipeSelectsNothing(t *testing.T) {
	t.Run("list", func(t *testing.T) {
		sel := 0
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		l.OnSelect = func() { sel++ }
		r, _ := newTestRoot(t, 300, 300, l)
		f := &fingers{r: r}
		swipeTouch(f, 1, 50, 200, 50, 50)
		if sel != 0 || len(l.Selected()) != 0 {
			t.Errorf("a swipe selected %v (%d OnSelect)", l.Selected(), sel)
		}
		if l.s.off.Y < 100 {
			t.Errorf("the swipe scrolled to %v", l.s.off.Y)
		}
		r.stopGlide() // else the tap only stops it
		tapTouch(f, 2, 50, 100)
		if sel != 1 || len(l.Selected()) != 1 {
			t.Errorf("a tap selected %v (%d OnSelect)", l.Selected(), sel)
		}
	})
	t.Run("grid", func(t *testing.T) {
		g := NewGridView(200, func(i int) string { return "t" })
		g.Multi = true
		r, _ := newTestRoot(t, 300, 300, g)
		f := &fingers{r: r}
		swipeTouch(f, 1, 50, 50, 50, 200) // pulled down at the top
		if len(g.Selected()) != 0 {
			t.Errorf("a pull at the top selected %v", g.Selected())
		}
		swipeTouch(f, 2, 50, 200, 50, 50)
		if len(g.Selected()) != 0 || g.s.off.Y < 100 {
			t.Errorf("a swipe selected %v, scrolled to %v", g.Selected(), g.s.off.Y)
		}
		r.stopGlide()
		g.s.jump(gfx.Point{})
		r.Layout()
		tapTouch(f, 3, 50, 50)
		if len(g.Selected()) != 1 {
			t.Errorf("a tap selected %v", g.Selected())
		}
	})
}

// A swipe that scrolls a page changes no value of a control it starts
// on; a tap does.
func TestTouchSwipeChangesNoControl(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(changed *int) Widget
		fx   float64
	}{
		{"segmented", func(n *int) Widget {
			return NewSegmentedControl(func(int) { *n++ }, "aaa", "bbb", "ccc")
		}, 0.8},
		{"slider", func(n *int) Widget { return NewSlider(0, 100, 0, func(float64) { *n++ }) }, 0.8},
		{"tabs", func(n *int) Widget {
			tabs := NewTabs()
			tabs.AddTab("one", NewLabel("1"))
			tabs.AddTab("two", NewLabel("2"))
			tabs.OnChange = func(int) { *n++ }
			return WithSize(tabs, 120, 80)
		}, 0.6},
		{"spin", func(n *int) Widget { return NewSpinBox(0, 100, 1, 5, func(float64) { *n++ }) }, 0.97},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changed := 0
			w := tc.make(&changed)
			sv := scrollPage(w)
			r, _ := newTestRoot(t, 300, 300, sv)
			x, y := pointIn(w, tc.fx, 0.5)
			if tc.name == "tabs" {
				x = w.WidgetBase().WindowRect().X + 60
				y = w.WidgetBase().WindowRect().Y + 8 // the headers
			}
			if tc.name == "spin" {
				x = w.WidgetBase().WindowRect().X + w.WidgetBase().WindowRect().W - 18 // clear of the scroll bar
				y = w.WidgetBase().WindowRect().Y + 6                                  // the up arrow
			}
			f := &fingers{r: r}
			swipeTouch(f, 1, x, y+1, x, y-100)
			if changed != 0 {
				t.Errorf("a swipe changed the value %d times", changed)
			}
			if sv.s.off.Y < 50 {
				t.Errorf("the swipe scrolled to %v", sv.s.off.Y)
			}
			r.stopGlide()
			sv.s.jump(gfx.Point{})
			r.Layout()
			tapTouch(f, 3, x, y)
			if changed != 1 {
				t.Errorf("a tap changed the value %d times", changed)
			}
		})
	}
}

// A held press is delivered by a lift, and not by a finger that is taken
// over or whose row is gone.
func TestTouchHeldPress(t *testing.T) {
	setup := func(t *testing.T) (*Root, *List, *int, *time.Time) {
		sel := 0
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		l.OnSelect = func() { sel++ }
		r, _ := newTestRoot(t, 300, 300, l)
		now := time.Now()
		r.clock = func() time.Time { return now }
		return r, l, &sel, &now
	}
	// A finger may rest on a row before it swipes: nothing is selected
	// until it lifts.
	t.Run("rest then swipe", func(t *testing.T) {
		r, l, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 200)
		*now = now.Add(300 * time.Millisecond)
		r.runTimers(*now)
		for y := 190.0; y >= 50; y -= 10 {
			f.move(1, 50, y)
		}
		f.up(1, 50, 50)
		if *sel != 0 || l.s.off.Y < 100 {
			t.Errorf("%d selects, scrolled to %v", *sel, l.s.off.Y)
		}
	})
	t.Run("rest then lift", func(t *testing.T) {
		r, _, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 100)
		*now = now.Add(300 * time.Millisecond)
		r.runTimers(*now)
		if *sel != 0 {
			t.Error("selected while the finger rests")
		}
		f.up(1, 50, 100)
		if *sel != 1 || r.buttons != 0 || r.capture != nil {
			t.Errorf("after the lift: %d selects, buttons %v", *sel, r.buttons)
		}
	})
	t.Run("cancel", func(t *testing.T) {
		r, _, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 100)
		r.Handle(window.TouchEvent{Kind: window.TouchCancel, ID: 1, X: 50, Y: 100})
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 50, Y: 100})
		r.Handle(window.PointerEvent{Kind: window.PointerLeave, X: 50, Y: 100})
		*now = now.Add(time.Second)
		r.runTimers(*now)
		if *sel != 0 || r.buttons != 0 || r.capture != nil {
			t.Errorf("cancelled: %d selects, buttons %v", *sel, r.buttons)
		}
	})
	t.Run("second finger", func(t *testing.T) {
		r, _, sel, now := setup(t)
		f := &fingers{r: r}
		f.down_(1, 50, 100)
		f.down_(2, 150, 100)
		*now = now.Add(time.Second)
		r.runTimers(*now)
		f.up(1, 50, 100)
		f.up(2, 150, 100)
		if *sel != 0 || r.buttons != 0 || r.capture != nil {
			t.Errorf("two fingers: %d selects, buttons %v", *sel, r.buttons)
		}
	})
	t.Run("dialog under the finger", func(t *testing.T) {
		r, _, sel, _ := setup(t)
		pressed := 0
		f := &fingers{r: r}
		f.down_(1, 150, 150)
		b := NewButton("Delete everything", func() { pressed++ })
		r.Push(&Layer{Widget: WithSize(b, 300, 300), Modal: true})
		r.Layout()
		f.up(1, 150, 150)
		if *sel != 0 || pressed != 0 || r.buttons != 0 {
			t.Errorf("a dialog opened under the finger: %d selects, %d presses", *sel, pressed)
		}
	})
}

// What waits for the release anyway is pressed, and shows it, at once.
func TestTouchButtonPressedAtOnce(t *testing.T) {
	b := NewButton("b", nil)
	sv := scrollPage(b)
	r, _ := newTestRoot(t, 300, 300, sv)
	x, y := pointIn(b, 0.5, 0.5)
	f := &fingers{r: r}
	f.down_(1, x, y)
	if !b.pressed {
		t.Error("not pressed as the finger went down")
	}
	f.up(1, x, y)
}

// A control that a finger drags keeps the finger, inside a view that
// scrolls too, though the finger does not move dead straight.
func TestTouchDragKeptByControl(t *testing.T) {
	drag := func(f *fingers, x, y, dx, dy float64) {
		f.down_(1, x, y)
		for i := 1.0; i <= 10; i++ {
			f.move(1, x+dx*i/10, y+dy*i/10)
		}
		f.up(1, x+dx, y+dy)
	}
	page := func(t *testing.T, w Widget) (*Root, *ScrollView, *fingers) {
		sv := scrollPage(w)
		r, _ := newTestRoot(t, 300, 300, sv)
		return r, sv, &fingers{r: r}
	}
	t.Run("slider", func(t *testing.T) {
		s := NewSlider(0, 100, 0, nil)
		_, sv, f := page(t, s)
		x, y := pointIn(s, 0.1, 0.5)
		drag(f, x, y, 180, -8)
		if s.Value() < 50 || sv.s.off.Y != 0 {
			t.Errorf("value %v, page scrolled by %v", s.Value(), sv.s.off.Y)
		}
	})
	t.Run("seek bar", func(t *testing.T) {
		s := NewSeekBar(time.Hour, nil)
		_, sv, f := page(t, s)
		x, y := pointIn(s, 0.3, 0.5)
		drag(f, x, y, 120, -8)
		if s.Position() < 30*time.Minute || sv.s.off.Y != 0 {
			t.Errorf("position %v, page scrolled by %v", s.Position(), sv.s.off.Y)
		}
	})
	t.Run("splitter", func(t *testing.T) {
		s := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
		r, sv, f := page(t, WithSize(s, 280, 100))
		h := s.handle
		x, y := pointIn(h, 0.5, 0.5)
		was := h.WidgetBase().WindowRect().X
		drag(f, x, y, 60, -8)
		r.Layout()
		if now := h.WidgetBase().WindowRect().X; now < was+40 || sv.s.off.Y != 0 {
			t.Errorf("divider %v to %v, page scrolled by %v", was, now, sv.s.off.Y)
		}
	})
	t.Run("column edge", func(t *testing.T) {
		tb := NewTable([]TableColumn{{Title: "a", Width: 100}, {Title: "b", Width: 100}}, 3,
			func(int, int) string { return "v" })
		_, sv, f := page(t, WithSize(tb, 280, 150))
		x := tb.WindowRect().X + tb.endX(0)
		y := tb.WindowRect().Y + 10
		drag(f, x, y, 40, -8)
		if tb.Columns[0].Width < 130 || sv.s.off.Y != 0 {
			t.Errorf("width %v, page scrolled by %v", tb.Columns[0].Width, sv.s.off.Y)
		}
	})
	t.Run("scroll thumb, slowly", func(t *testing.T) {
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		r, _ := newTestRoot(t, 300, 300, l)
		l.s.jump(gfx.Point{Y: 500})
		r.Layout()
		_, th, _ := l.s.thumb(1)
		x, y := th.X+th.W/2, th.Y+th.H/2
		f := &fingers{r: r}
		f.down_(1, x, y)
		for i := 1; i <= 20; i++ {
			f.move(1, x, y+float64(4*i))
		}
		f.up(1, x, y+80)
		if l.s.off.Y < 1000 {
			t.Errorf("the thumb dragged down by 80 went from 500 to %v", l.s.off.Y)
		}
	})
	t.Run("selection in a focused field", func(t *testing.T) {
		e := NewTextField("")
		e.SetText("one two three four five six")
		_, sv, f := page(t, e)
		x, y := pointIn(e, 0.05, 0.5)
		e.Focus()
		drag(f, x, y, 150, -8)
		if e.ed.caret == e.ed.anchor || sv.s.off.Y != 0 {
			t.Errorf("selected %d to %d, page scrolled by %v", e.ed.anchor, e.ed.caret, sv.s.off.Y)
		}
	})
}

// A finger may rest on a slider, a divider or a scroll bar before it
// drags, and on a spin arrow to repeat: that is no long press. A context
// menu of the control's own still opens.
func TestTouchRestOnControl(t *testing.T) {
	rest := func(t *testing.T, w Widget) (*Root, *fingers, func(d time.Duration)) {
		r, _ := newTestRoot(t, 300, 300, w)
		now := time.Now()
		r.clock = func() time.Time { return now }
		return r, &fingers{r: r}, func(d time.Duration) {
			now = now.Add(d)
			r.runTimers(now)
		}
	}
	t.Run("slider", func(t *testing.T) {
		s := NewSlider(0, 100, 0, nil)
		_, f, wait := rest(t, Column(s))
		x, y := pointIn(s, 0.03, 0.5)
		f.down_(1, x, y)
		wait(time.Second)
		f.move(1, x+150, y)
		f.up(1, x+150, y)
		if s.Value() < 40 {
			t.Errorf("value %v after resting and dragging", s.Value())
		}
	})
	t.Run("divider", func(t *testing.T) {
		s := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
		r, f, wait := rest(t, s)
		x, y := pointIn(s.handle, 0.5, 0.5)
		was := s.handle.WindowRect().X
		f.down_(1, x, y)
		wait(time.Second)
		f.move(1, x+60, y)
		f.up(1, x+60, y)
		r.Layout()
		if now := s.handle.WindowRect().X; now < was+40 {
			t.Errorf("divider %v to %v after resting and dragging", was, now)
		}
	})
	t.Run("scroll thumb", func(t *testing.T) {
		l := NewList(100, func(i int) string { return fmt.Sprint("row ", i) })
		l.ContextMenu = func() []*MenuItem { return []*MenuItem{{Label: "Copy"}} }
		r, f, wait := rest(t, l)
		_, th, _ := l.s.thumb(1)
		x, y := th.X+th.W/2, th.Y+th.H/2
		f.down_(1, x, y)
		wait(time.Second)
		f.move(1, x, y+80)
		f.up(1, x, y+80)
		if len(r.layers) != 0 || l.s.off.Y < 500 {
			t.Errorf("%d menus, scrolled to %v", len(r.layers), l.s.off.Y)
		}
	})
	t.Run("spin arrow", func(t *testing.T) {
		s := NewSpinBox(0, 100, 0, 1, nil)
		_, f, wait := rest(t, Column(s))
		x, y := s.WindowRect().X+s.WindowRect().W-10, s.WindowRect().Y+6
		f.down_(1, x, y)
		for range 20 {
			wait(100 * time.Millisecond)
		}
		f.up(1, x, y)
		if s.Value() < 5 {
			t.Errorf("held 2 s on the arrow: value %v", s.Value())
		}
	})
	t.Run("slider with a menu", func(t *testing.T) {
		s := NewSlider(0, 100, 0, nil)
		s.ContextMenu = func() []*MenuItem { return []*MenuItem{{Label: "Reset"}} }
		r, f, wait := rest(t, Column(s))
		x, y := pointIn(s, 0.5, 0.5)
		f.down_(1, x, y)
		wait(time.Second)
		f.up(1, x, y)
		if len(r.layers) != 1 {
			t.Errorf("%d menus after a long press", len(r.layers))
		}
	})
}

// A finger swipes a long drop-down list and a list of suggestions to
// scroll them; it picks nothing until it taps.
func TestTouchScrollsPopupLists(t *testing.T) {
	var items []string
	for i := range 60 {
		items = append(items, fmt.Sprint("item ", i))
	}
	t.Run("drop-down", func(t *testing.T) {
		picked := -1
		d := NewDropdown(items, 0, func(i int) { picked = i })
		r, _ := newTestRoot(t, 300, 300, Column(d))
		f := &fingers{r: r}
		x, y := pointIn(d, 0.5, 0.5)
		tapTouch(f, 1, x, y)
		r.Layout()
		if len(r.layers) != 1 {
			t.Fatalf("%d layers", len(r.layers))
		}
		m := r.layers[0].Widget.(*menu)
		x, y = pointIn(m, 0.5, 0.8)
		swipeTouch(f, 2, x, y, x, y-120)
		if picked != -1 || len(r.layers) != 1 || m.scroll < 80 {
			t.Fatalf("a swipe: picked %d, %d layers, scrolled %v", picked, len(r.layers), m.scroll)
		}
		r.stopGlide()
		tapTouch(f, 3, x, y-100)
		if picked < 1 || len(r.layers) != 0 {
			t.Errorf("a tap: picked %d, %d layers", picked, len(r.layers))
		}
	})
	t.Run("suggestions", func(t *testing.T) {
		e := NewTextField("")
		e.Suggest = func(string, int) []Suggestion {
			var s []Suggestion
			for _, i := range items {
				s = append(s, Suggestion{Text: i})
			}
			return s
		}
		r, _ := newTestRoot(t, 300, 400, Column(e))
		e.Focus()
		r.Handle(window.TextEvent{Text: "i"})
		r.Layout()
		if len(r.layers) != 1 {
			t.Fatalf("%d layers", len(r.layers))
		}
		p := r.layers[0].Widget.(*suggestPopup)
		f := &fingers{r: r}
		x, y := pointIn(p, 0.3, 0.8)
		swipeTouch(f, 1, x, y, x, y-120)
		if e.Text() != "i" || len(r.layers) != 1 || e.sug.top == 0 {
			t.Fatalf("a swipe: text %q, %d layers, top row %d", e.Text(), len(r.layers), e.sug.top)
		}
		r.stopGlide()
		tapTouch(f, 2, x, y-100)
		if e.Text() == "i" || len(r.layers) != 0 {
			t.Errorf("a tap: text %q, %d layers", e.Text(), len(r.layers))
		}
	})
}

// A finger scrolls a diff and a tab bar with more tabs than fit.
func TestTouchScrollsDiffAndTabs(t *testing.T) {
	t.Run("diff", func(t *testing.T) {
		var a, b string
		for i := range 100 {
			a += fmt.Sprint("line ", i, "\n")
			b += fmt.Sprint("line ", i, " new\n")
		}
		d := NewDiffView()
		if err := d.SetTexts(a, b, nil); err != nil {
			t.Fatal(err)
		}
		r, _ := newTestRoot(t, 300, 300, d)
		swipeTouch(&fingers{r: r}, 1, 100, 200, 100, 50)
		if len(d.SelectedLines()) != 0 || d.s.off.Y < 100 {
			t.Errorf("selected %d lines, scrolled to %v", len(d.SelectedLines()), d.s.off.Y)
		}
	})
	t.Run("tab bar", func(t *testing.T) {
		tb := NewTabBar()
		for i := range 8 {
			tb.Add(fmt.Sprint("Document number ", i))
		}
		tb.Reorderable = true
		tb.OnReorder = func(int, int) { t.Error("a swipe moved a tab") }
		picked := 0
		tb.OnSelect = func(int) { picked++ }
		r, _ := newTestRoot(t, 300, 100, Column(tb))
		x, y := pointIn(tb, 0.8, 0.5)
		f := &fingers{r: r}
		swipeTouch(f, 1, x, y, x-150, y)
		if picked != 0 || tb.scroll < 140 || tb.scroll > 160 {
			t.Errorf("picked %d, scrolled %v by a finger that went 150", picked, tb.scroll)
		}
		r.stopGlide()
		tapTouch(f, 2, x, y)
		if picked != 1 {
			t.Errorf("a tap picked %d", picked)
		}
	})
}

// A vertical swipe over something that scrolls only sideways scrolls the
// page it is in, and nothing sideways.
func TestTouchSwipeOverSidewaysStrip(t *testing.T) {
	row := Row()
	for range 20 {
		row.Add(WithSize(NewLabel("x"), 60, 60))
	}
	strip := NewScrollView(row)
	strip.SetAxes(true, false)
	page := scrollPage(WithSize(strip, 280, 80))
	r, _ := newTestRoot(t, 300, 300, page)
	f := &fingers{r: r}
	x, y := pointIn(strip, 0.5, 0.5)
	swipeTouch(f, 1, x, y, x-3, y-30)
	if strip.s.off.X != 0 || page.s.off.Y < 20 {
		t.Errorf("vertical: strip %v, page %v", strip.s.off.X, page.s.off.Y)
	}
	r.stopGlide()
	page.s.jump(gfx.Point{})
	r.Layout()
	swipeTouch(f, 2, x, y, x-100, y-3)
	if strip.s.off.X < 90 {
		t.Errorf("sideways: strip %v", strip.s.off.X)
	}
}

// A tap that stops a glide does nothing else, on rows and on buttons.
func TestTouchTapStopsGlide(t *testing.T) {
	sel := 0
	l := NewList(1000, func(i int) string { return fmt.Sprint("row ", i) })
	l.OnSelect = func() { sel++ }
	clicked := make([]int, 20)
	for name, w := range map[string]Widget{"list": l, "buttons": tallButtons(clicked)} {
		r, _ := newTestRoot(t, 300, 300, w)
		now := time.Now()
		r.clock = func() time.Time { return now }
		f := &fingers{r: r}
		f.down_(1, 20, 250)
		for y := 230.0; y >= 50; y -= 20 {
			now = now.Add(10 * time.Millisecond)
			f.move(1, 20, y)
		}
		f.up(1, 20, 50)
		if r.touch.glide == nil {
			t.Fatal(name, ": no glide")
		}
		tapTouch(f, 2, 20, 100)
		if r.touch.glide != nil {
			t.Error(name, ": still gliding")
		}
		tapped := sel
		for _, n := range clicked {
			tapped += n
		}
		if tapped != 0 || r.buttons != 0 || r.capture != nil {
			t.Errorf("%s: the tap that stopped the glide acted %d times", name, tapped)
		}
		tapTouch(f, 3, 20, 100)
		for _, n := range clicked {
			tapped += n
		}
		if tapped+sel == 0 {
			t.Error(name, ": the next tap did nothing")
		}
		sel = 0
		clear(clicked)
	}
}

// Two taps of a finger are a double tap though they land some way apart,
// in a view that scrolls and in one that does not.
func TestTouchDoubleTap(t *testing.T) {
	for _, rows := range []int{100, 3} {
		act := 0
		l := NewList(rows, func(i int) string { return fmt.Sprint("row ", i) })
		l.OnActivate = func(int) { act++ }
		r, _ := newTestRoot(t, 300, 300, l)
		f := &fingers{r: r}
		tapTouch(f, 1, 50, 40)
		tapTouch(f, 2, 61, 46)
		if act != 1 {
			t.Errorf("%d rows: a double tap 12 px apart activated %d times", rows, act)
		}
		// The mouse's two clicks that far apart are two clicks.
		act = 0
		for _, x := range []float64{150, 162} {
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: 40})
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x, Y: 40})
		}
		if act != 0 {
			t.Errorf("%d rows: the mouse's clicks 12 px apart activated", rows)
		}
	}
}

// A tap whose finger jitters is a tap on a header or a tab that can be
// moved, not the start of a move.
func TestTouchJitterTapMovesNothing(t *testing.T) {
	tap := func(f *fingers, x, y float64) {
		f.down_(1, x, y)
		f.move(1, x+7, y)
		f.up(1, x+7, y)
	}
	t.Run("table header", func(t *testing.T) {
		tb := NewTable([]TableColumn{{Title: "a", Width: 100}, {Title: "b", Width: 100}}, 3,
			func(int, int) string { return "v" })
		tb.ReorderColumns = true
		sorted := 0
		tb.OnSort = func(int, bool) { sorted++ }
		r, _ := newTestRoot(t, 300, 300, tb)
		tap(&fingers{r: r}, 50, 10)
		if sorted != 1 {
			t.Errorf("sorted %d times", sorted)
		}
	})
	t.Run("tab bar", func(t *testing.T) {
		tb := NewTabBar()
		tb.Add("one tab")
		tb.Add("another")
		tb.Reorderable = true
		tb.OnDragOut = func(int) *Drag { return nil }
		r, _ := newTestRoot(t, 300, 100, Column(tb))
		f := &fingers{r: r}
		x, y := pointIn(tb, 0.1, 0.5)
		f.down_(1, x, y)
		f.move(1, x+7, y)
		if tb.dragging {
			t.Error("a jitter started to move the tab")
		}
		f.up(1, x+7, y)
	})
}

// A tab that can be dragged out of its bar is, by a finger that goes
// down from it, also when the bar scrolls.
func TestTouchDragsTabOutOfFullBar(t *testing.T) {
	tb := NewTabBar()
	for i := range 8 {
		tb.Add(fmt.Sprint("Document number ", i))
	}
	tb.Reorderable = true
	out := -1
	tb.OnDragOut = func(i int) *Drag { out = i; return &Drag{Label: "tab", Source: tb} }
	r, _ := newTestRoot(t, 300, 300, Column(tb))
	x, y := pointIn(tb, 0.07, 0.5) // the first tab's title
	f := &fingers{r: r}
	f.down_(1, x, y)
	for i := 1.0; i <= 10; i++ {
		f.move(1, x+i/2, y+i*10)
	}
	f.up(1, x+5, y+100)
	if out != 0 {
		t.Errorf("dragged out tab %d, scrolled %v", out, tb.scroll)
	}
}

// A finger that goes down outside an open menu closes it at once, over a
// page that scrolls too.
func TestTouchOutsideClosesMenu(t *testing.T) {
	d := NewDropdown([]string{"one", "two"}, 0, nil)
	sv := scrollPage(d)
	r, _ := newTestRoot(t, 300, 300, sv)
	f := &fingers{r: r}
	x, y := pointIn(d, 0.5, 0.5)
	tapTouch(f, 1, x, y)
	r.Layout()
	if len(r.layers) != 1 {
		t.Fatalf("%d layers", len(r.layers))
	}
	swipeTouch(f, 2, 250, 250, 250, 150)
	if len(r.layers) != 0 {
		t.Error("the menu stayed open")
	}
}

// No tooltip comes up under a finger whose press is held back.
func TestTouchHeldPressNoTooltip(t *testing.T) {
	sl := NewSlider(0, 100, 0, nil)
	sl.Tooltip = "tip"
	sv := scrollPage(sl)
	r, _ := newTestRoot(t, 300, 300, sv)
	f := &fingers{r: r}
	x, y := pointIn(sl, 0.5, 0.5)
	f.down_(1, x, y)
	r.runTimers(time.Now().Add(2 * time.Second))
	if r.tipLayer != nil {
		t.Error("a tooltip under the finger")
	}
}

// A swipe over a sidebar that scrolls, rested first or not, goes to no
// destination; nor does one over a TimePicker step it. A tap does.
func TestTouchSwipeChoosesNothing(t *testing.T) {
	for _, name := range []string{"sidebar", "time"} {
		t.Run(name, func(t *testing.T) {
			changed := 0
			var w Widget
			var at func() (x, y float64)
			var sv *ScrollView
			if name == "sidebar" {
				n := NewNavView()
				n.OnChange = func(int) { changed++ }
				for i := range 40 {
					n.AddItem(nil, fmt.Sprint("page ", i), NewLabel("x"))
				}
				w, sv = n, n.scroll
				at = func() (x, y float64) { return pointIn(n.dests[5], 0.5, 0.5) }
			} else {
				p := NewTimePicker(time.Date(2026, 1, 1, 10, 10, 0, 0, time.UTC), func(time.Time) { changed++ })
				sv = scrollPage(p)
				w = sv
				at = func() (x, y float64) {
					b := p.WindowRect()
					for i := b.W; i > 0; i-- {
						if p.arrowAt(gfx.Point{X: i, Y: 6}) != 0 && sv.s.barAt(gfx.Point{X: b.X + i, Y: b.Y + 6}) == 0 {
							return b.X + i, b.Y + 6
						}
					}
					t.Fatal("no arrow")
					return 0, 0
				}
			}
			r, _ := newTestRoot(t, 900, 300, w)
			now := time.Now()
			r.clock = func() time.Time { return now }
			f := &fingers{r: r}
			for id, rest := range []time.Duration{0, 300 * time.Millisecond} {
				x, y := at()
				f.down_(id, x, y)
				now = now.Add(rest)
				r.runTimers(now)
				for i := 1.0; i <= 10; i++ {
					f.move(id, x, y-10*i)
				}
				f.up(id, x, y-100)
				if changed != 0 || sv.s.off.Y < 50 {
					t.Errorf("rested %v: changed %d times, scrolled to %v", rest, changed, sv.s.off.Y)
				}
				r.stopGlide()
				sv.s.jump(gfx.Point{})
				r.Layout()
			}
			x, y := at()
			tapTouch(f, 9, x, y)
			if changed != 1 {
				t.Errorf("a tap changed it %d times", changed)
			}
		})
	}
}

// touchLog counts the presses it gets and how they end.
type touchLog struct {
	Base
	down, up, cancel int
}

func (*touchLog) Measure(c Constraints) Size { return c.Clamp(Size{W: 100, H: 60}) }
func (*touchLog) Paint(*Painter)             {}
func (w *touchLog) Event(e Event) bool {
	p, ok := e.(*PointerEvent)
	if !ok {
		return false
	}
	switch p.Kind {
	case PointerDown:
		w.down++
		return true
	case PointerUp:
		w.up++
		return true
	case PointerCancel:
		w.cancel++
	}
	return false
}

// A widget on a page of Tabs, or a spin arrow in a list's row, gets a
// resting finger's press though Tabs and List act on a press themselves.
func TestTouchRestInsideTabsAndRows(t *testing.T) {
	held := func(r *Root, x, y float64) {
		now := time.Now()
		r.clock = func() time.Time { return now }
		f := &fingers{r: r}
		f.down_(1, x, y)
		for range 20 {
			now = now.Add(100 * time.Millisecond)
			r.runTimers(now)
		}
		f.up(1, x, y)
	}
	t.Run("spin on a page", func(t *testing.T) {
		s := NewSpinBox(0, 100, 0, 1, nil)
		tabs := NewTabs()
		tabs.AddTab("a", Column(s))
		r, _ := newTestRoot(t, 300, 300, scrollPage(tabs))
		held(r, s.WindowRect().X+s.WindowRect().W-18, s.WindowRect().Y+6)
		if s.Value() < 5 {
			t.Errorf("held 2 s on the arrow: value %v", s.Value())
		}
	})
	t.Run("spin in a row", func(t *testing.T) {
		s := NewSpinBox(0, 100, 0, 1, nil)
		l := NewList(100, func(i int) string { return "row" })
		l.Row = func(i int, reuse Widget) Widget {
			if i == 1 {
				return s
			}
			return NewLabel("row")
		}
		r, _ := newTestRoot(t, 300, 300, l)
		b := s.WindowRect()
		x := b.X + b.W - 1
		for ; x > b.X && (s.arrowAt(gfx.Point{X: x - b.X, Y: 6}) == 0 || l.s.barAt(gfx.Point{X: x, Y: b.Y + 6}) != 0); x-- {
		}
		held(r, x, b.Y+6)
		if s.Value() < 5 {
			t.Errorf("held 2 s on the arrow: value %v", s.Value())
		}
	})
	t.Run("own widget on a page", func(t *testing.T) {
		w := &touchLog{}
		tabs := NewTabs()
		tabs.AddTab("a", Column(w))
		r, _ := newTestRoot(t, 300, 300, scrollPage(tabs))
		now := time.Now()
		r.clock = func() time.Time { return now }
		f := &fingers{r: r}
		x, y := pointIn(w, 0.2, 0.5)
		f.down_(1, x, y)
		now = now.Add(200 * time.Millisecond)
		r.runTimers(now)
		if w.down != 1 {
			t.Errorf("%d presses while the finger rests", w.down)
		}
		f.up(1, x, y)
		if w.down != 1 || w.up != 1 || w.cancel != 0 {
			t.Errorf("a tap: %d presses, %d releases, %d cancels", w.down, w.up, w.cancel)
		}
	})
}

// A list that a flick took to its end is still: the next tap picks. The
// glide used to go on there for a second or more, and took the tap.
func TestTouchTapAfterFlickToEnd(t *testing.T) {
	var items []string
	for i := range 30 {
		items = append(items, fmt.Sprint("item ", i))
	}
	flick := func(r *Root, x, y, dx, dy float64) *fingers {
		now := time.Now()
		r.clock = func() time.Time { return now }
		f := &fingers{r: r}
		f.down_(1, x, y)
		for i := 1.0; i <= 10; i++ {
			now = now.Add(8 * time.Millisecond)
			f.move(1, x+dx*i/10, y+dy*i/10)
		}
		f.up(1, x+dx, y+dy)
		if r.touch.glide == nil {
			t.Error("no glide")
		}
		for range 40 {
			now = now.Add(16 * time.Millisecond)
			r.runAnims(now)
		}
		if r.touch.glide != nil {
			t.Error("still gliding at the end")
		}
		return f
	}
	t.Run("drop-down", func(t *testing.T) {
		picked := -1
		d := NewDropdown(items, 0, func(i int) { picked = i })
		r, _ := newTestRoot(t, 300, 300, Column(d))
		d.open()
		r.Layout()
		m := r.layers[0].Widget.(*menu)
		x, y := pointIn(m, 0.5, 0.9)
		f := flick(r, x, y, 0, -200)
		if m.scroll != m.maxScroll() {
			t.Fatalf("scrolled to %v of %v", m.scroll, m.maxScroll())
		}
		tapTouch(f, 2, x, y-100)
		if picked < 0 {
			t.Error("the tap picked nothing")
		}
	})
	t.Run("suggestions", func(t *testing.T) {
		e := NewTextField("")
		e.Suggest = func(string, int) []Suggestion {
			var s []Suggestion
			for _, i := range items[:15] {
				s = append(s, Suggestion{Text: i})
			}
			return s
		}
		r, _ := newTestRoot(t, 300, 400, Column(e))
		e.Focus()
		r.Handle(window.TextEvent{Text: "i"})
		r.Layout()
		p := r.layers[0].Widget.(*suggestPopup)
		x, y := pointIn(p, 0.3, 0.9)
		f := flick(r, x, y, 0, -180)
		tapTouch(f, 2, x, y-100)
		if e.Text() == "i" {
			t.Error("the tap picked nothing")
		}
	})
	t.Run("tab bar", func(t *testing.T) {
		tb := NewTabBar()
		for i := range 5 {
			tb.Add(fmt.Sprint("Document number ", i))
		}
		picked := 0
		tb.OnSelect = func(int) { picked++ }
		r, _ := newTestRoot(t, 300, 100, Column(tb))
		x, y := pointIn(tb, 0.9, 0.5)
		f := flick(r, x, y, -200, 0)
		tapTouch(f, 2, x-150, y)
		if picked != 1 {
			t.Errorf("the tap picked %d times", picked)
		}
	})
}

// A tap that lands outside an open menu closes it, though the page under
// the menu was still gliding.
func TestTouchOutsideClosesMenuOverGlide(t *testing.T) {
	sv := scrollPage(NewLabel("x"))
	r, _ := newTestRoot(t, 300, 300, sv)
	now := time.Now()
	r.clock = func() time.Time { return now }
	f := &fingers{r: r}
	f.down_(1, 20, 250)
	for y := 230.0; y >= 50; y -= 20 {
		now = now.Add(10 * time.Millisecond)
		f.move(1, 20, y)
	}
	f.up(1, 20, 50)
	r.PopupMenu([]*MenuItem{{Label: "One"}}, gfx.Point{X: 10, Y: 10}, nil)
	r.Layout()
	if len(r.layers) != 1 || r.touch.glide == nil {
		t.Fatalf("%d layers, glide %v", len(r.layers), r.touch.glide != nil)
	}
	tapTouch(f, 2, 250, 250)
	if len(r.layers) != 0 || r.buttons != 0 {
		t.Error("the menu stayed open")
	}
}

// A tap that jitters down from a menu bar's title opens the menu and
// picks nothing in it.
func TestTouchJitterTapOpensMenu(t *testing.T) {
	picked := 0
	it := func(s string) *MenuItem { return &MenuItem{Label: s, Action: func() { picked++ }} }
	mb := NewMenuBar().AddMenu("File", it("New"), it("Open"))
	r, _ := newTestRoot(t, 300, 300, Column(mb))
	f := &fingers{r: r}
	b := mb.WindowRect()
	x, y := b.X+15, b.Y+b.H-1
	f.down_(1, x, y)
	r.Layout()
	f.move(1, x, y+9)
	f.up(1, x, y+9)
	if picked != 0 || len(r.layers) != 1 {
		t.Errorf("picked %d, %d menus", picked, len(r.layers))
	}
}

// menuOnPress opens a menu as it is pressed.
type menuOnPress struct{ touchLog }

func (w *menuOnPress) Event(e Event) bool {
	used := w.touchLog.Event(e)
	if p, ok := e.(*PointerEvent); ok && p.Kind == PointerDown {
		w.Root().PopupMenu([]*MenuItem{{Label: "One"}, {Label: "Two"}}, gfx.Point{X: 5, Y: 30}, nil)
	}
	return used
}

// A widget whose press opened a menu hears that the press is over when
// the release goes to the menu, by finger and by mouse.
func TestReleaseInMenuEndsPress(t *testing.T) {
	w := &menuOnPress{}
	r, _ := newTestRoot(t, 300, 300, Column(w))
	f := &fingers{r: r}
	f.down_(1, 20, 10)
	r.Layout()
	f.move(1, 20, 50)
	f.up(1, 20, 50)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 20, Y: 10})
	r.Layout()
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 20, Y: 50})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: 20, Y: 50})
	if w.down != 2 || w.up+w.cancel != 2 || len(r.layers) != 0 {
		t.Errorf("%d presses, %d releases, %d cancels, %d layers", w.down, w.up, w.cancel, len(r.layers))
	}
}
