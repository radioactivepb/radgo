package widget

import (
	"fmt"
	"math"
	"math/rand"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func newTestCode(t testing.TB, src string) (*CodeEditor, *Root, *testHost) {
	t.Helper()
	c := NewCodeEditor()
	c.SetText(src)
	r, h := newTestRoot(t, 600, 400, c)
	c.Focus()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	return c, r, h
}

func TestCodeEditorTyping(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	changes := 0
	c.OnChange = func() { changes++ }
	typeText(r, "func f() {")
	press(r, window.KeyEnter, 0)
	if got, want := c.Text(), "func f() {\n    "; got != want {
		t.Fatalf("enter after brace: %q, want %q", got, want)
	}
	typeText(r, "x := 1")
	press(r, window.KeyEnter, 0)
	typeText(r, "y")
	if got, want := c.Text(), "func f() {\n    x := 1\n    y"; got != want {
		t.Fatalf("auto-indent: %q, want %q", got, want)
	}
	if changes == 0 {
		t.Error("OnChange not called")
	}
	// Backspace in the indentation removes a whole level.
	press(r, window.KeyLeft, 0)
	press(r, window.KeyBackspace, 0)
	if got, want := c.Text(), "func f() {\n    x := 1\ny"; got != want {
		t.Fatalf("backspace indent: %q, want %q", got, want)
	}
	// Brackets with the closer after the caret split onto three lines.
	c.SetText("if x {}")
	c.Select(6, 6)
	press(r, window.KeyEnter, 0)
	if got, want := c.Text(), "if x {\n    \n}"; got != want {
		t.Fatalf("enter between braces: %q, want %q", got, want)
	}
	if s, e := c.Selection(); s != 11 || e != 11 {
		t.Errorf("caret after enter between braces = %d,%d, want 11", s, e)
	}
	// Enter inside the indentation keeps only what is before the caret.
	c.SetText("        x")
	c.Select(4, 4)
	press(r, window.KeyEnter, 0)
	if got, want := c.Text(), "    \n        x"; got != want {
		t.Errorf("enter inside indentation: %q, want %q", got, want)
	}
	c.NoAutoIndent = true
	c.SetText("    a")
	c.Select(5, 5)
	press(r, window.KeyEnter, 0)
	if got := c.Text(); got != "    a\n" {
		t.Errorf("NoAutoIndent: %q", got)
	}
	c.NoAutoIndent = false
	// A file with CRLF line breaks gets CRLF from Enter and paste.
	c.SetText("a\r\nb")
	c.Select(4, 4)
	press(r, window.KeyEnter, 0)
	if got := c.Text(); got != "a\r\nb\r\n" {
		t.Errorf("enter in a CRLF file: %q", got)
	}
}

func TestCodeEditorTabs(t *testing.T) {
	c, r, _ := newTestCode(t, "ab")
	c.Select(1, 1)
	press(r, window.KeyTab, 0)
	if got := c.Text(); got != "a   b" {
		t.Fatalf("tab to the next stop: %q", got)
	}
	c.UseTabs = true
	press(r, window.KeyTab, 0)
	if got := c.Text(); got != "a   \tb" {
		t.Fatalf("UseTabs: %q", got)
	}
	c.UseTabs = false
	// Several lines indent and outdent together, and stay selected.
	c.SetText("one\n\ntwo\nthree")
	c.Select(1, 9)
	press(r, window.KeyTab, 0)
	if got, want := c.Text(), "    one\n\n    two\nthree"; got != want {
		t.Fatalf("indent lines: %q, want %q", got, want)
	}
	if s, e := c.Selection(); c.Text()[s:e] != "    one\n\n    two" {
		t.Errorf("selection after indent: %q", c.Text()[s:e])
	}
	press(r, window.KeyZ, window.ModPrimary)
	if got := c.Text(); got != "one\n\ntwo\nthree" {
		t.Errorf("indent is one undo step: %q", got)
	}
	press(r, window.KeyZ, window.ModPrimary|window.ModShift)
	c.Select(0, 18)
	press(r, window.KeyTab, window.ModShift)
	press(r, window.KeyTab, window.ModShift)
	if got := c.Text(); got != "one\n\ntwo\nthree" {
		t.Errorf("outdent: %q", got)
	}
	// Outdent on a bare caret, tabs too.
	c.SetText("\t\tx")
	c.Select(3, 3)
	press(r, window.KeyTab, window.ModShift)
	if got := c.Text(); got != "\tx" {
		t.Errorf("outdent tab: %q", got)
	}
	// Escape, then Tab, leaves Tab to focus traversal.
	press(r, window.KeyEscape, 0)
	press(r, window.KeyTab, 0)
	if got := c.Text(); got != "\tx" {
		t.Errorf("Escape Tab edited the text: %q", got)
	}
}

func TestCodeEditorTabDisplay(t *testing.T) {
	disp, tabs := codeExpandTabs("a\tbc\td", 4)
	if disp != "a   bc  d" {
		t.Fatalf("expanded %q", disp)
	}
	r := &codeRow{tabs: tabs}
	for src, want := range []int{0, 1, 4, 5, 6, 8} {
		if d := r.toDisp(src); d != want {
			t.Errorf("toDisp(%d) = %d, want %d", src, d, want)
		}
	}
	for d, want := range map[int]int{0: 0, 1: 1, 2: 1, 3: 2, 4: 2, 5: 3, 6: 4, 7: 4, 8: 5, 9: 6} {
		if s := r.fromDisp(d); s != want {
			t.Errorf("fromDisp(%d) = %d, want %d", d, s, want)
		}
	}
	// Wide characters take two columns.
	if disp, _ := codeExpandTabs("日\tx", 4); disp != "日  x" {
		t.Errorf("wide: %q", disp)
	}
	if got := columns("日\tx", 4); got != 5 {
		t.Errorf("columns = %d, want 5", got)
	}
}

func TestCodeEditorNavigation(t *testing.T) {
	c, r, _ := newTestCode(t, "    hello world\nab\n    longer line here")
	c.Select(9, 9)
	press(r, window.KeyHome, 0)
	if s, _ := c.Selection(); s != 4 {
		t.Errorf("home to first non-blank: %d", s)
	}
	press(r, window.KeyHome, 0)
	if s, _ := c.Selection(); s != 0 {
		t.Errorf("second home to line start: %d", s)
	}
	// Up and down keep the column across a short line.
	c.Select(12, 12)
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	if s, _ := c.Selection(); s != 19+12 {
		t.Errorf("down down: %d, want %d", s, 19+12)
	}
	press(r, window.KeyEnd, window.ModShift)
	if got := c.SelectedText(); got != "ine here" {
		t.Errorf("shift+end: %q", got)
	}
	press(r, window.KeyHome, window.ModPrimary)
	if s, e := c.Selection(); s != 0 || e != 0 {
		t.Errorf("ctrl+home: %d %d", s, e)
	}
	press(r, window.KeyRight, ModWord)
	press(r, window.KeyRight, ModWord|window.ModShift)
	if got := c.SelectedText(); got != " world" {
		t.Errorf("word select: %q", got)
	}
}

func TestCodeEditorUndoClipboard(t *testing.T) {
	c, r, _ := newTestCode(t, "")
	typeText(r, "h")
	typeText(r, "e")
	typeText(r, "y")
	press(r, window.KeyLeft, 0) // a caret move ends the typing run
	press(r, window.KeyRight, 0)
	typeText(r, "!")
	press(r, window.KeyZ, window.ModPrimary)
	if c.Text() != "hey" {
		t.Fatalf("undo: %q", c.Text())
	}
	press(r, window.KeyZ, window.ModPrimary)
	if c.Text() != "" {
		t.Fatalf("typing is one undo step: %q", c.Text())
	}
	// Primary+Shift+Z redoes on every platform; Ctrl+Y is the extra
	// redo shortcut off macOS only (Cmd+Y is not redo on a Mac).
	press(r, window.KeyZ, window.ModPrimary|window.ModShift)
	if c.Text() != "hey" {
		t.Fatalf("redo (shift+z): %q", c.Text())
	}
	if macKeys {
		press(r, window.KeyY, window.ModPrimary)
		if c.Text() != "hey" {
			t.Fatalf("Cmd+Y redid on macOS: %q", c.Text())
		}
		press(r, window.KeyZ, window.ModPrimary|window.ModShift)
	} else {
		press(r, window.KeyY, window.ModPrimary)
	}
	if c.Text() != "hey!" || !c.CanUndo() || c.CanRedo() {
		t.Fatalf("redo: %q", c.Text())
	}
	c.SelectAll()
	press(r, window.KeyC, window.ModPrimary)
	if got := r.Clipboard(); got != "hey!" {
		t.Errorf("copy: %q", got)
	}
	press(r, window.KeyEnd, window.ModPrimary)
	press(r, window.KeyV, window.ModPrimary)
	if c.Text() != "hey!hey!" {
		t.Errorf("paste: %q", c.Text())
	}
	c.Select(0, 4)
	press(r, window.KeyX, window.ModPrimary)
	if c.Text() != "hey!" || r.Clipboard() != "hey!" {
		t.Errorf("cut: %q", c.Text())
	}
	press(r, window.KeyZ, window.ModPrimary)
	if c.Text() != "hey!hey!" {
		t.Errorf("undo cut: %q", c.Text())
	}
	c.SetReadOnly(true)
	typeText(r, "x")
	press(r, window.KeyBackspace, 0)
	if c.Text() != "hey!hey!" || c.CanUndo() {
		t.Errorf("read-only edited: %q", c.Text())
	}
	c.SetReadOnly(false)
	// Replace keeps the caret where it was, moved by the edit.
	c.Select(6, 6)
	c.Replace(0, 0, ">>")
	if s, _ := c.Selection(); s != 8 || c.Text() != ">>hey!hey!" {
		t.Errorf("Replace: %q caret %d", c.Text(), s)
	}
}

// copyStyler keeps a copy of the text from TextChanged and marks every
// line's first byte, counting StyleLine calls.
type copyStyler struct {
	text  string
	calls int
	lines map[int]bool
}

func (s *copyStyler) TextChanged(a, b int, t string) { s.text = s.text[:a] + t + s.text[b:] }
func (s *copyStyler) ResetText(t string)             { s.text = t }
func (s *copyStyler) StyleLine(i int, line string) []TextStyle {
	s.calls++
	if s.lines != nil {
		s.lines[i] = true
	}
	if line == "" {
		return nil
	}
	return []TextStyle{{Start: 0, End: 1, Color: gfx.RGB(200, 0, 0)}}
}

// TestCodeEditorStylerFollowsEdits makes random edits through every path
// (typing, keys, undo, redo, multi-line indent, direct buffer edits)
// and checks that the styler's copy of the text stays the editor's.
func TestCodeEditorStylerFollowsEdits(t *testing.T) {
	c, r, h := newTestCode(t, "package main\n\nfunc main() {\n\tprintln(1)\n}\n")
	st := &copyStyler{}
	c.SetStyler(st)
	rng := rand.New(rand.NewSource(1))
	keys := []window.Key{window.KeyLeft, window.KeyRight, window.KeyUp, window.KeyDown, window.KeyBackspace, window.KeyDelete, window.KeyEnter, window.KeyTab, window.KeyHome, window.KeyEnd}
	for i := 0; i < 400; i++ {
		switch rng.Intn(8) {
		case 0:
			typeText(r, []string{"x", "{", "日本", "\t", "é"}[rng.Intn(5)])
		case 1:
			press(r, keys[rng.Intn(len(keys))], 0)
		case 2:
			press(r, keys[rng.Intn(4)], window.ModShift)
		case 3:
			press(r, window.KeyZ, window.ModPrimary)
		case 4:
			press(r, window.KeyZ, window.ModPrimary|window.ModShift)
		case 5:
			n := c.Buffer().Len()
			a := rng.Intn(n + 1)
			b := a + rng.Intn(n-a+1)
			c.Select(c.snapOff(a), c.snapOff(b))
			press(r, window.KeyTab, window.ModShift*window.Mods(rng.Intn(2)))
		case 6:
			// A direct edit of the buffer, several changes in one step.
			b := c.Buffer()
			if b.Len() > 4 {
				b.Apply([]buffer.Edit{{Off: 0, Len: 1, Text: []byte("AB")}, {Off: b.Len() - 1, Text: []byte("\nz")}})
			}
		case 7:
			r.Frame()
			r.Paint(h.Framebuffer())
		}
		c.flush()
		if st.text != c.Text() {
			t.Fatalf("step %d: styler has %q, editor %q", i, st.text, c.Text())
		}
	}
}

// lazyStyler is a LazyStyler that styles lines in order, Advance at a
// time, and records which lines StyleLine was asked for.
type lazyStyler struct {
	copyStyler
	styled, total int
}

func (s *lazyStyler) TextChanged(a, b int, t string) {
	s.copyStyler.TextChanged(a, b, t)
	s.total = strings.Count(s.text, "\n") + 1
	s.styled = min(s.styled, strings.Count(s.text[:a], "\n"))
}
func (s *lazyStyler) ResetText(t string) { s.copyStyler.ResetText(t); s.TextChanged(0, len(t), t) }
func (s *lazyStyler) StyledLines() int   { return s.styled }
func (s *lazyStyler) Advance(n int) bool {
	s.styled = min(s.total, s.styled+n)
	return s.styled == s.total
}
func (s *lazyStyler) StyleLine(i int, line string) []TextStyle {
	s.styled = max(s.styled, i+1)
	return s.copyStyler.StyleLine(i, line)
}

func bigCode(lines int) string {
	var b strings.Builder
	for i := 0; i < lines; i++ {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&b, "func f%d(x int) int {\n", i)
		case 1:
			fmt.Fprintf(&b, "\treturn x * %d // comment\n", i)
		case 2:
			b.WriteString("}\n")
		default:
			b.WriteString("\n")
		}
	}
	return b.String()
}

