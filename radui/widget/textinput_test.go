package widget

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestTextFieldEditing(t *testing.T) {
	f := NewTextField("Name")
	var changes int
	f.OnChange = func(string) { changes++ }
	r, _ := newTestRoot(t, 400, 100, Column(f).WithPadding(Pad(10)))
	f.Focus()
	typeText(r, "hello")
	typeText(r, " ")
	typeText(r, "world")
	if f.Text() != "hello world" || changes != 3 {
		t.Fatalf("text %q, %d changes", f.Text(), changes)
	}
	press(r, window.KeyBackspace, ModWord)
	if f.Text() != "hello " {
		t.Errorf("word backspace: %q", f.Text())
	}
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "hello world" {
		t.Errorf("undo: %q", f.Text())
	}
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "hello" {
		t.Errorf("second undo (typing ' world' was one step after the space): %q", f.Text())
	}
	press(r, window.KeyZ, window.ModPrimary|window.ModShift)
	if f.Text() != "hello " && f.Text() != "hello world" {
		t.Errorf("redo: %q", f.Text())
	}
	f.SetText("one two three")
	press(r, window.KeyHome, 0)
	press(r, window.KeyRight, ModWord)
	press(r, window.KeyRight, ModWord|window.ModShift)
	if a, b := f.Selection(); f.Text()[a:b] != " two" {
		t.Errorf("word selection = %q", f.Text()[a:b])
	}
	press(r, window.KeyC, window.ModPrimary)
	press(r, window.KeyEnd, 0)
	press(r, window.KeyV, window.ModPrimary)
	if f.Text() != "one two three two" {
		t.Errorf("paste: %q", f.Text())
	}
	press(r, window.KeyA, window.ModPrimary)
	typeText(r, "x")
	if f.Text() != "x" {
		t.Errorf("typing over select-all: %q", f.Text())
	}
	// Grapheme clusters move and delete as one, but backspace removes
	// only the last code point of a cluster.
	f.SetText("aéb")
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	if _, c := f.Selection(); c != 1 {
		t.Errorf("caret after two lefts = %d, want 1", c)
	}
	press(r, window.KeyEnd, 0)
	press(r, window.KeyLeft, 0)
	press(r, window.KeyBackspace, 0)
	if f.Text() != "aeb" {
		t.Errorf("backspace in cluster: %q", f.Text())
	}
	// Newlines never get into a field.
	typeText(r, "\n")
	f.SetText("a\nb")
	if f.Text() != "a b" {
		t.Errorf("SetText newline: %q", f.Text())
	}
	submitted := ""
	f.OnSubmit = func(s string) { submitted = s }
	press(r, window.KeyEnter, 0)
	if submitted != "a b" {
		t.Errorf("submit got %q", submitted)
	}
}

func TestTextFieldMouse(t *testing.T) {
	f := NewTextField("")
	r, _ := newTestRoot(t, 400, 100, Column(f).WithPadding(Pad(10)))
	f.SetText("alpha beta gamma")
	wr := f.WindowRect()
	// Double-click on "beta" selects it.
	x0, y0 := f.textOrigin()
	lx, _, _ := f.ed.lay.Caret(8)
	px, py := wr.X+x0+lx, wr.Y+y0+5
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: px, Y: py})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: px, Y: py})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: px, Y: py})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: px, Y: py})
	if a, b := f.Selection(); f.Text()[a:b] != "beta" {
		t.Errorf("double click selected %q", f.Text()[a:b])
	}
	if r.Focus() != f {
		t.Error("click did not focus")
	}
	// Drag from the start to the middle selects that part.
	sx, _, _ := f.ed.lay.Caret(0)
	ex, _, _ := f.ed.lay.Caret(5)
	time.Sleep(0)
	r.lastClick.count = 0
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: wr.X + x0 + sx + 1, Y: py})
	move(r, wr.X+x0+ex, py)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: wr.X + x0 + ex, Y: py})
	if a, b := f.Selection(); f.Text()[a:b] != "alpha" {
		t.Errorf("drag selected %q", f.Text()[a:b])
	}
	snapshot(t, r, "textfield")
}

