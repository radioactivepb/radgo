//go:build linux

package window

import (
	"math"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

func (b *wlBackend) setupTextInput(m *wayland.TextInputManager) {
	ti, err := m.GetTextInput(b.seat)
	if err != nil {
		return
	}
	b.ti = ti
	ti.OnEnter = func(surf uint32) {
		b.tiSurface = surf
		b.tiEnabled = false
		if ww := b.textWindow(); ww != nil && ww.tiSpec != nil {
			b.sendTextInput(ww)
		}
	}
	ti.OnLeave = func(surf uint32) {
		if b.tiSurface == surf {
			b.tiSurface = 0
			b.tiEnabled = false
		}
	}
	ti.OnDone = func(st wayland.TextInputState) {
		ww := b.textWindow()
		if ww == nil || ww.tiSpec == nil {
			return
		}
		b.app.push(IMEEvent{
			Window: ww.w, Preedit: st.Preedit, CursorBegin: int(st.CursorBegin), CursorEnd: int(st.CursorEnd),
			Commit: st.Commit, DeleteBefore: imeLen(st.DeleteBefore), DeleteAfter: imeLen(st.DeleteAfter),
		})
	}
}

// textWindow returns the window whose field gets the text input, or nil.
func (b *wlBackend) textWindow() *wlWindow {
	if ww := b.windows[b.tiSurface]; ww != nil {
		return ww.keysTo()
	}
	return nil
}

// sendTextInput enables the text input for ww (when it has it) and
// sends the field's state.
func (b *wlBackend) sendTextInput(ww *wlWindow) {
	ti := b.ti
	if ti == nil || b.textWindow() != ww {
		return
	}
	sp := ww.tiSpec
	if sp == nil {
		if b.tiEnabled {
			ti.Disable()
			ti.Commit()
			b.tiEnabled = false
		}
		return
	}
	if !b.tiEnabled {
		ti.Enable()
		b.tiEnabled = true
	}
	text, cur, anc := clampSurrounding(sp.Surrounding, sp.Cursor, sp.Anchor)
	ti.SetSurroundingText(text, int32(cur), int32(anc))
	ti.SetTextChangeCause(1)
	ti.SetContentType(contentType(sp))
	m, t := float64(ww.marginW()), float64(ww.titleH())
	if on := b.windows[b.tiSurface]; on != ww { // the caret counts from the popup that has the keyboard
		x, y := ww.w.Position()
		px, py := on.w.Position()
		m, t = float64(x-px), float64(y-py)
	}
	ti.SetCursorRectangle(int32(math.Round(sp.CaretX+m)), int32(math.Round(sp.CaretY+m+t)),
		int32(math.Max(1, math.Round(sp.CaretW))), int32(math.Max(1, math.Round(sp.CaretH))))
	ti.Commit()
}

// contentType is the field's content hint and purpose.
func contentType(sp *TextInputSpec) (hint, purpose uint32) {
	hint, purpose = wayland.ContentHintNone, wayland.ContentPurposeNormal
	if sp.Multiline {
		hint |= wayland.ContentHintMultiline
	}
	if sp.Terminal {
		purpose = wayland.ContentPurposeTerminal
	}
	if sp.Password {
		hint |= wayland.ContentHintSensitive | wayland.ContentHintHidden
		purpose = wayland.ContentPurposePassword
	}
	return hint, purpose
}

// clampSurrounding cuts text to the protocol's limit around the cursor,
// on UTF-8 boundaries, and moves the offsets with it.
func clampSurrounding(s string, cursor, anchor int) (string, int, int) {
	const limit = 4000
	cursor = max(0, min(cursor, len(s)))
	anchor = max(0, min(anchor, len(s)))
	if len(s) <= limit {
		return s, cursor, anchor
	}
	start := max(0, cursor-limit/2)
	for start > 0 && start < len(s) && s[start]&0xc0 == 0x80 {
		start--
	}
	end := min(len(s), start+limit)
	for end < len(s) && end > start && s[end]&0xc0 == 0x80 {
		end--
	}
	clip := func(v int) int { return max(0, min(v-start, end-start)) }
	return s[start:end], clip(cursor), clip(anchor)
}

func (ww *wlWindow) textInput(spec *TextInputSpec) {
	ww.tiSpec = spec
	ww.b.sendTextInput(ww)
}

// imeLen converts a delete_surrounding_text length, a uint32, to an
// int that is never negative, also where int has 32 bits (radui-go
// issue #176).
func imeLen(n uint32) int { return int(min(n, math.MaxInt32)) }
