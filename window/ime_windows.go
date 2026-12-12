//go:build windows

package window

import (
	"git.radon.win/radon/radlib-go/sys/win32"
)

// Input methods on Windows (IMM32; TSF input methods reach it through
// Windows' IMM32 compatibility layer).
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
//     in client device pixels, on every EnableTextInput and at the start
//     of each composition;
//   - the focused window owns a hidden system caret (CreateCaret, never
//     shown) kept at the field's caret, because some input methods place
//     their candidate list from the system caret and ignore
//     ImmSetCandidateWindow.
//
// DisableTextInput cancels any composition and detaches the context
// again.

// Local declarations of the caret functions, which radlib's sys/win32
// does not wrap.
var (
	user32IME        = win32.NewDLL("user32.dll")
	procCreateCaret  = user32IME.Proc("CreateCaret")
	procDestroyCaret = user32IME.Proc("DestroyCaret")
	procSetCaretPos  = user32IME.Proc("SetCaretPos")
)

// textInput turns inline composition on (spec non-nil) or off. UI thread.
func (ww *winWindow) textInput(spec *TextInputSpec) {
	if ww.destroyed {
		return
	}
	h := ww.hwnd
	if spec == nil {
		if ww.text == nil && ww.imeOff {
			return
		}
		ww.text = nil
		ww.preedit = ""
		// Text is nil first, so the messages the cancel sends go to
		// DefWindowProc and no IMEEvent reaches the field that is losing
		// the input method (as on macOS).
		if c := win32.ImmGetContext(h); c != 0 {
			_ = win32.ImmNotifyIME(c, win32.NI_COMPOSITIONSTR, win32.CPS_CANCEL, 0)
			win32.ImmReleaseContext(h, c)
		}
		ww.detachIME()
		ww.b.dropCaret(ww)
		return
	}
	s := *spec
	ww.text = &s
	if ww.imeOff {
		_ = win32.ImmAssociateContextEx(h, 0, win32.IACE_DEFAULT)
		ww.imeOff = false
	}
	ww.placeIME()
}

// detachIME takes the input method context away from the window. UI
// thread.
func (ww *winWindow) detachIME() {
	_ = win32.ImmAssociateContextEx(ww.hwnd, 0, 0)
	ww.imeOff = true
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
// input on; done is false for every other message, and for all of them
// when text input is off.
func (ww *winWindow) imeMessage(h win32.HWND, msg uint32, wp, lp uintptr) (r uintptr, done bool) {
	if ww.text == nil {
		return 0, false
	}
	switch msg {
	case win32.WM_IME_SETCONTEXT:
		if wp != 0 {
			lp &^= win32.ISC_SHOWUICOMPOSITIONWINDOW
		}
		return win32.DefWindowProc(h, msg, wp, lp), true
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

// imeEvent sends ev unless it changes nothing: an empty preedit with
// nothing committed when no preedit is showing.
func (ww *winWindow) imeEvent(ev IMEEvent) {
	if ev.Commit == "" && ev.Preedit == "" && ww.preedit == "" {
		return
	}
	ww.preedit = ev.Preedit
	ww.b.app.push(ev)
}
