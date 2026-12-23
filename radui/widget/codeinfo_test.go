package widget

import (
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// codeClock gives r a clock the test moves.
func codeClock(r *Root) func(time.Duration) {
	now := time.Now()
	r.clock = func() time.Time { return now }
	return func(d time.Duration) {
		now = now.Add(d)
		r.Frame()
	}
}

// at returns the window point over the middle of the character at off.
func codeAt(c *CodeEditor, off int) (float64, float64) {
	rc := c.OffsetRect(off)
	return rc.X + rc.W/2, rc.Y + rc.H/2
}

func TestCodeEditorOffsetAtRect(t *testing.T) {
	c, _, _ := newTestCode(t, "alpha beta\n\tsecond 日本")
	for _, off := range []int{0, 3, 6, 11, 12, 19, 22} {
		rc := c.OffsetRect(off)
		if rc.W <= 0 || rc.H != c.lineH() {
			t.Errorf("OffsetRect(%d) = %v", off, rc)
		}
		wr := c.WindowRect()
		p := gfx.Point{X: rc.X - wr.X + 1, Y: rc.Y - wr.Y + rc.H/2}
		if got := c.OffsetAt(p); got != off {
			t.Errorf("OffsetAt(left edge of %d) = %d", off, got)
		}
	}
	if a, b := c.OffsetRect(12), c.OffsetRect(13); b.X <= a.X+a.W-1 || a.Y != b.Y {
		t.Errorf("tab then s: %v %v", a, b)
	}
	if a, b := c.OffsetRect(0), c.OffsetRect(11); b.Y != a.Y+c.lineH() {
		t.Errorf("second line: %v %v", a, b)
	}
}

func TestCodeEditorOnRest(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta\nx")
	tick := codeClock(r)
	var rests []int
	c.OnRest = func(off int) { rests = append(rests, off) }
	x, y := codeAt(c, 7)
	move(r, x, y)
	tick(300 * time.Millisecond)
	if len(rests) != 0 {
		t.Fatalf("OnRest too early: %v", rests)
	}
	tick(400 * time.Millisecond)
	if !slices.Equal(rests, []int{7}) {
		t.Fatalf("rests %v, want [7]", rests)
	}
	// Past the end of a line, over the gutter, and with a button held:
	// nothing.
	rc := c.OffsetRect(1)
	for _, p := range [][2]float64{{rc.X + 200, rc.Y + rc.H*1.5}, {c.WindowRect().X + 1, y}} {
		move(r, p[0], p[1])
		tick(time.Second)
	}
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	tick(time.Second)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
	if !slices.Equal(rests, []int{7}) {
		t.Fatalf("rests %v, want [7]", rests)
	}
	// A key cancels a rest about to fire.
	move(r, x+1, y)
	press(r, window.KeyLeftShift, 0)
	tick(time.Second)
	if len(rests) != 1 {
		t.Fatalf("rest after a key: %v", rests)
	}
}

func TestCodeEditorOnTyped(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	var typed []string
	c.OnTyped = func(s string) { typed = append(typed, s) }
	typeText(r, "f(")
	c.IME(window.IMEEvent{Commit: "日", CursorBegin: -1, CursorEnd: -1})
	c.Replace(0, 0, "x")         // a program's edit
	c.paste("pasted")            // a paste
	press(r, window.KeyEnter, 0) // a key that edits but types no text
	if !slices.Equal(typed, []string{"f(", "日"}) {
		t.Errorf("typed %q", typed)
	}
}

func TestCodeEditorOnTextClick(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta")
	tick := codeClock(r)
	var got []int
	c.OnTextClick = func(off int, mods window.Mods) bool {
		got = append(got, off)
		return mods.Has(window.ModCtrl)
	}
	c.Select(0, 0)
	x, y := codeAt(c, 7)
	r.Handle(window.KeyEvent{Key: window.KeyLeftCtrl, Pressed: true, Mods: window.ModCtrl})
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y, Mods: window.ModCtrl})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y, Mods: window.ModCtrl})
	r.Handle(window.KeyEvent{Key: window.KeyLeftCtrl, Pressed: false})
	if a, _ := c.Selection(); a != 0 || len(got) != 1 {
		t.Fatalf("consumed click moved the caret to %d (calls %v)", a, got)
	}
	tick(time.Second) // not a double click
	click(r, x, y)
	if a, _ := c.Selection(); len(got) != 2 || a == 0 {
		t.Fatalf("plain click: caret %d, calls %v", a, got)
	}
}

