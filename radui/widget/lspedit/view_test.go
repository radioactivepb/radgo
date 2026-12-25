package lspedit

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

const viewCaps = `{
 "textDocumentSync": {"openClose": true, "change": 2},
 "completionProvider": {"triggerCharacters": ["."], "resolveProvider": true},
 "signatureHelpProvider": {"triggerCharacters": ["("]},
 "diagnosticProvider": {"interFileDependencies": true},
 "foldingRangeProvider": true,
 "inlayHintProvider": true,
 "codeLensProvider": {"resolveProvider": true},
 "documentSymbolProvider": true,
 "executeCommandProvider": {"commands": ["run.it"]}
}`

const (
	mPull    = "textDocument/diagnostic"
	mFold    = "textDocument/foldingRange"
	mHint    = "textDocument/inlayHint"
	mLens    = "textDocument/codeLens"
	mResolve = "codeLens/resolve"
	mSymbol  = "textDocument/documentSymbol"
	mExec    = "workspace/executeCommand"
)

// viewSetup shows an editor with text bound to a server with viewCaps. on
// sets the server's answers before the binding asks.
func viewSetup(t *testing.T, text string, copt *lsp.Options, opt *Options, on func(f *fake)) (*widgettest.Harness, *widget.CodeEditor, *Binding, *fake) {
	t.Helper()
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	c, f := newFakeConn(t, copt, viewCaps, nil)
	if on != nil {
		on(f)
	}
	b, err := Attach(h.Root(), ed, c, testURI, "go", opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	return h, ed, b, f
}

// answer makes the server answer method with v.
func (f *fake) answer(method string, v any) {
	f.handle(method, func(json.RawMessage) (any, error) { return v, nil })
}

// idle waits until no request of the pullers waits.
func idle(t *testing.T, h *widgettest.Harness, b *Binding) {
	t.Helper()
	until(t, h, "the answers", func() bool {
		for _, p := range b.pullers() {
			if p.busy {
				return false
			}
		}
		return true
	})
}

// call makes a request of the server's.
func (f *fake) call(t *testing.T, method string, params any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.conn.Call(ctx, method, params, nil); err != nil {
		t.Fatal(method, err)
	}
}

func diag(l, c1, c2 int, msg string) map[string]any {
	return map[string]any{"range": rng(l, c1, l, c2), "severity": 1, "message": msg}
}

func tips(ed *widget.CodeEditor) string {
	var out []string
	for _, m := range ed.GutterMarks(MarkSet) {
		out = append(out, m.Tip)
	}
	slices.Sort(out)
	return strings.Join(out, " ")
}

func TestPullDiagnostics(t *testing.T) {
	prev := make(chan string, 8)
	h, ed, b, f := viewSetup(t, "one\ntwo\n", &lsp.Options{PullDiagnostics: true}, nil, func(f *fake) {
		f.handle(mPull, func(p json.RawMessage) (any, error) {
			var x struct{ PreviousResultID string }
			json.Unmarshal(p, &x)
			prev <- x.PreviousResultID
			return map[string]any{"kind": "full", "resultId": "r", "items": []any{diag(0, 0, 3, "pulled")}}, nil
		})
	})
	until(t, h, "the pulled diagnostic", func() bool { return tips(ed) == "pulled" })
	// Pushed ones show with them.
	f.conn.Notify(context.Background(), "textDocument/publishDiagnostics", map[string]any{
		"uri": testURI, "version": 1, "diagnostics": []any{diag(1, 0, 3, "pushed")}})
	until(t, h, "both", func() bool { return tips(ed) == "pulled pushed" })
	// Asked again after a pause in the typing, not before.
	ed.Replace(0, 0, "x")
	h.Advance(100 * time.Millisecond)
	if n := f.count(mPull); n != 1 {
		t.Errorf("%d pulls while typing", n)
	}
	h.Advance(200 * time.Millisecond)
	until(t, h, "a pull after the edit", func() bool { return f.count(mPull) == 2 && !b.ext.diag.busy })
	// And when the server wants it.
	f.call(t, "workspace/diagnostic/refresh", nil)
	until(t, h, "the refresh", func() bool { return b.ext.diag.timer != nil })
	h.Advance(300 * time.Millisecond)
	until(t, h, "a pull after the refresh", func() bool { return f.count(mPull) == 3 && !b.ext.diag.busy })
	if got := []string{<-prev, <-prev, <-prev}; !slices.Equal(got, []string{"", "r", "r"}) {
		t.Errorf("previous result IDs %q", got)
	}
	b.Detach()
	ed.Replace(0, 0, "x")
	h.Advance(time.Second)
	if n := f.count(mPull); n != 3 {
		t.Errorf("%d pulls after Detach", n)
	}
}

// A client that did not say it pulls is left to the pushed diagnostics.
func TestNoPullWithoutOption(t *testing.T) {
	h, ed, _, f := viewSetup(t, "one\n", nil, &Options{NoFolding: true}, nil)
	ed.Replace(0, 0, "x")
	h.Advance(time.Second)
	if n := f.count(mPull); n != 0 {
		t.Errorf("%d pulls", n)
	}
}

const foldSrc = `func f() {
	if x {
		a()
	} else {
		b()
	}
	g(1,
		2)
}
/* one
   two
 */
import (
	"a"
)
class c:
    def m(self):
        pass
`

func fold(l1, c1, l2, c2 int, kind string) map[string]any {
	m := map[string]any{"startLine": l1, "startCharacter": c1, "endLine": l2, "endCharacter": c2}
	if kind != "" {
		m["kind"] = kind
	}
	return m
}

func TestFolding(t *testing.T) {
	ranges := []any{
		fold(0, 10, 8, 0, ""),        // the function: "}" stays
		fold(1, 7, 3, 1, ""),         // "} else {" stays
		fold(3, 9, 5, 1, ""),         // "}" stays
		fold(6, 3, 7, 3, ""),         // "2)": one line, nothing to fold
		fold(9, 2, 11, 1, "comment"), // " */" goes with the comment
		fold(12, 8, 14, 0, "imports"),
		map[string]any{"startLine": 15, "endLine": 17, "kind": "region"}, // whole lines, no closer
		map[string]any{"startLine": 16, "endLine": 17},
	}
	h, ed, b, f := viewSetup(t, foldSrc, nil, nil, func(f *fake) { f.answer(mFold, ranges) })
	want := []widget.FoldRange{
		{Start: 0, End: 7}, {Start: 1, End: 2}, {Start: 3, End: 4},
		{Start: 9, End: 11, Kind: widget.FoldComment}, {Start: 12, End: 13, Kind: widget.FoldImports},
		{Start: 15, End: 17, Kind: widget.FoldRegion}, {Start: 16, End: 17},
	}
	until(t, h, "folds", func() bool { return len(ed.FoldRanges()) > 0 })
	if got := ed.FoldRanges(); !slices.Equal(got, want) {
		t.Errorf("folds %v, want %v", got, want)
	}
	// A closed fold stays closed over an edit and the next answer, and
	// "} else {" stays in view.
	ed.Fold(1)
	ed.Replace(0, 0, "\n")
	moved := []any{fold(2, 7, 4, 1, "")}
	f.answer(mFold, moved)
	h.Advance(300 * time.Millisecond)
	until(t, h, "the new folds", func() bool { return len(ed.FoldRanges()) == 1 })
	if got := ed.Folded(); !slices.Equal(got, []int{2}) {
		t.Errorf("folded %v", got)
	}
	b.Detach()
	if got := ed.FoldRanges(); got != nil {
		t.Errorf("after Detach: %v", got)
	}
}

// An answer about a text that has changed since is not applied.
func TestFoldingStale(t *testing.T) {
	gate := make(chan struct{})
	asked := make(chan struct{}, 8)
	h, ed, b, f := viewSetup(t, "a {\nb\n}\n", nil, nil, func(f *fake) {
		f.handle(mFold, func(json.RawMessage) (any, error) {
			asked <- struct{}{}
			<-gate
			return []any{fold(0, 3, 2, 0, "")}, nil
		})
	})
	<-asked
	ed.Replace(0, 0, "// new first line\n")
	f.handle(mFold, func(json.RawMessage) (any, error) { return []any{fold(1, 3, 3, 0, "")}, nil })
	gate <- struct{}{}
	for range 20 {
		h.Frame()
		time.Sleep(time.Millisecond)
	}
	if got := ed.FoldRanges(); got != nil {
		t.Errorf("a stale answer was applied: %v", got)
	}
	h.Advance(300 * time.Millisecond)
	until(t, h, "the fold", func() bool { return len(ed.FoldRanges()) == 1 })
	if got := ed.FoldRanges()[0]; got.Start != 1 || got.End != 2 {
		t.Errorf("fold %v", got)
	}
	idle(t, h, b)
}

func TestFoldingOff(t *testing.T) {
	ed := widget.NewCodeEditor()
	ed.SetText("a\nb\nc\n")
	h := widgettest.New(t, ed, nil)
	h.Frame()
	own := []widget.FoldRange{{Start: 0, End: 1}}
	ed.SetFoldRanges(own)
	c, f := newFakeConn(t, nil, viewCaps, nil)
	f.answer(mFold, []any{fold(1, 0, 2, 1, "")})
	b, err := Attach(h.Root(), ed, c, testURI, "go", &Options{NoFolding: true})
	if err != nil {
		t.Fatal(err)
	}
	h.Advance(time.Second)
	b.Detach()
	if n := f.count(mFold); n != 0 || !slices.Equal(ed.FoldRanges(), own) {
		t.Errorf("%d requests, folds %v", n, ed.FoldRanges())
	}
}

func hint(l, c int, label string, kind int) map[string]any {
	m := map[string]any{"position": lsp.Position{Line: uint32(l), Character: uint32(c)}, "label": label}
	if kind != 0 {
		m["kind"] = kind
	}
	return m
}

func TestInlayHints(t *testing.T) {
	text := "x := f(1)\n" + strings.Repeat("y\n", 2000)
	ranges := make(chan lsp.Range, 16)
	var hints atomic.Value
	hints.Store([]any{hint(0, 7, "n:", 2), hint(0, 1, " int", 1), hint(0, 8, "= 1", 0), hint(0, 6, ".a=", 0)})
	hints.Load().([]any)[0].(map[string]any)["tooltip"] = "a number"
	h, ed, b, f := viewSetup(t, text, nil, &Options{InlayHints: true}, func(f *fake) {
		f.handle(mHint, func(p json.RawMessage) (any, error) {
			var x struct{ Range lsp.Range }
			json.Unmarshal(p, &x)
			ranges <- x.Range
			return hints.Load(), nil
		})
	})
	until(t, h, "hints", func() bool { return len(ed.InlayHints()) == 4 })
	want := []widget.InlayHint{
		{Offset: 1, Text: " int"}, {Offset: 6, Text: ".a=", Leading: true},
		{Offset: 7, Text: "n:", Leading: true, Tooltip: "a number"}, {Offset: 8, Text: "= 1"},
	}
	if got := ed.InlayHints(); !slices.Equal(got, want) {
		t.Errorf("hints %+v", got)
	}
	// Only the lines around the view are asked for.
	if r := <-ranges; r.Start.Line != 0 || r.End.Line < 100 || r.End.Line > 500 {
		t.Errorf("asked for %+v", r)
	}
	ed.ScrollTo(gfx.Point{Y: 3 * ed.LineHeight()})
	h.Advance(300 * time.Millisecond)
	if len(ranges) != 0 {
		t.Error("asked again for lines that have hints")
	}
	hints.Store([]any{hint(1500, 0, "far", 1)})
	ed.ScrollTo(gfx.Point{Y: 1500 * ed.LineHeight()})
	h.Advance(300 * time.Millisecond)
	until(t, h, "the hints in view", func() bool { x := ed.InlayHints(); return len(x) == 1 && x[0].Text == "far" })
	if r := <-ranges; r.Start.Line > 1500 || r.End.Line < 1500 || r.Start.Line < 1000 {
		t.Errorf("asked for %+v", r)
	}
	// A refresh asks again.
	hints.Store([]any{hint(1500, 0, "new", 1)})
	f.call(t, "workspace/inlayHint/refresh", nil)
	until(t, h, "the refresh", func() bool { return b.ext.hint.timer != nil })
	h.Advance(300 * time.Millisecond)
	until(t, h, "the new hints", func() bool { x := ed.InlayHints(); return len(x) == 1 && x[0].Text == "new" })
	b.Detach()
	if got := ed.InlayHints(); got != nil {
		t.Errorf("after Detach: %v", got)
	}
}

func TestHintsAndLensesAreOff(t *testing.T) {
	h, ed, _, f := viewSetup(t, "abc\n", nil, nil, nil)
	ed.Replace(0, 0, "x")
	h.Advance(time.Second)
	if n := f.count(mHint) + f.count(mLens); n != 0 {
		t.Errorf("%d requests", n)
	}
}

func lensAt(line int, data int) map[string]any {
	return map[string]any{"range": rng(line, 0, line, 1), "data": data}
}

func command(title, cmd string) map[string]any {
	return map[string]any{"title": title, "command": cmd, "arguments": []any{7}}
}

// titles lists the editor's lenses as "line:title", with "*" for those
// that can be clicked.
func titles(ed *widget.CodeEditor) string {
	var out []string
	for _, l := range ed.CodeLenses() {
		s := string(rune('0'+l.Line)) + ":" + l.Title
		if l.OnClick != nil {
			s += "*"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func TestCodeLenses(t *testing.T) {
	ran := make(chan string, 4)
	var app []string
	// A gate at a time holds the server's resolves.
	var gates atomic.Pointer[chan struct{}]
	shut := func() chan struct{} {
		g := make(chan struct{})
		gates.Store(&g)
		return g
	}
	gate := shut()
	text := "a\nb\nc\nd\n"
	h, ed, b, f := viewSetup(t, text, nil, &Options{CodeLenses: true, OnCommand: func(c lsp.Command) { app = append(app, c.Command) }}, func(f *fake) {
		with := func(line int, c map[string]any) map[string]any {
			m := lensAt(line, 0)
			m["command"] = c
			return m
		}
		f.answer(mLens, []any{with(2, command("show", "editor.show")), lensAt(0, 1),
			with(1, command("plain", "")), with(2, command("run", "run.it"))})
		f.handle(mResolve, func(p json.RawMessage) (any, error) {
			<-*gates.Load()
			var m map[string]any
			json.Unmarshal(p, &m)
			m["command"] = command("resolved", "run.it")
			return m, nil
		})
		f.handle(mExec, func(p json.RawMessage) (any, error) {
			ran <- string(p)
			return nil, nil
		})
	})
	// The row of a lens to be resolved is there at once.
	until(t, h, "lenses", func() bool { return titles(ed) == "0:… 1:plain 2:show* 2:run*" })
	close(gate)
	until(t, h, "resolved", func() bool { return titles(ed) == "0:resolved* 1:plain 2:show* 2:run*" })
	ed.CodeLenses()[2].OnClick()
	if !slices.Equal(app, []string{"editor.show"}) || f.count(mExec) != 0 {
		t.Errorf("app got %v, server %d", app, f.count(mExec))
	}
	ed.CodeLenses()[3].OnClick()
	until(t, h, "the command", func() bool { return f.count(mExec) == 1 })
	if s := <-ran; !strings.Contains(s, `"run.it"`) || !strings.Contains(s, "[7]") {
		t.Errorf("ran %s", s)
	}
	// After an edit the titles shown stand in while the new ones come.
	gate = shut()
	ed.Replace(0, 0, "x")
	h.Advance(300 * time.Millisecond)
	until(t, h, "the next list", func() bool { return f.count(mLens) == 2 && !b.ext.lens.busy })
	if got := titles(ed); got != "0:resolved 1:plain 2:show* 2:run*" {
		t.Errorf("while resolving: %s", got)
	}
	close(gate)
	until(t, h, "resolved again", func() bool { return strings.HasPrefix(titles(ed), "0:resolved*") })
	// A refresh asks again.
	f.answer(mLens, []any{})
	f.call(t, "workspace/codeLens/refresh", nil)
	until(t, h, "the refresh", func() bool { return b.ext.lens.timer != nil })
	h.Advance(300 * time.Millisecond)
	until(t, h, "no lenses", func() bool { return len(ed.CodeLenses()) == 0 })
	b.Detach()
}

// Without OnCommand a command the server does not run is only text, and
// Detach takes the lenses off.
func TestCodeLensText(t *testing.T) {
	h, ed, b, _ := viewSetup(t, "a\n", nil, &Options{CodeLenses: true}, func(f *fake) {
		m := lensAt(0, 0)
		m["command"] = command("3 references", "editor.showReferences")
		f.answer(mLens, []any{m})
	})
	until(t, h, "the lens", func() bool { return titles(ed) == "0:3 references" })
	b.Detach()
	if got := ed.CodeLenses(); got != nil {
		t.Errorf("after Detach: %v", got)
	}
}

// Lenses far from the view are resolved when they are scrolled to.
func TestCodeLensResolvedInView(t *testing.T) {
	h, ed, _, f := viewSetup(t, strings.Repeat("a\n", 3000), nil, &Options{CodeLenses: true}, func(f *fake) {
		f.answer(mLens, []any{lensAt(1, 1), lensAt(2500, 2)})
		f.handle(mResolve, func(p json.RawMessage) (any, error) {
			var m map[string]any
			json.Unmarshal(p, &m)
			m["command"] = command("done", "run.it")
			return m, nil
		})
	})
	until(t, h, "the first", func() bool {
		l := ed.CodeLenses()
		return len(l) == 2 && l[0].Title == "done" && l[1].Title == lensPending
	})
	if n := f.count(mResolve); n != 1 {
		t.Fatalf("%d resolved", n)
	}
	ed.ScrollTo(gfx.Point{Y: 2500 * ed.LineHeight()})
	h.Advance(300 * time.Millisecond)
	until(t, h, "the second", func() bool { return ed.CodeLenses()[1].Title == "done" })
	if n := f.count(mResolve); n != 2 {
		t.Errorf("%d resolved", n)
	}
}

// With a server whose diagnostics depend on other files, an edit in one
// pulls those of the others too.
func TestPullOtherFiles(t *testing.T) {
	a, other := widget.NewCodeEditor(), widget.NewCodeEditor()
	h := widgettest.New(t, a, nil)
	h.Frame()
	pulled := make(chan string, 16)
	w := NewWorkspace(h.Root(), func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
		c, f := newFakeConn(t, opt, viewCaps, nil)
		f.handle(mPull, func(p json.RawMessage) (any, error) {
			var x struct{ TextDocument struct{ URI string } }
			json.Unmarshal(p, &x)
			pulled <- filepath.Base(x.TextDocument.URI)
			return map[string]any{"kind": "full", "items": []any{}}, nil
		})
		f.answer(mFold, []any{})
		return c, nil
	}, nil)
	defer w.Close(context.Background())
	b, err := w.Attach(a, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	b2, err := w.Attach(other, "file:///w/b.go", "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	until(t, h, "the first pulls", func() bool { return len(pulled) == 2 })
	idle(t, h, b)
	idle(t, h, b2)
	<-pulled
	<-pulled
	a.Replace(0, 0, "x")
	h.Advance(300 * time.Millisecond)
	until(t, h, "both again", func() bool { return len(pulled) == 2 })
	got := []string{<-pulled, <-pulled}
	slices.Sort(got)
	if !slices.Equal(got, []string{"a.go", "b.go"}) {
		t.Errorf("pulled %v", got)
	}
}

// A workspace says it takes snippets and pulls, a click on a lens runs the
// command and its edit comes back through workspace/applyEdit; a crash
// takes off hints and lenses, and they come again.
func TestWorkspaceViewFeatures(t *testing.T) {
	ed := widget.NewCodeEditor()
	ed.SetText("a\nb\nc\n")
	h := widgettest.New(t, ed, nil)
	h.Frame()
	fakes := make(chan *fake, 4)
	var snippets, pulls atomic.Bool
	outside := lsp.FileURI(filepath.Join(t.TempDir(), "not-allowed"))
	applied := make(chan bool, 4)
	start := func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
		snippets.Store(opt.Snippets)
		pulls.Store(opt.PullDiagnostics)
		c, f := newFakeConn(t, opt, viewCaps, nil)
		f.answer(mFold, []any{fold(0, 1, 2, 0, "")})
		f.answer(mHint, []any{hint(0, 1, ": A", 1)})
		m := lensAt(0, 0)
		m["command"] = command("run", "run.it")
		f.answer(mLens, []any{m})
		f.handle(mExec, func(json.RawMessage) (any, error) {
			go func() {
				for _, u := range []lsp.URI{outside, testURI} {
					var res struct{ Applied bool }
					f.conn.Call(context.Background(), "workspace/applyEdit", map[string]any{"edit": map[string]any{
						"changes": map[lsp.URI]any{u: []any{map[string]any{"range": rng(1, 0, 1, 0), "newText": "// ran\n"}}}}}, &res)
					applied <- res.Applied
				}
			}()
			return nil, nil
		})
		fakes <- f
		return c, nil
	}
	w := NewWorkspace(h.Root(), start, nil)
	defer w.Close(context.Background())
	b, err := w.Attach(ed, testURI, "go", &Options{InlayHints: true, CodeLenses: true})
	if err != nil {
		t.Fatal(err)
	}
	until(t, h, "all three", func() bool {
		return len(ed.FoldRanges()) == 1 && len(ed.InlayHints()) == 1 && len(ed.CodeLenses()) == 1
	})
	if !snippets.Load() || !pulls.Load() {
		t.Errorf("Snippets %v, PullDiagnostics %v", snippets.Load(), pulls.Load())
	}
	f := <-fakes
	until(t, h, "a pull", func() bool { return f.count(mPull) == 1 })
	ed.CodeLenses()[0].OnClick()
	until(t, h, "the edit", func() bool { return strings.Contains(ed.Text(), "// ran") })
	until(t, h, "the answers", func() bool { return len(applied) == 2 })
	if first, second := <-applied, <-applied; first || !second {
		t.Errorf("applied outside %v, inside %v", first, second)
	}
	idle(t, h, b)
	f.conn.Close()
	until(t, h, "crash", func() bool { return b.Document() == nil })
	if ed.InlayHints() != nil || ed.CodeLenses() != nil || len(ed.FoldRanges()) != 1 {
		t.Errorf("after the crash: %v %v %v", ed.InlayHints(), ed.CodeLenses(), ed.FoldRanges())
	}
	h.Advance(1100 * time.Millisecond)
	until(t, h, "again", func() bool { return len(ed.InlayHints()) == 1 && len(ed.CodeLenses()) == 1 })
}

// Detach while requests wait: their answers change nothing.
func TestDetachWhileAsking(t *testing.T) {
	gate := make(chan struct{})
	h, ed, b, f := viewSetup(t, "a {\nb\n}\n", &lsp.Options{PullDiagnostics: true}, &Options{InlayHints: true, CodeLenses: true}, func(f *fake) {
		f.handle(mPull, func(json.RawMessage) (any, error) {
			<-gate
			return map[string]any{"kind": "full", "items": []any{diag(0, 0, 1, "late")}}, nil
		})
		f.answer(mFold, []any{fold(0, 3, 2, 0, "")})
		f.answer(mHint, []any{hint(0, 1, "late", 1)})
		m := lensAt(0, 0)
		m["command"] = command("late", "run.it")
		f.answer(mLens, []any{m})
	})
	until(t, h, "the first ask", func() bool { return f.count(mPull) == 1 })
	b.Detach()
	close(gate)
	for range 30 {
		h.Advance(50 * time.Millisecond)
		time.Sleep(time.Millisecond)
	}
	if ed.FoldRanges() != nil || ed.InlayHints() != nil || ed.CodeLenses() != nil || ed.GutterMarks(MarkSet) != nil {
		t.Errorf("after Detach: %v %v %v %v", ed.FoldRanges(), ed.InlayHints(), ed.CodeLenses(), ed.GutterMarks(MarkSet))
	}
}

// complete types at the end of the first line and takes the first
// completion.
func complete(t *testing.T, h *widgettest.Harness, ed *widget.CodeEditor, b *Binding, typed string) {
	t.Helper()
	at := strings.Index(ed.Text(), "\n}")
	ed.Select(at, at)
	lists := b.lists
	h.Type(typed)
	until(t, h, "completion list", func() bool { return b.lists > lists && ed.CompletionsShown() })
	h.Press(window.KeyEnter, 0)
}

func snippetItem(text string) []any {
	return []any{map[string]any{"label": "for", "insertTextFormat": 2, "insertText": text}}
}

func TestSnippetCompletion(t *testing.T) {
	const snip = "for ${1:i} := 0; $1 < ${2|n,len(s)|}; $1++ {\n\t// $TM_FILENAME_BASE:$TM_LINE_NUMBER ${NOPE:x} $TM_SELECTED_TEXT\n\t$0\n}"
	h, ed, b, _ := viewSetup(t, "func f() {\n\t\n}\n", nil, &Options{NoFolding: true}, func(f *fake) {
		f.answer("textDocument/completion", map[string]any{"items": snippetItem(snip)})
		f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) {
			var it map[string]any
			json.Unmarshal(p, &it)
			it["additionalTextEdits"] = []any{map[string]any{"range": rng(0, 0, 0, 0), "newText": "import \"x\"\n"}}
			return it, nil
		})
	})
	ed.UseTabs = true
	complete(t, h, ed, b, "fo")
	until(t, h, "the import", func() bool { return strings.HasPrefix(ed.Text(), "import") })
	want := "import \"x\"\nfunc f() {\n\tfor i := 0; i < n; i++ {\n\t\t// a:2 x \n\t\t\n\t}\n}\n"
	if ed.Text() != want {
		t.Fatalf("text %q, want %q", ed.Text(), want)
	}
	if !ed.SnippetActive() || ed.SelectedText() != "i" {
		t.Fatalf("snippet %v, selected %q", ed.SnippetActive(), ed.SelectedText())
	}
	h.Type("k") // the mirrors follow
	if !strings.Contains(ed.Text(), "for k := 0; k < n; k++") {
		t.Errorf("mirrors: %q", ed.Text())
	}
	h.Press(window.KeyTab, 0)
	if ed.SelectedText() != "n" || !ed.CompletionsShown() {
		t.Errorf("the choices: %q, list %v", ed.SelectedText(), ed.CompletionsShown())
	}
	h.Press(window.KeyTab, 0) // takes the choice
	h.Press(window.KeyTab, 0) // and on to the end
	if s, e := ed.Selection(); s != e || s != strings.Index(ed.Text(), "\n\t}") || ed.SnippetActive() {
		t.Errorf("the final stop: %d-%d in %q", s, e, ed.Text())
	}
}

func TestSnippetsOff(t *testing.T) {
	h, ed, b, _ := viewSetup(t, "func f() {\n\t\n}\n", nil, &Options{NoSnippets: true}, func(f *fake) {
		f.answer("textDocument/completion", snippetItem("for ${1:i} {$0}"))
		f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) { return p, nil })
	})
	complete(t, h, ed, b, "fo")
	if ed.SnippetActive() || !strings.Contains(ed.Text(), "for i {}") {
		t.Errorf("text %q", ed.Text())
	}
}

