package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// pageStackBackClick clicks s's back button.
func pageStackBackClick(r *Root, s *PageStack) {
	b := s.back.WindowRect()
	click(r, b.X+b.W/2, b.Y+b.H/2)
	r.Layout()
}

func TestPageStackPushPop(t *testing.T) {
	f0, f1 := NewTextField(""), NewTextField("")
	home := Column(NewLabel("home"), f0, f1) // f1 is not the first field
	s := NewPageStack("Settings", home)
	var backs []Widget
	s.OnBack = func(p Widget) { backs = append(backs, p) }
	r, _ := newTestRoot(t, 400, 300, s)
	if s.Len() != 1 || s.Top() != home || !s.back.Hidden() || s.title.Text() != "Settings" {
		t.Fatalf("start: len %d back hidden %v title %q", s.Len(), s.back.Hidden(), s.title.Text())
	}
	if s.Pop() != nil || s.PopTo(1) != nil || s.Len() != 1 {
		t.Fatal("popped the only page")
	}
	r.SetFocus(f1)
	f2 := NewTextField("")
	sub := Column(f2)
	s.Push("Network", sub)
	r.Layout()
	if s.Len() != 2 || s.Top() != sub || !home.Hidden() || s.back.Hidden() || s.title.Text() != "Network" {
		t.Fatalf("after push: len %d home hidden %v", s.Len(), home.Hidden())
	}
	if r.Focus() != f2 {
		t.Errorf("focus %T after push, want the new page's field", r.Focus())
	}
	if hr := s.header.Rect(); sub.Rect().Y != hr.H || hr.H <= 0 {
		t.Errorf("page at %v under a header %v", sub.Rect(), hr)
	}
	s.Push("again", sub) // already on the stack
	if s.Len() != 2 {
		t.Fatal("pushed a page twice")
	}
	pageStackBackClick(r, s)
	if s.Len() != 1 || home.Hidden() || sub.WidgetBase().Parent() != nil {
		t.Fatalf("after back: len %d", s.Len())
	}
	if len(backs) != 1 || backs[0] != sub {
		t.Errorf("OnBack got %v", backs)
	}
	if r.Focus() != f1 {
		t.Errorf("focus %T after back, want the field that had it", r.Focus())
	}
	// Programmatic pops do not call OnBack.
	a, b := NewLabel("a"), NewLabel("b")
	s.Push("A", a)
	s.Push("B", b)
	if got := s.PopTo(1); len(got) != 2 || got[0] != a || got[1] != b {
		t.Errorf("PopTo returned %v", got)
	}
	s.Push("A", a)
	if s.Pop() != a || len(backs) != 1 {
		t.Error("Pop")
	}
}

func TestPageStackKeysAndMouse(t *testing.T) {
	f1, f2 := NewTextField(""), NewTextField("")
	s := NewPageStack("one", f1)
	n := 0
	s.OnBack = func(Widget) { n++ }
	r, _ := newTestRoot(t, 400, 300, s)
	r.SetFocus(f1)
	s.Push("two", f2)
	press(r, window.KeyLeft, window.ModAlt)
	if s.Len() != 1 || n != 1 {
		t.Fatalf("Alt+Left: len %d, OnBack %d", s.Len(), n)
	}
	press(r, window.KeyLeft, window.ModAlt) // nothing to go back to
	if n != 1 {
		t.Error("went back from the first page")
	}
	s.Push("two", f2)
	r.Layout()
	p := f2.WindowRect()
	r.Handle(window.ButtonEvent{Button: window.ButtonBack, Pressed: true, X: p.X + 2, Y: p.Y + 2})
	r.Handle(window.ButtonEvent{Button: window.ButtonBack, Pressed: false, X: p.X + 2, Y: p.Y + 2})
	if s.Len() != 1 || n != 2 {
		t.Errorf("mouse back: len %d, OnBack %d", s.Len(), n)
	}
}

func TestPageStackFocusFallbackAndA11y(t *testing.T) {
	s := NewPageStack("Home", NewButton("go", nil))
	r, _ := newTestRoot(t, 400, 300, s)
	r.SetFocus(s.Top())
	s.Push("Details", NewLabel("nothing focusable"))
	r.Layout()
	if r.Focus() != s.back {
		t.Errorf("focus %T, want the back button", r.Focus())
	}
	tree := r.AccessTree("w")
	if findNode(tree, a11y.RoleGroup, "Details") == nil {
		t.Error("no group named by the top page")
	}
	if findNode(tree, a11y.RoleButton, "Back") == nil {
		t.Error("no Back button")
	}
	r.SetStrings(Strings{Back: "Zurück"})
	if findNode(r.AccessTree("w"), a11y.RoleButton, "Zurück") == nil {
		t.Error("back button not relabelled")
	}
	s.SetTitle(1, "More")
	if s.title.Text() != "More" || s.Title(1) != "More" {
		t.Error("SetTitle")
	}
	s.SetHeaderHidden(true)
	r.Layout()
	if !s.HeaderHidden() || s.Top().WidgetBase().Rect().Y != 0 {
		t.Error("hidden header still takes room")
	}
}

func TestPageStackRTL(t *testing.T) {
	s := NewPageStack("one", NewLabel("1"))
	s.SetDirection(DirRTL)
	r, _ := newTestRoot(t, 400, 300, s)
	s.Push("two", NewLabel("2"))
	r.Layout()
	if b := s.back.WindowRect(); b.X < 200 {
		t.Errorf("back button at %v in a right-to-left stack", b)
	}
	r.SetFocus(s.back)
	press(r, window.KeyRight, window.ModAlt) // Alt+Right is back when mirrored
	if s.Len() != 1 {
		t.Error("Alt+Right did not go back right to left")
	}
}
