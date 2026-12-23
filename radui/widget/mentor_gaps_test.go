package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestButtonWarning(t *testing.T) {
	for _, s := range []Scheme{Light, Dark} {
		btn := NewButton("Save drive", nil)
		btn.Kind = ButtonWarning
		r, _ := newTestRoot(t, 200, 80, Column(btn).WithPadding(Pad(10)).WithAlign(AlignStart))
		r.SetTheme(testTheme(t, s))
		surf := gfx.NewSurface(200, 80)
		r.Paint(surf)
		br := btn.WindowRect()
		got := surf.Pixel(int(br.X+4), int(br.Y+br.H/2))
		want, label := btn.fill(r.Theme())
		if d := max(absDiff(got.R, want.R), absDiff(got.G, want.G), absDiff(got.B, want.B)); d > 6 {
			t.Errorf("scheme %v: face %v, want %v", s, got, want)
		}
		if c := contrast(label, want); c < labelContrast {
			t.Errorf("scheme %v: label contrast %.2f on %v", s, c, want)
		}
	}
}

func absDiff(a, b uint8) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func TestDialogMaxWidth(t *testing.T) {
	long := NewLabel("A long line of text that keeps going so the dialog wants to be as wide as it may be, and then some more words after that to be sure.")
	d := NewDialog("Title", long)
	d.AddButton("OK", ButtonNormal, nil)
	r, _ := newTestRoot(t, 1200, 800, NewLabel(""))
	r.ShowDialog(d)
	c := Constraints{MaxW: 1200, MaxH: 800}
	if w := d.Measure(c).W; w > DefaultDialogWidth {
		t.Errorf("default width %v > %v", w, DefaultDialogWidth)
	}
	d.MaxWidth = 900
	if w := d.Measure(c).W; w <= DefaultDialogWidth || w > 900 {
		t.Errorf("MaxWidth 900 gave width %v", w)
	}
	if w := d.Measure(Constraints{MaxW: 500, MaxH: 800}).W; w > 500 {
		t.Errorf("small window gave width %v", w)
	}
}

func TestTextFieldOnKey(t *testing.T) {
	f := NewTextField("")
	var downs int
	f.OnKey = func(e *KeyEvent) bool {
		if e.Pressed && e.Key == window.KeyDown {
			downs++
			return true
		}
		return false
	}
	r, _ := newTestRoot(t, 300, 60, Column(f).WithPadding(Pad(10)))
	r.SetFocus(f)
	press(r, window.KeyDown, 0)
	typeText(r, "ab")
	if downs != 1 {
		t.Errorf("OnKey saw %d Down presses", downs)
	}
	if f.Text() != "ab" {
		t.Errorf("text %q: OnKey returning false must leave keys to the field", f.Text())
	}
	// Down was taken by OnKey, so a parent sees nothing of it, and
	// the field's own keys still work.
	press(r, window.KeyBackspace, 0)
	if f.Text() != "a" {
		t.Errorf("backspace: %q", f.Text())
	}
}

// A search box that leaves Up and Down to a result list.
func ExampleTextField_onKey() {
	results := NewList(3, func(i int) string { return []string{"apple", "pear", "plum"}[i] })
	search := NewTextField("Search")
	search.OnKey = func(e *KeyEvent) bool {
		switch {
		case e.Shortcut(0, window.KeyDown):
			results.Event(e)
			return true
		case e.Shortcut(0, window.KeyUp):
			results.Event(e)
			return true
		}
		return false
	}
	_ = Column(search, results)
}

// TextField.OnKey sees Escape and Enter in a SearchField before the
// search box clears or submits (MentorSoft, 2026-12-08).
func TestSearchFieldOnKeyFirst(t *testing.T) {
	s := NewSearchField("Search", nil)
	s.SetText("abc")
	var seen []window.Key
	submitted := 0
	s.OnSubmit = func(string) { submitted++ }
	s.OnKey = func(e *KeyEvent) bool {
		if e.Pressed {
			seen = append(seen, e.Key)
		}
		return e.Key == window.KeyEscape // take Escape, leave Enter
	}
	s.Event(&KeyEvent{Key: window.KeyEscape, Pressed: true})
	if s.Text() != "abc" {
		t.Errorf("Escape taken by OnKey still cleared the field: %q", s.Text())
	}
	s.Event(&KeyEvent{Key: window.KeyEnter, Pressed: true})
	if len(seen) != 2 || seen[0] != window.KeyEscape || seen[1] != window.KeyEnter {
		t.Errorf("OnKey saw %v, want [Escape Enter]", seen)
	}
	if submitted != 1 {
		t.Errorf("Enter left by OnKey submitted %d times, want 1", submitted)
	}
	s.OnKey = nil
	s.Event(&KeyEvent{Key: window.KeyEscape, Pressed: true})
	if s.Text() != "" {
		t.Errorf("Escape without OnKey did not clear: %q", s.Text())
	}
}