// A snippet that leaves the caret inside a call shows the signature.
func TestSnippetSignature(t *testing.T) {
	h, ed, b, f := viewSetup(t, "func f() {\n\t\n}\n", nil, nil, func(f *fake) {
		f.handle("textDocument/completion", func(json.RawMessage) (any, error) { return snippetItem("g($0)"), nil })
		f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) { return p, nil })
		f.answer("textDocument/signatureHelp", map[string]any{"signatures": []any{map[string]any{"label": "g(sig)"}}})
	})
	complete(t, h, ed, b, "fo")
	until(t, h, "signature help", func() bool { return ed.InfoShown(SigInfo) && treeHas(h, "sig") })
	if n := f.count("textDocument/signatureHelp"); n != 1 {
		t.Errorf("%d asks", n)
	}
}

// Snippets that expand past a bound are inserted as plain text.
func TestSnippetBound(t *testing.T) {
	long := "${1:" + strings.Repeat("x", 2000) + "}" + strings.Repeat("$1", 450)
	h, ed, b, _ := viewSetup(t, "func f() {\n\t\n}\n", nil, nil, func(f *fake) {
		items := make([]any, 5)
		for i := range items {
			items[i] = map[string]any{"label": "for" + strings.Repeat("r", i), "sortText": string(rune('a' + i)), "insertTextFormat": 2, "insertText": long}
		}
		f.answer("textDocument/completion", items)
	})
	var got []bool
	ed.OnCompleted = func(it widget.CompletionItem) { got = append(got, it.Snippet != nil) }
	complete(t, h, ed, b, "fo")
	if !slices.Equal(got, []bool{true}) {
		t.Errorf("the first: %v", got)
	}
	ed.EndSnippet()
	ed.SetText("func f() {\n\t\n}\n")
	at := strings.Index(ed.Text(), "\n}")
	ed.Select(at, at)
	lists := b.lists
	h.Type("fo")
	until(t, h, "completion list", func() bool { return b.lists > lists && ed.CompletionsShown() })
	h.Press(window.KeyUp, 0) // the last
	h.Press(window.KeyEnter, 0)
	if !slices.Equal(got, []bool{true, false}) {
		t.Errorf("the last: %v", got)
	}
}

