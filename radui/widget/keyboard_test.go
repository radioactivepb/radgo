package widget

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Keyboard navigation and focus order, driven by synthetic key events.

func keyDown(r *Root, k window.Key, mods window.Mods, repeat bool) {
	r.Handle(window.KeyEvent{Key: k, Pressed: true, Repeat: repeat, Mods: mods})
}

// Tab skips widgets with no area, such as the pane of a split view
// dragged shut.
func TestTabSkipsZeroSize(t *testing.T) {
	a, b, c := NewButton("A", nil), NewButton("B", nil), NewButton("C", nil)
	split := NewSplitView(Horizontal, Column(b), Column(c))
	split.MinFirst = 0
	split.SetRatio(0)
	split.Grow = 1
	r, _ := newTestRoot(t, 400, 200, Column(a, split).WithAlign(AlignStart))
	r.Layout()
	if w := split.first.WidgetBase().Rect().W; w != 0 {
		t.Fatalf("first pane not collapsed: %v", split.first.WidgetBase().Rect())
	}
	var got []Widget
	for i := 0; i < 3; i++ {
		press(r, window.KeyTab, 0)
		got = append(got, r.Focus())
	}
	for _, w := range got {
		if w == b {
			t.Fatalf("Tab focused a button in a collapsed pane")
		}
	}
	if got[0] != a {
		t.Errorf("first Tab focused %T, want A", got[0])
	}
}

// A radio group is one Tab stop: the checked radio (the first when none
// is), and the arrows move within it.
func TestTabRadioGroupOneStop(t *testing.T) {
	g := NewRadioGroup(nil)
	r1, r2, r3 := g.NewRadio("One"), g.NewRadio("Two"), g.NewRadio("Three")
	before, after := NewButton("Before", nil), NewButton("After", nil)
	r, _ := newTestRoot(t, 300, 300, Column(before, r1, r2, r3, after).WithAlign(AlignStart))
	tab := func(back bool) Widget {
		m := window.Mods(0)
		if back {
			m = window.ModShift
		}
		press(r, window.KeyTab, m)
		return r.Focus()
	}
	if tab(false) != before || tab(false) != r1 || tab(false) != after {
		t.Fatal("Tab did not treat the unchecked group as one stop at its first radio")
	}
	g.Select(2)
	if tab(true) != r3 {
		t.Fatalf("Shift+Tab into the group focused %v, want the checked radio", r.Focus())
	}
	press(r, window.KeyUp, 0)
	if r.Focus() != r2 || g.Selected() != 1 {
		t.Fatalf("Up: focus %v selected %d", r.Focus(), g.Selected())
	}
	if tab(true) != before {
		t.Errorf("Shift+Tab out of the group focused %v", r.Focus())
	}
}

// The arrows skip a radio that cannot be focused because a container
// holding it is hidden.
func TestRadioArrowsSkipHidden(t *testing.T) {
	g := NewRadioGroup(nil)
	r1, r2, r3 := g.NewRadio("One"), g.NewRadio("Two"), g.NewRadio("Three")
	box := Column(r2)
	r, _ := newTestRoot(t, 300, 300, Column(r1, box, r3).WithAlign(AlignStart))
	box.SetHidden(true)
	r.Layout()
	r1.Focus()
	press(r, window.KeyDown, 0)
	if r.Focus() != r3 || g.Selected() != 2 {
		t.Errorf("Down went to %v (selected %d), want the third radio", r.Focus(), g.Selected())
	}
	// Ctrl+arrows are the application's.
	press(r, window.KeyUp, window.ModCtrl)
	if g.Selected() != 2 {
		t.Errorf("Ctrl+Up moved the selection to %d", g.Selected())
	}
}

