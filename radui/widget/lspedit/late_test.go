package lspedit

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// answered runs frames until the answers the server has given are
// handled: it asks once more, which the server answers after them.
func answered(t *testing.T, h *widgettest.Harness, b *Binding) {
	t.Helper()
	done := false
	wait(b, b.doc.Hover(0), func(*lsp.Hover, error) { done = true })
	until(t, h, "the answers", func() bool { return done })
	time.Sleep(10 * time.Millisecond)
	h.Frame()
}

// lateSetup is an editor beside a text field, bound to a fake server.
func lateSetup(t *testing.T, text string) (*widgettest.Harness, *widget.CodeEditor, *widget.TextField, *Binding, *fake) {
	t.Helper()
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	other := widget.NewTextField("")
	h := widgettest.New(t, widget.Column(ed, other), nil)
	ed.Focus()
	h.Frame()
	c, f := newFake(t, nil)
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	return h, ed, other, b, f
}

// Answers that move the caret or take the keys are dropped when they
// come after the user has typed, moved the caret or left the editor.
func TestLateAnswersDropped(t *testing.T) {
	const src = "func helper() {}\n\nfunc a() {\n\thelper()\n}\n"
	loc := []lsp.Location{{URI: testURI, Range: rng(0, 5, 0, 11)}}
	asks := []struct {
		name, method string
		answer       any
		ask          func(b *Binding, at int)
		shown        func(h *widgettest.Harness, ed *widget.CodeEditor, at int) bool
	}{
		{"definition", "textDocument/definition", loc,
			func(b *Binding, at int) { b.definition(at) },
			func(_ *widgettest.Harness, ed *widget.CodeEditor, _ int) bool { return ed.SelectedText() == "helper" }},
		{"references", "textDocument/references", loc,
			func(b *Binding, at int) { b.references(at) },
			func(_ *widgettest.Harness, ed *widget.CodeEditor, _ int) bool { return ed.SelectedText() == "helper" }},
		{"rename", "textDocument/prepareRename", map[string]any{"defaultBehavior": true},
			func(b *Binding, at int) { b.rename(at) },
			func(h *widgettest.Harness, _ *widget.CodeEditor, _ int) bool { return treeHas(h, "Rename Symbol") }},
		{"quick fix", "textDocument/codeAction", []any{map[string]any{"title": "late-fix"}},
			func(b *Binding, _ int) { b.quickFix() },
			func(h *widgettest.Harness, _ *widget.CodeEditor, _ int) bool { return treeHas(h, "late-fix") }},
	}
	moves := []struct {
		name string
		move func(h *widgettest.Harness, ed *widget.CodeEditor, other *widget.TextField)
		want bool // the answer still counts
	}{
		{"stayed", func(*widgettest.Harness, *widget.CodeEditor, *widget.TextField) {}, true},
		{"typed", func(h *widgettest.Harness, _ *widget.CodeEditor, _ *widget.TextField) { h.Type("x") }, false},
		{"moved", func(h *widgettest.Harness, _ *widget.CodeEditor, _ *widget.TextField) { h.Press(window.KeyDown, 0) }, false},
		{"deleted", func(h *widgettest.Harness, _ *widget.CodeEditor, _ *widget.TextField) {
			h.Press(window.KeyBackspace, 0)
		}, false},
		{"edited elsewhere by the program", func(_ *widgettest.Harness, ed *widget.CodeEditor, _ *widget.TextField) {
			ed.Buffer().InsertString(0, "// c\n")
		}, true},
		{"left", func(_ *widgettest.Harness, _ *widget.CodeEditor, other *widget.TextField) { other.Focus() }, false},
	}
	for _, a := range asks {
		for _, m := range moves {
			t.Run(a.name+" "+m.name, func(t *testing.T) {
				h, ed, other, b, f := lateSetup(t, src)
				release := make(chan struct{})
				f.handle(a.method, func(json.RawMessage) (any, error) {
					<-release
					return a.answer, nil
				})
				at := strings.LastIndex(src, "helper") + 2
				ed.Select(at, at)
				a.ask(b, at)
				m.move(h, ed, other)
				h.Frame()
				close(release)
				answered(t, h, b)
				if got := a.shown(h, ed, at); got != m.want {
					t.Errorf("answer taken: %v, want %v", got, m.want)
				}
			})
		}
	}
}

// Signature help that comes after the keyboard has left the editor does
// not pop up.
func TestLateSignatureHelpDropped(t *testing.T) {
	h, ed, other, b, f := lateSetup(t, "f")
	release := make(chan struct{})
	f.handle("textDocument/signatureHelp", func(json.RawMessage) (any, error) {
		<-release
		return map[string]any{"signatures": []any{map[string]any{"label": "f(a int)"}}}, nil
	})
	ed.Select(1, 1)
	h.Type("(")
	other.Focus()
	h.Frame()
	close(release)
	answered(t, h, b)
	if ed.InfoShown(SigInfo) {
		t.Error("signature help shows while another field has the keyboard")
	}
}

// A completion list that arrives after the keyboard has left the editor
// does not open.
func TestLateCompletionDropped(t *testing.T) {
	h, ed, other, b, f := lateSetup(t, "x := 1\n")
	release := make(chan struct{})
	f.handle("textDocument/completion", func(json.RawMessage) (any, error) {
		<-release
		return []any{map[string]any{"label": "fmtPrintln"}}, nil
	})
	ed.Select(ed.Buffer().Len(), ed.Buffer().Len())
	h.Type("f")
	other.Focus()
	h.Frame()
	close(release)
	until(t, h, "the answer", func() bool { return b.lists > 0 })
	if ed.CompletionsShown() {
		t.Error("completion list shows while another field has the keyboard")
	}
}

// Items are listed by sortText, or label, and the one the server
// preselects is selected: servers such as pyright send them in no order.
func TestCompletionOrder(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []any
		keys  []window.Key
		want  string
	}{
		{"sortText", []any{
			map[string]any{"label": "__class__", "sortText": "9"},
			map[string]any{"label": "name", "sortText": "1"},
		}, nil, "obj.name"},
		{"label when no sortText", []any{
			map[string]any{"label": "zeta"},
			map[string]any{"label": "alpha"},
			map[string]any{"label": "beta", "sortText": "c"},
		}, []window.Key{window.KeyDown}, "obj.beta"},
		{"preselect", []any{
			map[string]any{"label": "aaa"},
			map[string]any{"label": "name", "preselect": true},
		}, nil, "obj.name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ed, b, f := setup(t, "obj")
			f.handle("textDocument/completion", func(json.RawMessage) (any, error) { return tc.items, nil })
			ed.Select(3, 3)
			h.Type(".")
			until(t, h, "list", func() bool { return b.lists > 0 && ed.CompletionsShown() })
			for _, k := range tc.keys {
				h.Press(k, 0)
			}
			h.Press(window.KeyEnter, 0)
			if got := ed.Text(); got != tc.want {
				t.Errorf("Enter took %q, want %q", got, tc.want)
			}
		})
	}
}