// Servers name editor commands on completions; those are not sent back.
func TestCompletionCommands(t *testing.T) {
	var app []string
	h, ed, b, f := viewSetup(t, "func f() {\n\t\n}\n", nil, &Options{OnCommand: func(c lsp.Command) { app = append(app, c.Command) }}, func(f *fake) {
		item := func(cmd string) []any {
			items := snippetItem("g($0)")
			items[0].(map[string]any)["command"] = map[string]any{"title": "c", "command": cmd}
			return items
		}
		f.handle("textDocument/completion", func(json.RawMessage) (any, error) { return item("editor.action.triggerParameterHints"), nil })
		f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) { return p, nil })
		f.answer("textDocument/signatureHelp", map[string]any{"signatures": []any{map[string]any{"label": "g(sig)"}}})
	})
	complete(t, h, ed, b, "fo")
	until(t, h, "signature help", func() bool { return ed.InfoShown(SigInfo) && treeHas(h, "sig") })
	b.completionCommand(lsp.Command{Command: "my.editor.command"})
	if f.count(mExec) != 0 || !slices.Equal(app, []string{"my.editor.command"}) {
		t.Errorf("server %d, app %v", f.count(mExec), app)
	}
}

func sym(name string, kind, line int, children ...any) map[string]any {
	r := rng(line, 0, line, len(name))
	return map[string]any{"name": name, "kind": kind, "range": r, "selectionRange": r, "children": children}
}

