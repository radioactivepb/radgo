//go:build windows

package window

import (
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Input methods on Windows (IMM32; TSF input methods reach it through
// Windows' IMM32 compatibility layer), issue #50.
//
// As on Wayland and macOS, input methods work only in windows that
// called EnableTextInput. A window starts with its input method context
// detached (ImmAssociateContextEx with no context), so keys go to the
// app as plain key presses and an input method left in, say, Hiragana
// mode cannot swallow shortcuts while no text field has the focus.
// EnableTextInput attaches the default context and turns on inline
// composition:
//
//   - WM_IME_SETCONTEXT clears ISC_SHOWUICOMPOSITIONWINDOW, and
//     WM_IME_STARTCOMPOSITION, WM_IME_COMPOSITION and
//     WM_IME_ENDCOMPOSITION are handled here and not passed to
//     DefWindowProc, so the input method draws no composition window and
//     sends no WM_IME_CHAR; the composition and the committed text go to
//     the app as IMEEvents, which it draws at its caret;
//   - the composition window (CFS_POINT) and candidate window
//     (CFS_EXCLUDE, the caret rectangle) are placed at the field's caret
//     in client device pixels, on every EnableTextInput, at the start of
//     each composition, on focus and on a DPI change, and
//     IMR_QUERYCHARPOSITION is answered with the caret in screen
//     coordinates;
//   - the focused window owns a hidden system caret (CreateCaret, never
//     shown) kept at the field's caret, because some input methods place
//     their candidate list from the system caret and ignore
//     ImmSetCandidateWindow.
//
// A Password field keeps the context detached, as a native ES_PASSWORD
// edit control does (#159), so no input method composes, shows or
// learns the password; its keys arrive as plain TextEvents. A mouse
// press while composing commits the composition into the field first
// (completeIME), so a click on another field cannot carry it over.
// DisableTextInput cancels any composition, without an IMEEvent, and
// detaches the context again. imeGate (passwordinput.go) holds the
// attach rule, ime_win.go the message decoding; both are tested on every
// platform. A test attaches and detaches the context on Windows;
// composing with a real input method has not been tried there.

// Local declarations of functions radlib's sys/win32 does not wrap.
var (
	user32IME                    = win32.NewDLL("user32.dll")
	procCreateCaret              = user32IME.Proc("CreateCaret")
	procDestroyCaret             = user32IME.Proc("DestroyCaret")
	procSetCaretPos              = user32IME.Proc("SetCaretPos")
	imm32IME                     = win32.NewDLL("imm32.dll")
	procImmSetCompositionStringW = imm32IME.Proc("ImmSetCompositionStringW")
)

// scsSetStr is SCS_SETSTR for ImmSetCompositionStringW (imm.h).
const scsSetStr = 0x0009

// textInput turns inline composition on (spec non-nil) or off. UI thread.
func (ww *winWindow) textInput(spec *TextInputSpec) {
	if ww.destroyed {
		return
	}
	on, change := ww.ime.set(spec)
	if !on {
		if change {
			// Leaving a field, or entering a password field: drop the
			// composition so it lands nowhere, then detach.
			ww.cancelIME()
			_ = win32.ImmAssociateContextEx(ww.hwnd, 0, 0)
		}
		ww.text = nil
		ww.b.dropCaret(ww)
		return
	}
	s := *spec
	ww.text = &s
	if change {
		_ = win32.ImmAssociateContextEx(ww.hwnd, 0, win32.IACE_DEFAULT)
	}
	ww.placeIME()
}

// detachIME detaches the input method context from a new window, until
// EnableTextInput. UI thread.
func (ww *winWindow) detachIME() {
	_ = win32.ImmAssociateContextEx(ww.hwnd, 0, 0)
}

// cancelIME ends any composition without an event: text is nil first, so
// the messages the cancel sends go to DefWindowProc and no IMEEvent
// reaches the field that is losing the input method (as on macOS). UI
// thread.
func (ww *winWindow) cancelIME() {
	ww.text = nil
	ww.track = imeTrack{}
	h := ww.hwnd
	if c := win32.ImmGetContext(h); c != 0 {
		cancelComposition(c)
		win32.ImmReleaseContext(h, c)
	}
}

// cancelComposition tells the input method to drop its composition. An
// input method that refuses CPS_CANCEL has its composition string set to
// empty instead, so it cannot come back in the next field (review 5310,
// S2-a).
func cancelComposition(c win32.HIMC) {
	if win32.ImmNotifyIME(c, win32.NI_COMPOSITIONSTR, win32.CPS_CANCEL, 0) == nil {
		return
	}
	var empty uint16
	procImmSetCompositionStringW.Call(uintptr(c), scsSetStr, uintptr(unsafe.Pointer(&empty)), 0, 0, 0)
}

// completeIME commits the composition, as shown, into the field that
// has it, and ends the composition. The window calls it when a mouse
// button goes down, before the press reaches the app (imeTrack.commitShown).
// The commit is sent from the preedit the app already has rather than
// with CPS_COMPLETE, whose result some input methods deliver later
// (after the press, so into the new field); the cancel that follows
// sends only an empty composition, which imeTrack drops. UI thread.
func (ww *winWindow) completeIME() {
	if ww.text == nil {
		return
	}
	ev, ok := ww.track.commitShown(ww.w)
	if !ok {
		return
	}
	ww.b.app.push(ev)
	h := ww.hwnd
	if c := win32.ImmGetContext(h); c != 0 {
		cancelComposition(c)
		win32.ImmReleaseContext(h, c)
	}
}

// placeIME puts the input method's windows and the system caret at the
// field's caret. UI thread.
func (ww *winWindow) placeIME() {
	if ww.text == nil || ww.destroyed {
		return
	}
	l, t, r, b := imeCaretRect(ww.text, ww.w.scale)
	ww.b.placeCaret(ww, l, t, r-l, b-t)
	h := ww.hwnd
	c := win32.ImmGetContext(h)
	if c == 0 {
		return
	}
	defer win32.ImmReleaseContext(h, c)
	cf := win32.CompositionForm{Style: win32.CFS_POINT, CurrentPos: win32.Point{X: l, Y: t}}
	_ = win32.ImmSetCompositionWindow(c, &cf)
	cand := win32.CandidateForm{
		Index: 0, Style: win32.CFS_EXCLUDE,
		CurrentPos: win32.Point{X: l, Y: b},
		Area:       win32.Rect{Left: l, Top: t, Right: r, Bottom: b},
	}
	_ = win32.ImmSetCandidateWindow(c, &cand)
}

// placeCaret creates or moves the hidden system caret for ww, when ww
// has the keyboard. A thread has one caret; CreateCaret replaces any
// other.
func (b *winBackend) placeCaret(ww *winWindow, x, y, w, h int32) {
	if b.focus != ww {
		return
	}
	if b.caretOwner != ww || b.caretW != w || b.caretH != h {
		r, _, _ := procCreateCaret.Call(uintptr(ww.hwnd), 0, uintptr(w), uintptr(h))
		if r == 0 {
			b.caretOwner = nil
			return
		}
		b.caretOwner, b.caretW, b.caretH = ww, w, h
	}
	procSetCaretPos.Call(uintptr(x), uintptr(y))
}

// dropCaret destroys the system caret if ww owns it.
func (b *winBackend) dropCaret(ww *winWindow) {
	if b.caretOwner == ww {
		procDestroyCaret.Call()
		b.caretOwner = nil
	}
}

// imeMessage handles the input method messages for a window with text
// input on, and WM_IME_SETCONTEXT always; done is false for every other
// message, and for all the others when text input is off.
func (ww *winWindow) imeMessage(h win32.HWND, msg uint32, wp, lp uintptr) (r uintptr, done bool) {
	if msg == win32.WM_IME_SETCONTEXT {
		// Cleared even with text input off, so an activation that runs
		// ahead of EnableTextInput never arms the default composition
		// window.
		if wp != 0 {
			lp &^= win32.ISC_SHOWUICOMPOSITIONWINDOW
		}
		return win32.DefWindowProc(h, msg, wp, lp), true
	}
	if ww.text == nil {
		return 0, false
	}
	switch msg {
	case win32.WM_IME_REQUEST:
		if wp == imrQueryCharPosition && lp != 0 {
			return ww.queryCharPosition(win32.FromLParam[imeCharPosition](lp)), true
		}
	case win32.WM_IME_STARTCOMPOSITION:
		ww.placeIME()
		return 0, true
	case win32.WM_IME_COMPOSITION:
		c := win32.ImmGetContext(h)
		if c == 0 {
			return 0, true
		}
		f := uint32(lp)
		in := imeComp{flags: f, cursor: -1}
		if f&gcsResultStr != 0 {
			in.result = win32.ImmCompositionString(c, win32.GCS_RESULTSTR)
		}
		if f&gcsCompStr != 0 {
			in.comp = win32.ImmCompositionString(c, win32.GCS_COMPSTR)
			if f&gcsCursorPos != 0 {
				in.cursor = win32.ImmCompositionCursor(c)
			}
		}
		win32.ImmReleaseContext(h, c)
		ww.imeEvent(imeCompEvent(ww.w, in))
		return 0, true
	case win32.WM_IME_ENDCOMPOSITION:
		ww.imeEvent(IMEEvent{Window: ww.w, CursorBegin: -1, CursorEnd: -1})
		return 0, true
	}
	return 0, false
}

// The IMECHARPOSITION the input method passes must have imm.h's layout.
var _ [36]byte = [unsafe.Sizeof(imeCharPosition{})]byte{}

// queryCharPosition answers IMR_QUERYCHARPOSITION with the field's caret
// in screen coordinates. Newer input methods place their candidate list
// from this answer. UI thread.
func (ww *winWindow) queryCharPosition(cp *imeCharPosition) uintptr {
	l, t, r, b := imeCaretRect(ww.text, ww.w.scale)
	tl := win32.ClientToScreen(ww.hwnd, win32.Point{X: l, Y: t})
	br := win32.ClientToScreen(ww.hwnd, win32.Point{X: r, Y: b})
	if !cp.answer(tl.X, tl.Y, br.X, br.Y) {
		return 0
	}
	return 1
}

// imeEvent sends ev unless it changes nothing (imeTrack.send).
func (ww *winWindow) imeEvent(ev IMEEvent) {
	if ww.track.send(ev) {
		ww.b.app.push(ev)
	}
}
