package widget

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/clipwait"
	"git.radon.win/radon/radgo/radui/window"
)

// lateRoot is a Root on a host that answers clipboard requests when the
// test says so, with a clock that the test moves.
type lateRoot struct {
	*Root
	h   *clipReadHost
	now time.Time
}

func newLateRoot(t testing.TB, w, h int, content Widget) *lateRoot {
	l := &lateRoot{h: &clipReadHost{testHost: newTestHost(w, h)}, now: time.Now()}
	l.Root = NewRoot(l.h, testTheme(t, Light))
	l.clock = func() time.Time { return l.now }
	l.SetContent(content)
	l.Layout()
	return l
}

// send answers request id (from 1) with text.
func (l *lateRoot) send(id int, text string) {
	l.Handle(window.ClipboardEvent{ID: id, Type: window.MimeText, Data: []byte(text)})
}

func (l *lateRoot) press(k window.Key, m window.Mods) {
	l.Handle(window.KeyEvent{Key: k, Pressed: true, Mods: m})
	l.Handle(window.KeyEvent{Key: k, Mods: m})
}

func (l *lateRoot) typeText(s string) {
	for _, c := range s {
		l.Handle(window.TextEvent{Text: string(c)})
	}
}

// pass lets d go by and runs a frame.
func (l *lateRoot) pass(t testing.TB, d time.Duration) {
	t.Helper()
	l.now = l.now.Add(d)
	if err := l.Frame(); err != nil {
		t.Fatal(err)
	}
}

func (l *lateRoot) click(p gfx.Point, b window.Button) {
	l.Handle(window.PointerEvent{Kind: window.PointerMove, X: p.X, Y: p.Y})
	l.Handle(window.ButtonEvent{Button: b, Pressed: true, X: p.X, Y: p.Y})
	l.Handle(window.ButtonEvent{Button: b, X: p.X, Y: p.Y})
}