func TestSymbols(t *testing.T) {
	text := "point\nx\nmain\n"
	h, ed, b, f := viewSetup(t, text, nil, nil, func(f *fake) {
		f.answer(mSymbol, []any{sym("point", 23, 0, sym("x", 8, 1)), sym("main", 12, 2)})
	})
	var syms []Symbol
	get := func() {
		syms = nil
		b.Symbols(func(s []Symbol, err error) {
			if err != nil {
				t.Error(err)
			}
			syms = s
		})
		until(t, h, "symbols", func() bool { return syms != nil })
	}
	get()
	var got []string
	for _, s := range syms {
		got = append(got, s.Container+"/"+s.Name+"/"+string(rune('0'+s.Depth))+" "+text[s.Start:s.End])
	}
	if want := []string{"/point/0 point", "point/x/1 x", "/main/0 main"}; !slices.Equal(got, want) {
		t.Errorf("symbols %q", got)
	}
	// Jumping follows the edits made since.
	ed.Replace(0, 0, "// c\n")
	if !b.GoToSymbol(syms[2]) || ed.SelectedText() != "main" {
		t.Errorf("selected %q", ed.SelectedText())
	}
	// The action lists them to search.
	acts := b.Actions()
	last := acts[len(acts)-1]
	if last.Label() != "Go to Symbol in File" {
		t.Fatalf("action %q", last.Label())
	}
	f.answer(mSymbol, []any{sym("point", 23, 1, sym("x", 8, 2)), sym("main", 12, 3)})
	ed.Select(0, 0)
	h.Press(window.KeyHome, 0)
	last.Run()
	until(t, h, "the list", func() bool { return treeHas(h, "point.x") })
	h.Type("ma")
	h.Press(window.KeyEnter, 0)
	until(t, h, "the jump", func() bool { return ed.SelectedText() == "main" })
	b.Detach()
	if b.GoToSymbol(syms[2]) {
		t.Error("jumped after Detach")
	}
}

