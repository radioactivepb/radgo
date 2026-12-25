package widget

import (
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/internal/clipwait"
	"git.radon.win/radon/radgo/radui/window"
)

// How the widgets paste (#391). On Linux the clipboard's text is with
// another program, which can take its time. A widget therefore asks with
// Root.paste, and while the answer is on its way the window goes on
// drawing. The Root then holds the user's input back, as events, and
// plays it once the paste is in. So everything the user does keeps its
// order without the widgets knowing of it: typed text, input method
// commits, Enter (which may send a form), undo, select all, a click that
// moves the caret or presses a button, a second paste, the close button.
//
//   - Where the data is at hand (the app's own clipboard, Windows, macOS,
//     a host that is no ClipboardRequester) the paste is done before
//     Root.paste returns, and nothing is held.
//   - Moving the pointer, scrolling and releases go through until there is
//     something to hold; from then on all input is held. Resizing,
//     drawing, timers and a drag from another program always go through.
//   - Input is held for at most pasteHold, counted anew when a paste came
//     and the next is asked for. If the paste is not there by then it is
//     given up, and the input goes on without it. With no
//     input waiting, a paste may take as long as RequestClipboard gives it.
//   - The paste goes where the caret of its widget is when it comes, which
//     only the program can have moved meanwhile; an edit by the program
//     moves the caret along. It is dropped, and the input goes on, when
//     its widget is hidden, disabled, read-only or out of the tree by
//     then, or its whole text was replaced (SetText).
//   - When the program moves the focus meanwhile, the paste and what was
//     typed before the move stay with the widgets they were meant for.
//   - A window that closes drops the paste and the input.

// pasteHold is how long input waits for a paste: as long as the window
// stood still for one before (window.App.Clipboard on Wayland).
const pasteHold = 2 * time.Second

// pasteWait is a paste that a widget asked for.
type pasteWait struct {
	w       *Base
	primary bool
	// apply puts the answer in. It may return types to ask for instead,
	// when what came was of no use.
	apply func(e window.ClipboardEvent) (again []string)
	// late, if set, wraps an apply that comes after Root.paste returned,
	// with what the widget's event handler does around it otherwise.
	late func(apply func())
	// still, if set, reports whether the widget still wants the paste.
	still func() bool

	cancel func()
	answer *window.ClipboardEvent
	isLate bool
}

// heldInput is an input event that waits for a paste.
type heldInput struct {
	ev window.Event
	at time.Time
	// focus had the focus when ev came, and moves was Root.focusMoves.
	focus Widget
	moves int
}

func init() {
	clipwait.PasteText = func(w any, primary bool, paste func(string)) {
		b := w.(Widget).WidgetBase()
		if b.root == nil {
			return
		}
		b.root.paste(&pasteWait{w: b, primary: primary, apply: func(e window.ClipboardEvent) []string {
			if len(e.Data) > 0 {
				paste(string(e.Data))
			}
			return nil
		}})
	}
}

// paste reads the clipboard for p, which wants one of types (best first;
// none means text), and applies it: before it returns when the data is at
// hand and no other paste is on its way.
func (r *Root) paste(p *pasteWait, types ...string) {
	r.pastes = append(r.pastes, p)
	r.askPaste(p, types)
	r.applyPastes()
	p.isLate = true
}

func (r *Root) askPaste(p *pasteWait, types []string) {
	q := window.ClipboardRequest{Types: types, Primary: p.primary}
	p.cancel = func() {}
	if r.hostClosed() {
		e := r.clipboardNow(q) // no event comes to a closed window
		p.answer = &e
		return
	}
	cancel := r.RequestClipboard(q, func(e window.ClipboardEvent) { p.answer = &e })
	if p.answer != nil {
		return
	}
	p.cancel = cancel
	if clipwait.AtHand != nil {
		if e, ok := clipwait.AtHand(r.host); ok {
			cancel() // forgets the callback
			e := e.(window.ClipboardEvent)
			p.answer, p.cancel = &e, func() {}
		}
	}
}

