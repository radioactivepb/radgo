package widget

import "testing"

// The keyboard moving on while the completion list is open goes where it
// was sent: closing the list used to give it back to the editor.
func TestCodeEditorCompletionFocusMoves(t *testing.T) {
	c := NewCodeEditor()
	c.SetText("ab")
	f := NewTextField("")
	r, _ := newTestRoot(t, 600, 400, Column(Grow(c, 1), f))
	open := func() {
		t.Helper()
		c.Focus()
		c.Select(2, 2)
		c.ShowCompletions(2, []CompletionItem{{Label: "abc"}})
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if !c.CompletionsShown() {
			t.Fatal("no list")
		}
	}
	open()
	r.SetFocus(f)
	if r.Focus() != Widget(f) || c.CompletionsShown() {
		t.Fatalf("focus %T, list shown %v", r.Focus(), c.CompletionsShown())
	}
	open()
	p := NewCommandPalette([]Command{{Title: "x"}})
	r.ShowCommandPalette(p)
	if r.Focus() != Widget(p.field) || c.CompletionsShown() {
		t.Fatalf("focus %T, list shown %v", r.Focus(), c.CompletionsShown())
	}
	p.Close()
	if r.Focus() != Widget(c) {
		t.Fatalf("focus %T after closing the palette", r.Focus())
	}
}