// TestCodeEditorLargeFile is the performance smoke test: a 10k-line
// file (100k without -short) opens, jumps to the end and takes typing
// while laying out and styling only about the lines in view. It counts
// work rather than timing it.
func TestCodeEditorLargeFile(t *testing.T) {
	n := 100000
	if smallRuns() {
		n = 10000
	}
	start := time.Now()
	c, r, h := newTestCode(t, bigCode(n))
	now := time.Unix(0, 0)
	r.clock = func() time.Time { return now }
	st := &lazyStyler{}
	c.SetStyler(st)
	frame := func() {
		t.Helper()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		r.Paint(h.Framebuffer())
	}
	frame()
	view := int(c.rect.H/c.LineHeight()) + 2
	if st.calls > view {
		t.Errorf("first frame styled %d lines, want at most %d", st.calls, view)
	}
	if len(c.rows) > view {
		t.Errorf("first frame laid out %d lines, want at most %d", len(c.rows), view)
	}

	// Jump to the end: the lines there show plain, and are styled
	// between frames, never all at once in one frame.
	st.calls, st.lines = 0, map[int]bool{}
	press(r, window.KeyEnd, window.ModPrimary)
	frame()
	if st.calls > view {
		t.Errorf("jump to end styled %d lines in one frame, want at most %d", st.calls, view)
	}
	if st.styled > lazyLookahead+view {
		t.Errorf("jump to end styled %d lines synchronously", st.styled)
	}
	last := c.Buffer().LineCount() - 1
	if !c.row(last).lazy {
		t.Error("the last line is not shown plain before idle styling reaches it")
	}
	for i := 0; i < 2*n/lazyIdleStep+10 && c.row(last).lazy; i++ {
		now = now.Add(10 * time.Millisecond)
		frame()
	}
	if c.row(last).lazy || !st.lines[last-1] {
		t.Errorf("idle styling did not reach the end: styled %d of %d", st.styled, st.total)
	}

	// Typing at the end lays out only the lines it changes.
	frame()
	before := st.calls
	for i := 0; i < 50; i++ {
		typeText(r, "x")
		frame()
	}
	if per := (st.calls - before) / 50; per > 3 {
		t.Errorf("typing restyled %d lines per keystroke, want at most 3", per)
	}
	if got := c.Buffer().Slice(c.Buffer().Len()-50, c.Buffer().Len()); string(got) != strings.Repeat("x", 50) {
		t.Errorf("typed text: %q", got)
	}

	// Scrolling to the middle lays out what comes into view only.
	before = st.calls
	c.ScrollTo(gfx.Point{Y: float64(n/2) * c.LineHeight()})
	frame()
	if d := st.calls - before; d > view+lazyLookahead {
		t.Errorf("scroll to the middle styled %d lines", d)
	}
	if len(c.rows) > 8*view+64 {
		t.Errorf("row cache holds %d lines", len(c.rows))
	}
	t.Logf("%d lines: %v", n, time.Since(start))
}

