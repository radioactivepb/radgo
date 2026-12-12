package widget

import (
	"testing"

	"git.radon.win/radon/radui-go/window"
)

// winIMEHost is a fake host that behaves like the Windows backend's
// input method code (window/ime_windows.go, #50), to check that it
// composes with the Root's own commit on focus change (#62) without
// committing twice:
//
//   - a mouse press while composing first sends the shown preedit as a
//     commit, then the press (winWindow.completeIME, called from
//     winWindow.button before the ButtonEvent is pushed);
//   - DisableTextInput cancels the composition without any event
//     (winWindow.cancelIME clears ww.text first, so the CPS_CANCEL
//     messages go to DefWindowProc) and detaches the context;
//   - while text input is off the input method sends nothing.
//
// Events go through a queue, as the backend pushes them to the app
// goroutine, and pump delivers them in order.
type winIMEHost struct {
	*testHost
	on       bool   // ww.text != nil
	preedit  string // ww.preedit
	queue    []window.Event
	disables int
}

func (h *winIMEHost) EnableTextInput(window.TextInputSpec) { h.on = true }

func (h *winIMEHost) DisableTextInput() {
	h.disables++
	h.on, h.preedit = false, "" // cancelIME: no event
}

// imeEvent is winWindow.imeEvent: it drops an update that changes
// nothing and remembers the preedit it sent.
func (h *winIMEHost) imeEvent(ev window.IMEEvent) {
	if !h.on {
		return
	}
	if ev.Commit == "" && ev.Preedit == "" && h.preedit == "" {
		return
	}
	h.preedit = ev.Preedit
	h.queue = append(h.queue, ev)
}

func (h *winIMEHost) compose(s string) {
	h.imeEvent(window.IMEEvent{Preedit: s, CursorBegin: -1, CursorEnd: -1})
}

func (h *winIMEHost) result(s string) {
	h.imeEvent(window.IMEEvent{Commit: s, CursorBegin: -1, CursorEnd: -1})
}

// click queues what winWindow.button sends for a left click at (x, y).
func (h *winIMEHost) click(x, y float64) {
	h.queue = append(h.queue, window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
	if h.on && h.preedit != "" { // completeIME
		h.result(h.preedit)
	}
	h.queue = append(h.queue,
		window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y},
		window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
}

func (h *winIMEHost) key(k window.Key) {
	h.queue = append(h.queue,
		window.KeyEvent{Key: k, Pressed: true},
		window.KeyEvent{Key: k, Pressed: false})
}

// pump delivers the queued events in order, then runs a Frame (which
// enables text input for the newly focused field).
func (h *winIMEHost) pump(r *Root) {
	for len(h.queue) > 0 {
		ev := h.queue[0]
		h.queue = h.queue[1:]
		r.Handle(ev)
	}
	r.Frame()
}

// winIMESetup builds two text fields, focuses the first and composes
// "にほん" in it through the fake Windows host. changes counts the first
// field's OnChange calls with a committed text.
func winIMESetup(t *testing.T) (r *Root, h *winIMEHost, a, b *TextField, changes *int) {
	t.Helper()
	h = &winIMEHost{testHost: newTestHost(400, 200)}
	r = NewRoot(h, testTheme(t, Light))
	a, b = NewTextField(""), textFieldWith("b")
	n := 0
	a.OnChange = func(s string) {
		if s != "" {
			n++
		}
	}
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	a.Focus()
	r.Frame()
	if !h.on {
		t.Fatal("text input not enabled for the focused field")
	}
	h.compose("にほ")
	h.compose("にほん")
	h.pump(r)
	n = 0
	return r, h, a, b, &n
}

// TestIMEWinClickOtherField: the backend's commit-before-press and the
// Root's commit on focus change land the composition in the old field
// once, not twice, and the new field gets nothing.
func TestIMEWinClickOtherField(t *testing.T) {
	r, h, a, b, changes := winIMESetup(t)
	br := b.WindowRect()
	h.click(br.X+br.W/2, br.Y+br.H/2)
	h.pump(r)
	if !b.Focused() {
		t.Fatal("click did not focus the second field")
	}
	if a.Text() != "にほん" || b.Text() != "b" {
		t.Errorf("a=%q b=%q, want a=%q b=%q", a.Text(), b.Text(), "にほん", "b")
	}
	if *changes != 1 {
		t.Errorf("old field's OnChange ran %d times with text, want 1", *changes)
	}
	if h.disables != 1 || !h.on {
		t.Errorf("host disables=%d on=%v, want one disable and text input on for the new field", h.disables, h.on)
	}
	// The new field composes as usual.
	h.compose("x")
	h.result("x")
	h.pump(r)
	if b.Text() != "bx" || a.Text() != "にほん" {
		t.Errorf("after composing in the new field: a=%q b=%q", a.Text(), b.Text())
	}
}

// TestIMEWinClickSameField: a click inside the composing field commits
// once and keeps the focus.
func TestIMEWinClickSameField(t *testing.T) {
	r, h, a, _, changes := winIMESetup(t)
	ar := a.WindowRect()
	h.click(ar.X+ar.W/2, ar.Y+ar.H/2)
	h.pump(r)
	if !a.Focused() || a.Text() != "にほん" || *changes != 1 {
		t.Errorf("focused=%v text=%q changes=%d, want true %q 1", a.Focused(), a.Text(), *changes, "にほん")
	}
	if h.disables != 0 {
		t.Errorf("host disabled %d times, want 0", h.disables)
	}
}

// TestIMEWinTab: a focus move with no click goes through the Root's
// commit only; the backend's cancel sends nothing.
func TestIMEWinTab(t *testing.T) {
	r, h, a, b, changes := winIMESetup(t)
	h.key(window.KeyTab)
	h.pump(r)
	if !b.Focused() || a.Text() != "にほん" || b.Text() != "b" || *changes != 1 {
		t.Errorf("b focused=%v a=%q b=%q changes=%d", b.Focused(), a.Text(), b.Text(), *changes)
	}
}

// TestIMEWinResultBeforeClick: the input method committed (Enter) just
// before the click, so the result is already queued; completeIME then
// sees no preedit and adds nothing.
func TestIMEWinResultBeforeClick(t *testing.T) {
	r, h, a, b, changes := winIMESetup(t)
	h.result("日本")
	br := b.WindowRect()
	h.click(br.X+br.W/2, br.Y+br.H/2)
	h.pump(r)
	if !b.Focused() || a.Text() != "日本" || b.Text() != "b" || *changes != 1 {
		t.Errorf("b focused=%v a=%q b=%q changes=%d", b.Focused(), a.Text(), b.Text(), *changes)
	}
}

// TestIMEWinResultAfterTab: the input method's result is queued behind
// a Tab press. The Root commits the shown preedit at the focus move and
// turns text input off, so the late result is dropped rather than
// typed into the new field or committed a second time.
func TestIMEWinResultAfterTab(t *testing.T) {
	r, h, a, b, changes := winIMESetup(t)
	h.key(window.KeyTab)
	h.result("にほん")
	h.pump(r)
	if !b.Focused() || a.Text() != "にほん" || b.Text() != "b" || *changes != 1 {
		t.Errorf("b focused=%v a=%q b=%q changes=%d", b.Focused(), a.Text(), b.Text(), *changes)
	}
}
