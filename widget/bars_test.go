package widget

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/window"
)

func TestToolbarAndStatusBar(t *testing.T) {
	var clicks []string
	mk := func(name string) *Button {
		return NewIconButton(searchIcon, name, func() { clicks = append(clicks, name) })
	}
	a, b, c := mk("Find"), mk("Bold"), mk("Close")
	tb := NewToolbar(a, b, NewSpacer(), c)
	sb := NewStatusBar(NewLabel("Ln 1, Col 1"))
	sb.SetText("Saved")
	col := Column(tb, NewSpacer(), sb)
	col.Gap = 0
	r, _ := newTestRoot(t, 400, 200, col)
	r.Layout()

	if w := a.WidgetBase().Rect(); w.W != w.H {
		t.Errorf("icon button not square: %v", w)
	}
	if cr := c.WidgetBase().Rect(); cr.X+cr.W < 380 {
		t.Errorf("spacer did not push the last button to the end: %v", cr)
	}
	// Left and Right move focus along the toolbar, wrapping.
	a.Focus()
	press(r, window.KeyRight, 0)
	if r.Focus() != Widget(b) {
		t.Fatalf("Right: focus %T", r.Focus())
	}
	press(r, window.KeyRight, 0)
	press(r, window.KeyRight, 0)
	if r.Focus() != Widget(a) {
		t.Fatalf("Right should wrap to the first item")
	}
	press(r, window.KeyLeft, 0)
	if r.Focus() != Widget(c) {
		t.Fatalf("Left should wrap to the last item")
	}
	press(r, window.KeySpace, 0)
	if strings.Join(clicks, ",") != "Close" {
		t.Errorf("clicks %v", clicks)
	}

	if got, want := sb.Message().Theme().FontSize, r.Theme().FontSize-2; got != want {
		t.Errorf("status bar font size %v, want %v", got, want)
	}
	if !near(sb.Rect().Y+sb.Rect().H, 200) {
		t.Errorf("status bar not at the bottom: %v", sb.Rect())
	}
	tr := r.AccessTree("t")
	if find(tr, a11y.RoleToolBar, "") == nil {
		t.Errorf("no toolbar node:\n%s", dump(tr))
	}
	// The tooltip repeats the label, so it is not the description too:
	// screen readers would say it twice.
	if n := find(tr, a11y.RoleButton, "Bold"); n == nil || n.Description != "" {
		t.Errorf("icon button not named by its label once:\n%s", dump(tr))
	}
	if find(tr, a11y.RoleStatusBar, "Saved") == nil {
		t.Errorf("no status bar node:\n%s", dump(tr))
	}
	snapshot(t, r, "toolbar")
}

func TestSearchField(t *testing.T) {
	var got []string
	s := NewSearchField("Search notes", func(q string) { got = append(got, q) })
	s.Delay = 30 * time.Millisecond
	r, _ := newTestRoot(t, 300, 60, Padded(Pad(10), s))
	s.Focus()
	typeText(r, "ab")
	typeText(r, "c")
	if len(got) != 0 {
		t.Fatalf("OnSearch ran before the pause: %v", got)
	}
	time.Sleep(50 * time.Millisecond)
	r.Frame()
	if strings.Join(got, "|") != "abc" {
		t.Fatalf("after pause: %q", got)
	}
	// Enter with unchanged text does not repeat the search.
	press(r, window.KeyEnter, 0)
	if len(got) != 1 {
		t.Fatalf("Enter repeated the search: %q", got)
	}
	typeText(r, "d")
	press(r, window.KeyEnter, 0)
	if strings.Join(got, "|") != "abc|abcd" {
		t.Fatalf("Enter should search at once: %q", got)
	}
	time.Sleep(50 * time.Millisecond)
	r.Frame()
	if len(got) != 2 {
		t.Fatalf("pending timer not cancelled by Enter: %q", got)
	}
	r.Layout()
	snapshot(t, r, "search")
	// The clear button empties the field and searches at once.
	wr := s.WindowRect()
	click(r, wr.X+wr.W-wr.H/2, wr.Y+wr.H/2)
	if s.Text() != "" || got[len(got)-1] != "" {
		t.Fatalf("clear button: text %q, searches %q", s.Text(), got)
	}
	typeText(r, "x")
	press(r, window.KeyEscape, 0)
	if s.Text() != "" {
		t.Fatalf("Escape did not clear")
	}
	// Escape on an empty field falls through (to close a dialog, say).
	if s.Event(&KeyEvent{Key: window.KeyEscape, Pressed: true}) {
		t.Errorf("Escape on an empty field was used")
	}
	// The text starts after the magnifying glass.
	if x, _ := s.textOrigin(); x < 16 {
		t.Errorf("text origin %v overlaps the icon", x)
	}
}

