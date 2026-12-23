package lsp

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// Interop tests run real servers. They skip with -short and when the
// server is not installed (gopls on PATH or in $(go env GOPATH)/bin;
// clangd on PATH). scripts/ci-install-tools.sh installs both in CI.

// interopServer returns the path of a server, or skips the test.
func interopServer(t *testing.T, name string) string {
	t.Helper()
	if testing.Short() {
		t.Skip("short")
	}
	if p, err := exec.LookPath(name); err == nil {
		return p
	}
	if out, err := exec.Command("go", "env", "GOPATH").Output(); err == nil {
		p := filepath.Join(strings.TrimSpace(string(out)), "bin", name)
		if exe := p + exeSuffix(); fileExists(exe) {
			return exe
		}
	}
	t.Skipf("%s is not installed", name)
	return ""
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

func exeSuffix() string {
	if filepath.Separator == '\\' {
		return ".exe"
	}
	return ""
}

// interopDir makes a project directory with files, symlinks resolved
// (macOS /var is /private/var) so that URIs match the server's.
func interopDir(t *testing.T, files map[string]string) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// waitDiags waits for diagnostics that satisfy ok.
func waitDiags(t *testing.T, ch <-chan []Diagnostic, ok func([]Diagnostic) bool) []Diagnostic {
	t.Helper()
	deadline := time.After(60 * time.Second)
	for {
		select {
		case ds := <-ch:
			if ok(ds) {
				return ds
			}
		case <-deadline:
			t.Fatal("no matching diagnostics")
		}
	}
}

// interopStop shuts the client down and checks that its process group
// has ended.
func interopStop(t *testing.T, c *Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := c.Shutdown(ctx); err != nil {
		t.Errorf("Shutdown: %v", err)
	}
	if !errors.Is(c.Err(), ErrClosed) {
		t.Errorf("Err after Shutdown = %v", c.Err())
	}
	if g, ok := c.proc.(*groupProc); ok && alive(g.g.PID()) {
		t.Errorf("server %d still running", g.g.PID())
	}
}

func TestInteropGopls(t *testing.T) {
	gopls := interopServer(t, "gopls")
	dir := interopDir(t, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n",
		"main.go": "package main\n\nimport \"fmt\"\n\nfunc main() {\n\tfmt.Println(\"hi\")\n\tvar unused int\n}\n",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.Command(gopls)
	cmd.Dir = dir
	c, err := Start(ctx, cmd, &Options{ClientName: "radlib-test", RootURI: FileURI(dir)})
	if err != nil {
		t.Fatal(err)
	}
	defer interopStop(t, c)
	diags := make(chan []Diagnostic, 16)
	b := buffer.NewString(mustRead(t, filepath.Join(dir, "main.go")))
	d, err := c.Open(FileURI(filepath.Join(dir, "main.go")), "go", b, &DocumentOptions{
		OnDiagnostics: func(v int32, ok bool, ds []Diagnostic) { diags <- ds },
	})
	if err != nil {
		t.Fatal(err)
	}
	// "unused" is declared and not used.
	ds := waitDiags(t, diags, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if !strings.Contains(ds[0].Message, "unused") || b.String()[ds[0].Span.Start:ds[0].Span.End] != "unused" {
		t.Errorf("diagnostic %q at %v", ds[0].Message, ds[0].Span)
	}
	// Remove the line: the diagnostics clear.
	at := strings.Index(b.String(), "\tvar unused")
	b.Delete(at, len("\tvar unused int\n"))
	waitDiags(t, diags, func(ds []Diagnostic) bool { return len(ds) == 0 })

	// Hover on Println.
	off := strings.Index(b.String(), "Println") + 2
	h, err := d.Hover(off).Wait(ctx)
	if err != nil || h == nil || !strings.Contains(h.Contents.Value, "Println") {
		t.Errorf("hover %+v %v", h, err)
	}
	// Completion after "fmt.Pr".
	b.InsertString(off-2, "Pr\n\tfmt.")
	off = strings.Index(b.String(), "fmt.Pr") + len("fmt.Pr")
	l, err := d.Completion(off, CompletionContext{TriggerKind: TriggerInvoked}).Wait(ctx)
	if err != nil || l == nil {
		t.Fatalf("completion %+v %v", l, err)
	}
	found := false
	for _, it := range l.Items {
		found = found || it.Label == "Println"
	}
	if !found {
		t.Errorf("no Println among %d items", len(l.Items))
	}
	b.Undo()
	// Definition of main's call to fmt.Println leaves the file.
	off = strings.Index(b.String(), "Println")
	locs, err := d.Definition(off).Wait(ctx)
	if err != nil || len(locs) == 0 || !strings.HasSuffix(string(locs[0].URI), "print.go") {
		t.Errorf("definition %+v %v", locs, err)
	}
	// Rename main's local and format a badly spaced line.
	b.InsertString(strings.Index(b.String(), "\tfmt.Println"), "\tmsg :=   \"x\"\n\t_ = msg\n")
	off = strings.Index(b.String(), "msg")
	pr := d.Rename(off, "text")
	we, err := pr.Wait(ctx)
	if err != nil || we == nil {
		t.Fatalf("rename %+v %v", we, err)
	}
	from, ok := we.Versions[d.URI()]
	if !ok {
		from = pr.Version()
	}
	if err := d.Apply(from, we.Changes[d.URI()]); err != nil || strings.Contains(b.String(), "msg") || !strings.Contains(b.String(), "_ = text") {
		t.Errorf("rename applied %v: %q", err, b.String())
	}
	pf := d.Format(FormattingOptions{TabSize: 4})
	es, err := pf.Wait(ctx)
	if err != nil {
		t.Fatalf("format %v", err)
	}
	if err := d.Apply(pf.Version(), es); err != nil || !strings.Contains(b.String(), "text := \"x\"") {
		t.Errorf("format applied %v: %q", err, b.String())
	}
	d.Close()
}

// interopTokens asks for semantic tokens until done likes them (a server
// may give some first and more once it has read the project), and lists
// them as tokText does.
func interopTokens(t *testing.T, ctx context.Context, d *Document, b *buffer.Buffer, prev *SemanticTokens, done func(string) bool) (*SemanticTokens, string) {
	t.Helper()
	got := ""
	for ctx.Err() == nil {
		r, err := d.SemanticTokensDelta(prev).Wait(ctx)
		if err != nil {
			t.Fatalf("semantic tokens: %v", err)
		}
		if r != nil {
			if got = tokText(b.String(), r.Tokens); done(got) {
				return r, got
			}
			prev = r
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("semantic tokens: %s", got)
	return nil, ""
}

func TestInteropGoplsSemanticTokens(t *testing.T) {
	gopls := interopServer(t, "gopls")
	dir := interopDir(t, map[string]string{
		"go.mod":  "module example.com/m\n\ngo 1.22\n",
		"main.go": "package main\n\nconst Max = 3\n\ntype T struct{ é, n int }\n\nfunc (t *T) sum(by int) int { return t.é + by + Max }\n",
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.Command(gopls)
	cmd.Dir = dir
	c, err := Start(ctx, cmd, &Options{RootURI: FileURI(dir), InitializationOptions: map[string]any{"semanticTokens": true}})
	if err != nil {
		t.Fatal(err)
	}
	defer interopStop(t, c)
	caps := c.Capabilities()
	t.Logf("full %v delta %v range %v %v %v", caps.SemanticTokens, caps.SemanticTokensDelta, caps.SemanticTokensRange, caps.SemanticTokenTypes, caps.SemanticTokenModifiers)
	b := buffer.NewString(mustRead(t, filepath.Join(dir, "main.go")))
	d, err := c.Open(FileURI(filepath.Join(dir, "main.go")), "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	has := func(want ...string) func(string) bool {
		return func(got string) bool {
			for _, w := range want {
				if !strings.Contains(" "+got+" ", " "+w) {
					return false
				}
			}
			return true
		}
	}
	r, got := interopTokens(t, ctx, d, b, nil, has("Max:variable+", "T:type+", "sum:method+", "by:parameter"))
	t.Log(got)
	b.InsertString(b.Len(), "\nfunc more() {}\n")
	interopTokens(t, ctx, d, b, r, has("sum:method+", "more:function+"))
	if caps.SemanticTokensRange {
		at := strings.Index(b.String(), "func more")
		r, err := d.SemanticTokensRange(at, b.Len()).Wait(ctx)
		if err != nil || r == nil || !has("more:function+")(tokText(b.String(), r.Tokens)) || has("sum:method+")(tokText(b.String(), r.Tokens)) {
			t.Errorf("range %+v %v", r, err)
		}
	}
}

func TestInteropClangdSemanticTokens(t *testing.T) {
	clangd := interopServer(t, "clangd")
	dir := interopDir(t, map[string]string{"a.cpp": "#define TWO 2\nstruct P { int x; };\nstatic int f(const P &p) { return p.x * TWO; }\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := Start(ctx, exec.Command(clangd), &Options{RootURI: FileURI(dir)})
	if err != nil {
		t.Fatal(err)
	}
	defer interopStop(t, c)
	caps := c.Capabilities()
	t.Logf("full %v delta %v range %v %v %v", caps.SemanticTokens, caps.SemanticTokensDelta, caps.SemanticTokensRange, caps.SemanticTokenTypes, caps.SemanticTokenModifiers)
	if !caps.SemanticTokens {
		t.Skip("this clangd gives no semantic tokens")
	}
	b := buffer.NewString(mustRead(t, filepath.Join(dir, "a.cpp")))
	d, err := c.Open(FileURI(filepath.Join(dir, "a.cpp")), "cpp", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	holds := func(want ...string) func(string) bool {
		return func(got string) bool {
			for _, w := range want {
				if !strings.Contains(got, w) {
					return false
				}
			}
			return true
		}
	}
	r, got := interopTokens(t, ctx, d, b, nil, holds("TWO:macro", "P:class", "x:property", "f:function"))
	t.Log(got)
	// An edit near the start: a delta gives the same as the whole.
	b.InsertString(strings.Index(b.String(), "struct"), "enum E { One };\n")
	_, got = interopTokens(t, ctx, d, b, r, holds("E:enum", "One:enumMember", "TWO:macro", "f:function"))
	if _, whole := interopTokens(t, ctx, d, b, nil, func(string) bool { return true }); whole != got {
		t.Errorf("after the delta %s\nwhole           %s", got, whole)
	}
}

func TestInteropClangd(t *testing.T) {
	clangd := interopServer(t, "clangd")
	// y has a function of its own: clangd 21 and later drop a whole
	// statement that holds an undeclared name, so a definition asked for
	// inside it answers [] (#121).
	dir := interopDir(t, map[string]string{"a.c": "int twice(int x) { return 2 * x; }\nint main(void) { return twice(1); }\nint other(void) { return y; }\n"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	c, err := Start(ctx, exec.Command(clangd), &Options{RootURI: FileURI(dir)})
	if err != nil {
		t.Fatal(err)
	}
	defer interopStop(t, c)
	diags := make(chan []Diagnostic, 16)
	b := buffer.NewString(mustRead(t, filepath.Join(dir, "a.c")))
	d, err := c.Open(FileURI(filepath.Join(dir, "a.c")), "c", b, &DocumentOptions{
		OnDiagnostics: func(v int32, ok bool, ds []Diagnostic) { diags <- ds },
	})
	if err != nil {
		t.Fatal(err)
	}
	ds := waitDiags(t, diags, func(ds []Diagnostic) bool { return len(ds) > 0 })
	if b.String()[ds[0].Span.Start:ds[0].Span.End] != "y" {
		t.Errorf("diagnostic %q at %v", ds[0].Message, ds[0].Span)
	}
	off := strings.Index(b.String(), "twice(1)")
	locs, err := d.Definition(off).Wait(ctx)
	if err != nil || len(locs) == 0 || !locs[0].HasSpan || locs[0].Span.Start != strings.Index(b.String(), "twice") {
		t.Errorf("definition %+v %v", locs, err)
	}
}

func mustRead(t *testing.T, p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