func TestCodeEditorPointer(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha beta\n\tgamma\nlast")
	r.Frame()
	lh := c.LineHeight()
	ox, oy := c.origin()
	wr := c.WindowRect()
	at := func(ln int, col float64) (float64, float64) {
		return wr.X + ox + col*c.cellW() + 1, wr.Y + oy + (float64(ln)+0.5)*lh
	}
	// A click after the tab of line 1 lands after it (tab stops at 4
	// columns: "gamma" starts at column 4).
	x, y := at(1, 4)
	click(r, x, y)
	if s, _ := c.Selection(); s != 12 {
		t.Errorf("click after the tab: %d, want 12", s)
	}
	// Double click selects a word.
	x, y = at(0, 7)
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
	if got := c.SelectedText(); got != "beta" {
		t.Errorf("double click: %q", got)
	}
	// A click on a line number selects the line.
	click(r, wr.X+4, wr.Y+oy+1.5*lh)
	if got := c.SelectedText(); got != "\tgamma\n" {
		t.Errorf("gutter click: %q", got)
	}
}

func TestCodeEditorIME(t *testing.T) {
	c, r, _ := newTestCode(t, "ab\ncd")
	c.Select(4, 4)
	c.IME(window.IMEEvent{Preedit: "にほ", CursorBegin: -1, CursorEnd: -1})
	r.Frame()
	if c.Text() != "ab\ncd" {
		t.Fatalf("preedit went into the text: %q", c.Text())
	}
	sp := c.TextInputSpec()
	if sp.Surrounding != "cd" || sp.Cursor != 1 {
		t.Errorf("surrounding %q cursor %d", sp.Surrounding, sp.Cursor)
	}
	c.IME(window.IMEEvent{Commit: "日本", CursorBegin: -1, CursorEnd: -1})
	if c.Text() != "ab\nc日本d" {
		t.Errorf("commit: %q", c.Text())
	}
	r.Frame()
}

