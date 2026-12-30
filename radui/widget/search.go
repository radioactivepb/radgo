package widget

import (
	"time"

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
	// twice in a row with the same text. Changes made by SetText,
	// Replace and Clear call it too, as they call OnChange.
	// Removing the field pauses a pending search. Its delay starts
	// again when the field joins a root.
	OnSearch func(string)
	// Delay is how long typing must pause before OnSearch runs. Zero
	// means 250 ms; a negative delay runs it on every change.
	Delay time.Duration
	// Icon replaces the magnifying glass; set it to an empty function
	// for none.
	Icon Icon

	pending bool // waiting to resume after detaching
	timer   func()
	last    string
}

// NewSearchField returns an empty search field.
func NewSearchField(placeholder string, onSearch func(string)) *SearchField {
	s := &SearchField{OnSearch: onSearch}
	s.init(placeholder)
	s.clearBtn = true
	s.leadHook = s.icon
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

func (s *SearchField) detachHook() {
	if s.timer != nil {
		s.timer()
		s.timer = nil
		s.pending = true
	}
	s.TextField.detachHook()
}

func (s *SearchField) attachHook() {
	if s.pending {
		s.changed(s.Text())
	}
}

func (s *SearchField) changed(text string) {
	s.pending = false
	if s.timer != nil {
		s.timer()
		s.timer = nil
	}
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

// icon is the field's start icon: Icon, or the magnifying glass.
func (s *SearchField) icon() Icon {
	if s.Icon != nil {
		return s.Icon
	}
	return searchIcon
}
