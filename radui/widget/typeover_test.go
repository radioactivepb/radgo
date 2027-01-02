package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Typing over a selection and the letters right after it are one undo step
// in every editor.
func TestTypeOverSelectionUndo(t *testing.T) {
	type editor interface {
		Widget
		Text() string
		Select(start, end int)
		Selection() (start, end int)
		InsertText(string)
		Focus()
	}
	for name, e := range map[string]editor{
		"CodeEditor": NewCodeEditor(),
		"TextArea":   NewTextArea(),
		"TextField":  NewTextField(""),
		"RichEditor": NewRichEditor(nil),
	} {
		t.Run(name, func(t *testing.T) {
			r, _ := newTestRoot(t, 600, 400, e)
			e.Focus()
			typed := func(s string) {
				for _, c := range s {
					typeText(r, string(c))
				}
			}
			set := func(s string) {
				if re, ok := e.(*RichEditor); ok {
					re.SetMarkdown(s)
				} else {
					e.(interface{ SetText(string) }).SetText(s)
				}
			}
			undo := func() { press(r, window.KeyZ, window.ModPrimary) }
			want := func(what, s string) {
				t.Helper()
				if got := e.Text(); got != s {
					t.Fatalf("%s: %q, want %q", what, got, s)
				}
			}
			set("a red car")
			e.Select(2, 5)
			typed("blue")
			want("typed", "a blue car")
			undo()
			want("one undo", "a red car")
			press(r, window.KeyZ, window.ModPrimary|window.ModShift)
			want("redo", "a blue car")

			// It does not go on in the typing before it.
			set("")
			typed("red")
			e.Select(0, 3)
			typed("blue")
			undo()
			want("undo after typing", "red")
			undo()
			want("second undo", "")

			// A Backspace after it is a step of its own.
			set("red")
			e.Select(0, 3)
			typed("blue")
			press(r, window.KeyBackspace, 0)
			undo()
			want("undo of Backspace", "blue")
			undo()
			want("undo of typing", "red")

			// So is typing after other text was put over a selection.
			set("red")
			e.Select(0, 3)
			e.InsertText("blue")
			typed("ish")
			undo()
			want("undo after InsertText", "blue")
			undo()
			want("undo of InsertText", "red")
		})
	}
}

// The same at several cursors of a CodeEditor, some with a selection.
func TestTypeOverSelectionsUndo(t *testing.T) {
	c, r, _ := newTestCode(t, "red 1\nred 2\nred 3\n")
	c.Select(0, 3)
	press(r, window.KeyD, window.ModPrimary)
	press(r, window.KeyD, window.ModPrimary)
	for _, s := range []string{"b", "l", "u", "e"} {
		typeText(r, s)
	}
	if got := c.Text(); got != "blue 1\nblue 2\nblue 3\n" {
		t.Fatalf("typed: %q", got)
	}
	// A second word typed over the first is a step of its own.
	press(r, window.KeyLeft, ModWord|window.ModShift)
	for _, s := range []string{"t", "e", "a", "l"} {
		typeText(r, s)
	}
	for _, want := range []string{"blue 1\nblue 2\nblue 3\n", "red 1\nred 2\nred 3\n"} {
		c.Undo()
		if got := c.Text(); got != want {
			t.Fatalf("undo: %q, want %q", got, want)
		}
	}
	if s := c.SelectedText(); s != "red" {
		t.Errorf("selected after undo: %q", s)
	}
	c.Redo()
	c.Redo()
	if got := c.Text(); got != "teal 1\nteal 2\nteal 3\n" {
		t.Errorf("redo: %q", got)
	}
}
