package widget

import (
	"errors"
	"math"
	"strings"
	"testing"
	"unicode"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// depthClickLocal clicks w at p, in w's local coordinates.
func depthClickLocal(r *Root, w Widget, p gfx.Point) {
	wr := w.WidgetBase().WindowRect()
	click(r, wr.X+p.X, wr.Y+p.Y)
}

func depthCentre(rc gfx.Rect) gfx.Point { return gfx.Point{X: rc.X + rc.W/2, Y: rc.Y + rc.H/2} }

func TestDepthFilter(t *testing.T) {
	f := NewTextField("")
	f.Filter = unicode.IsDigit
	a := NewTextArea()
	a.Filter = func(r rune) bool { return r != '\n' && r != 'x' }
	r, _ := newTestRoot(t, 400, 300, Column(f, a).WithAlign(AlignStart))
	r.SetFocus(f)
	typeText(r, "a1b2")
	if f.Text() != "12" {
		t.Fatalf("typed a1b2 through a digit filter: %q", f.Text())
	}
	f.Select(0, 2)
	typeText(r, "z") // rejected whole: the selection stays
	if s, e := f.Selection(); f.Text() != "12" || s != 0 || e != 2 {
		t.Fatalf("rejected key changed the field: %q sel %d,%d", f.Text(), s, e)
	}
	r.SetClipboard("3-4")
	f.Select(2, 2)
	press(r, window.KeyV, window.ModPrimary)
	if f.Text() != "1234" {
		t.Fatalf("pasted 3-4: %q", f.Text())
	}
	f.SetText("abc") // programs are not filtered
	if f.Text() != "abc" {
		t.Fatalf("SetText filtered: %q", f.Text())
	}
	f.SetText("")
	f.IME(window.IMEEvent{Commit: "x9", CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "9" {
		t.Fatalf("IME commit x9: %q", f.Text())
	}

	r.SetFocus(a)
	typeText(r, "axb")
	press(r, window.KeyEnter, 0)
	if a.Text() != "ab" {
		t.Fatalf("text area filter: %q", a.Text())
	}
}

func TestDepthMaxLengthReadOnly(t *testing.T) {
	f := NewTextField("")
	f.SetMaxLength(3)
	a := NewTextArea()
	a.SetMaxLength(4)
	r, _ := newTestRoot(t, 400, 300, Column(f, a).WithAlign(AlignStart))
	r.SetFocus(f)
	typeText(r, "abcd")
	if f.Text() != "abc" || f.MaxLength() != 3 {
		t.Fatalf("max 3: %q (%d)", f.Text(), f.MaxLength())
	}
	r.SetFocus(a)
	typeText(r, "ab")
	press(r, window.KeyEnter, 0)
	typeText(r, "cd")
	if a.Text() != "ab\nc" || a.MaxLength() != 4 {
		t.Fatalf("area max 4: %q (%d)", a.Text(), a.MaxLength())
	}

	f.SetReadOnly(true)
	a.SetReadOnly(true)
	if !f.ReadOnly() || !a.ReadOnly() {
		t.Fatal("ReadOnly() false after SetReadOnly(true)")
	}
	r.SetFocus(f)
	typeText(r, "z")
	press(r, window.KeyA, window.ModPrimary)
	press(r, window.KeyC, window.ModPrimary)
	if f.Text() != "abc" || r.Clipboard() != "abc" {
		t.Fatalf("read-only field: text %q, copied %q", f.Text(), r.Clipboard())
	}
	f.SetText("key") // programs still can
	if f.Text() != "key" {
		t.Fatalf("SetText on read-only: %q", f.Text())
	}
}

func TestDepthClearButton(t *testing.T) {
	f := NewTextField("")
	f.SetClearButton(true)
	var changes []string
	f.OnChange = func(s string) { changes = append(changes, s) }
	other := NewButton("x", nil)
	r, _ := newTestRoot(t, 400, 300, Column(f, other).WithAlign(AlignStart))
	if !f.clearRect().Empty() {
		t.Fatal("clear button on an empty field")
	}
	w0 := f.inner().W
	f.SetText("hello")
	cr := f.clearRect()
	if cr.Empty() || cr.H != f.boxH() || cr.X+cr.W > f.rect.W+1e-9 {
		t.Fatalf("clear button %+v in a %v x %v box", cr, f.rect.W, f.boxH())
	}
	if in := f.inner(); in.X+in.W > cr.X+(cr.W-f.iconSize())/2 || in.W >= w0 {
		t.Fatalf("text area %+v runs under the clear button %+v", in, cr)
	}
	move(r, f.WindowRect().X+depthCentre(cr).X, f.WindowRect().Y+depthCentre(cr).Y)
	if f.Cursor() != window.CursorDefault {
		t.Error("no arrow over the clear button")
	}
	r.SetFocus(other)
	depthClickLocal(r, f, depthCentre(cr))
	if f.Text() != "" || len(changes) == 0 || changes[len(changes)-1] != "" {
		t.Fatalf("after clear: %q, changes %q", f.Text(), changes)
	}
	if r.Focus() != Widget(f) {
		t.Error("clear did not focus the field")
	}
	f.SetText("x")
	f.SetReadOnly(true)
	if !f.clearRect().Empty() {
		t.Error("clear button on a read-only field")
	}
	f.SetReadOnly(false)
	f.SetDisabled(true)
	if !f.clearRect().Empty() {
		t.Error("clear button on a disabled field")
	}
}

// Icons and buttons stay on the box when a validation message shows
// under it (#232).
func TestDepthIconsOnBox(t *testing.T) {
	f := NewPasswordField("")
	f.SetLeadingIcon(searchIcon)
	f.SetClearButton(true)
	f.SetRevealButton(true)
	f.SetText("pw")
	r, _ := newTestRoot(t, 400, 300, Column(f).WithAlign(AlignStart))
	f.SetError(errors.New("Too short"))
	r.Layout()
	h := f.boxH()
	if h >= f.rect.H {
		t.Fatalf("box %v not shorter than the field %v with a message", h, f.rect.H)
	}
	for k := range 2 {
		if br := f.buttonRect(k); br.H != h || br.Y != 0 {
			t.Errorf("button %d %+v, want on the %v box", k, br, h)
		}
	}
	if b, n := f.buttons(); n != 2 || b[0] != revealButton || b[1] != clearButton {
		t.Fatalf("buttons %v %d", b, n)
	}
	in := f.inner()
	if in.X < f.Theme().Padding*0.8+f.iconSize() || in.X+in.W > f.buttonRect(1).X+f.buttonRect(1).W {
		t.Fatalf("text area %+v overlaps the icons", in)
	}
	ltr := in
	r.SetDirection(DirRTL)
	r.Layout()
	if got := f.inner(); math.Abs(got.X-(f.rect.W-ltr.X-ltr.W)) > 1e-9 || got.W != ltr.W {
		t.Errorf("rtl text area %+v, want the mirror of %+v", got, ltr)
	}
	if got, want := f.buttonRect(0), mirrorX(gfx.Rect{X: f.rect.W - h, W: h, H: h}, f.rect.W); got != want {
		t.Errorf("rtl reveal button %+v, want %+v", got, want)
	}
	fb := gfx.NewSurface(400, 300)
	f.btnHover = clearButton
	r.Paint(fb) // smoke: icons, hover, reveal
	snapshot(t, r, "depth-icons")
}

func TestDepthReveal(t *testing.T) {
	f := NewPasswordField("")
	f.SetRevealButton(true)
	f.SetText("secret")
	r, _ := newTestRoot(t, 400, 300, Column(f).WithAlign(AlignStart))
	if strings.Contains(f.ed.displayText(), "secret") {
		t.Fatal("password shown before reveal")
	}
	depthClickLocal(r, f, depthCentre(f.buttonRect(0)))
	if !f.Revealed() || f.ed.displayText() != "secret" {
		t.Fatalf("revealed %v, shows %q", f.Revealed(), f.ed.displayText())
	}
	r.SetClipboard("")
	press(r, window.KeyA, window.ModPrimary)
	press(r, window.KeyC, window.ModPrimary)
	if r.Clipboard() != "" {
		t.Fatalf("a revealed password copied: %q", r.Clipboard())
	}
	f.ed.move(len("sec"), false)
	if got := f.ed.toDisplay(f.ed.caret); got != len("sec") {
		t.Errorf("revealed caret maps to %d", got)
	}
	depthClickLocal(r, f, depthCentre(f.buttonRect(0)))
	if f.Revealed() || strings.Contains(f.ed.displayText(), "secret") {
		t.Fatal("second click did not hide the password")
	}
	f.setRevealed(true)
	f.SetRevealButton(false)
	if f.Revealed() {
		t.Fatal("password still shown with the button off")
	}
	t2 := NewTextField("")
	t2.SetRevealButton(true)
	if _, n := t2.buttons(); n != 0 {
		t.Fatal("reveal button on a plain field")
	}
}

func TestDepthAutoGrow(t *testing.T) {
	a := NewTextArea()
	a.Lines, a.MaxLines = 1, 3
	r, _ := newTestRoot(t, 400, 400, Column(a).WithAlign(AlignStart))
	lh := a.ed.face().Metrics().LineHeight()
	h1 := a.Size().H
	if want := lh + 2*a.pad(); math.Abs(h1-want) > 1e-6 {
		t.Fatalf("empty growing area %v tall, want one line %v", h1, want)
	}
	r.SetFocus(a)
	typeText(r, "one")
	press(r, window.KeyEnter, 0)
	typeText(r, "two")
	if !r.needLayout {
		t.Fatal("a new line asked for no layout")
	}
	r.Layout()
	if got := a.Size().H; math.Abs(got-(h1+lh)) > 1e-6 {
		t.Fatalf("two lines: %v tall, want %v", got, h1+lh)
	}
	r.needLayout = false
	typeText(r, "x") // same line count: no new layout
	if r.needLayout {
		t.Error("an edit that keeps the height asked for a layout")
	}
	a.SetText(strings.Repeat("line\n", 10))
	r.Layout()
	if got := a.Size().H; math.Abs(got-(3*lh+2*a.pad())) > 1e-6 {
		t.Fatalf("ten lines: %v tall, want three lines", got)
	}
	if a.s.content.H <= a.s.view.H {
		t.Error("a full growing area does not scroll")
	}
	a.SetText("")
	r.Layout()
	if got := a.Size().H; math.Abs(got-h1) > 1e-6 {
		t.Fatalf("emptied: %v tall, want %v", got, h1)
	}
	// Long text wraps into more lines.
	a.SetText(strings.Repeat("word ", 80))
	r.Layout()
	if got := a.Size().H; got <= h1 {
		t.Fatalf("wrapped text did not grow the area: %v", got)
	}
	// Without MaxLines the height stays at Lines.
	b := NewTextArea()
	b.Lines = 2
	b.SetText(strings.Repeat("line\n", 10))
	newTestRoot(t, 400, 400, Column(b).WithAlign(AlignStart))
	if got := b.Size().H; math.Abs(got-(2*lh+2*b.pad())) > 1e-6 {
		t.Fatalf("fixed area %v tall", got)
	}
}

// TestDepthAutoGrowWidth checks that a growing TextArea wraps at the
// width it was arranged at, not the width it asks for, and that its
// layout settles in one Layout (Root.Layout runs the extra pass an
// Arrange asks for).
func TestDepthAutoGrowWidth(t *testing.T) {
	a := NewTextArea()
	a.Lines, a.MaxLines = 1, 8
	// About 450 px of text: two or more lines at the 300 px the area
	// asks for, one line in the 700 px a stretching column gives it.
	r, host := newTestRoot(t, 700, 600, Column(a))
	f := a.ed.face()
	s := ""
	for f.Advance(s) < 450 {
		s += "word "
	}
	a.SetText(s)
	lh := f.Metrics().LineHeight()
	lines := func() int { return int(math.Round((a.Size().H - 2*a.pad()) / lh)) }
	settle := func(what string) {
		t.Helper()
		r.Layout() // one pass settles it: a resize lays out already
		if r.needLayout {
			t.Fatalf("%s: layout not settled after one Layout", what)
		}
		if want := a.growLines(a.textWidth()); lines() != want {
			t.Errorf("%s: %d lines tall in %v px, text needs %d", what, lines(), a.Rect().W, want)
		}
	}
	settle("stretched")
	if lines() != 1 {
		t.Errorf("stretched to %v px: %d lines tall, want 1", a.Rect().W, lines())
	}

	// A narrower window wraps the text onto more lines.
	host.w = 260
	r.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
	settle("narrow")
	if lines() < 2 {
		t.Errorf("narrow: %d lines tall", lines())
	}
	// And back.
	host.w = 700
	r.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
	settle("wide again")
	if lines() != 1 {
		t.Errorf("wide again: %d lines", lines())
	}

	// A typed line break asks for one layout, and that one settles.
	r.SetFocus(a)
	press(r, window.KeyEnd, window.ModPrimary)
	press(r, window.KeyEnter, 0)
	if !r.needLayout {
		t.Fatal("a new line asked for no layout")
	}
	r.Layout()
	if r.needLayout {
		t.Error("a second layout was needed after a new line")
	}
	if lines() != 2 {
		t.Errorf("after Enter: %d lines", lines())
	}
}

// The clear button is one undo step, and the hover it had goes when it
// is no longer shown.
func TestDepthClearUndoAndHover(t *testing.T) {
	f := NewTextField("")
	f.SetClearButton(true)
	var changes []string
	f.OnChange = func(s string) { changes = append(changes, s) }
	r, _ := newTestRoot(t, 400, 300, Column(f).WithAlign(AlignStart))
	f.SetText("hello")
	cr := f.clearRect()
	move(r, f.WindowRect().X+depthCentre(cr).X, f.WindowRect().Y+depthCentre(cr).Y)
	if f.btnHover != clearButton {
		t.Fatalf("hover %v over the clear button", f.btnHover)
	}
	// The program empties the field under the pointer: the button goes,
	// and so does its hover.
	f.SetText("")
	if f.btnHover != noButton || f.Cursor() != window.CursorText {
		t.Errorf("hover %v, cursor %v after the button went", f.btnHover, f.Cursor())
	}
	f.SetText("hello")
	move(r, f.WindowRect().X+depthCentre(cr).X+1, f.WindowRect().Y+depthCentre(cr).Y)
	changes = nil
	depthClickLocal(r, f, depthCentre(cr))
	if f.Text() != "" || len(changes) != 1 || changes[0] != "" {
		t.Fatalf("after clear: %q, changes %q", f.Text(), changes)
	}
	if f.btnHover != noButton {
		t.Errorf("hover %v kept after clear", f.btnHover)
	}
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "hello" {
		t.Errorf("undo after clear: %q", f.Text())
	}
}

// A press on the clear button that a touch pan cancels is forgotten: a
// later mouse drag from the text that ends over the cross selects text
// and does not empty the field (#319).
func TestClearButtonAfterTouchPan(t *testing.T) {
	f := NewTextField("")
	f.SetClearButton(true)
	f.SetText("hello world")
	col := Column(f)
	for i := 0; i < 40; i++ {
		col.Add(NewLabel("row"))
	}
	sv := NewScrollView(col)
	r, _ := newTestRoot(t, 300, 200, sv)
	cr := f.clearRect()
	bx, by := f.Rect().X+cr.X+cr.W/2, f.Rect().Y+cr.Y+cr.H/2
	fg := &fingers{r: r}
	fg.down_(1, bx, by) // a finger goes down on the cross and pans the page
	for d := 5.0; d <= 60; d += 5 {
		fg.move(1, bx, by-d)
	}
	fg.up(1, bx, by-60)
	sv.ScrollTo(gfx.Point{})
	r.Layout()
	if f.btnDown != noButton {
		t.Errorf("btnDown is still %v after the press was cancelled", f.btnDown)
	}
	// later: a mouse drag from the text that ends over the cross
	move(r, 20, by)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 20, Y: by})
	move(r, bx, by)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: bx, Y: by})
	if f.Text() != "hello world" {
		t.Fatalf("the drag emptied the field: %q", f.Text())
	}
}