// A modal layer keeps keys and typing from the widget below it that had
// focus, Tab stays inside it, and closing it gives the focus back.
func TestModalLayerTrapsKeys(t *testing.T) {
	field := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, Column(field, NewButton("Below", nil)))
	field.Focus()
	ok := NewButton("OK", nil)
	l := &Layer{Widget: Column(NewLabel("Modal"), ok), Center: true, Modal: true}
	r.Push(l)
	typeText(r, "x")
	press(r, window.KeyBackspace, 0)
	if field.Text() != "" {
		t.Errorf("typing reached the field under a modal layer: %q", field.Text())
	}
	for i := 0; i < 3; i++ {
		press(r, window.KeyTab, 0)
		if r.Focus() != ok {
			t.Fatalf("Tab %d left the modal layer: %T", i, r.Focus())
		}
	}
	r.Pop(l)
	if r.Focus() != field {
		t.Errorf("focus after the modal layer closed: %T, want the field", r.Focus())
	}
	typeText(r, "y")
	if field.Text() != "y" {
		t.Errorf("field text %q", field.Text())
	}
}

// A non-modal layer that took the focus gives it back when popped.
func TestLayerPopReturnsFocus(t *testing.T) {
	a := NewButton("A", nil)
	r, _ := newTestRoot(t, 400, 300, Column(a, NewButton("B", nil)))
	a.Focus()
	in := NewButton("In layer", nil)
	l := &Layer{Widget: in, Pos: gfx.Point{X: 100, Y: 100}, Dismiss: func() {}}
	r.Push(l)
	press(r, window.KeyTab, 0)
	if r.Focus() != in {
		t.Fatalf("Tab did not enter the layer: %T", r.Focus())
	}
	r.Pop(l)
	if r.Focus() != a {
		t.Errorf("focus after Pop: %v, want A", r.Focus())
	}
}

// Escape skips overlay layers (toasts, tool panels) and never reaches a
// layer below a modal one.
func TestEscapeLayers(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewButton("A", nil))
	var dismissed []string
	under := &Layer{Widget: NewLabel("under"), Pos: gfx.Point{X: 10, Y: 10}, Dismiss: func() { dismissed = append(dismissed, "under") }}
	over := &Layer{Widget: NewLabel("overlay"), Pos: gfx.Point{X: 200, Y: 10}, Overlay: true, Dismiss: func() { dismissed = append(dismissed, "overlay") }}
	r.Push(under)
	r.Push(over)
	press(r, window.KeyEscape, 0)
	if len(dismissed) != 1 || dismissed[0] != "under" {
		t.Fatalf("Escape dismissed %v, want the layer under the overlay", dismissed)
	}
	dismissed = nil
	modal := &Layer{Widget: NewLabel("modal"), Center: true, Modal: true}
	r.Push(modal)
	press(r, window.KeyEscape, 0)
	if len(dismissed) != 0 {
		t.Errorf("Escape over a modal layer without Dismiss dismissed %v below it", dismissed)
	}
}

// Ctrl+Tab from a field inside a page switches pages and keeps the
// keyboard in the Tabs, so the next Ctrl+Tab works too.
func TestTabsCtrlTabKeepsFocus(t *testing.T) {
	f1, f2, f3 := NewTextField(""), NewTextField(""), NewTextField("")
	tabs := NewTabs().AddTab("One", f1).AddTab("Two", f2).AddTab("Three", f3)
	tabs.Grow = 1
	r, _ := newTestRoot(t, 400, 300, Column(tabs))
	f1.Focus()
	press(r, window.KeyTab, window.ModCtrl)
	if tabs.Selected() != 1 {
		t.Fatalf("Ctrl+Tab: page %d", tabs.Selected())
	}
	if r.Focus() == nil {
		t.Fatal("focus lost after the page with it was hidden")
	}
	r.Layout()
	press(r, window.KeyTab, window.ModCtrl)
	if tabs.Selected() != 2 {
		t.Errorf("second Ctrl+Tab: page %d", tabs.Selected())
	}
}

