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
	s.Push("two", f2) // the focus moves into f2, a text field
	k, m := pageBackKey(false)
	press(r, k, m)
	if s.Len() != 1 || n != 1 {
		t.Fatalf("back key %v+%v from a text field: len %d, OnBack %d", m, k, s.Len(), n)
	}
	press(r, k, m) // nothing to go back to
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
	k, m := pageBackKey(true) // Alt+Right is back when mirrored; Command+[ is not mirrored
	press(r, k, m)
	if s.Len() != 1 {
		t.Errorf("%v+%v did not go back right to left", m, k)
	}
}

// pageBackKey is the platform's PageStack back key, for a stack laid
// out right to left if rtl is set.
func pageBackKey(rtl bool) (window.Key, window.Mods) {
	switch {
	case macKeys:
		return window.KeyLeftBracket, window.ModSuper
	case rtl:
		return window.KeyRight, window.ModAlt
	}
	return window.KeyLeft, window.ModAlt
}

// TestPageStackBackKeyPlatforms checks the back key on both sides of
// macKeys (#57): Command+[ on macOS, where a text field takes
// Option+Left; Alt+Left elsewhere, mirrored right to left.
func TestPageStackBackKeyPlatforms(t *testing.T) {
	ltr := NewPageStack("one", NewLabel("1"))
	rtl := NewPageStack("one", NewLabel("1"))
	rtl.SetDirection(DirRTL)
	for _, c := range []struct {
		s    *PageStack
		mac  bool
		key  window.Key
		mods window.Mods
		want bool
	}{
		{ltr, true, window.KeyLeftBracket, window.ModSuper, true},
		{ltr, true, window.KeyLeftBracket, window.ModSuper | window.ModCapsLock, true},
		{rtl, true, window.KeyLeftBracket, window.ModSuper, true},
		{ltr, true, window.KeyLeft, window.ModAlt, false},
		{rtl, true, window.KeyRight, window.ModAlt, false},
		{ltr, true, window.KeyRightBracket, window.ModSuper, false},
		{ltr, true, window.KeyLeftBracket, window.ModSuper | window.ModShift, false},
		{ltr, false, window.KeyLeft, window.ModAlt, true},
		{ltr, false, window.KeyLeft, window.ModAlt | window.ModNumLock, true},
		{rtl, false, window.KeyRight, window.ModAlt, true},
		{rtl, false, window.KeyLeft, window.ModAlt, false},
		{ltr, false, window.KeyLeftBracket, window.ModSuper, false},
		{ltr, false, window.KeyLeftBracket, window.ModCtrl, false},
		{ltr, false, window.KeyLeft, window.ModAlt | window.ModShift, false},
	} {
		e := &KeyEvent{Key: c.key, Mods: c.mods, Pressed: true}
		if got := c.s.isBackKey(e, c.mac); got != c.want {
			t.Errorf("mac %v, rtl %v, %v+%v: back %v, want %v", c.mac, c.s == rtl, c.mods, c.key, got, c.want)
		}
	}
}