func TestSymbolsUnsupported(t *testing.T) {
	h, _, b, _ := setup(t, "abc\n")
	var got error
	b.Symbols(func(_ []Symbol, err error) { got = err })
	until(t, h, "the answer", func() bool { return got != nil })
	if !errors.Is(got, lsp.ErrUnsupported) {
		t.Errorf("error %v", got)
	}
	acts := b.Actions()
	acts[len(acts)-1].Run()
	until(t, h, "the toast", func() bool { return treeHas(h, "Go to Symbol") })
}

// A failed ask is made again a few times, and no more.
func TestViewRetries(t *testing.T) {
	h, _, b, f := viewSetup(t, "abc\n", nil, nil, func(f *fake) {
		f.handle(mFold, func(json.RawMessage) (any, error) { return nil, errors.New("not yet") })
	})
	for range 10 {
		idle(t, h, b)
		h.Advance(semRetryDelay + 100*time.Millisecond)
	}
	until(t, h, "the retries", func() bool { return f.count(mFold) == 1+semRetries && !b.ext.fold.busy })
	h.Advance(time.Minute)
	if n := f.count(mFold); n != 1+semRetries {
		t.Errorf("asked %d times", n)
	}
}

// However far and fast the view scrolls, a bounded number of lenses is
// being resolved at a time, those in view first; the rest follow without
// another scroll.
func TestCodeLensResolvesBounded(t *testing.T) {
	const lines = 3000
	gate := make(chan struct{})
	h, ed, _, f := viewSetup(t, strings.Repeat("a\n", lines), nil, &Options{CodeLenses: true}, func(f *fake) {
		all := make([]any, lines)
		for i := range all {
			all[i] = lensAt(i, i)
		}
		f.answer(mLens, all)
		f.handle(mResolve, func(p json.RawMessage) (any, error) {
			<-gate
			var m map[string]any
			json.Unmarshal(p, &m)
			m["command"] = command("done", "run.it")
			return m, nil
		})
	})
	until(t, h, "the first resolve", func() bool { return f.count(mResolve) == 1 })
	for i := range 10 {
		ed.ScrollTo(gfx.Point{Y: float64(i+1) * 500 * ed.LineHeight()})
		h.Advance(200 * time.Millisecond)
		time.Sleep(5 * time.Millisecond)
	}
	close(gate)
	first := ed.Buffer().LineOf(ed.OffsetAt(gfx.Point{}))
	until(t, h, "the lenses around the view", func() bool {
		n := 0
		for _, l := range ed.CodeLenses() {
			if l.Line >= first && l.Line < min(first+semMinLines-20, lines-1) {
				if l.Title != "done" {
					return false
				}
				n++
			}
		}
		return n > 0
	})
	// The first ones, and those around the view when they were answered.
	if n := f.count(mResolve); n > 2*lensResolves+semMinLines {
		t.Errorf("%d resolves", n)
	}
}

