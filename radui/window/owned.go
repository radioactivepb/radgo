package window

import (
	"errors"
	"slices"
)

// Owned and modal windows (Options.Owner and Options.Modal).
//
// The shared part lives here: checking the owner, closing, hiding and
// showing owned windows with their owner, and holding back the owner's
// input while a modal window is open (App.admit, called from
// PollTimeout as each event is handed to the app). Each backend adds
// its own hints in its newWindow: the owner's handle, the dialog
// window type and the modal state.

// ErrBadOwner is returned by NewWindow when Options.Owner is closed,
// hidden, a popup, a layer surface (Options.Layer) or a window of another
// App, and for a layer surface with any Owner.
var ErrBadOwner = errors.New("window: owner must be an open, shown top-level window of the same app")

// Owner returns the window this one belongs to (Options.Owner), or nil.
// It is unrelated to Parent, which is a popup's window.
func (w *Window) Owner() *Window { return w.owner }

// Modal reports whether the window was opened with Options.Modal and
// an Owner: while it is open and shown, its owner gets no input.
func (w *Window) Modal() bool { return w.modal }

// checkOwner reports ErrBadOwner when o.Owner cannot own a new window
// of a.
func (a *App) checkOwner(o Options) error {
	ow := o.Owner
	if ow == nil {
		return nil
	}
	if ow.app != a || ow.closed || ow.hidden || ow.parent != nil || ow.layer != nil {
		return ErrBadOwner
	}
	return nil
}

// closeOwned closes the windows w owns, topmost (newest) first.
func (w *Window) closeOwned() {
	for len(w.owned) > 0 {
		w.owned[len(w.owned)-1].Close()
	}
}

// leaveOwner takes a closing window out of its owner's list.
func (w *Window) leaveOwner() {
	if ow := w.owner; ow != nil {
		if i := slices.Index(ow.owned, w); i >= 0 {
			ow.owned = slices.Delete(ow.owned, i, i+1)
		}
	}
}

// hideOwned hides the shown windows w owns, topmost first, marking
// them to come back when w is shown again.
func (w *Window) hideOwned() {
	for i := len(w.owned) - 1; i >= 0; i-- {
		ow := w.owned[i]
		if !ow.hidden && !ow.closed {
			ow.Hide()
			ow.hiddenByOwner = true
		}
	}
}

// showOwned shows again, oldest first, the windows that hideOwned hid.
func (w *Window) showOwned() {
	for _, ow := range slices.Clone(w.owned) {
		if ow.hiddenByOwner && !ow.closed {
			ow.hiddenByOwner = false
			ow.Show()
		}
	}
}

// modalBlocker returns the window that holds back w's input: the
// topmost open, shown modal window owned by w's top-level window (or,
// for a nested dialog, the one that holds back that window's input in
// turn); nil when w takes input.
func (w *Window) modalBlocker() *Window {
	top := w.Toplevel()
	for i := len(top.owned) - 1; i >= 0; i-- {
		o := top.owned[i]
		if o.modal && !o.closed && !o.hidden {
			if inner := o.modalBlocker(); inner != nil {
				return inner
			}
			return o
		}
	}
	return nil
}

// inModal reports whether a modal window is open at w: w or a window it
// belongs to is one, or waits for one.
func (w *Window) inModal() bool {
	for o := w.Toplevel(); o != nil; o = o.owner {
		if o.modal || o.modalBlocker() != nil {
			return true
		}
	}
	return false
}

// raiseModal answers a press on a window that a modal window holds
// back: it asks for the modal window to come to the front, or at least
// to draw the user's eye. A nil w is a native sheet, which is always in
// front of its window.
func (w *Window) raiseModal() {
	if w == nil || w.be == nil || w.closed || w.hidden {
		return
	}
	if !w.be.activate("") {
		w.be.requestAttention()
	}
}

// forgetHeld drops what heldInput remembers for w and its popups, as
// when the window is hidden in the middle of a press: no release for it
// will come.
func (w *Window) forgetHeld() {
	w.Toplevel().held = heldInput{}
}

// popupGone forgets the buttons pressed on a closing popup: their
// releases will not come (a Wayland popup that closes on a press).
func (w *Window) popupGone() {
	if w.parent != nil && w.pressedHere != 0 {
		w.Toplevel().held.buttons &^= w.pressedHere
		w.pressedHere = 0
	}
}

// releasedOnPopups clears bit from the presses recorded on w's popups:
// a button's release ends its press wherever it began.
func (w *Window) releasedOnPopups(bit uint64) {
	for _, c := range w.children {
		c.pressedHere &^= bit
		c.releasedOnPopups(bit)
	}
}

// heldInput is what a top-level window and its popups have been given
// and not yet seen end: mouse buttons, keys, touch points, the pen's
// tip and a gesture. While a modal window holds back the window's
// input, the ends of these still come through, so a widget pressed
// before the dialog opened is let go.
type heldInput struct {
	buttons uint64   // bit per Button
	keys    []uint32 // KeyEvent.Code values pressed
	touches []int    // TouchEvent.ID values down
	pen     bool     // the pen's tip is down
	gesture bool     // a gesture has begun
	drop    bool     // a drag has come over the window (each window's own)
	ime     bool     // the app was shown a composition's preedit
	dropX   float64  // where the app last saw it
	dropY   float64
	scroll  bool // a finger scroll was shown that has had no End
}

func buttonBit(b Button) uint64 { return 1 << (uint(b) & 63) }

