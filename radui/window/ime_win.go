package window

import (
	"math"
	"unicode/utf16"
)

// Pure helpers for the Windows input method code (ime_windows.go), kept
// free of Win32 so they are tested on every platform (#50).

// The GCS_ bits of WM_IME_COMPOSITION's lParam that imeCompEvent reads
// (imm.h).
const (
	gcsCompStr   = 0x0008
	gcsCursorPos = 0x0080
	gcsResultStr = 0x0800
)

// imeCaretRect returns the caret of sp in client device pixels (left,
// top, right, bottom) for a window at scale, at least one pixel wide and
// tall so the input method has something to place its windows against.
// Values that do not fit clamp to ±MaxInt32/2, so right-left and
// bottom-top cannot overflow.
func imeCaretRect(sp *TextInputSpec, scale float64) (l, t, r, b int32) {
	if scale <= 0 || math.IsNaN(scale) || math.IsInf(scale, 0) {
		scale = 1
	}
	px := func(v float64) int32 {
		v = math.Round(v * scale)
		if math.IsNaN(v) {
			return 0
		}
		return int32(max(min(v, math.MaxInt32/2), math.MinInt32/2))
	}
	l, t = px(sp.CaretX), px(sp.CaretY)
	r, b = px(sp.CaretX+sp.CaretW), px(sp.CaretY+sp.CaretH)
	r, b = max(r, l+1), max(b, t+1)
	return l, t, r, b
}

// imeComp is what one WM_IME_COMPOSITION carried: its GCS_ flags and the
// strings and cursor read for them.
type imeComp struct {
	flags  uint32
	result string // GCS_RESULTSTR: text the input method committed
	comp   string // GCS_COMPSTR: the composition still being edited
	cursor int    // GCS_CURSORPOS: in comp, UTF-16 units; -1 if not given
}

// imeCompEvent turns one WM_IME_COMPOSITION into an IMEEvent. The
// preedit is the composition when the message has one and empty
// otherwise: a commit alone ends the composition, and no strings at all
// (lParam 0) means the input method cancelled it. Without a cursor
// position the cursor sits at the end of the preedit.
func imeCompEvent(w *Window, c imeComp) IMEEvent {
	ev := IMEEvent{Window: w, CursorBegin: -1, CursorEnd: -1}
	if c.flags&gcsResultStr != 0 {
		ev.Commit = c.result
	}
	if c.flags&gcsCompStr != 0 {
		ev.Preedit = c.comp
	}
	if ev.Preedit != "" {
		at := len(ev.Preedit)
		if c.flags&gcsCursorPos != 0 && c.cursor >= 0 {
			at = utf16ToByte(ev.Preedit, c.cursor)
		}
		ev.CursorBegin, ev.CursorEnd = at, at
	}
	return ev
}

// imeTrack keeps the preedit last sent to the app, so the Windows
// backend drops IMEEvents that change nothing and can commit the shown
// composition itself (commitShown).
type imeTrack struct {
	preedit string
}

// send reports whether ev should go to the app, and records its preedit
// when it does. An event with no preedit and nothing committed while no
// preedit is showing changes nothing: the WM_IME_ENDCOMPOSITION after a
// commit, or the empty composition a cancel sends.
func (t *imeTrack) send(ev IMEEvent) bool {
	if ev.Commit == "" && ev.Preedit == "" && t.preedit == "" {
		return false
	}
	t.preedit = ev.Preedit
	return true
}

// commitShown returns an event that commits the composition as the app
// shows it and ends the composition, and forgets the preedit; ok is
// false when nothing is being composed. The window sends it when a mouse
// button goes down, before the press: the click may move the focus to
// another field, and the text must land in the field that showed it, as
// a native edit control commits on a click.
func (t *imeTrack) commitShown(w *Window) (ev IMEEvent, ok bool) {
	if t.preedit == "" {
		return IMEEvent{}, false
	}
	ev = IMEEvent{Window: w, Commit: t.preedit, CursorBegin: -1, CursorEnd: -1}
	t.preedit = ""
	return ev, true
}

// imeCharPosition is IMECHARPOSITION (imm.h): DWORD dwSize, DWORD
// dwCharPos, POINT pt, UINT cLineHeight, RECT rcDocument. Every field is
// 4 bytes, so it is 36 bytes with the same layout on 386, amd64 and
// arm64 (TestIMECharPositionLayout).
type imeCharPosition struct {
	Size       uint32
	CharPos    uint32
	PtX, PtY   int32
	LineHeight uint32
	DocLeft    int32
	DocTop     int32
	DocRight   int32
	DocBottom  int32
}

// imrQueryCharPosition is IMR_QUERYCHARPOSITION, the WM_IME_REQUEST
// that asks where a character of the composition is (imm.h).
const imrQueryCharPosition = 0x0006

// answer fills cp with the caret (l, t, r, b in screen pixels),
// whichever character was asked about: the app does not tell the window
// where each preedit character is drawn. It reports false, leaving cp
// alone, when cp is too small to be an IMECHARPOSITION.
func (cp *imeCharPosition) answer(l, t, r, b int32) bool {
	if cp.Size < 36 {
		return false
	}
	cp.PtX, cp.PtY = l, t
	cp.LineHeight = uint32(max(b-t, 1))
	cp.DocLeft, cp.DocTop, cp.DocRight, cp.DocBottom = l, t, r, b
	return true
}

// utf16ToByte converts a UTF-16 offset into s to a byte offset.
func utf16ToByte(s string, u int) int {
	if u <= 0 {
		return 0
	}
	n := 0
	for i, r := range s {
		if n >= u {
			return i
		}
		n += utf16.RuneLen(r)
	}
	return len(s)
}
