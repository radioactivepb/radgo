package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// imeHost records what the root tells the input method.
type imeHost struct {
	*testHost
	specs    []window.TextInputSpec
	disabled int
}

func (h *imeHost) EnableTextInput(s window.TextInputSpec) { h.specs = append(h.specs, s) }
func (h *imeHost) DisableTextInput()                      { h.disabled++ }

func TestIME(t *testing.T) {
	host := &imeHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	f := NewTextField("")
	pw := NewPasswordField("")
	r.SetContent(Column(f, pw).WithPadding(Pad(10)))
	r.Frame()
	if len(host.specs) != 0 {
		t.Fatalf("text input enabled with nothing focused: %+v", host.specs)
	}

	f.Focus()
	f.SetText("ab")
	r.Frame()
	if len(host.specs) != 1 {
		t.Fatalf("%d specs after focus", len(host.specs))
	}
	s := host.specs[0]
	if s.Surrounding != "ab" || s.Cursor != 2 || s.Anchor != 2 || s.Multiline || s.Password {
		t.Errorf("spec %+v", s)
	}
	fr := f.WindowRect()
	if s.CaretX < fr.X || s.CaretX > fr.X+fr.W || s.CaretY < fr.Y || s.CaretH <= 0 {
		t.Errorf("caret %v,%v,%v outside field %+v", s.CaretX, s.CaretY, s.CaretH, fr)
	}
	r.Frame()
	if len(host.specs) != 1 {
		t.Errorf("unchanged spec sent again")
	}

	// Preedit is shown but not part of the text.
	r.Handle(window.IMEEvent{Preedit: "にほ", CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "ab" {
		t.Errorf("preedit leaked into text: %q", f.Text())
	}
	// Commit replaces the preedit.
	r.Handle(window.IMEEvent{Commit: "日本", CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "ab日本" {
		t.Errorf("commit: %q", f.Text())
	}
	r.Frame()
	if s := host.specs[len(host.specs)-1]; s.Cursor != len("ab日本") {
		t.Errorf("cursor after commit %d", s.Cursor)
	}
	// Delete surrounding text in bytes; a cut inside a character
	// widens to the whole character.
	r.Handle(window.IMEEvent{DeleteBefore: 2, Commit: "x", CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "ab日x" {
		t.Errorf("delete before: %q", f.Text())
	}
	press(r, window.KeyHome, 0)
	r.Handle(window.IMEEvent{DeleteAfter: 1, CursorBegin: -1, CursorEnd: -1})
	if f.Text() != "b日x" {
		t.Errorf("delete after: %q", f.Text())
	}
	// IME commits are undoable.
	press(r, window.KeyZ, window.ModPrimary)
	if f.Text() != "ab日x" {
		t.Errorf("undo: %q", f.Text())
	}

	// Passwords never expose their text. Moving the focus turns text
	// input off once before it is enabled for the new field (#62).
	pw.Focus()
	pw.SetText("secret")
	r.Frame()
	if host.disabled != 1 {
		t.Errorf("focus move disabled %d times", host.disabled)
	}
	host.disabled = 0
	s = host.specs[len(host.specs)-1]
	if !s.Password || s.Surrounding != "" {
		t.Errorf("password spec %+v", s)
	}

	// Losing window focus disables the input method.
	r.Handle(window.FocusEvent{Focused: false})
	r.Frame()
	if host.disabled != 1 {
		t.Errorf("disabled %d times", host.disabled)
	}
}

// TestIMECommitBeforeClick checks the order the Windows backend relies
// on to commit a composition into the field that has it when a click
// moves the focus (#50): a commit sent before the press reaches the old
// field, and the new field gets nothing.
func TestIMECommitBeforeClick(t *testing.T) {
	host := &imeHost{testHost: newTestHost(400, 200)}
	r := NewRoot(host, testTheme(t, Light))
	a, b := NewTextField(""), NewTextField("")
	r.SetContent(Column(a, b).WithPadding(Pad(10)))
	r.Frame()
	a.Focus()
	r.Frame()
	r.Handle(window.IMEEvent{Preedit: "にほん", CursorBegin: -1, CursorEnd: -1})
	r.Handle(window.IMEEvent{Commit: "にほん", CursorBegin: -1, CursorEnd: -1})
	br := b.WindowRect()
	click(r, br.X+br.W/2, br.Y+br.H/2)
	r.Frame()
	if !b.Focused() {
		t.Fatal("click did not focus the second field")
	}
	if a.Text() != "にほん" || b.Text() != "" {
		t.Errorf("commit went to the wrong field: a=%q b=%q", a.Text(), b.Text())
	}
}
