package widget

import (
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// SearchField is a TextField for filtering and searching: it shows a
// magnifying glass, a clear button while it holds text, clears on
// Escape, and calls OnSearch once typing pauses rather than on every
// key. All of TextField's methods and fields (OnChange, OnSubmit,
// SetText, ...) work as usual.
//
// Make one with NewSearchField; the zero SearchField is not usable.
type SearchField struct {
	TextField
	// OnSearch is called with the text after typing pauses for Delay,
	// at once when Enter is pressed or the field is cleared, and never
	// twice in a row with the same text.
	OnSearch func(string)
	// Delay is how long typing must pause before OnSearch runs. Zero
	// means 250 ms; a negative delay runs it on every change.
	Delay time.Duration
	// Icon replaces the magnifying glass; set it to an empty function
	// for none.
	Icon Icon

	timer      func()
	last       string
	clearHover bool
	clearDown  bool
}

// NewSearchField returns an empty search field.
func NewSearchField(placeholder string, onSearch func(string)) *SearchField {
	s := &SearchField{OnSearch: onSearch}
	s.init(placeholder)
	s.changeHook = s.changed
	s.keyHook = s.key
	return s
}

// key handles Escape (clear) and Enter (search now, then OnSubmit). It
// runs as the field's keyHook, after TextField.OnKey, so OnKey still
// sees every key first.
func (s *SearchField) key(e *KeyEvent) bool {
	if e.Pressed && e.Key == window.KeyEscape && s.Text() != "" {
		s.Clear()
		return true
	}
	if e.Pressed && (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) {
		s.fire()
		if s.OnSubmit != nil {
			s.OnSubmit(s.Text())
		}
		return true
	}
	return false
}

func (s *SearchField) changed(text string) {
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
	s.updatePads()
	d := s.Delay
	if d == 0 {
		d = 250 * time.Millisecond
	}
	r := s.Root()
	if d < 0 || text == "" || r == nil {
		s.fire()
		return
	}
	s.timer = r.After(d, func() { s.timer = nil; s.fire() })
}

// fire runs OnSearch now if the text changed since it last ran.
func (s *SearchField) fire() {
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
	t := s.Text()
	if t == s.last {
		return
	}
	s.last = t
	if s.OnSearch != nil {
		s.OnSearch(t)
	}
}

// Clear empties the field and runs OnSearch with "" at once, unless
// that is what it last ran with.
func (s *SearchField) Clear() { s.SetText("") }

func (s *SearchField) iconSize() float64 { return min(16, s.rect.H-8) }

func (s *SearchField) updatePads() {
	t := s.Theme()
	if t == nil {
		return
	}
	is := s.iconSize()
	s.leftPad = is + 4
	s.rightPad = 0
	if s.Text() != "" {
		s.rightPad = is + t.Padding*0.4
	}
	s.Invalidate()
}

// clearRect is the clear button's hit area, in local coordinates.
func (s *SearchField) clearRect() gfx.Rect {
	if s.Text() == "" {
		return gfx.Rect{}
	}
	h := s.rect.H
	r := gfx.Rect{X: s.rect.W - h, Y: 0, W: h, H: h}
	if s.rtl() {
		r = mirrorX(r, s.rect.W)
	}
	return r
}

// Arrange recomputes the room kept for the icons.
func (s *SearchField) Arrange() { s.updatePads() }

// ThemeChanged drops cached layouts.
func (s *SearchField) ThemeChanged() { s.TextField.ThemeChanged(); s.updatePads() }

// Paint draws the field, the magnifying glass and the clear button.
func (s *SearchField) Paint(p *Painter) {
	s.TextField.Paint(p)
	t := p.Theme
	is := s.iconSize()
	y := (s.rect.H - is) / 2
	ic := s.Icon
	if ic == nil {
		ic = searchIcon
	}
	ir := gfx.Rect{X: t.Padding * 0.6, Y: y, W: is, H: is}
	if s.rtl() {
		ir = mirrorX(ir, s.rect.W) // at the start; the icon itself is not flipped
	}
	ic(p, ir, t.TextMuted)
	if cr := s.clearRect(); !cr.Empty() {
		col := t.TextMuted
		if s.clearHover {
			p.FillRound(gfx.Rect{X: cr.X + (cr.W-is-6)/2, Y: y - 3, W: is + 6, H: is + 6}, (is+6)/2, t.Hover)
			col = t.Text
		}
		closeIcon(p, gfx.Rect{X: cr.X + (cr.W-is)/2, Y: y, W: is, H: is}, col)
	}
}

// Cursor is the text cursor, or an arrow over the clear button.
func (s *SearchField) Cursor() window.Cursor {
	if s.clearHover {
		return window.CursorDefault
	}
	return window.CursorText
}

// Event handles the clear button and passes the rest to the
// TextField, where OnKey sees each key before Escape and Enter are
// handled.
func (s *SearchField) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		in := contains(s.clearRect(), e.Pos)
		switch e.Kind {
		case PointerMove, PointerEnter:
			if in != s.clearHover {
				s.clearHover = in
				s.Invalidate()
				s.Root().CursorChanged()
			}
			if s.clearDown {
				return true
			}
		case PointerLeave:
			if s.clearHover {
				s.clearHover = false
				s.Invalidate()
			}
		case PointerDown:
			if in && e.Button == window.ButtonLeft {
				s.clearDown = true
				return true
			}
		case PointerUp:
			if s.clearDown {
				s.clearDown = false
				if in {
					s.Clear()
					s.Root().SetFocus(s)
				}
				return true
			}
		}
	}
	return s.TextField.Event(e)
}
