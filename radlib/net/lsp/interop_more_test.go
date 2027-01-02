package lsp

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// symbolNames lists a tree of symbols with the text each one selects.
func symbolNames(text string, list []DocumentSymbol) string {
	var out []string
	for _, s := range list {
		n := s.Name + "=" + text[s.SelectionSpan.Start:s.SelectionSpan.End]
		if len(s.Children) > 0 {
			n += "{" + symbolNames(text, s.Children) + "}"
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

func hintList(text string, list []InlayHint) string {
	var out []string
	for _, h := range list {
		at := text[h.Offset:]
		if i := strings.IndexAny(at, " ,(){}\n"); i > 0 {
			at = at[:i]
		}
		out = append(out, h.Text()+"@"+at)
	}
	return strings.Join(out, " ")
}

// completionSnippet returns the parsed completion of label at off.
func completionSnippet(t *testing.T, ctx context.Context, d *Document, off int, label string) (Snippet, int) {
	t.Helper()
	l, err := d.Completion(off, CompletionContext{TriggerKind: TriggerInvoked}).Wait(ctx)
	if err != nil || l == nil {
		t.Fatalf("completion %+v %v", l, err)
	}
	for _, it := range l.Items {
		if strings.TrimSpace(it.Label) == label || strings.HasPrefix(strings.TrimSpace(it.Label), label+"(") {
			s, err := it.Snippet(nil)
			if err != nil {
				t.Fatal(err)
			}
			return s, int(it.InsertTextFormat)
		}
	}
	t.Fatalf("no %s among %d items", label, len(l.Items))
	return Snippet{}, 0
}

func stopTexts(s Snippet) string {
	var out []string
	for _, st := range s.Stops {
		var texts []string
		for _, r := range st.Ranges {
			texts = append(texts, s.Text[r.Start:r.End])
		}
		out = append(out, fmt.Sprintf("%d:%s", st.Number, strings.Join(texts, "|")))
	}
	return strings.Join(out, " ")
}

const interopGo = `package main

import (
	"fmt"
)

// Point is a point.
type Point struct {
	X, Y int
}

func (p *Point) Move(dx, dy int) {
	p.X += dx
	p.Y += dy
}

func main() {
	p := Point{1, 2}
	p.Move(3, 4)
	var unused int
	fmt.Println(p)
}
`

func startGopls(t *testing.T, ctx context.Context, dir string, opt Options) *Client {
	t.Helper()
	gopls := interopServer(t, "gopls")
	settings := map[string]any{
		"pullDiagnostics": true,
		"usePlaceholders": true,
		"hints":           map[string]bool{"parameterNames": true, "compositeLiteralFields": true, "assignVariableTypes": true},
		"codelenses":      map[string]bool{"test": true, "tidy": true},
	}
	cmd := exec.Command(gopls)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=", "GOTOOLCHAIN=local")
	opt.RootURI, opt.InitializationOptions = FileURI(dir), settings
	opt.Settings = func(URI, string) any { return settings }
	c, err := Start(ctx, cmd, &opt)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func openFile(t *testing.T, c *Client, dir, name, lang string, o *DocumentOptions) (*Document, *buffer.Buffer) {
	t.Helper()
	b := buffer.NewString(mustRead(t, filepath.Join(dir, name)))
	d, err := c.Open(FileURI(filepath.Join(dir, name)), lang, b, o)
	if err != nil {
		t.Fatal(err)
	}
	return d, b
}

func TestInteropGoplsPullDiagnostics(t *testing.T) {
	interopServer(t, "gopls")
	dir := interopDir(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "main.go": interopGo})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := startGopls(t, ctx, dir, Options{PullDiagnostics: true})
	defer interopStop(t, c)
	if !c.Capabilities().PullDiagnostics {
		t.Fatalf("gopls offers no pull diagnostics: %s", c.Capabilities().Raw)
	}
	diags := make(chan []Diagnostic, 64)
	d, b := openFile(t, c, dir, "main.go", "go", &DocumentOptions{OnDiagnostics: func(_ int32, _ bool, ds []Diagnostic) { diags <- ds }})
	p := d.PullDiagnostics()
	r, err := p.Wait(ctx)
	if err != nil || r == nil || len(r.Diagnostics) == 0 {
		t.Fatalf("pull: %+v %v", r, err)
	}
	g := r.Diagnostics[0]
	if !strings.Contains(g.Message, "unused") || b.String()[g.Span.Start:g.Span.End] != "unused" {
		t.Errorf("pulled %q at %v", g.Message, g.Span)
	}
	// Through OnDiagnostics, once each however many ways it came.
	waitDiags(t, diags, func(ds []Diagnostic) bool {
		n := 0
		for _, x := range ds {
			if strings.Contains(x.Message, "unused") {
				n++
			}
		}
		if n > 1 {
			t.Errorf("doubled: %+v", ds)
		}
		return n == 1
	})
	r2, err := d.PullDiagnostics().Wait(ctx)
	if err != nil || r2 == nil || len(r2.Diagnostics) != len(r.Diagnostics) {
		t.Fatalf("second pull: %+v %v", r2, err)
	}
	t.Logf("second pull unchanged=%v resultId=%q", r2.Unchanged, d.diag.resultID)
	at := strings.Index(b.String(), "\tvar unused")
	b.Delete(at, len("\tvar unused int\n"))
	r3, err := d.PullDiagnostics().Wait(ctx)
	if err != nil || r3 == nil || len(r3.Diagnostics) != 0 {
		t.Fatalf("pull after the fix: %+v %v", r3, err)
	}
	waitDiags(t, diags, func(ds []Diagnostic) bool { return len(ds) == 0 })
}

func TestInteropGoplsOutline(t *testing.T) {
	interopServer(t, "gopls")
	src := strings.Replace(interopGo, "\tvar unused int\n", "", 1)
	dir := interopDir(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "main.go": src,
		"m_test.go": "package main\n\nimport \"testing\"\n\nfunc TestMove(t *testing.T) {}\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := startGopls(t, ctx, dir, Options{Snippets: true})
	defer interopStop(t, c)
	caps := c.Capabilities()
	t.Logf("inlay %v/%v fold %v lens %v/%v symbols %v/%v", caps.InlayHints, caps.InlayHintResolve, caps.FoldingRanges,
		caps.CodeLens, caps.CodeLensResolve, caps.DocumentSymbols, caps.WorkspaceSymbols)
	if !caps.InlayHints || !caps.FoldingRanges || !caps.CodeLens || !caps.DocumentSymbols || !caps.WorkspaceSymbols {
		t.Fatalf("capabilities: %s", caps.Raw)
	}
	d, b := openFile(t, c, dir, "main.go", "go", nil)

	syms, err := d.Symbols().Wait(ctx)
	if got := symbolNames(b.String(), syms); err != nil || got != "Point=Point{X=X Y=Y} (*Point).Move=Move main=main" {
		t.Errorf("symbols %q %v", got, err)
	}
	ws, err := c.WorkspaceSymbols(ctx, "Point.Move")
	if err != nil || len(ws) == 0 || ws[0].Name != "Point.Move" || ws[0].Kind != SymbolMethod ||
		ws[0].Location.URI.Normalize() != d.URI().Normalize() || ws[0].Location.Range.Start.Line != 11 {
		t.Errorf("workspace symbols %+v %v", ws, err)
	}

	hints, err := d.InlayHints(0, b.Len()).Wait(ctx)
	got := hintList(b.String(), hints)
	t.Log("hints:", got)
	for _, want := range []string{"X:@1", "Y:@2", "dx:@3", "dy:@4"} {
		if !strings.Contains(got, want) {
			t.Errorf("no hint %s: %q %v", want, got, err)
		}
	}
	for i := range hints {
		h, err := d.ResolveInlayHint(&hints[i]).Wait(ctx)
		if err != nil || h.Offset != hints[i].Offset {
			t.Errorf("resolve: %+v %v", h, err)
		}
		break
	}

	folds, err := d.FoldingRanges().Wait(ctx)
	var lines []string
	for _, f := range folds {
		lines = append(lines, fmt.Sprintf("%d-%d%s", f.StartLine, f.EndLine, f.Kind))
	}
	t.Log("folds:", lines)
	if err != nil || !strings.Contains(strings.Join(lines, " "), "2-4imports") {
		t.Errorf("folds %v %v", lines, err)
	}
	body := false
	for _, f := range folds {
		body = body || f.StartLine == 16 && strings.HasPrefix(strings.TrimSpace(b.String()[f.Span.Start:f.Span.End]), "p := Point")
	}
	if !body {
		t.Errorf("no fold of main's body: %+v", folds)
	}

	// Completion with a snippet.
	b.InsertString(strings.Index(b.String(), "\tfmt.Println"), "\tp.Mov\n")
	s, format := completionSnippet(t, ctx, d, strings.Index(b.String(), "p.Mov\n")+len("p.Mov"), "Move")
	if format != 2 || s.Text != "Move(dx int, dy int)" || stopTexts(s) != "1:dx int 2:dy int 0:" {
		t.Errorf("snippet %d %q %q", format, s.Text, stopTexts(s))
	}
	b.Undo()

	// A code lens of a test file.
	td, _ := openFile(t, c, dir, "m_test.go", "go", nil)
	lenses, err := td.CodeLenses().Wait(ctx)
	if err != nil || len(lenses) == 0 {
		t.Fatalf("lenses %+v %v", lenses, err)
	}
	var run *CodeLens
	for i := range lenses {
		l, err := td.ResolveCodeLens(&lenses[i]).Wait(ctx)
		if err != nil || l.Command == nil {
			t.Fatalf("resolve lens %+v %v", l, err)
		}
		t.Log("lens:", l.Command.Title, l.Command.Command)
		if strings.Contains(l.Command.Title, "run test") {
			run = l
		}
	}
	if run == nil {
		t.Errorf("no run test lens: %+v", lenses)
	}
}

// Without Options.Snippets no snippets come.
func TestInteropGoplsNoSnippets(t *testing.T) {
	interopServer(t, "gopls")
	src := strings.Replace(interopGo, "\tvar unused int\n", "\tp.Mov\n", 1)
	dir := interopDir(t, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "main.go": src})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c := startGopls(t, ctx, dir, Options{})
	defer interopStop(t, c)
	d, b := openFile(t, c, dir, "main.go", "go", nil)
	s, format := completionSnippet(t, ctx, d, strings.Index(b.String(), "p.Mov\n")+len("p.Mov"), "Move")
	if format == 2 || strings.Contains(s.Text, "$") {
		t.Errorf("snippet unasked: %d %q", format, s.Text)
	}
}

// Running a lens: gopls's "tidy" lens of go.mod edits the file through
// workspace/applyEdit.
func TestInteropGoplsRunCodeLens(t *testing.T) {
	interopServer(t, "gopls")
	gomod := "module example.com/m\n\ngo 1.22\n\nrequire example.com/dep v0.0.0\n\nreplace example.com/dep => ./dep\n"
	dir := interopDir(t, map[string]string{"go.mod": gomod, "main.go": "package main\n\nfunc main() {}\n"})
	if err := os.Mkdir(filepath.Join(dir, "dep"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"go.mod": "module example.com/dep\n\ngo 1.22\n", "dep.go": "package dep\n"} {
		if err := os.WriteFile(filepath.Join(dir, "dep", name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var mu sync.Mutex
	var doc *Document
	applied := make(chan error, 4)
	c := startGopls(t, ctx, dir, Options{OnApplyEdit: func(_ context.Context, _ string, e *WorkspaceEdit) error {
		mu.Lock()
		defer mu.Unlock()
		var err error = errors.New("no edit for go.mod")
		for u, es := range e.Changes {
			if u.Normalize() == doc.URI().Normalize() {
				err = doc.Apply(doc.ServerVersion(), es)
			}
		}
		applied <- err
		return err
	}})
	defer interopStop(t, c)
	d, b := openFile(t, c, dir, "go.mod", "go.mod", nil)
	mu.Lock()
	doc = d
	mu.Unlock()
	var tidy *Command
	for tidy == nil && ctx.Err() == nil {
		lenses, err := d.CodeLenses().Wait(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, l := range lenses {
			if l.Command != nil && strings.Contains(l.Command.Command, "tidy") {
				tidy = l.Command
			}
		}
		if tidy == nil {
			time.Sleep(200 * time.Millisecond)
		}
	}
	if tidy == nil {
		t.Fatal("no tidy lens")
	}
	found := false
	for _, x := range c.Capabilities().ExecuteCommands {
		found = found || x == tidy.Command
	}
	if !found {
		t.Errorf("%s is not among the server's commands", tidy.Command)
	}
	if _, err := c.ExecuteCommand(ctx, *tidy); err != nil {
		t.Fatalf("%s: %v", tidy.Command, err)
	}
	select {
	case err := <-applied:
		if err != nil || strings.Contains(b.String(), "require example.com/dep") {
			t.Errorf("tidy: %v: %q", err, b.String())
		}
	case <-ctx.Done():
		t.Fatal("no workspace/applyEdit")
	}
}

func TestInteropClangdOutline(t *testing.T) {
	clangd := interopServer(t, "clangd")
	src := "namespace geo {\nstruct Point {\n  int x, y;\n  void move(int dx, int dy) {\n    x += dx;\n    y += dy;\n  }\n};\n} // namespace geo\n" +
		"int add(int left, int right) { return left + right; }\n" +
		"int main() {\n  auto v = add(1, 2);\n  geo::Point p{v, 2};\n  p.mo\n  return v;\n}\n"
	dir := interopDir(t, map[string]string{"a.cpp": src})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := Start(ctx, exec.Command(clangd), &Options{RootURI: FileURI(dir), Snippets: true, PullDiagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	defer interopStop(t, c)
	caps := c.Capabilities()
	t.Logf("pull %v inlay %v fold %v lens %v symbols %v/%v", caps.PullDiagnostics, caps.InlayHints, caps.FoldingRanges,
		caps.CodeLens, caps.DocumentSymbols, caps.WorkspaceSymbols)
	diags := make(chan []Diagnostic, 16)
	d, b := openFile(t, c, dir, "a.cpp", "cpp", &DocumentOptions{OnDiagnostics: func(_ int32, _ bool, ds []Diagnostic) { diags <- ds }})
	// Pushed diagnostics still arrive with Options.PullDiagnostics and a
	// server that cannot be pulled.
	waitDiags(t, diags, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if !caps.PullDiagnostics {
		if _, err := d.PullDiagnostics().Wait(ctx); !errors.Is(err, ErrUnsupported) {
			t.Errorf("pull: %v", err)
		}
	} else if r, err := d.PullDiagnostics().Wait(ctx); err != nil || r == nil || len(r.Diagnostics) == 0 {
		t.Errorf("pull: %+v %v", r, err)
	}
	if !caps.InlayHints || !caps.FoldingRanges || !caps.DocumentSymbols || !caps.WorkspaceSymbols {
		t.Fatalf("capabilities: %s", caps.Raw)
	}

	syms, err := d.Symbols().Wait(ctx)
	if got := symbolNames(b.String(), syms); err != nil || got != "geo=geo{Point=Point{x=x y=y move=move}} add=add main=main" {
		t.Errorf("symbols %q %v", got, err)
	}
	var ws []WorkspaceSymbol
	for ctx.Err() == nil { // the index is built in the background
		if ws, err = c.WorkspaceSymbols(ctx, "geo::Point"); err != nil || len(ws) > 0 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil || len(ws) == 0 || ws[0].Name != "Point" || ws[0].ContainerName != "geo" || ws[0].Location.Range.Start.Line != 1 {
		t.Errorf("workspace symbols %+v %v", ws, err)
	}

	hints, err := d.InlayHints(0, b.Len()).Wait(ctx)
	got := hintList(b.String(), hints)
	t.Log("hints:", got)
	for _, want := range []string{"left:@1", "right:@2", ": int@"} {
		if !strings.Contains(got, want) {
			t.Errorf("no hint %s: %q %v", want, got, err)
		}
	}

	folds, err := d.FoldingRanges().Wait(ctx)
	var texts []string
	for _, f := range folds {
		texts = append(texts, fmt.Sprintf("%d-%d", f.StartLine, f.EndLine))
	}
	t.Log("folds:", texts)
	found := false
	for _, f := range folds {
		found = found || f.StartLine == 3 && strings.Contains(b.String()[f.Span.Start:f.Span.End], "x += dx;")
	}
	if err != nil || !found {
		t.Errorf("no fold of move's body: %+v %v", folds, err)
	}

	s, format := completionSnippet(t, ctx, d, strings.Index(b.String(), "p.mo\n")+len("p.mo"), "move")
	if format != 2 || s.Text != "move(int dx, int dy)" || stopTexts(s) != "1:int dx 2:int dy 0:" {
		t.Errorf("snippet %d %q %q", format, s.Text, stopTexts(s))
	}
}