// admit returns the event to give the app for e, and whether it goes
// to the app at all. Input events for a window
// whose top-level window has a modal window open, or a native sheet
// (Window.sheet), are held back, menu
// events too, except the ends of presses the app was given before (a
// button or key release, a touch lifted or cancelled, the pen's tip
// lifted, a gesture ending, a finger scroll's End, the end of a
// composition whose preedit the app was shown), the rest of a drag that
// came over the window
// before (its drop, at the place of the last move the app was given,
// not its moves), and leave events; a held-back press raises the modal
// window.
// Events about no window, window events (close, resize, focus and the
// like) and the app's own events always go through.
func (a *App) admit(e Event) (Event, bool) {
	ok := a.admitted(e)
	if d, isDrop := e.(DropEvent); ok && isDrop && d.Window != nil && !d.Window.closed {
		h := &d.Window.held
		switch d.Kind {
		case DropEnter, DropMove:
			h.dropX, h.dropY = d.X, d.Y
		case DropDrop:
			if t := d.Window.Toplevel(); t.sheet || len(t.owned) > 0 && d.Window.modalBlocker() != nil {
				// Its moves were held back: it drops where the app
				// last saw it, on what accepted it there.
				d.X, d.Y = h.dropX, h.dropY
				e = d
			}
		}
	}
	return e, ok
}

// admitted is admit's verdict.
func (a *App) admitted(e Event) bool {
	t := e.Target()
	if t == nil || t.closed {
		return true
	}
	// One record for the top-level window and its popups: a press on
	// the window may end on a popup that took the pointer (an X11 menu
	// grab), and that release ends the press.
	h := &t.Toplevel().held
	var m *Window // the modal window, nil when it is a native sheet
	if len(t.Toplevel().owned) > 0 {
		m = t.modalBlocker()
	}
	blocked := m != nil || t.Toplevel().sheet
	switch ev := e.(type) {
	case ButtonEvent:
		bit := buttonBit(ev.Button)
		if ev.Pressed {
			if blocked {
				m.raiseModal()
				return false
			}
			h.buttons |= bit
			if t.parent != nil {
				t.pressedHere |= bit
			}
			return true
		}
		was := h.buttons&bit != 0
		h.buttons &^= bit
		t.Toplevel().releasedOnPopups(bit)
		return !blocked || was
	case KeyEvent:
		i := slices.Index(h.keys, ev.Code)
		if ev.Pressed {
			if blocked {
				return false
			}
			if i < 0 {
				h.keys = append(h.keys, ev.Code)
			}
			return true
		}
		if i >= 0 {
			h.keys = slices.Delete(h.keys, i, i+1)
		}
		return !blocked || i >= 0
	case TouchEvent:
		i := slices.Index(h.touches, ev.ID)
		switch ev.Kind {
		case TouchDown:
			if blocked {
				m.raiseModal()
				return false
			}
			if i < 0 {
				h.touches = append(h.touches, ev.ID)
			}
			return true
		case TouchUp, TouchCancel:
			if i >= 0 {
				h.touches = slices.Delete(h.touches, i, i+1)
			}
			return !blocked || i >= 0
		}
		return !blocked || i >= 0 // a move of a touch begun before
	case PenEvent:
		switch ev.Kind {
		case PenDown:
			if blocked {
				m.raiseModal()
				return false
			}
			h.pen = true
			return true
		case PenUp:
			was := h.pen
			h.pen = false
			return !blocked || was
		case PenLeave:
			h.pen = false
			return true
		}
		return !blocked || h.pen
	case GestureEvent:
		switch ev.Kind {
		case GesturePinchBegin, GestureSwipeBegin, GestureHoldBegin:
			if blocked {
				return false
			}
			h.gesture = true
			return true
		case GesturePinchEnd, GestureSwipeEnd, GestureHoldEnd:
			was := h.gesture
			h.gesture = false
			return !blocked || was
		}
		return !blocked || h.gesture
	case PointerEvent:
		if ev.Kind == PointerLeave {
			// Not a reason to forget held buttons: touch and pen
			// emulation sends a leave while a mouse button can still
			// be down, and its release follows (ButtonEvent's promise).
			return true
		}
		// Motion goes on while a button pressed before is held (a
		// drag), so the release finds the pointer where it is.
		return !blocked || h.buttons != 0
	case FocusEvent:
		if !ev.Focused && t.parent == nil {
			h.keys = nil // released before the focus went, or lost
		}
		return true
	case DropEvent:
		// A drag that came over the window before the modal window
		// opened ends as the app left it: the app may have accepted it,
		// and the source is told so when it is dropped. Its moves are
		// held back, so what accepted it stays the target, and the drop
		// comes where the app last saw the drag (admit). The record
		// is the window's own, so a popup's goes with it.
		d := &t.held.drop
		switch ev.Kind {
		case DropEnter:
			*d = !blocked
			return !blocked
		case DropLeave, DropDrop:
			was := *d
			*d = false
			return !blocked || was || ev.Kind == DropLeave
		}
		return !blocked
	case MenuEvent:
		return !blocked // the owner's menus, still in the menu bar
	case IMEEvent:
		// A composition the app was shown ends (commits or clears,
		// Preedit empty) even with a modal window open: X11 commits it
		// when the owner loses the focus to the modal window, and that
		// text would be lost. Its updates, and new compositions, are
		// held back.
		if !blocked {
			h.ime = ev.Preedit != ""
			return true
		}
		if h.ime && ev.Preedit == "" {
			h.ime = false
			return true
		}
		return false
	case ScrollEvent:
		// The end of a finger scroll that the app was shown gets through,
		// as the end of a press does.
		if ev.End {
			was := h.scroll
			h.scroll = false
			return !blocked || was && ev.DX == 0 && ev.DY == 0
		}
		h.scroll = h.scroll || !blocked && ev.Precise && !ev.Momentum
		return !blocked
	case TextEvent, RelativeMotionEvent:
		return !blocked
	}
	return true
}
