package lspedit

import (
	"context"
	"image/png"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/syntax"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

const goplsSrc = `// Package greet says hello,
// as often as asked.
package greet

import (
	"fmt"
	"strings"
	"testing"
)

//go:generate echo generating

type point struct {
	x, y int
}

func greet(name string, times int) string {
	var b strings.Builder
	for i := 0; i < times; i++ {
		fmt.Fprintln(&b, "Hello,", name)
	}
	return b.String()
}

func TestGreet(t *testing.T) {
	want := 2
	got := strings.Count(greet("Ada", want), "\n")
	var spare int
	if got != want {
		t.Errorf("got %d lines", got)
	} else {
		t.Log(point{1, 2})
	}

}
`

// slow runs frames until cond holds, for longer than until, as a real
// server takes its time.
func slow(t *testing.T, h *widgettest.Harness, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(90 * time.Second); time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		h.Advance(20 * time.Millisecond)
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Folding, inlay hints, code lenses, pulled diagnostics, snippets and
// symbols against gopls, where it is installed. With
// RADGO_LSPEDIT_PICTURE set to a file name, the editor is saved there.
func TestViewGopls(t *testing.T) {
	if testing.Short() {
		t.Skip("starts gopls")
	}
	if _, err := exec.LookPath("gopls"); err != nil {
		t.Skip("gopls is not installed")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "greet_test.go")
	for name, text := range map[string]string{"go.mod": "module example.com/greet\n\ngo 1.22\n", "greet_test.go": goplsSrc} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ed := widget.NewCodeEditor()
	ed.SetText(goplsSrc)
	ed.UseTabs, ed.TabWidth = true, 4
	ed.SetStyler(syntax.New(grammars.ForFile("a.go", ""), themes.LightPlus()))
	h := widgettest.New(t, ed, &widgettest.Options{Width: 760, Height: 800})
	ed.Focus()
	var mu sync.Mutex
	var messages []string
	s := NewServers(h.Root(), []lsp.ServerConfig{{Command: "gopls", Languages: map[string]string{".go": "go"}, RootMarkers: []string{"go.mod"}}},
		&ServersOptions{Configure: func(_ *lsp.ServerConfig, _ string, o *lsp.Options) {
			o.InitializationOptions = map[string]any{"pullDiagnostics": true}
			o.Settings = func(lsp.URI, string) any {
				return map[string]any{
					"pullDiagnostics": true,
					"codelenses":      map[string]bool{"test": true},
					"hints":           map[string]bool{"parameterNames": true, "assignVariableTypes": true},
				}
			}
			o.OnMessage = func(m lsp.Message) {
				mu.Lock()
				messages = append(messages, m.Message)
				mu.Unlock()
			}
		}})
	defer func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s.Close(ctx)
	}()
	b, err := s.Open(ed, path, &Options{InlayHints: true, CodeLenses: true})
	if err != nil {
		t.Fatal(err)
	}
	slow(t, h, "folds, hints, lenses and diagnostics", func() bool {
		return len(ed.FoldRanges()) > 0 && len(ed.InlayHints()) > 0 && len(ed.CodeLenses()) > 1 && len(ed.GutterMarks(MarkSet)) > 0
	})
	if !b.c.PullsDiagnostics() {
		t.Error("diagnostics are not pulled")
	}
	line := func(sub string) int {
		return strings.Count(ed.Text()[:strings.Index(ed.Text(), sub)], "\n")
	}
	folds := ed.FoldRanges()
	for _, want := range []widget.FoldRange{
		{Start: line("// Package"), End: line("// as often"), Kind: widget.FoldComment},
		{Start: line("import ("), End: line(`"testing"`), Kind: widget.FoldImports},
		{Start: line("func greet"), End: line("return b.String")},
		{Start: line("if got"), End: line("t.Errorf")}, // "} else {" stays
		{Start: line("} else {"), End: line("t.Log")},
	} {
		if !slices.Contains(folds, want) {
			t.Errorf("no fold %v in %v", want, folds)
		}
	}
	var hints []string
	for _, x := range ed.InlayHints() {
		hints = append(hints, x.Text)
	}
	for _, want := range []string{"name:", "times:", "int"} {
		if !slices.Contains(hints, want) {
			t.Errorf("no hint %q in %q", want, hints)
		}
	}
	var run func()
	var lenses []string
	for _, l := range ed.CodeLenses() {
		lenses = append(lenses, l.Title)
		if l.Title == "run test" {
			run = l.OnClick
		}
	}
	if run == nil || !slices.Contains(lenses, "run go generate") {
		t.Fatalf("lenses %q", lenses)
	}
	if tip := ed.GutterMarks(MarkSet)[0].Tip; !strings.Contains(tip, "spare") {
		t.Errorf("diagnostic %q", tip)
	}

	if out := os.Getenv("RADGO_LSPEDIT_PICTURE"); out != "" {
		slow(t, h, "colours", func() bool { return len(ed.Tokens()) > 0 || !b.c.Capabilities().SemanticTokens })
		idle(t, h, b)
		ed.Fold(line("for i"))
		ed.Fold(line("import ("))
		h.Frame()
		f, err := os.Create(out)
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, h.Image()); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
		ed.UnfoldAll()
	}

	// The lens's command runs in the server, which reports the result:
	// the test does not build, with "spare" unused.
	run()
	slow(t, h, "the test's result", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(messages, func(m string) bool { return strings.HasPrefix(m, "1 / 1 tests failed") })
	})

	// Symbols.
	var syms []Symbol
	b.Symbols(func(s []Symbol, err error) {
		if err != nil {
			t.Error(err)
		}
		syms = s
	})
	slow(t, h, "symbols", func() bool { return syms != nil })
	var names []string
	for _, s := range syms {
		names = append(names, strings.TrimPrefix(s.Container+"."+s.Name, "."))
	}
	if want := []string{"point", "point.x", "point.y", "greet", "TestGreet"}; !slices.Equal(names, want) {
		t.Errorf("symbols %q", names)
	}

	// A snippet completion with its import.
	blank := strings.LastIndex(ed.Text(), "\n}")
	ed.Select(blank, blank)
	h.Type("_ = strconv")
	h.Type(".") // gopls's trigger character
	lists := b.lists
	slow(t, h, "the completions", func() bool { return b.lists > lists })
	h.Type("Ito")
	slow(t, h, "the completion", func() bool { return b.lists > lists && b.compCancel == nil && ed.CompletionsShown() })
	h.Press(window.KeyEnter, 0)
	slow(t, h, "the import", func() bool { return strings.Contains(ed.Text(), `"strconv"`) })
	at, _ := ed.Selection()
	if text := ed.Text(); !strings.Contains(text, "_ = strconv.Itoa()") || text[at-1] != '(' {
		t.Errorf("completed to %q, caret %d", text[max(0, at-30):min(len(text), at+10)], at)
	}
	slow(t, h, "signature help", func() bool { return ed.InfoShown(SigInfo) })
}