// An app's OnCommand may close the file, or start the server again.
func TestCommandDetaches(t *testing.T) {
	ran := false
	var detach func()
	h, ed, b, _ := viewSetup(t, "func f() {\n\t\n}\n", nil, &Options{OnCommand: func(lsp.Command) { ran = true; detach() }}, func(f *fake) {
		items := snippetItem("g($0)")
		items[0].(map[string]any)["command"] = map[string]any{"title": "c", "command": "app.close"}
		f.answer("textDocument/completion", items)
		f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) { return p, nil })
	})
	detach = b.Detach
	complete(t, h, ed, b, "fo")
	until(t, h, "the command", func() bool { return ran })
	h.Frame()
}

// Snippets that take long to expand to nothing do not hold the UI up.
func TestSnippetTimeBound(t *testing.T) {
	// Far less than the list takes to convert on any machine.
	defer func(d time.Duration) { maxSnippetTime = d }(maxSnippetTime)
	maxSnippetTime = time.Millisecond
	slow := "${2:}${1:" + strings.Repeat("$2", 60) + "}" + strings.Repeat("$1", 14)
	const n = 10000
	h, ed, b, _ := viewSetup(t, "func f() {\n\t\n}\n", nil, nil, func(f *fake) {
		items := make([]any, n)
		for i := range items {
			items[i] = map[string]any{"label": "for", "insertTextFormat": 2, "insertText": slow}
		}
		f.answer("textDocument/completion", items)
	})
	var got []bool
	ed.OnCompleted = func(it widget.CompletionItem) { got = append(got, it.Snippet != nil) }
	at := strings.Index(ed.Text(), "\n}")
	ed.Select(at, at)
	h.Type("fo")
	until(t, h, "completion list", func() bool { return b.lists > 0 && ed.CompletionsShown() })
	h.Press(window.KeyUp, 0) // the last
	h.Press(window.KeyEnter, 0)
	if !slices.Equal(got, []bool{false}) {
		t.Errorf("the last is a snippet: %v", got)
	}
}