func TestToast(t *testing.T) {
	body := NewLabel("content")
	r, _ := newTestRoot(t, 500, 300, body)
	var undone, closed int
	closeIt := r.ShowToast(Toast{Text: "Note deleted", Action: "Undo",
		OnAction: func() { undone++ }, OnClose: func() { closed++ }, Duration: -1})
	r.ShowToast(Toast{Text: "Saved", Icon: searchIcon, Duration: 30 * time.Millisecond})
	r.Layout()
	ls := r.Layers()
	if len(ls) != 1 || !ls[0].Overlay {
		t.Fatalf("want one overlay layer, got %d", len(ls))
	}
	st := ls[0].Widget.WidgetBase()
	if len(st.Children()) != 2 {
		t.Fatalf("want 2 toasts, got %d", len(st.Children()))
	}
	sr := st.WindowRect()
	if sr.Y+sr.H != 300-16 || absf(sr.X+sr.W/2-250) > 1 {
		t.Errorf("toasts not at the bottom centre: %v", sr)
	}
	snapshot(t, r, "toast")
	tr := r.AccessTree("t")
	if find(tr, a11y.RoleAlert, "Note deleted") == nil {
		t.Errorf("no alert node:\n%s", dump(tr))
	}
	// Tab stays in the content: the overlay is not a focus scope.
	if r.focusScope() != r.Content() {
		t.Errorf("toast layer took the focus scope")
	}
	time.Sleep(50 * time.Millisecond)
	r.Frame()
	if n := len(st.Children()); n != 1 {
		t.Fatalf("timed toast still shown: %d", n)
	}
	// Click Undo.
	var undo *Button
	Walk(r.Layers()[0].Widget, func(w Widget) bool {
		if b, ok := w.(*Button); ok && b.Text() == "Undo" {
			undo = b
		}
		return true
	})
	r.Layout()
	ur := undo.WindowRect()
	click(r, ur.X+ur.W/2, ur.Y+ur.H/2)
	if undone != 1 || closed != 1 {
		t.Fatalf("undo %d, closed %d", undone, closed)
	}
	if len(r.Layers()) != 0 {
		t.Fatalf("layer not popped after the last toast")
	}
	closeIt() // closing again is harmless
	if closed != 1 {
		t.Errorf("OnClose ran twice")
	}
}

func TestToastPausesWhileHovered(t *testing.T) {
	r, _ := newTestRoot(t, 500, 300, NewLabel("x"))
	r.ShowToast(Toast{Text: "Hover me", Duration: 40 * time.Millisecond, NoClose: true})
	r.Layout()
	l := r.Layers()[0]
	wr := l.Widget.WidgetBase().WindowRect()
	move(r, wr.X+wr.W/2, wr.Y+wr.H/2)
	time.Sleep(60 * time.Millisecond)
	r.Frame()
	if len(r.Layers()) != 1 {
		t.Fatalf("toast closed while hovered")
	}
	move(r, 5, 5)
	time.Sleep(1100 * time.Millisecond) // a resumed toast keeps at least a second
	r.Frame()
	if len(r.Layers()) != 0 {
		t.Fatalf("toast not closed after the pointer left")
	}
}

func TestExpander(t *testing.T) {
	content := NewLabel("hidden stuff")
	x := NewExpander("Tags", content)
	var toggles []bool
	x.OnToggle = func(open bool) { toggles = append(toggles, open) }
	count := NewLabel("3")
	x.SetTrailing(count)
	r, _ := newTestRoot(t, 300, 200, Column(x, NewSpacer()))
	if !content.Hidden() || x.Expanded() {
		t.Fatal("expander should start closed")
	}
	closedH := x.Rect().H
	hr := x.header.WindowRect()
	click(r, hr.X+hr.W/3, hr.Y+hr.H/2)
	r.Layout()
	if !x.Expanded() || content.Hidden() || x.Rect().H <= closedH {
		t.Fatalf("click did not open: expanded %v, h %v", x.Expanded(), x.Rect().H)
	}
	if cr := count.WindowRect(); cr.X+cr.W < hr.X+hr.W-20 {
		t.Errorf("trailing widget not at the right: %v in %v", cr, hr)
	}
	snapshot(t, r, "expander")
	x.header.Focus()
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0) // already closed: no second toggle
	press(r, window.KeySpace, 0)
	if got := toggles; len(got) != 3 || !got[0] || got[1] || !got[2] {
		t.Fatalf("toggles %v", got)
	}
	tr := r.AccessTree("t")
	n := find(tr, a11y.RoleButton, "Tags")
	if n == nil || n.States&a11y.Expanded == 0 {
		t.Fatalf("header node:\n%s", dump(tr))
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.DoAction, Action: a11y.Collapse})
	if x.Expanded() {
		t.Errorf("Collapse action did not close")
	}
	x.SetExpanded(true) // no OnToggle
	if len(toggles) != 4 {
		t.Errorf("SetExpanded should not call OnToggle: %v", toggles)
	}
}

func TestIconHelpers(t *testing.T) {
	iv := NewIconView(searchIcon, 0)
	r, _ := newTestRoot(t, 300, 200, Column(iv))
	if s := iv.Rect(); s.H != r.Theme().FontSize+2 {
		t.Errorf("icon view default size %v", s)
	}
}
