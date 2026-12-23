package widget

import (
	"regexp"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
	"git.radon.win/radon/radgo/radui/window"
)

// fakeTerm is a widget registered through termhook.FindTargets, as
// package widget/terminal registers its views.
type fakeTerm struct {
	Base
	text       string
	sa, sb     int
	marked     *regexp.Regexp
	cur        [2]int
	hook       func()
	sendsF     bool
	sawPrimary int
}

func (f *fakeTerm) Measure(c Constraints) Size { return Size{W: c.MaxW, H: c.MaxH} }
func (f *fakeTerm) Event(e Event) bool {
	// Like a terminal, take every Primary key but Primary+Shift+F.
	if k, ok := e.(*KeyEvent); ok && k.Pressed && f.sendsF && k.Mods.Has(window.ModPrimary) &&
		!k.Shortcut(window.ModPrimary|window.ModShift, window.KeyF) {
		f.sawPrimary++
		return true // the program gets it
	}
	return false
}

type fakeTermFind struct{ f *fakeTerm }

func (t fakeTermFind) Lines(from int, f func(int, []byte) bool) { stringLines(t.f.text, from, f) }
func (t fakeTermFind) Length() int                              { return len(t.f.text) }
func (t fakeTermFind) Text(a, b int) string                     { return t.f.text[a:b] }
func (t fakeTermFind) Selection() (int, int)                    { return t.f.sa, t.f.sb }
func (t fakeTermFind) Show(s, e int)                            { t.f.sa, t.f.sb = s, e }
func (t fakeTermFind) Mark(re *regexp.Regexp, cur [2]int)       { t.f.marked, t.f.cur = re, cur }
func (t fakeTermFind) Watch(f func()) func()                    { t.f.hook = f; return func() { t.f.hook = nil } }
func (t fakeTermFind) Widget() any                              { return t.f }
func (t fakeTermFind) SendsPrimaryF() bool                      { return t.f.sendsF }

func registerFakeTerm(t *testing.T) {
	old := termhook.FindTargets
	termhook.FindTargets = append(termhook.FindTargets[:len(old):len(old)], func(w any) (termhook.FindTarget, bool) {
		if f, ok := w.(*fakeTerm); ok {
			return fakeTermFind{f}, true
		}
		return nil, false
	})
	t.Cleanup(func() { termhook.FindTargets = old })
}

// TestFindBarHookTarget drives a FindBar over a target registered
// through termhook: count, next, previous, marks, live refresh, and no
// replacement field (radgo #43).
func TestFindBarHookTarget(t *testing.T) {
	registerFakeTerm(t)
	ft := &fakeTerm{text: "error one\nok\nerror two\nError three"}
	ft.SetFocusable(true)
	f := NewFindBar(ft, nil)
	r, _ := newTestRoot(t, 600, 300, f)
	r.Frame()
	ft.Focus()
	f.OpenReplace()
	if !f.replRow.Hidden() {
		t.Fatal("a read-only target got a replacement field")
	}
	f.SetQuery("error")
	if cur, n := f.Matches(); cur != 1 || n != 3 {
		t.Fatalf("matches %d of %d", cur, n)
	}
	if ft.sa != 0 || ft.sb != 5 || ft.marked == nil || ft.cur != [2]int{0, 5} {
		t.Fatalf("first match: sel [%d,%d) marked %v cur %v", ft.sa, ft.sb, ft.marked, ft.cur)
	}
	f.Next()
	if ft.sa != 13 || ft.sb != 18 {
		t.Fatalf("second match at [%d,%d)", ft.sa, ft.sb)
	}
	f.Previous()
	f.Previous() // wraps to the last
	if want := strings.LastIndex(ft.text, "Error"); ft.sa != want {
		t.Fatalf("wrapped to %d, want %d", ft.sa, want)
	}
	if n := f.ReplaceAll(); n != 0 || !strings.HasPrefix(ft.text, "error one") {
		t.Fatal("replaced in a read-only target")
	}
	// New text arrives: the bar recounts after its delay.
	ft.text += "\nerror four"
	if ft.hook == nil {
		t.Fatal("bar is not watching the target")
	}
	ft.hook()
	f.refresh()
	if _, n := f.Matches(); n != 4 {
		t.Fatalf("after new text: %d matches", n)
	}
	f.Close()
	if ft.marked != nil || ft.hook != nil {
		t.Fatal("marks or watch left after Close")
	}
}