// wanted reports whether p can still go into its widget.
func (p *pasteWait) wanted(r *Root) bool {
	return p.w.root == r && typable(p.w) && (p.still == nil || p.still())
}

// typable reports whether the user could type into b: neither it nor a
// widget around it is hidden or disabled.
func typable(b *Base) bool {
	if b.hidden || b.Disabled() {
		return false
	}
	return b.parent == nil || shownInTree(b.parent)
}

// applyPastes applies the pastes that have their answer, in the order
// they were asked for, and drops those that are not wanted any more.
func (r *Root) applyPastes() {
	for len(r.pastes) > 0 {
		p := r.pastes[0]
		// One that is applied at once goes in whatever the widget's
		// state, as its own checks decide.
		if p.isLate && !p.wanted(r) {
			r.pastes = r.pastes[1:]
			p.cancel()
			continue
		}
		if p.answer == nil {
			return
		}
		r.pastes = r.pastes[1:]
		e := *p.answer
		p.answer = nil
		var again []string
		if p.isLate {
			r.pasteCame = r.now()
			r.asInput(func() {
				r.hold()
				defer r.release()
				defer r.showTyping()()
				do := func() { again = p.apply(e) }
				if p.late != nil {
					p.late(do)
				} else {
					do()
				}
			})
		} else {
			again = p.apply(e)
		}
		if len(again) > 0 {
			r.pastes = slices.Insert(r.pastes, 0, p)
			r.askPaste(p, again)
		}
	}
	r.pastes = nil
}

// asInput runs fn, which handles input the user made earlier: a focus
// move it makes is the user's own, and what was typed next follows it.
func (r *Root) asInput(fn func()) {
	was, focus, composing := r.focusMoves, r.focus, r.tiPreedit != ""
	fn()
	r.focusMoves = was
	if r.focus != focus && !composing && len(r.held) > 0 {
		// Text input is off until the next Frame turns it on for the new
		// field, and what an input method commits is dropped, as it can
		// only be the old field's. Here it may have been typed after the
		// Tab, both long ago.
		r.syncTextInput()
	}
}

// holdsInput reports whether ev is input that has to wait for a paste,
// and keeps it then.
func (r *Root) holdsInput(ev window.Event) bool {
	if len(r.pastes) == 0 && len(r.held) == 0 {
		return false
	}
	if h, ok := r.host.(*window.Window); ok && ev.Target() != nil && ev.Target().Toplevel() != h {
		return false // another window's, which Handle ignores
	}
	if _, ok := ev.(window.ClipboardEvent); ok {
		return false // before looking at the time: it may be just in time
	}
	r.playHeld()
	if len(r.pastes) == 0 || !isInput(ev) || len(r.held) == 0 && !r.startsHold(ev) {
		return false
	}
	r.held = append(r.held, heldInput{ev: ev, at: r.now(), focus: r.focus, moves: r.focusMoves})
	r.wakeForHeld()
	return true
}

// isInput reports whether ev is something the user did in the window. A
// drag is not among them: its events want an answer while they are
// handled.
func isInput(ev window.Event) bool {
	switch ev.(type) {
	case window.KeyEvent, window.TextEvent, window.IMEEvent, window.PointerEvent, window.ButtonEvent,
		window.ScrollEvent, window.TouchEvent, window.PenEvent, window.GestureEvent, window.MenuEvent,
		window.RelativeMotionEvent, window.FocusEvent, window.CloseEvent:
		return true
	}
	return false
}