// Widgets whose keys take no Ctrl leave Ctrl+Page Down and Up to the
// Tabs around them.
func TestModifiedKeysReachTabs(t *testing.T) {
	for _, tc := range []struct {
		name string
		w    func() (Widget, Widget) // the page, the widget to focus
	}{
		{"Slider", func() (Widget, Widget) { s := NewSlider(0, 100, 50, nil); return s, s }},
		{"Calendar", func() (Widget, Widget) {
			c := NewCalendar(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC), nil)
			return c, c
		}},
		{"List", func() (Widget, Widget) { l := NewList(40, nil); return l, l }},
		{"SpinBox", func() (Widget, Widget) { s := NewSpinBox(0, 100, 5, 1, nil); return s, s.field }},
		{"SplitView", func() (Widget, Widget) {
			s := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
			return s, s.handle
		}},
		{"ColorPicker", func() (Widget, Widget) { p := NewColorPicker(gfx.RGB(200, 20, 20), nil); return p, p.hue }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page, focus := tc.w()
			tabs := NewTabs().AddTab("One", page).AddTab("Two", NewLabel("two"))
			tabs.Grow = 1
			r, _ := newTestRoot(t, 500, 400, Column(tabs))
			focus.WidgetBase().Focus()
			if r.Focus() != focus {
				t.Fatal("could not focus")
			}
			press(r, window.KeyPageDown, window.ModCtrl)
			if tabs.Selected() != 1 {
				t.Errorf("Ctrl+Page Down in a %s did not switch pages", tc.name)
			}
		})
	}
}

// Focusing a widget inside a scroll view nested in another scrolls both.
func TestNestedScrollFocusReveal(t *testing.T) {
	field := NewTextField("")
	var inner []Widget
	for i := 0; i < 30; i++ {
		inner = append(inner, NewLabel("inner"))
	}
	inner = append(inner, field)
	in := WithSize(NewScrollView(Column(inner...)), 0, 150)
	var outer []Widget
	for i := 0; i < 30; i++ {
		outer = append(outer, NewLabel("outer"))
	}
	outer = append(outer, in)
	out := NewScrollView(Column(outer...))
	out.Grow = 1
	r, _ := newTestRoot(t, 300, 200, Column(out))
	field.Focus()
	r.Layout()
	fr, wr := field.WindowRect(), r.windowRect()
	if fr.Intersect(wr).Empty() {
		t.Errorf("focused field off screen at %v (window %v)", fr, wr)
	}
}

// Keys that arrive before the next frame after a menu opens go to the
// menu: open a dropdown with Space, then Down and Enter pick an option.
func TestMenuKeysBeforeFrame(t *testing.T) {
	got := -1
	d := NewDropdown([]string{"a", "b", "c"}, 0, func(i int) { got = i })
	r, _ := newTestRoot(t, 300, 300, Column(d).WithAlign(AlignStart))
	d.Focus()
	press(r, window.KeySpace, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyEnter, 0)
	if got != 1 {
		t.Errorf("picked %d, want 1", got)
	}
	if len(r.Layers()) != 0 {
		t.Errorf("%d layers left open", len(r.Layers()))
	}
	if r.Focus() != d {
		t.Errorf("focus %T, want the dropdown", r.Focus())
	}
}

// Holding Space on an expander's header toggles it once.
func TestExpanderSpaceRepeat(t *testing.T) {
	x := NewExpander("More", NewLabel("content"))
	r, _ := newTestRoot(t, 300, 300, Column(x))
	x.header.Focus()
	keyDown(r, window.KeySpace, 0, false)
	for i := 0; i < 5; i++ {
		keyDown(r, window.KeySpace, 0, true)
	}
	r.Handle(window.KeyEvent{Key: window.KeySpace})
	if !x.Expanded() {
		t.Error("held Space left the expander closed")
	}
}

// The swatch cursor stays valid when the swatches are replaced by
// fewer.
func TestSwatchCursorAfterSetSwatches(t *testing.T) {
	p := NewColorPicker(gfx.RGB(0, 0, 0), nil)
	cs := make([]gfx.Color, 10)
	for i := range cs {
		cs[i] = gfx.RGB(uint8(i*20), 0, 0)
	}
	p.SetSwatches(cs)
	r, _ := newTestRoot(t, 400, 500, Column(p))
	p.swatches.Focus()
	for i := 0; i < 9; i++ {
		press(r, window.KeyRight, 0)
	}
	p.SetSwatches(cs[:2])
	r.Layout()
	press(r, window.KeyEnter, 0)
	if c := p.Color(); c != cs[1] {
		t.Errorf("Enter picked %v, want the last swatch %v", c, cs[1])
	}
}