// Everything the user does between Ctrl+V and the text keeps its order.
func TestPasteLateOrder(t *testing.T) {
	f := NewTextField("")
	var sent []string
	f.OnSubmit = func(s string) { sent = append(sent, s) }
	l := newLateRoot(t, 300, 60, f)
	l.SetFocus(f)
	l.typeText("a")
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("bc")
	l.press(window.KeyEnter, 0)
	l.press(window.KeyV, window.ModPrimary)
	l.Handle(window.IMEEvent{Preedit: "é", CursorBegin: -1, CursorEnd: -1})
	l.Handle(window.IMEEvent{Commit: "é", CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "a" || len(sent) != 0 || len(l.h.asked) != 1 {
		t.Fatalf("before the text came: %q, sent %q, %d requests", f.Text(), sent, len(l.h.asked))
	}
	l.send(1, "ONE\r\nx")
	if f.Text() != "aONE xbc" || !slices.Equal(sent, []string{"aONE xbc"}) || len(l.h.asked) != 2 {
		t.Fatalf("first paste: %q, sent %q, %d requests", f.Text(), sent, len(l.h.asked))
	}
	l.press(window.KeyA, window.ModPrimary)
	l.press(window.KeyC, window.ModPrimary)
	l.typeText("z")
	l.press(window.KeyZ, window.ModPrimary)
	l.send(2, "TWO")
	if f.Text() != "aONE xbcTWOé" || l.Clipboard() != "aONE xbcTWOé" {
		t.Fatalf("second paste: %q, copied %q", f.Text(), l.Clipboard())
	}
	// The pastes are undo steps of their own, as ever.
	for _, want := range []string{"aONE xbcTWO", "aONE xbc", "aONE x", "a", ""} {
		if l.press(window.KeyZ, window.ModPrimary); f.Text() != want {
			t.Fatalf("undo: %q, want %q", f.Text(), want)
		}
	}
	if len(l.held) != 0 || l.pastes != nil || l.heldWake != nil {
		t.Errorf("left over: %d events, %d pastes", len(l.held), len(l.pastes))
	}
}

// The same input gives the same result whether the data is at hand or
// comes at any later point.
func TestPasteLateSameAsAtOnce(t *testing.T) {
	was := clipwait.AtHand
	defer func() { clipwait.AtHand = was }()
	kinds := map[string]func() (Widget, func() string){
		"field": func() (Widget, func() string) {
			f := NewTextField("")
			f.SetMaxLength(40)
			n := 0
			f.OnSubmit = func(string) { n++ }
			f.Filter = func(r rune) bool { return r != 'x' }
			return f, func() string { return fmt.Sprintf("%q %d %d %d", f.Text(), f.ed.anchor, f.ed.caret, n) }
		},
		"area": func() (Widget, func() string) {
			a := NewTextArea()
			return a, func() string { return fmt.Sprintf("%q %d %d", a.Text(), a.ed.anchor, a.ed.caret) }
		},
		"code": func() (Widget, func() string) {
			c := NewCodeEditor()
			return c, func() string {
				a, b := c.Selection()
				return fmt.Sprintf("%q %d %d", c.Text(), a, b)
			}
		},
		"rich": func() (Widget, func() string) {
			e := NewRichEditor(nil)
			return e, func() string {
				a, b := e.Selection()
				return fmt.Sprintf("%q %d %d", e.Markdown(), a, b)
			}
		},
	}
	run := func(kind string, seed uint64, late bool) string {
		w, dump := kinds[kind]()
		// So tall that nothing scrolls: where a click lands would depend on
		// how far the scrolling got.
		l := newLateRoot(t, 300, 3000, w)
		if e, ok := w.(*RichEditor); ok {
			e.Focus()
		} else {
			l.SetFocus(w)
		}
		answered := 0
		answer := func(id int) window.ClipboardEvent {
			q := l.h.asked[id-1]
			e := window.ClipboardEvent{ID: id, Type: window.MimeText, Data: fmt.Appendf(nil, "<%d>x\nq", id)}
			if q.Primary {
				e.Data = fmt.Appendf(nil, "(%d)", id)
			} else if slices.Contains(q.Types, window.MimeHTML) && id%2 == 0 {
				e.Type, e.Data = window.MimeHTML, fmt.Appendf(nil, "<b>B%d</b>", id)
			}
			return e
		}
		clipwait.AtHand = func(any) (any, bool) {
			if late {
				return nil, false
			}
			answered = len(l.h.asked)
			return answer(answered), true
		}
		in := rand.New(rand.NewPCG(seed, 1))
		when := rand.New(rand.NewPCG(seed, 2))
		give := func() bool {
			if answered >= len(l.h.asked) {
				return false
			}
			answered++
			l.Handle(answer(answered))
			return true
		}
		for range 60 {
			switch in.IntN(12) {
			case 0, 1:
				l.press(window.KeyV, window.ModPrimary)
			case 2:
				l.press(window.KeyInsert, window.ModShift)
			case 3:
				l.press(window.KeyZ, window.ModPrimary)
			case 4:
				l.press(window.KeyZ, window.ModPrimary|window.ModShift)
			case 5:
				l.press(window.KeyEnter, 0)
			case 6:
				l.press(window.KeyLeft, []window.Mods{0, window.ModShift}[in.IntN(2)])
			case 7:
				l.press(window.KeyBackspace, 0)
			case 8:
				l.Handle(window.IMEEvent{Commit: "é", CursorBegin: -1, CursorEnd: -1})
			case 9:
				b := []window.Button{window.ButtonLeft, window.ButtonMiddle}[in.IntN(2)]
				l.click(gfx.Point{X: 20 + 60*in.Float64(), Y: 12 + 30*in.Float64()}, b)
				l.now = l.now.Add(time.Second / 1000)
			case 10:
				if in.IntN(4) == 0 {
					l.press(window.KeyA, window.ModPrimary)
				}
			default:
				l.typeText(string(rune('a' + in.IntN(26))))
			}
			if when.IntN(5) == 0 {
				give()
			}
			if when.IntN(3) == 0 {
				l.Layout()
			}
		}
		for give() {
		}
		if len(l.pastes)+len(l.held) != 0 {
			t.Fatalf("%s, seed %d: %d pastes and %d events left", kind, seed, len(l.pastes), len(l.held))
		}
		l.pass(t, 0)
		out := dump()
		for range 8 {
			l.press(window.KeyZ, window.ModPrimary)
			out += "\n" + dump()
		}
		return out
	}
	seeds := uint64(30)
	if smallRuns() {
		seeds = 12
	}
	for kind := range kinds {
		for seed := range seeds {
			if a, b := run(kind, seed, false), run(kind, seed, true); a != b {
				t.Fatalf("%s, seed %d:\nat once\n%s\nlate\n%s", kind, seed, a, b)
			}
		}
	}
}

// Input waits 2 seconds for a paste; then the paste is given up. A paste
// for which nothing waits has all the time it needs.
func TestPasteGivenUp(t *testing.T) {
	f := NewTextField("")
	l := newLateRoot(t, 300, 60, f)
	l.SetFocus(f)
	l.pass(t, 0)
	l.press(window.KeyV, window.ModPrimary)
	l.Handle(window.PointerEvent{Kind: window.PointerMove, X: 5, Y: 5})
	l.Handle(window.KeyEvent{Key: window.KeyLeftCtrl})
	l.pass(t, time.Minute)
	if len(l.h.cancelled) != 0 || len(l.pastes) != 1 || len(l.held) != 0 {
		t.Fatalf("no input waits: cancelled %v", l.h.cancelled)
	}
	l.typeText("ab")
	l.pass(t, pasteHold-time.Millisecond)
	if f.Text() != "" {
		t.Fatalf("input went ahead: %q", f.Text())
	}
	f.ed.blinkStop() // its timer is no part of this
	if d := l.Deadline(); d != time.Millisecond {
		t.Errorf("Deadline %v, want 1ms", d)
	}
	l.press(window.KeyV, window.ModPrimary) // held just before
	l.typeText("c")
	l.pass(t, time.Millisecond)
	if f.Text() != "ab" || !slices.Equal(l.h.cancelled, []int{1}) {
		t.Fatalf("after the limit: %q, cancelled %v", f.Text(), l.h.cancelled)
	}
	l.send(1, "LATE")
	l.send(2, "ok")
	if f.Text() != "abokc" {
		t.Errorf("then %q", f.Text())
	}

	// However many pastes of a program that is stuck there are, nothing
	// waits longer than that.
	f.SetText("")
	for range 30 {
		l.press(window.KeyV, window.ModPrimary)
	}
	l.typeText("x")
	l.pass(t, pasteHold)
	if f.Text() != "x" {
		t.Errorf("30 pastes: %q", f.Text())
	}
	// An answer that comes with the frame that would give up counts.
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("y")
	l.now = l.now.Add(pasteHold)
	l.send(len(l.h.asked), "P")
	if f.Text() != "xPy" {
		t.Errorf("just in time: %q", f.Text())
	}
	// Nothing to paste.
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("z")
	l.Handle(window.ClipboardEvent{ID: len(l.h.asked), Err: window.ErrNoClipboardData})
	if f.Text() != "xPyz" {
		t.Errorf("no data: %q", f.Text())
	}
}

// What becomes of a paste when the program changes something before the
// text is there. In each case "ab" is typed after Ctrl+V.
func TestPasteLateProgramChanges(t *testing.T) {
	type env struct {
		l     *lateRoot
		f     *TextField
		other *TextField
		box   *Flex
	}
	for _, tc := range []struct {
		name          string
		do            func(e env)
		field, other  string
		wantCancelled bool
	}{
		{"nothing", func(env) {}, "12Pab3", "", false},
		{"focus", func(e env) { e.l.SetFocus(e.other) }, "12Pab3", "", false},
		{"no focus", func(e env) { e.l.SetFocus(nil) }, "12Pab3", "", false},
		{"SetText", func(e env) { e.f.SetText("new") }, "newab", "", true},
		{"Replace before", func(e env) { e.f.Replace(0, 1, "long") }, "long2Pab3", "", false},
		{"Select", func(e env) { e.f.Select(0, 1) }, "Pab23", "", false},
		{"read-only", func(e env) { e.f.SetReadOnly(true) }, "123", "", true},
		{"disabled", func(e env) { e.f.SetDisabled(true) }, "123", "", true},
		{"hidden", func(e env) { e.f.SetHidden(true) }, "123", "", true},
		{"hidden around", func(e env) { e.box.SetHidden(true) }, "123", "", true},
		{"removed", func(e env) { e.box.Remove(e.f) }, "123", "", true},
		{"removed, other focused", func(e env) { e.box.Remove(e.f); e.l.SetFocus(e.other) }, "123", "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := env{f: NewTextField(""), other: NewTextField("")}
			e.box = Column(e.f)
			e.l = newLateRoot(t, 300, 200, Column(e.box, e.other))
			e.f.SetText("123")
			e.l.SetFocus(e.f)
			e.f.Select(2, 2)
			e.l.press(window.KeyV, window.ModPrimary)
			e.l.typeText("ab")
			tc.do(e)
			e.l.pass(t, 0)
			if tc.wantCancelled {
				if len(e.l.h.cancelled) != 1 || len(e.l.held) != 0 {
					t.Errorf("cancelled %v, %d events held", e.l.h.cancelled, len(e.l.held))
				}
			}
			e.l.send(1, "P")
			if e.f.Text() != tc.field || e.other.Text() != tc.other {
				t.Errorf("got %q and %q, want %q and %q", e.f.Text(), e.other.Text(), tc.field, tc.other)
			}
			if tc.name == "focus" { // what is typed from now on
				e.l.typeText("c")
				if e.other.Text() != "c" {
					t.Errorf("other field: %q", e.other.Text())
				}
			}
		})
	}
}

// Tab and clicks that waited move the focus for what comes after them.
func TestPasteLateFocusByUser(t *testing.T) {
	a, b := NewTextField(""), NewTextField("")
	clicks := 0
	btn := NewButton("Send", func() { clicks++ })
	l := newLateRoot(t, 300, 200, Column(a, b, btn))
	l.SetFocus(a)
	l.press(window.KeyV, window.ModPrimary)
	l.press(window.KeyTab, 0)
	l.typeText("b")
	r := btn.WindowRect()
	l.click(gfx.Point{X: r.X + 5, Y: r.Y + 5}, window.ButtonLeft)
	if clicks != 0 {
		t.Fatal("the button was pressed before the paste")
	}
	l.send(1, "P")
	if a.Text() != "P" || b.Text() != "b" || clicks != 1 {
		t.Errorf("%q, %q, %d clicks", a.Text(), b.Text(), clicks)
	}

	// The paste moves the focus itself (a code entered field by field).
	a.SetText("")
	b.SetText("")
	a.OnChange = func(string) { l.SetFocus(b) }
	l.SetFocus(a)
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("2")
	l.send(2, "1")
	if a.Text() != "1" || b.Text() != "2" {
		t.Errorf("focus from OnChange: %q, %q", a.Text(), b.Text())
	}
}

// A paste into a field that lost the focus is validated, as the field was
// when it was left.
func TestPasteLateValidates(t *testing.T) {
	f, other := NewTextField(""), NewTextField("")
	f.Validate = func(s string) error {
		if s != "" {
			return fmt.Errorf("bad")
		}
		return nil
	}
	l := newLateRoot(t, 300, 200, Column(f, other))
	l.SetFocus(f)
	l.press(window.KeyV, window.ModPrimary)
	l.SetFocus(other)
	l.send(1, "x")
	if f.Err() == nil {
		t.Error("no error shown")
	}
}

// Closing the window waits for a paste as other input does; a window that
// the program closes drops it.
func TestPasteLateClose(t *testing.T) {
	f := NewTextField("")
	l := newLateRoot(t, 300, 60, f)
	l.SetFocus(f)
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("a")
	var seen []string
	l.OnClose = func() bool { seen = append(seen, f.Text()); return false }
	if !l.holdsInput(window.CloseEvent{}) || len(seen) != 0 {
		t.Fatalf("the close went ahead: %q", seen)
	}
	l.send(1, "P")
	if !slices.Equal(seen, []string{"Pa"}) {
		t.Errorf("OnClose saw %q", seen)
	}
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("b")
	l.frameClosed()
	l.send(2, "Q")
	if f.Text() != "Pa" || len(l.held)+len(l.pastes) != 0 || !slices.Equal(l.h.cancelled, []int{2}) {
		t.Errorf("after closing: %q, cancelled %v", f.Text(), l.h.cancelled)
	}
}

// Pastes by the program and the menu keep their order too, whatever order
// the answers come in, and an editor scrolls to a late paste.
func TestPasteLateMethods(t *testing.T) {
	a, c := NewTextArea(), NewCodeEditor()
	l := newLateRoot(t, 300, 300, Column(a, c))
	a.Paste()
	c.Paste()
	a.Paste()
	l.send(3, "3")
	if a.Text() != "" {
		t.Fatalf("the third went first: %q", a.Text())
	}
	l.send(1, "1")
	l.send(2, strings.Repeat("line\n", 100))
	if a.Text() != "13" || len(c.Text()) != 500 {
		t.Errorf("area %q, code %d bytes", a.Text(), len(c.Text()))
	}
	if c.Offset().Y == 0 {
		t.Error("the code editor did not scroll to the caret")
	}
	for _, m := range a.EditMenu() {
		if m.Label == l.Strings().Paste {
			m.Action()
		}
	}
	l.send(4, "4")
	if a.Text() != "134" {
		t.Errorf("from the menu: %q", a.Text())
	}
	a.SetReadOnly(true)
	l.SetFocus(a)
	l.press(window.KeyV, window.ModPrimary)
	if len(l.h.asked) != 4 {
		t.Error("a read-only area asked for the clipboard")
	}
}

// picturesHost lists what is on the clipboard, which a rich paste asks for
// on Windows and macOS only.
type picturesHost struct{ *clipReadHost }

func (picturesHost) ClipboardTypes() []string {
	return []string{window.MimeText, window.MimePNG, "image/gif"}
}
func (picturesHost) ClipboardData(string) ([]byte, bool)      { return nil, false }
func (picturesHost) SetClipboardData(map[string][]byte) error { return nil }

// A RichEditor asks for the types it can take, best first, and for the
// next ones when the first gives nothing to paste.
func TestRichPasteLateTypes(t *testing.T) {
	e := NewRichEditor(nil)
	var pic string
	e.OnPasteImage = func(m string, d []byte) (InlineImage, bool) { pic = m; return InlineImage{}, false }
	l := newLateRoot(t, 300, 200, e)
	l.host = picturesHost{l.h}
	e.Focus()
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("z")
	q := l.h.asked[0].Types
	if len(q) < 4 || q[0] != mimeMarkdown || q[1] != window.MimeHTML || q[2] != window.MimePNG || q[len(q)-1] != window.MimeText {
		t.Fatalf("asked for %q", q)
	}
	l.Handle(window.ClipboardEvent{ID: 1, Type: window.MimeHTML, Data: []byte("<script>x</script>")})
	if len(l.h.asked) != 2 || !slices.Equal(l.h.asked[1].Types, q[2:]) {
		t.Fatalf("then asked for %+v", l.h.asked[1:])
	}
	l.Handle(window.ClipboardEvent{ID: 2, Type: window.MimeText, Data: []byte("*t*")})
	if e.Text() != "*t*z" {
		t.Errorf("text %q", e.Text())
	}
	l.press(window.KeyV, window.ModPrimary)
	l.Handle(window.ClipboardEvent{ID: 3, Type: "image/gif", Data: []byte("GIF")})
	if pic != "image/gif" {
		t.Errorf("picture %q", pic)
	}
	l.press(window.KeyV, window.ModPrimary|window.ModShift)
	if got := l.h.asked[3].Types; len(got) != 0 {
		t.Errorf("without formats: asked for %q", got)
	}
	l.send(4, "**p**")
	if e.Text() != "*t*z**p**" {
		t.Errorf("without formats: %q", e.Text())
	}
}

// The middle button pastes the primary selection where it was pressed.
func TestPasteLatePrimary(t *testing.T) {
	a := NewTextArea()
	l := newLateRoot(t, 300, 200, a)
	a.SetText("one\ntwo")
	a.SetFocusable(true)
	l.pass(t, 0)
	l.click(gfx.Point{X: 290, Y: 10}, window.ButtonMiddle)
	l.typeText("!")
	if len(l.h.asked) != 1 || !l.h.asked[0].Primary {
		t.Fatalf("asked %+v", l.h.asked)
	}
	l.send(1, "P")
	if a.Text() != "oneP!\ntwo" {
		t.Errorf("got %q", a.Text())
	}
}

// A key pressed with no focus stays a shortcut when the program sets one.
func TestPasteLateNoFocus(t *testing.T) {
	a, b := NewTextArea(), NewTextField("")
	l := newLateRoot(t, 300, 200, Column(a, b))
	keys := 0
	l.OnKey = func(e *KeyEvent) bool { keys++; return true }
	a.Paste()
	l.press(window.KeyJ, 0)
	l.typeText("j")
	l.SetFocus(b)
	l.send(1, "P")
	if a.Text() != "P" || b.Text() != "" || keys != 1 {
		t.Errorf("%q, %q, %d keys", a.Text(), b.Text(), keys)
	}
}

// lateIMEHost is a clipReadHost with an input method.
type lateIMEHost struct {
	*clipReadHost
	on bool
}

func (h *lateIMEHost) EnableTextInput(window.TextInputSpec) { h.on = true }
func (h *lateIMEHost) DisableTextInput()                    { h.on = false }

// An input method's text that waited behind a Tab goes to the next field.
func TestPasteLateIMEAfterTab(t *testing.T) {
	a, b := NewTextField(""), NewTextField("")
	h := &lateIMEHost{clipReadHost: &clipReadHost{testHost: newTestHost(300, 200)}}
	r := NewRoot(h, testTheme(t, Light))
	r.SetContent(Column(a, b))
	r.Handle(window.FocusEvent{Focused: true})
	r.SetFocus(a)
	r.Frame()
	ime := func(s string) { r.Handle(window.IMEEvent{Commit: s, CursorBegin: -1, CursorEnd: -1}) }
	r.Handle(window.KeyEvent{Key: window.KeyV, Pressed: true, Mods: window.ModPrimary})
	ime("é")
	r.Handle(window.KeyEvent{Key: window.KeyTab, Pressed: true})
	ime("ü")
	r.Handle(window.ClipboardEvent{ID: 1, Type: window.MimeText, Data: []byte("P")})
	if a.Text() != "Pé" || b.Text() != "ü" || !h.on {
		t.Errorf("%q and %q, text input on: %v", a.Text(), b.Text(), h.on)
	}
}

// An input method's text that waited when the program moved the focus
// stays with its field.
func TestPasteLateIMEFocusMoved(t *testing.T) {
	a, b := NewTextField(""), NewTextField("")
	l := newLateRoot(t, 300, 200, Column(a, b))
	l.SetFocus(a)
	l.press(window.KeyV, window.ModPrimary)
	l.Handle(window.IMEEvent{Commit: "é", Preedit: "x", CursorBegin: -1, CursorEnd: -1})
	l.SetFocus(b)
	l.Handle(window.IMEEvent{Commit: "ü", CursorBegin: -1, CursorEnd: -1})
	l.send(1, "P")
	if a.Text() != "Pé" || a.ed.preedit != "" || b.Text() != "ü" {
		t.Errorf("%q (composing %q) and %q", a.Text(), a.ed.preedit, b.Text())
	}
}

// A paste asked for while another was on its way has its own 2 seconds.
func TestPasteSecondIsWaitedFor(t *testing.T) {
	f := NewTextArea()
	l := newLateRoot(t, 300, 60, f)
	l.SetFocus(f)
	l.press(window.KeyV, window.ModPrimary)
	l.typeText("-")
	l.press(window.KeyV, window.ModPrimary) // held
	l.pass(t, 1900*time.Millisecond)
	l.send(1, "ONE") // within 2 s: the second is asked for now
	l.pass(t, 200*time.Millisecond)
	l.pass(t, 300*time.Millisecond)
	l.send(2, "TWO") // 0.5 s after it was asked for
	if f.Text() != "ONE-TWO" {
		t.Errorf("second paste lost: %q", f.Text())
	}
}

// Two Ctrl+V in a row, a source that takes 1.1 s to answer each.
func TestPasteTwiceSlowly(t *testing.T) {
	f := NewTextArea()
	l := newLateRoot(t, 300, 60, f)
	l.SetFocus(f)
	l.press(window.KeyV, window.ModPrimary)
	l.press(window.KeyV, window.ModPrimary)
	l.pass(t, 1100*time.Millisecond)
	l.send(1, "ONE")
	l.pass(t, 1000*time.Millisecond)
	l.pass(t, 100*time.Millisecond)
	l.send(2, "TWO")
	if f.Text() != "ONETWO" {
		t.Errorf("got %q, want both", f.Text())
	}
}
