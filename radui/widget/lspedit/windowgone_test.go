package lspedit

import (
	"context"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// moveEditor takes ed to a window of its own. The old window's clock then
// stands still, as a closed window's timers never run; what is posted to
// it still does.
func moveEditor(t *testing.T, h *widgettest.Harness, ed *widget.CodeEditor) *widgettest.Harness {
	t.Helper()
	h.Root().SetContent(nil)
	h2 := widgettest.New(t, ed, nil)
	ed.Focus()
	h2.Frame()
	return h2
}

// An editor that moved to another window goes on asking for semantic
// tokens and diagnostics after the window given to Attach has closed, also
// when a timer was running as it did.
func TestAsksAfterAttachWindowClosed(t *testing.T) {
	h, ed, b, f := semSetup(t, "func foo(x int)\n", `"full": true}, "diagnosticProvider": {"interFileDependencies": false`,
		&lsp.Options{PullDiagnostics: true}, &Options{SemanticStyle: semStyle}, func(f *fake) {
			f.answer(semFull, map[string]any{"data": []int{0, 5, 3, 1, 0}})
			f.answer(mPull, map[string]any{"kind": "full", "items": []any{}})
		})
	asked := func(n int) func() bool {
		return func() bool {
			return f.count(semFull) == n && f.count(mPull) == n && !b.sem.busy && !b.ext.diag.busy
		}
	}
	until(t, h, "the first answers", asked(1))
	ed.Replace(0, 0, " ") // sets the timers, which are lost
	h2 := moveEditor(t, h, ed)
	f.call(t, "workspace/semanticTokens/refresh", nil)
	f.call(t, "workspace/diagnostic/refresh", nil)
	h.Frame()
	h2.Advance(time.Second)
	until(t, h, "answers after a refresh", asked(2))
	ed.Replace(0, 0, " ")
	h2.Advance(time.Second)
	until(t, h, "answers after an edit", asked(3))
}

// The same for the hints of lines scrolled to.
func TestHintsAfterAttachWindowClosed(t *testing.T) {
	text := ""
	for range 2000 {
		text += "x\n"
	}
	h, ed, _, f := viewSetup(t, text, nil, &Options{InlayHints: true}, func(f *fake) {
		f.answer("textDocument/inlayHint", []any{})
	})
	hints := func() int { return f.count("textDocument/inlayHint") }
	until(t, h, "the first hints", func() bool { return hints() > 0 })
	ed.ScrollTo(gfx.Point{Y: 3000}) // sets the timer, which is lost
	h2 := moveEditor(t, h, ed)
	n := hints()
	ed.ScrollTo(gfx.Point{Y: 9000})
	h2.Advance(time.Second)
	until(t, h, "hints in the new window", func() bool { return hints() > n })
}

// A Workspace starts a crashed server again though the window it was made
// in has closed.
func TestWorkspaceRestartAfterWindowClosed(t *testing.T) {
	ed := widget.NewCodeEditor()
	h := widgettest.New(t, ed, nil)
	fakes := make(chan *fake, 4)
	start := func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
		c, f := newFake(t, opt)
		fakes <- f
		return c, nil
	}
	ws := NewWorkspace(h.Root(), start, nil)
	defer ws.Close(context.Background())
	b, err := ws.Attach(ed, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	until(t, h, "ready", func() bool { return b.Document() != nil })
	h2 := moveEditor(t, h, ed)
	(<-fakes).conn.Close()
	until(t, h, "crash", func() bool { return b.Document() == nil && ws.timer != nil })
	h2.Advance(1100 * time.Millisecond)
	until(t, h, "restart", func() bool { return b.Document() != nil })
	h.Advance(5 * time.Second) // the other window's timer does not start another
	if n := len(fakes); n != 1 {
		t.Errorf("%d servers after the crash, want 1", n)
	}
}