// Left and Right in a menu opened from a menu bar move to the
// neighbouring menus.
func TestMenuBarArrowsSwitchMenus(t *testing.T) {
	ran := ""
	bar := NewMenuBar().
		AddMenu("File", &MenuItem{Label: "Open", Action: func() { ran = "open" }}).
		AddMenu("Edit", &MenuItem{Label: "Copy", Action: func() { ran = "copy" }},
			&MenuItem{Label: "More", Submenu: []*MenuItem{{Label: "Deep", Action: func() { ran = "deep" }}}}).
		AddMenu("View", &MenuItem{Label: "Zoom", Action: func() { ran = "zoom" }})
	field := NewTextField("")
	r, _ := newTestRoot(t, 400, 300, Column(bar, field))
	field.Focus()
	click(r, bar.x[0]+5, 10)
	if bar.open != 0 {
		t.Fatal("File did not open")
	}
	press(r, window.KeyRight, 0)
	if bar.open != 1 {
		t.Fatalf("Right: open menu %d, want Edit", bar.open)
	}
	press(r, window.KeyDown, 0) // More
	press(r, window.KeyRight, 0)
	if bar.open != 1 {
		t.Fatalf("Right on a submenu item switched menus")
	}
	press(r, window.KeyRight, 0) // inside the submenu: on to View
	if bar.open != 2 {
		t.Fatalf("Right in a submenu: open menu %d, want View", bar.open)
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	if bar.open != 0 {
		t.Fatalf("Left twice: open menu %d, want File", bar.open)
	}
	press(r, window.KeyLeft, 0) // wraps
	press(r, window.KeyEnter, 0)
	if ran != "zoom" {
		t.Errorf("ran %q, want zoom", ran)
	}
	if r.Focus() != field {
		t.Errorf("focus after the menu %T, want the field", r.Focus())
	}
}

// Disabling the focused widget, or a container around it, moves the
// focus to the nearest ancestor that can take it (here the Tabs), or
// clears it when there is none; enabling it again does not give the
// focus back.
func TestDisableMovesFocus(t *testing.T) {
	field := NewTextField("")
	page := Column(field)
	tabs := NewTabs().AddTab("One", page)
	tabs.Grow = 1
	r, _ := newTestRoot(t, 400, 300, Column(tabs))

	field.Focus()
	field.SetDisabled(true)
	if r.Focus() != tabs {
		t.Fatalf("after disabling the field, focus is %T, want the Tabs", r.Focus())
	}
	if field.Focused() {
		t.Error("disabled field still reports Focused")
	}
	field.SetDisabled(false)
	if r.Focus() != tabs {
		t.Errorf("enabling the field moved the focus to %T", r.Focus())
	}

	field.Focus()
	page.SetDisabled(true)
	if r.Focus() != tabs {
		t.Errorf("after disabling the page, focus is %T, want the Tabs", r.Focus())
	}
	page.SetDisabled(false)

	field.Focus()
	tabs.SetDisabled(true)
	if r.Focus() != nil {
		t.Errorf("after disabling the Tabs, focus is %T, want none", r.Focus())
	}
	typeText(r, "x")
	if field.Text() != "" {
		t.Errorf("typing reached the disabled field: %q", field.Text())
	}
}

// Disabling a widget while a pointer press is held on it cancels the
// press: it is no longer pressed and the release does not click it.
func TestDisableCancelsPress(t *testing.T) {
	clicks := 0
	b := NewButton("Press", func() { clicks++ })
	r, _ := newTestRoot(t, 400, 300, Column(b))
	br := b.WindowRect()
	x, y := br.X+br.W/2, br.Y+br.H/2
	down(r, x, y)
	if !b.Pressed() {
		t.Fatal("the button is not pressed")
	}
	b.SetDisabled(true)
	if b.Pressed() {
		t.Error("the disabled button is still pressed")
	}
	b.SetDisabled(false)
	up(r, x, y)
	if clicks != 0 {
		t.Errorf("the release after disabling clicked the button %d times", clicks)
	}
}