// The clear button needs the release on the same button: a press on the
// cross released over the text leaves the text alone (#319).
func TestClearButtonReleaseElsewhere(t *testing.T) {
	f := NewTextField("")
	f.SetClearButton(true)
	f.SetText("hello")
	r, _ := newTestRoot(t, 400, 300, Column(f).WithAlign(AlignStart))
	wr := f.WindowRect()
	c := depthCentre(f.clearRect())
	bx, by := wr.X+c.X, wr.Y+c.Y
	move(r, bx, by)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: bx, Y: by})
	move(r, wr.X+10, by)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: wr.X + 10, Y: by})
	if f.Text() != "hello" {
		t.Fatalf("a press on the cross released elsewhere cleared the field: %q", f.Text())
	}
	if f.btnDown != noButton {
		t.Errorf("btnDown is %v after the release", f.btnDown)
	}
}

// A press on the clear or reveal button is dropped when the field is
// hidden or disabled while it is held, so a release after it comes back
// does not run the button (#319).
func TestFieldButtonCancelledWhileHeld(t *testing.T) {
	for _, how := range []string{"hidden", "disabled"} {
		f := NewPasswordField("")
		f.SetRevealButton(true)
		f.SetClearButton(true)
		f.SetText("secret")
		r, _ := newTestRoot(t, 400, 300, Column(f).WithAlign(AlignStart))
		for _, b := range []fieldButton{clearButton, revealButton} {
			var rc gfx.Rect
			bs, n := f.buttons()
			for k := range n {
				if bs[k] == b {
					rc = f.buttonRect(k)
				}
			}
			if rc.Empty() {
				t.Fatalf("%s: button %v not shown", how, b)
			}
			wr := f.WindowRect()
			bx, by := wr.X+rc.X+rc.W/2, wr.Y+rc.Y+rc.H/2
			move(r, bx, by)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: bx, Y: by})
			if f.btnDown != b {
				t.Fatalf("%s: press on %v not taken", how, b)
			}
			if how == "hidden" {
				f.SetHidden(true)
				r.Layout()
				f.SetHidden(false)
			} else {
				f.SetDisabled(true)
				r.Layout()
				f.SetDisabled(false)
			}
			r.Layout()
			if f.btnDown != noButton {
				t.Errorf("%s: btnDown is still %v", how, f.btnDown)
			}
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: bx, Y: by})
			if f.Text() != "secret" || f.ed.revealed {
				t.Errorf("%s: release after the cancel ran %v: text %q revealed %v", how, b, f.Text(), f.ed.revealed)
			}
		}
	}
}