// startsHold reports whether ev has to wait for a paste when no input
// does yet. The rest can go ahead of the paste: it changes neither text
// nor caret. That matters because a paste is given up when input has
// waited for long, and every Ctrl+V ends with the release of two keys.
func (r *Root) startsHold(ev window.Event) bool {
	switch e := ev.(type) {
	case window.KeyEvent:
		switch e.Key {
		case window.KeyLeftShift, window.KeyRightShift, window.KeyLeftCtrl, window.KeyRightCtrl,
			window.KeyLeftAlt, window.KeyRightAlt, window.KeyLeftSuper, window.KeyRightSuper:
			return false
		}
		return e.Pressed
	case window.TextEvent, window.MenuEvent, window.CloseEvent:
		return true
	case window.IMEEvent:
		return e.Commit != "" || e.Preedit != "" || e.DeleteBefore > 0 || e.DeleteAfter > 0 || r.tiPreedit != ""
	case window.ButtonEvent:
		return e.Pressed
	case window.TouchEvent:
		return e.Kind == window.TouchDown
	case window.PointerEvent:
		return r.buttons&buttonBit(window.ButtonLeft) != 0 // selecting by a drag
	}
	return false
}

// playHeld applies the pastes that came and plays the input that waited
// for them, up to the next paste that has to wait.
func (r *Root) playHeld() {
	for len(r.pastes) > 0 || len(r.held) > 0 {
		if r.hostClosed() {
			r.dropPastes()
			return
		}
		r.applyPastes()
		if len(r.pastes) > 0 {
			if len(r.held) == 0 || r.now().Before(r.heldUntil()) {
				break
			}
			r.pastes[0].cancel()
			r.pastes = r.pastes[1:]
			continue // the next one may have its answer
		}
		if len(r.held) > 0 {
			h := r.held[0]
			r.held[0] = heldInput{}
			r.held = r.held[1:]
			r.asInput(func() { r.playInput(h) })
		}
	}
	r.wakeForHeld()
}

func (r *Root) playInput(h heldInput) {
	ev := h.ev
	if r.tool != nil && r.syncToolHeld() {
		var ok bool
		if ev, ok = blockedInput(ev); !ok {
			return
		}
	}
	if _, ok := ev.(window.CloseEvent); ok {
		r.closeAsked()
		return
	}
	if h.moves == r.focusMoves {
		r.handle(ev)
		return
	}
	switch ev.(type) {
	case window.KeyEvent, window.TextEvent, window.IMEEvent:
	default:
		r.handle(ev)
		return
	}
	// The program moved the focus after this was typed.
	if f := h.focus; f != nil && (f.WidgetBase().root != r || !typable(f.WidgetBase())) {
		return
	}
	r.hold()
	defer r.release()
	switch e := ev.(type) {
	case window.KeyEvent:
		r.mods = e.Mods
		r.keyTo(h.focus, &KeyEvent{Key: e.Key, Code: e.Code, Pressed: e.Pressed, Repeat: e.Repeat, Mods: e.Mods, Layout: e.Layout})
	case window.TextEvent:
		r.textTo(h.focus, e.Text)
	case window.IMEEvent:
		if c, ok := h.focus.(TextInputClient); ok {
			// Its composition is over: only a commit counts.
			e.Preedit, e.CursorBegin, e.CursorEnd = "", -1, -1
			c.IME(e)
		}
	}
}

// heldUntil is when the input that waits goes on without the paste: pasteHold
// after the oldest came, or after the last paste that was answered.
func (r *Root) heldUntil() time.Time {
	from := r.held[0].at
	if r.pasteCame.After(from) {
		from = r.pasteCame
	}
	return from.Add(pasteHold)
}

// wakeForHeld has the loop wake up, for Frame to look, when the oldest
// held input has waited long enough.
func (r *Root) wakeForHeld() {
	var due time.Time
	if len(r.held) > 0 {
		due = r.heldUntil()
	}
	if due.Equal(r.heldDue) {
		return
	}
	if r.heldWake != nil {
		r.heldWake()
		r.heldWake = nil
	}
	if r.heldDue = due; !due.IsZero() {
		r.heldWake = r.After(due.Sub(r.now()), func() {})
	}
}

// dropPastes forgets the pastes on their way and the input that waits.
func (r *Root) dropPastes() {
	for _, p := range r.pastes {
		p.cancel()
	}
	r.pastes, r.held = nil, nil
	r.wakeForHeld()
}