func TestTextAreaLines(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 200, 200, Column(a).WithPadding(Pad(10)))
	a.Focus()
	typeText(r, "first line that wraps around the narrow area")
	press(r, window.KeyEnter, 0)
	typeText(r, "second")
	if a.Text() != "first line that wraps around the narrow area\nsecond" {
		t.Fatalf("text %q", a.Text())
	}
	press(r, window.KeyHome, 0)
	if _, c := a.Selection(); c != len("first line that wraps around the narrow area\n") {
		t.Errorf("home went to %d", c)
	}
	press(r, window.KeyUp, 0)
	_, c := a.Selection()
	if c >= len("first line that wraps around the narrow area") || c == 0 {
		t.Errorf("up from the second paragraph went to %d, want the last wrapped line", c)
	}
	if len(a.ed.lay.Lines()) < 3 {
		t.Errorf("no wrapping: %d lines", len(a.ed.lay.Lines()))
	}
	press(r, window.KeyEnd, window.ModPrimary)
	press(r, window.KeyHome, window.ModPrimary|window.ModShift)
	if s, e := a.Selection(); s != 0 || e != len(a.Text()) {
		t.Errorf("ctrl-shift-home selection %d..%d", s, e)
	}
	snapshot(t, r, "textarea")
}

func TestPasswordField(t *testing.T) {
	f := NewPasswordField("Password")
	r, _ := newTestRoot(t, 300, 60, Column(f))
	f.Focus()
	typeText(r, "secret")
	press(r, window.KeyA, window.ModPrimary)
	press(r, window.KeyC, window.ModPrimary)
	if r.Clipboard() != "" {
		t.Error("password copied to the clipboard")
	}
	if f.ed.displayText() != "••••••" {
		t.Errorf("display %q", f.ed.displayText())
	}
	press(r, window.KeyLeft, 0)
	press(r, window.KeyRight, 0)
	press(r, window.KeyBackspace, 0)
	if f.Text() != "ecret" {
		t.Errorf("after edits %q", f.Text())
	}
}

func TestTextAreaScrollAPI(t *testing.T) {
	a := NewTextArea()
	var lines []string
	for i := 0; i < 100; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	a.SetText(strings.Join(lines, "\n"))
	var heard []gfx.Point
	a.OnScroll = func(p gfx.Point) { heard = append(heard, p) }
	newTestRoot(t, 300, 200, a)
	at := strings.Index(a.Text(), "line 50")
	r := a.TextRect(at)
	a.ScrollTo(gfx.Point{Y: r.Y + a.Offset().Y})
	if len(heard) == 0 || heard[len(heard)-1] != a.Offset() {
		t.Fatalf("OnScroll heard %v, offset %v", heard, a.Offset())
	}
	if r := a.TextRect(at); r.Y < -1 || r.Y > 1 {
		t.Errorf("line 50 at y %v after scrolling to it", r.Y)
	}
	if i := a.TextAt(gfx.Point{X: 20, Y: 3}); i < at || i > at+len("line 50") {
		t.Errorf("TextAt top = %d, want in line 50 at %d", i, at)
	}
	sv := NewScrollView(NewLabel("x"))
	var svHeard bool
	sv.OnScroll = func(gfx.Point) { svHeard = true }
	sv.s.content, sv.s.view = Size{W: 10, H: 1000}, Size{W: 10, H: 100}
	sv.ScrollTo(gfx.Point{Y: 50})
	if !svHeard {
		t.Error("ScrollView.OnScroll not called")
	}
}

func TestTextAreaTab(t *testing.T) {
	a := NewTextArea()
	r, _ := newTestRoot(t, 400, 200, Column(a).WithPadding(Pad(10)))
	r.SetFocus(a)
	a.SetText("a\nb")
	press(r, window.KeyTab, 0)
	if a.Text() != "\ta\nb" {
		t.Fatalf("tab: %q", a.Text())
	}
	a.SelectAll()
	press(r, window.KeyTab, 0)
	if a.Text() != "\t\ta\n\tb" {
		t.Fatalf("block indent: %q", a.Text())
	}
	press(r, window.KeyTab, window.ModShift)
	if a.Text() != "\ta\nb" {
		t.Fatalf("outdent: %q", a.Text())
	}
	press(r, window.KeyEscape, 0)
	press(r, window.KeyTab, 0)
	if a.Text() != "\ta\nb" {
		t.Fatalf("esc,tab inserted: %q", a.Text())
	}
	a.SetIndent("")
	press(r, window.KeyTab, 0)
	if a.Text() != "\ta\nb" {
		t.Fatalf("empty indent inserted: %q", a.Text())
	}
}