// TestFindBarHookShiftF checks that a target that sends Primary+F to a
// program opens the bar on Primary+Shift+F, and that one that does not
// keeps Primary+Shift+F free.
func TestFindBarHookShiftF(t *testing.T) {
	registerFakeTerm(t)
	for _, sends := range []bool{true, false} {
		ft := &fakeTerm{text: "abc", sendsF: sends}
		ft.SetFocusable(true)
		f := NewFindBar(ft, nil)
		r, _ := newTestRoot(t, 600, 300, f)
		r.Frame()
		ft.Focus()
		press(r, window.KeyF, window.ModPrimary)
		if sends && (f.IsOpen() || ft.sawPrimary != 1) {
			t.Fatalf("Primary+F: open %v, program saw %d", f.IsOpen(), ft.sawPrimary)
		}
		if !sends && !f.IsOpen() {
			t.Fatal("Primary+F did not open the bar")
		}
		f.Close()
		ft.Focus()
		press(r, window.KeyF, window.ModPrimary|window.ModShift)
		if f.IsOpen() != sends {
			t.Fatalf("sends %v: Primary+Shift+F open = %v", sends, f.IsOpen())
		}
	}
}

// scrollOwner is a widget that uses the hook scroll bar.
type scrollOwner struct {
	Base
	bar   termhook.ScrollBar
	moved int
}

func (s *scrollOwner) Measure(c Constraints) Size { return Size{W: c.MaxW, H: c.MaxH} }
func (s *scrollOwner) Paint(p *Painter)           { s.bar.Paint(p) }
func (s *scrollOwner) Event(e Event) bool         { return s.bar.Event(e) }

// TestHookScrollBar checks the scroll bar wrapper: sizes clamp the
// offset, the wheel scrolls, the bar paints, and a drag on the thumb
// moves the offset as on every radui scroll bar.
func TestHookScrollBar(t *testing.T) {
	o := &scrollOwner{}
	o.bar = termhook.NewScrollBar(o.WidgetBase())
	o.bar.OnScroll(func() { o.moved++ })
	r, host := newTestRoot(t, 300, 200, o)
	now := animTestClock(r)
	r.Frame()
	o.bar.SetSizes(1000, 200)
	if o.bar.Max() != 800 || o.bar.Offset() != 0 {
		t.Fatalf("max %v offset %v", o.bar.Max(), o.bar.Offset())
	}
	if !o.bar.SetOffset(5000) || o.bar.Offset() != 800 || o.moved != 1 {
		t.Fatalf("SetOffset clamps: %v, moved %d", o.bar.Offset(), o.moved)
	}
	o.bar.SetOffset(0)
	if !o.bar.ScrollBy(100, false) || o.bar.Offset() != 100 {
		t.Fatalf("ScrollBy: %v", o.bar.Offset())
	}
	// Shrinking the content clamps.
	o.bar.SetSizes(250, 200)
	if o.bar.Offset() != 50 {
		t.Fatalf("clamped to %v", o.bar.Offset())
	}
	o.bar.SetSizes(1000, 200)
	o.bar.SetOffset(0)
	// The wheel glides; the fake clock lets it settle.
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 1})
	for i := 0; i < 60 && o.bar.Offset() < 48; i++ {
		*now = now.Add(16 * time.Millisecond)
		r.Frame()
	}
	if o.bar.Offset() != 48 {
		t.Fatalf("wheel moved to %v, want 48", o.bar.Offset())
	}
	// The bar shows at the right edge and drags.
	// SetOffset during a glide ends the glide there.
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 2})
	*now = now.Add(16 * time.Millisecond)
	r.Frame()
	o.bar.SetOffset(10)
	for range 30 {
		*now = now.Add(16 * time.Millisecond)
		r.Frame()
	}
	if o.bar.Offset() != 10 {
		t.Fatalf("glide pulled SetOffset(10) to %v", o.bar.Offset())
	}
	if !o.bar.Over(296, 10) || o.bar.Over(100, 10) {
		t.Fatal("Over")
	}
	fb := host.Framebuffer()
	r.Paint(fb)
	bg := fb.At(100, 100)
	found := false
	for y := 0; y < 200; y++ {
		if c := fb.At(296, y); c != bg {
			found = true
			break
		}
	}
	if !found {
		t.Fatal("no scroll bar painted at the right edge")
	}
	o.bar.SetOffset(0)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 296, Y: 10})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 296, Y: 10})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: 296, Y: 60})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 296, Y: 60})
	if o.bar.Offset() <= 0 {
		t.Fatal("dragging the thumb did not scroll")
	}
}