func TestCodeEditorPaint(t *testing.T) {
	c, r, h := newTestCode(t, bigCode(40))
	c.SetStyler(&copyStyler{})
	c.Select(30, 60)
	r.Frame()
	r.Paint(h.Framebuffer())
	snapshot(t, r, "codeeditor")
	c.HideLineNumbers = true
	c.HideCurrentLine = true
	c.Invalidate()
	r.Frame()
	if c.gutterW() != 1 {
		t.Errorf("hidden gutter is %v wide", c.gutterW())
	}
}

// BenchmarkCodeEditorType types one character into the middle of a
// 100k-line file, then lays out and paints.
func BenchmarkCodeEditorType(b *testing.B) {
	c, r, h := newTestCode(b, bigCode(100000))
	c.Select(c.Buffer().Len()/2, c.Buffer().Len()/2)
	r.Frame()
	r.Paint(h.Framebuffer())
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		typeText(r, "x")
		r.Frame()
		r.Paint(h.Framebuffer())
	}
}

func TestCodeEditorCRLF(t *testing.T) {
	c, r, _ := newTestCode(t, "ab\r\ncd")
	c.Select(4, 4) // start of "cd"
	press(r, window.KeyBackspace, 0)
	if got := c.Text(); got != "abcd" {
		t.Errorf("backspace over CRLF: %q", got)
	}
	c.SetText("ab\r\ncd")
	c.Select(2, 2)
	press(r, window.KeyRight, 0)
	if s, _ := c.Selection(); s != 4 {
		t.Errorf("right over CRLF: %d", s)
	}
	press(r, window.KeyLeft, 0)
	if s, _ := c.Selection(); s != 2 {
		t.Errorf("left over CRLF: %d", s)
	}
	press(r, window.KeyDelete, 0)
	if got := c.Text(); got != "abcd" {
		t.Errorf("delete over CRLF: %q", got)
	}
	// Typed, input-method and pasted text with line breaks takes the
	// file's CRLF, whatever breaks it came with.
	c.SetText("a\r\nb\r\n")
	c.Select(1, 1)
	typeText(r, "x\ny")
	if got := c.Text(); got != "ax\r\ny\r\nb\r\n" {
		t.Errorf("typed: %q", got)
	}
	c.IME(window.IMEEvent{Commit: "p\nq", CursorBegin: -1, CursorEnd: -1})
	if got := c.Text(); got != "ax\r\nyp\r\nq\r\nb\r\n" {
		t.Errorf("IME commit: %q", got)
	}
	r.SetClipboard("3\r4\n5")
	press(r, window.KeyV, window.ModPrimary)
	if got := c.Text(); got != "ax\r\nyp\r\nq3\r\n4\r\n5\r\nb\r\n" {
		t.Errorf("paste: %q", got)
	}
	// An LF file gets LF for a lone CR.
	c.SetText("a\nb")
	c.Select(1, 1)
	typeText(r, "1\r2")
	if got := c.Text(); got != "a1\n2\nb" {
		t.Errorf("lone CR in an LF file: %q", got)
	}
}