// A space or tab typed at the end of a line moves the caret at once, in
// the text field and the text area, and the frame draws it there; before
// issue #83's fix the caret stayed at the end of the ink until the next
// other character.
func TestTypedSpaceMovesCaret(t *testing.T) {
	area := NewTextArea()
	field := NewTextField("")
	for _, w := range []interface {
		Widget
		CaretRect() gfx.Rect
		Focus()
	}{field, area} {
		r, host := newTestRoot(t, 400, 200, Column(w).WithPadding(Pad(10)))
		now := time.Unix(1e9, 0)
		r.clock = func() time.Time { return now } // the caret never blinks off
		w.Focus()
		r.Frame()
		typeText(r, "ab")
		r.Frame()
		steps := []func(){
			func() { typeText(r, " ") },
			func() { typeText(r, " ") },
			func() { typeText(r, "\t") },
		}
		if w == Widget(area) {
			steps = append(steps,
				func() { press(r, window.KeyTab, 0) }, // the area's Tab inserts a tab
				func() { press(r, window.KeyEnter, 0) },
				func() { typeText(r, " ") })
		}
		prev := w.CaretRect()
		for k, step := range steps {
			step()
			r.Frame()
			cr := w.CaretRect()
			if cr.Y == prev.Y && cr.X <= prev.X+1 {
				t.Errorf("%T step %d: caret at x %v, was %v", w, k, cr.X, prev.X)
			}
			// The frame shows the caret where it now is.
			fb := host.Framebuffer()
			bg := fb.At(int(cr.X+3), int(cr.Y+cr.H/2))
			if got := fb.At(int(cr.X), int(cr.Y+cr.H/2)); got == bg {
				t.Errorf("%T step %d: no caret drawn at x %v", w, k, cr.X)
			}
			prev = cr
		}
	}
}

// Down onto a line wrapped where it hangs a space, and a click to the
// right of that line, put the caret on that line (before the space),
// not at the start of the line after it (issue #83 review).
func TestTextAreaWrappedLineEnd(t *testing.T) {
	area := NewTextArea()
	r, _ := newTestRoot(t, 140, 300, Column(area).WithPadding(Pad(10)))
	area.SetText("wwwwww\nhello wwwwwwww")
	area.Focus()
	r.Frame()
	lines := area.ed.lay.Lines()
	if len(lines) < 3 || area.Text()[lines[1].Start:lines[1].End] != "hello " {
		t.Fatalf("layout did not wrap after %q", "hello ")
	}
	want := lines[1].Start + len("hello")
	area.Select(len("wwwwww"), len("wwwwww"))
	r.Frame()
	above := area.CaretRect()
	press(r, window.KeyDown, 0)
	r.Frame()
	if _, c := area.Selection(); c != want {
		t.Errorf("Down: caret %d, want %d (before the hung space)", c, want)
	}
	if cr := area.CaretRect(); cr.Y != above.Y+above.H {
		t.Errorf("Down: caret drawn at y %v, want the next line at %v", cr.Y, above.Y+above.H)
	}
	area.Select(0, 0)
	r.Frame()
	click(r, 125, above.Y+above.H*1.5)
	r.Frame()
	if _, c := area.Selection(); c != want {
		t.Errorf("click right of the wrapped line: caret %d, want %d", c, want)
	}
}

// An unwrapped TextArea right to left keeps its lines at the left, clear
// of the vertical bar at the left edge (bughunt W3).
func TestTextAreaNoWrapRTLBarClear(t *testing.T) {
	a := NewTextArea()
	a.SetWrap(false)
	a.SetText(strings.Repeat("line of text\n", 200))
	r, _ := newTestRoot(t, 600, 400, a)
	r.SetDirection(DirRTL)
	r.Layout()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	strip := a.s.vbarStrip(gfx.Rect{W: a.rect.W, H: a.rect.H})
	x, y := a.textOrigin()
	if strip.X != 0 || x < strip.X+strip.W {
		t.Errorf("text starts at %v, bar strip %v..%v", x, strip.X, strip.X+strip.W)
	}
	// A click just right of the strip lands before the first character.
	wr := a.WindowRect()
	move(r, wr.X+strip.X+strip.W/2, wr.Y+y+2) // the bar widens on hover
	click(r, wr.X+x+0.5, wr.Y+y+2)
	if s, _ := a.ed.selection(); s != 0 {
		t.Errorf("click at the line start: caret %d, want 0", s)
	}
}

// A selection is one even area: no lines where two letters meet.
func TestSelectionEven(t *testing.T) {
	f := NewTextArea()
	f.SetText("Wavy illumination, fit\nand more")
	r, h := newTestRoot(t, 260, 90, f)
	r.theme.Text = r.theme.Selection // hide the letters
	f.Focus()
	f.SelectAll()
	for _, scale := range []float64{1, 1.25} {
		h.scale = scale
		s := gfx.NewSurface(int(260*scale), int(90*scale))
		r.Paint(s)
		sel, bad := s.Pixel(int(20*scale), int(14*scale)), 0
		if sel != r.theme.Selection {
			t.Fatalf("scale %v: no selection at (20, 14) but %v", scale, sel)
		}
		for x := int(20 * scale); x < int(110*scale); x++ {
			if s.Pixel(x, int(14*scale)) != sel {
				bad++
			}
		}
		if bad > 0 {
			t.Errorf("scale %v: %d pixels in the selection have another colour", scale, bad)
		}
	}
}
