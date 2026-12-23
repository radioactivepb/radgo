package main

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/text/spell"
	"git.radon.win/radon/radgo/radui/a11y"

	"git.radon.win/radon/radgo/radui/internal/testutil"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

func TestMain(m *testing.M) { testutil.IsolatedMain(m) }

// A message typed with a format key and sent with Enter lands in the
// history with its format, and the editor is empty again.
func TestComposerSend(t *testing.T) {
	v := newView()
	h := widgettest.New(t, v.root, &widgettest.Options{Width: 560, Height: 480})
	v.editor.Focus()
	h.Press(window.KeyB, window.ModPrimary)
	h.Type("hello")
	h.Press(window.KeyEnter, 0)
	if !v.editor.IsEmpty() {
		t.Fatalf("editor holds %q after sending", v.editor.Text())
	}
	// A toolbar button leaves the keyboard in the editor.
	h.Find(a11y.RoleToggleButton, "Italic").Click()
	h.Type("x")
	if v.editor.Text() != "x" || v.editor.Format() != widget.FormatItalic {
		t.Fatalf("after the Italic button: %q, format %v", v.editor.Text(), v.editor.Format())
	}
	if len(v.sent) != 1 || v.sent[0].Kind != widget.BlockParagraph || len(v.sent[0].Spans) != 1 ||
		v.sent[0].Spans[0].Text != "hello" || v.sent[0].Spans[0].Style != widget.Bold {
		t.Fatalf("sent %+v", v.sent)
	}
}

// Typing works from the start, without a click (#245).
func TestComposerStartFocus(t *testing.T) {
	h := widgettest.New(t, widget.NewLabel(""), &widgettest.Options{Width: 560, Height: 480})
	h.Root().SetContent(build(h.Root(), nil))
	h.Frame()
	h.Type("hi")
	if got := h.Find(a11y.RoleTextArea, "").Text(); got != "hi" {
		t.Errorf("typed at the start: %q, want hi", got)
	}
}

// The menu over a misspelled word fixes it, and Markdown is formatted as
// it is typed.
func TestComposerSpelling(t *testing.T) {
	d, err := spell.Load([]byte("SET UTF-8\nTRY dogcat\n"), []byte("2\ndog\nthe\n"))
	if err != nil {
		t.Fatal(err)
	}
	v := newView()
	v.checkSpelling(d)
	h := widgettest.New(t, v.root, &widgettest.Options{Width: 560, Height: 480})
	v.editor.Focus()
	for _, c := range "the **dgo**" {
		h.Type(string(c))
	}
	if got := v.editor.Markdown(); got != "the **dgo**\n" {
		t.Fatalf("typed %q", got)
	}
	items := v.editor.ContextMenu()
	if len(items) == 0 || items[0].Label != "dog" {
		t.Fatalf("menu %v", items)
	}
	items[0].Action()
	if got := v.editor.Markdown(); got != "the **dog**\n" {
		t.Fatalf("after the suggestion %q", got)
	}
}