// Deleting a selection is an undo step of its own: a Backspace after
// it does not merge into it.
func TestCodeEditorUndoSelectionDelete(t *testing.T) {
	c, r, _ := newTestCode(t, "abcdef")
	c.Select(2, 4)
	press(r, window.KeyBackspace, 0)
	press(r, window.KeyBackspace, 0)
	if got := c.Text(); got != "aef" {
		t.Fatalf("backspace: %q", got)
	}
	press(r, window.KeyZ, window.ModPrimary)
	if got := c.Text(); got != "abef" {
		t.Errorf("one undo: %q", got)
	}
}

// Scrolling a CodeEditor matches a full repaint: vertical scrolls copy
// the text and gutter, sideways ones repaint (the gutter stays put).
func TestCodeEditorScrollRepaint(t *testing.T) {
	for _, scale := range []float64{1, 1.5} {
		ah := newAgedHost(500, 300, 1)
		ah.scale = scale
		r := NewRoot(copyHost{ah}, testTheme(t, Light))
		c := NewCodeEditor()
		c.SetText(bigCode(400) + strings.Repeat("w", 300))
		c.SetStyler(&copyStyler{})
		r.SetContent(Padded(Pad(8), c))
		c.Focus()
		c.Select(100, 140)
		frame := func(what string) {
			t.Helper()
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			want := gfx.NewSurface(ah.shown.W, ah.shown.H)
			r.Paint(want)
			if n, at := diffPixels(ah.shown, want); n > 0 {
				t.Fatalf("scale %v, %s: %d pixels differ from a full repaint, first at %s", scale, what, n, at)
			}
		}
		frame("start")
		for i, d := range []gfx.Point{{Y: 13}, {Y: 40}, {X: 30}, {Y: -9}, {X: -12, Y: 7}, {Y: 300}} {
			c.s.scrollBy(d, false)
			frame(fmt.Sprint("scroll ", i))
		}
		typeText(r, "x")
		frame("typing")
	}
}

