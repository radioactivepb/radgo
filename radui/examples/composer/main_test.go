package main

import (
	"testing"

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
	if len(v.sent) != 1 || v.sent[0].Kind != widget.BlockParagraph || len(v.sent[0].Spans) != 1 ||
		v.sent[0].Spans[0].Text != "hello" || v.sent[0].Spans[0].Style != widget.Bold {
		t.Fatalf("sent %+v", v.sent)
	}
}