// Folding and hints against clangd, where it is installed: it names the
// closing brace's line in its folding ranges.
func TestViewClangd(t *testing.T) {
	if testing.Short() {
		t.Skip("starts clangd")
	}
	if _, err := exec.LookPath("clangd"); err != nil {
		t.Skip("clangd is not installed")
	}
	const src = `static int add(int left, int right) {
	return left + right;
}

int main(void) {
	int n = add(1, 2);
	if (n > 0) {
		n++;
	} else {
		n--;
	}
	return n;
}
`
	path := filepath.Join(t.TempDir(), "main.c")
	if err := os.WriteFile(path, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	ed := widget.NewCodeEditor()
	ed.SetText(src)
	h := widgettest.New(t, ed, nil)
	s := NewServers(h.Root(), []lsp.ServerConfig{{Command: "clangd", Languages: map[string]string{".c": "c"}}}, nil)
	defer s.Close(context.Background())
	if _, err := s.Open(ed, path, &Options{InlayHints: true, CodeLenses: true}); err != nil {
		t.Fatal(err)
	}
	slow(t, h, "folds and hints", func() bool { return len(ed.FoldRanges()) > 0 && len(ed.InlayHints()) == 2 })
	want := []widget.FoldRange{{Start: 0, End: 1}, {Start: 4, End: 11}, {Start: 6, End: 7}, {Start: 8, End: 9}}
	got := ed.FoldRanges()
	for i := range got {
		got[i].Kind = 0
	}
	if !slices.Equal(got, want) {
		t.Errorf("folds %v, want %v", got, want)
	}
	if x := ed.InlayHints()[0]; x.Text != "left:" || !x.Leading {
		t.Errorf("hint %+v", x)
	}
}