// A line whose tab becomes spaces (or the other way round) displays the
// same, so its layout comes from the pool; the tab map must still be
// the new line's (bughunt W1).
func TestCodeEditorPooledRowTabs(t *testing.T) {
	c, r, _ := newTestCode(t, "\tx\n    y")
	cw := c.cellW()
	c.Replace(0, 1, "    ") // tab to four spaces
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	if tabs := c.row(0).tabs; len(tabs) != 0 {
		t.Errorf("spaces line kept a tab map: %+v", tabs)
	}
	if x := c.caretX(0, 1); x > 1.5*cw {
		t.Errorf("caret after one space at %v, want about %v", x, cw)
	}
	// And back: spaces to a tab, with an edit above so both lines go
	// through the pool.
	c.SetText("    x\n\tx")
	r.Frame()
	c.Replace(0, 0, "a\n")
	r.Frame()
	// "a\n    x\n\tx": line 1 starts at byte 2, line 2 at byte 8.
	if x1, x4 := c.caretX(1, 6), c.caretX(2, 9); x1 < x4-0.5 || x1 > x4+0.5 {
		t.Errorf("four spaces end at %v, the tab at %v", x1, x4)
	}
	if x := c.caretX(1, 3); x > 1.5*cw {
		t.Errorf("caret after one space at %v, want about %v", x, cw)
	}
	if tabs := c.row(2).tabs; len(tabs) != 1 {
		t.Errorf("tab line has tab map %+v", tabs)
	}
}

