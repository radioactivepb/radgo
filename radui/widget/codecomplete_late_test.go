package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// An answer that comes after the keyboard has left the editor opens no
// list: it would pop up over whatever has the keyboard now.
func TestCodeEditorLateCompletionsUnfocused(t *testing.T) {
	c := NewCodeEditor()
	c.OnComplete = func(int) []CompletionItem { return nil } // answers later
	other := NewTextField("")
	r, _ := newTestRoot(t, 500, 300, Column(c, other))
	for _, back := range []bool{false, true} {
		c.SetText("fm")
		c.Select(2, 2)
		r.SetFocus(c)
		c.Complete()
		r.SetFocus(other)
		if back {
			r.SetFocus(c)
		}
		c.ShowCompletions(2, []CompletionItem{{Label: "fmt"}})
		if c.CompletionsShown() {
			t.Errorf("list shown though the keyboard left (and came back: %v)", back)
		}
		c.CloseCompletions()
	}
	// A new ask is answered.
	r.SetFocus(c)
	c.Complete()
	c.ShowCompletions(2, []CompletionItem{{Label: "fmt"}})
	if !c.CompletionsShown() {
		t.Error("no list for a new ask")
	}
}

type preselectData bool

func (p preselectData) CompletionPreselected() bool { return bool(p) }

// The item a server preselects is selected while nothing of the word is
// typed, also far down the list; once letters are typed the best match
// is.
func TestCodeEditorCompletionPreselect(t *testing.T) {
	c := NewCodeEditor()
	r, _ := newTestRoot(t, 500, 400, c)
	r.SetFocus(c)
	var items []CompletionItem
	for i := range 30 {
		items = append(items, CompletionItem{Label: "a" + strings.Repeat("x", i), Data: preselectData(i == 25)})
	}
	for range 2 { // a new list, and one that replaces it
		c.SetText("")
		c.ShowCompletions(0, items)
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		l := c.comp.list
		if got := l.SelectedIndex(); got != 25 {
			t.Fatalf("selected %d, want the preselected 25", got)
		}
		if first, last := l.visible(); first > 25 || last < 25 {
			t.Fatalf("rows %d to %d show, not the selected 25", first, last)
		}
	}
	press(r, window.KeyEnter, 0)
	if got := c.Text(); got != items[25].Label {
		t.Errorf("Enter took %q", got)
	}
	c.SetText("a")
	c.Select(1, 1)
	c.ShowCompletions(1, items)
	if got := c.comp.list.SelectedIndex(); got != 0 {
		t.Errorf("with a word typed %d is selected, want the best match", got)
	}
}