// Long names inside one another do not multiply.
func TestSymbolContainerBound(t *testing.T) {
	long := strings.Repeat("n", 100_000)
	h, _, b, _ := viewSetup(t, "abc\n", nil, nil, func(f *fake) {
		s := map[string]any{"name": "leaf", "kind": 8, "range": rng(0, 0, 0, 1), "selectionRange": rng(0, 0, 0, 1)}
		for range 20 {
			s = map[string]any{"name": long, "kind": 8, "range": rng(0, 0, 0, 1), "selectionRange": rng(0, 0, 0, 1), "children": []any{s}}
		}
		f.answer(mSymbol, []any{s})
	})
	var syms []Symbol
	b.Symbols(func(s []Symbol, err error) { syms = s })
	until(t, h, "symbols", func() bool { return syms != nil })
	leaf := syms[len(syms)-1]
	if leaf.Name != "leaf" || leaf.Depth != 20 || len(leaf.Container) > maxContainer+len("…") {
		t.Errorf("%q at depth %d in a container of %d bytes", cutText(leaf.Name, 20), leaf.Depth, len(leaf.Container))
	}
}

// Go to Symbol used twice shows one list, and none once the user types on.
func TestSymbolListOnce(t *testing.T) {
	gate := make(chan struct{}, 8)
	defer close(gate)
	h, ed, b, f := viewSetup(t, "main\n", nil, nil, func(f *fake) {
		f.handle(mSymbol, func(json.RawMessage) (any, error) {
			<-gate
			return []any{sym("thesymbol", 12, 0)}, nil
		})
	})
	acts := b.Actions()
	run := acts[len(acts)-1].Run
	run()
	run()
	until(t, h, "the ask", func() bool { return f.count(mSymbol) == 1 })
	gate <- struct{}{}
	gate <- struct{}{}
	until(t, h, "the list", func() bool { return treeHas(h, "thesymbol") })
	for range 20 {
		h.Frame()
		time.Sleep(time.Millisecond)
	}
	h.Press(window.KeyEscape, 0)
	h.Advance(time.Second)
	if treeHas(h, "thesymbol") {
		t.Error("a second list was behind the first")
	}
	ed.Focus()
	run()
	h.Type("x")
	gate <- struct{}{}
	for range 50 {
		h.Frame()
		time.Sleep(time.Millisecond)
	}
	if treeHas(h, "thesymbol") || !strings.Contains(ed.Text(), "x") {
		t.Errorf("a list over the typing; text %q", ed.Text())
	}
}
