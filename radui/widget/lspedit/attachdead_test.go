package lspedit

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A server that has ended is not running, also while the UI goroutine has
// not heard of it yet: a binding made then waits for the next start.
func TestAttachAsServerStops(t *testing.T) {
	ed, ed2 := widget.NewCodeEditor(), widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	var c *lsp.Client
	w := NewWorkspace(h.Root(), func(_ context.Context, opt *lsp.Options) (*lsp.Client, error) {
		c, _ = newFake(t, opt)
		return c, nil
	}, nil)
	defer w.Close(context.Background())
	until(t, h, "ready", func() bool { return w.Client() != nil })
	c.Close() // and no frame has run since
	b, err := w.Attach(ed2, "file:///w/b.go", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Document() != nil {
		t.Error("a document with a server that has ended")
	}
	until(t, h, "crash", func() bool { return w.Client() == nil })
	h.Advance(1100 * time.Millisecond)
	until(t, h, "restart", func() bool { return b.Document() != nil })
}
