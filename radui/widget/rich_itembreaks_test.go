package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// A list item that holds only line breaks (Shift+Enter) is written as an
// empty one is: a lone "-" under a line of text would make a heading of
// it, "1." would become part of it, and a task box without text would go
// to the item inside.
func TestRichEditorItemOfLineBreaks(t *testing.T) {
	for _, c := range []struct{ keys, md string }{
		{"- a\n\t|", "- a\n\n  -\n"},
		{"- a\n\t||", "- a\n\n  -\n"},
		{"1. a\n\t|", "1. a\n\n   1.\n"},
		{"> - a\n\t|", "> - a\n>\n>   -\n"},
		{"- a\n\t|b", "- a\n  - b\n"}, // with text the list stays tight
		{"[] |\nb", "- [ ]\n- [ ] b\n"},
	} {
		e, r := richEditorRoot(t, "")
		for _, k := range c.keys {
			switch k {
			case '\n':
				press(r, window.KeyEnter, 0)
			case '\t':
				press(r, window.KeyTab, 0)
			case '|':
				press(r, window.KeyEnter, window.ModShift)
			default:
				typeText(r, string(k))
			}
		}
		md := e.Markdown()
		if md != c.md {
			t.Errorf("%q writes %q, want %q", c.keys, md, c.md)
		}
		e2, _ := richEditorRoot(t, md)
		if got, want := e2.HTML(), e.HTML(); got != want || e2.Markdown() != md {
			t.Errorf("%q: %q reads back as %q, want %q", c.keys, md, got, want)
		}
	}
	// In front of a nested item the box stays with its own.
	d := &richDoc{srcs: map[int]*richSrc{}, paras: []ParagraphFormat{
		{Kind: BlockItem, Task: true}, {Kind: BlockItem, Indent: 1}}}
	if it := d.tree("\u2028\nb").FirstChild.FirstChild; it.FirstChild == nil || it.FirstChild.FirstChild != nil {
		t.Error("a task item of a line break has no empty paragraph for its box")
	}
}
