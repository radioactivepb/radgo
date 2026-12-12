package window

import (
	"math"
	"unicode/utf16"
)

// Pure helpers for the Windows input method code (ime_windows.go), kept
// free of Win32 so they are tested on every platform.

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
func imeCaretRect(sp *TextInputSpec, scale float64) (l, t, r, b int32) {
	if scale <= 0 || math.IsNaN(scale) {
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

// imeCommitEvent commits preedit, the composition the app shows, and
// ends the composition.
func imeCommitEvent(w *Window, preedit string) IMEEvent {
	return IMEEvent{Window: w, Commit: preedit, CursorBegin: -1, CursorEnd: -1}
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