// Tab on a whole line selected with its break (triple-click, a click on
// the line number) indents it rather than replacing it (bughunt W2).
func TestCodeEditorTabWholeLineWithBreak(t *testing.T) {
	c, r, _ := newTestCode(t, "alpha\nbeta\ngamma")
	a, b := c.lineBounds(6) // "beta\n"
	c.Select(a, b)
	press(r, window.KeyTab, 0)
	if got, want := c.Text(), "alpha\n    beta\ngamma"; got != want {
		t.Fatalf("Tab: %q, want %q", got, want)
	}
	press(r, window.KeyTab, window.ModShift)
	if got, want := c.Text(), "alpha\nbeta\ngamma"; got != want {
		t.Fatalf("Shift+Tab: %q, want %q", got, want)
	}
	// An empty line with its break: nothing to indent, nothing deleted.
	c.SetText("a\n\nb")
	c.Select(2, 3)
	press(r, window.KeyTab, 0)
	if got := c.Text(); got != "a\n\nb" {
		t.Errorf("Tab on an empty line: %q", got)
	}
}

// Right to left the vertical bar is at the left edge; the gutter starts
// clear of it, so it covers no line number and a click on the first
// digit selects the line (bughunt W3).
func TestCodeEditorRTLBarClearOfGutter(t *testing.T) {
	c := NewCodeEditor()
	c.SetText(bigCode(50000))
	r, _ := newTestRoot(t, 600, 400, c)
	r.SetDirection(DirRTL)
	r.Layout()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	strip := c.s.vbarStrip(gfx.Rect{W: c.rect.W, H: c.rect.H})
	if strip.X != 0 {
		t.Fatalf("bar strip at %v, want the left edge", strip)
	}
	cw, lh := c.cellW(), c.LineHeight()
	digits := len(fmt.Sprint(c.buf.LineCount()))
	first := c.gutterW() - 1 - cw - float64(digits)*cw // as Paint draws them
	if first < strip.X+strip.W {
		t.Errorf("line numbers start at %v, under the bar strip %v..%v", first, strip.X, strip.X+strip.W)
	}
	if c.textLeft() < c.gutterW() {
		t.Errorf("text at %v starts inside the gutter (%v)", c.textLeft(), c.gutterW())
	}
	wr := c.WindowRect()
	_, oy := c.origin()
	move(r, wr.X+strip.X+strip.W/2, wr.Y+oy+1.5*lh) // the bar widens on hover
	if c.s.hoverBar != 1 {
		t.Fatalf("pointer on the strip does not hover the bar")
	}
	click(r, wr.X+first+0.5, wr.Y+oy+1.5*lh)
	if s, e := c.Selection(); s != c.buf.LineStart(1) || e != c.buf.LineStart(2) {
		t.Errorf("click on line 2's first digit selected %d..%d", s, e)
	}
	// Left to right nothing moves.
	r.SetDirection(DirLTR)
	r.Layout()
	r.Frame()
	if want := 1 + math.Ceil(float64(digits+2)*cw); c.gutterW() != want {
		t.Errorf("LTR gutter %v, want %v", c.gutterW(), want)
	}
}