func TestCodeEditorShowInfo(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta\nsecond line\nthird")
	tick := codeClock(r)
	layers := func() int { return len(c.infos) }
	inStack := func(name string) bool {
		for _, in := range c.infos {
			if in.name == name {
				return slices.Contains(r.layers, in.layer)
			}
		}
		return false
	}
	c.ShowInfo("sig", 12, NewLabel("f(a int)"), &InfoOptions{Above: true})
	c.ShowInfo("sig", 12, NewLabel("f(a int, b int)"), &InfoOptions{Above: true}) // replaces
	tick(0)
	if layers() != 1 || !inStack("sig") || !c.InfoShown("sig") || c.InfoShown("x") {
		t.Fatalf("infos %d", layers())
	}
	in := c.infos[0]
	if lr, tr := in.box.WindowRect(), c.OffsetRect(12); lr.Y+lr.H > tr.Y+1 {
		t.Errorf("info above the text: info %v, text %v", lr, tr)
	}
	// It follows edits.
	c.Replace(0, 0, "\n")
	tick(0)
	if lr, tr := in.box.WindowRect(), c.OffsetRect(13); lr.Y+lr.H > tr.Y+1 || lr.Y+lr.H < tr.Y-2 {
		t.Errorf("info did not follow: info %v, text %v", lr, tr)
	}
	// Escape closes every info; a second Escape is the editor's.
	press(r, window.KeyEscape, 0)
	if layers() != 0 || slices.Contains(r.layers, in.layer) || c.InfoShown("sig") {
		t.Fatal("Escape left the info")
	}
	// A click and focus loss close infos too; CloseInfo closes one.
	c.ShowInfo("a", 0, NewLabel("a"), nil)
	c.ShowInfo("b", 0, NewLabel("b"), nil)
	c.CloseInfo("a")
	if layers() != 1 || c.infos[0].name != "b" {
		t.Fatalf("CloseInfo: %d", layers())
	}
	x, y := codeAt(c, 3)
	click(r, x, y)
	if layers() != 0 {
		t.Fatal("click left the info")
	}
	c.ShowInfo("a", 0, NewLabel("a"), nil)
	c.Event(&FocusEvent{Focused: false})
	if layers() != 0 {
		t.Fatal("focus loss left the info")
	}
}

// A hover info closes when the pointer moves away from its rest point,
// but not while it moves onto the info.
func TestCodeEditorHoverInfo(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta\nsecond line\nthird\nfourth\nfifth")
	tick := codeClock(r)
	c.OnRest = func(off int) { c.ShowInfo("hover", off, NewLabel("docs for beta"), &InfoOptions{Hover: true}) }
	x, y := codeAt(c, 7)
	move(r, x, y)
	tick(time.Second)
	if len(c.infos) != 1 || !c.infos[0].hover {
		t.Fatalf("no hover info: %d", len(c.infos))
	}
	// Small moves keep it.
	move(r, x+2, y+1)
	tick(10 * time.Millisecond)
	if len(c.infos) != 1 {
		t.Fatal("a small move closed the hover info")
	}
	// Onto the info: kept.
	lr := c.infos[0].box.WindowRect()
	move(r, lr.X+lr.W/2, lr.Y+lr.H/2)
	tick(100 * time.Millisecond)
	if len(c.infos) != 1 {
		t.Fatal("moving onto the info closed it")
	}
	// Off the info, away from the rest point: closed.
	fx, fy := codeAt(c, len("alpha beta\nsecond line\nthird\nfourth\nfi")) // the last line
	move(r, fx, fy)
	tick(100 * time.Millisecond)
	if len(c.infos) != 0 {
		t.Fatal("hover info kept after the pointer left")
	}
}

// Infos are shown in a right-to-left editor too, next to the text.
func TestCodeEditorInfoRTL(t *testing.T) {
	c, r, _ := newTestCode(t, "abc")
	c.SetDirection(DirRTL)
	r.Frame()
	c.ShowInfo("x", 1, NewLabel("info"), nil)
	r.Frame()
	lr, tr := c.infos[0].box.WindowRect(), c.OffsetRect(1)
	if lr.Y < tr.Y+tr.H-1 || lr.W <= 0 {
		t.Errorf("info %v below text %v", lr, tr)
	}
}

// Leaving the tree closes the infos; a hover answer that comes after
// the pointer moved on is not shown; a consumed click keeps the view.
func TestCodeEditorInfoLifecycle(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta\n"+strings.Repeat("line\n", 200))
	tick := codeClock(r)
	c.ShowInfo("sig", 3, NewLabel("sig"), &InfoOptions{Above: true})
	l := c.infos[0].layer
	r.SetContent(NewLabel("other"))
	if len(c.infos) != 0 || slices.Contains(r.layers, l) {
		t.Fatal("info kept after the editor left the tree")
	}
	r.SetContent(c)
	tick(0)
	c.ShowInfo("hover", 3, NewLabel("late"), &InfoOptions{Hover: true}) // no rest: too late
	if len(c.infos) != 0 {
		t.Fatal("hover info shown without a rest")
	}
	c.OnTextClick = func(int, window.Mods) bool { return true }
	c.Select(0, 0)
	c.ScrollTo(gfx.Point{Y: 100 * c.lineH()})
	tick(0)
	before := c.Offset()
	x, y := codeAt(c, c.Buffer().LineStart(110))
	click(r, x, y)
	if c.Offset() != before {
		t.Errorf("consumed click scrolled from %v to %v", before, c.Offset())
	}
}

// Page Down scrolls and closes infos; typing that scrolls keeps them.
func TestCodeEditorInfoKeyScroll(t *testing.T) {
	c, r, _ := newTestCode(t, strings.Repeat("line\n", 300))
	tick := codeClock(r)
	c.ShowInfo("sig", 0, NewLabel("sig"), nil)
	press(r, window.KeyPageDown, 0)
	tick(0)
	if len(c.infos) != 0 {
		t.Fatal("Page Down kept the info")
	}
	c.Select(c.Buffer().Len(), c.Buffer().Len())
	c.ScrollTo(gfx.Point{})
	tick(0)
	c.ShowInfo("sig", 0, NewLabel("sig"), nil)
	typeText(r, "x") // reveals the caret at the end: scrolls
	if len(c.infos) != 1 {
		t.Fatal("typing that scrolled closed the info")
	}
}
