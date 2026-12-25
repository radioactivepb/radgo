package lspedit

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

const testURI = lsp.URI("file:///w/a.go")

const testCaps = `{
 "textDocumentSync": {"openClose": true, "change": 2},
 "completionProvider": {"triggerCharacters": ["."], "resolveProvider": true},
 "hoverProvider": true,
 "signatureHelpProvider": {"triggerCharacters": ["("], "retriggerCharacters": [","]},
 "definitionProvider": true,
 "referencesProvider": true,
 "renameProvider": {"prepareProvider": true},
 "documentFormattingProvider": true,
 "codeActionProvider": {"resolveProvider": true}
}`

// fake is a small language server over net.Pipe.
type fake struct {
	conn *jsonrpc.Conn
	mu   sync.Mutex
	h    map[string]func(json.RawMessage) (any, error)
	got  []string
}

func (f *fake) handle(method string, h func(json.RawMessage) (any, error)) {
	f.mu.Lock()
	f.h[method] = h
	f.mu.Unlock()
}

func (f *fake) methods() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

// newFake starts a fake server and a client for it with opt.
func newFake(t *testing.T, opt *lsp.Options) (*lsp.Client, *fake) {
	t.Helper()
	return newFakeConn(t, opt, testCaps, nil)
}

// newFakeConn is newFake with the server's capabilities, and the
// client's end of the connection passed through wrap when it is set.
func newFakeConn(t *testing.T, opt *lsp.Options, caps string, wrap func(net.Conn) net.Conn) (*lsp.Client, *fake) {
	t.Helper()
	p1, p2 := net.Pipe()
	if wrap != nil {
		p1 = wrap(p1)
	}
	f := &fake{h: map[string]func(json.RawMessage) (any, error){}}
	f.conn = jsonrpc.New(p2, &jsonrpc.Options{MaxConcurrent: 1, CancelMethod: "$/cancelRequest",
		Handler: jsonrpc.HandlerFunc(func(ctx context.Context, req *jsonrpc.Request) (any, error) {
			f.mu.Lock()
			f.got = append(f.got, req.Method)
			h := f.h[req.Method]
			f.mu.Unlock()
			switch {
			case h != nil:
				return h(req.Params)
			case req.Method == "initialize":
				return map[string]any{"capabilities": json.RawMessage(caps)}, nil
			case req.IsNotification(), req.Method == "shutdown":
				return nil, nil
			}
			return nil, &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: req.Method}
		})})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	c, err := lsp.NewClient(ctx, p1, opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Close()
		f.conn.Close()
	})
	return c, f
}

// setup shows an editor with text bound to a fake server.
func setup(t *testing.T, text string) (*widgettest.Harness, *widget.CodeEditor, *Binding, *fake) {
	t.Helper()
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	c, f := newFake(t, nil)
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	return h, ed, b, f
}

// until runs frames until cond holds, for at most 5 s of real time.
func until(t *testing.T, h *widgettest.Harness, what string, cond func() bool) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		h.Frame()
		if cond() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// treeHas reports whether some accessible node's name or text holds s.
func treeHas(h *widgettest.Harness, s string) bool {
	for _, n := range h.Tree().Nodes {
		if strings.Contains(n.Name, s) || n.Text != nil && strings.Contains(n.Text.Value, s) {
			return true
		}
	}
	return false
}

func rng(l1, c1, l2, c2 int) lsp.Range {
	return lsp.Range{Start: lsp.Position{Line: uint32(l1), Character: uint32(c1)}, End: lsp.Position{Line: uint32(l2), Character: uint32(c2)}}
}

func TestDiagnosticsAndHover(t *testing.T) {
	h, ed, _, f := setup(t, "package a\n\nvar x int\n")
	f.handle("textDocument/hover", func(json.RawMessage) (any, error) {
		return map[string]any{"contents": map[string]string{"kind": "markdown", "value": "hover-doc"}}, nil
	})
	f.conn.Notify(context.Background(), "textDocument/publishDiagnostics", map[string]any{
		"uri": testURI, "version": 1, "diagnostics": []any{
			map[string]any{"range": rng(2, 4, 2, 5), "severity": 1, "message": "x declared and not used"},
			map[string]any{"range": rng(0, 0, 0, 7), "severity": 4, "message": "a hint"},
		}})
	until(t, h, "diagnostics", func() bool { return len(ed.GutterMarks(MarkSet)) == 1 })
	if m := ed.GutterMarks(MarkSet)[0]; m.Line != 2 || m.Kind != widget.GutterError {
		t.Errorf("mark %+v", m)
	}
	ds := ed.Decorations(MarkSet)
	if len(ds) != 1 || ds[0].Start != 15 || ds[0].End != 16 || ds[0].Style.Wavy.A == 0 {
		t.Errorf("decorations %+v", ds)
	}
	// Resting on x shows the diagnostic and the hover text together.
	rc := ed.OffsetRect(15)
	h.Move(rc.X+rc.W/2, rc.Y+rc.H/2)
	h.Advance(700 * time.Millisecond)
	until(t, h, "hover box", func() bool { return treeHas(h, "hover-doc") })
	if !treeHas(h, "declared and not used") {
		t.Error("the diagnostic is not in the hover box")
	}
}

func TestCompletionWithImport(t *testing.T) {
	h, ed, b, f := setup(t, "package a\n\nfunc f() {\n\tfmt\n}\n")
	f.handle("textDocument/completion", func(p json.RawMessage) (any, error) {
		return map[string]any{"items": []any{
			map[string]any{"label": "Println", "textEdit": map[string]any{"range": rng(3, 5, 3, 5), "newText": "Println"}, "data": 1},
		}}, nil
	})
	f.handle("completionItem/resolve", func(p json.RawMessage) (any, error) {
		var it map[string]any
		json.Unmarshal(p, &it)
		it["additionalTextEdits"] = []any{map[string]any{"range": rng(1, 0, 1, 0), "newText": "import \"fmt\"\n"}}
		return it, nil
	})
	at := strings.Index(ed.Text(), "fmt") + 3
	ed.Select(at, at)
	h.Type(".")
	until(t, h, "completion request", func() bool { return strings.Contains(strings.Join(f.methods(), " "), "textDocument/completion") })
	until(t, h, "completion list", func() bool { return b.lists == 1 })
	h.Press(window.KeyEnter, 0)
	until(t, h, "import", func() bool { return strings.Contains(ed.Text(), "import") })
	if want := "package a\nimport \"fmt\"\n\nfunc f() {\n\tfmt.Println\n}\n"; ed.Text() != want {
		t.Errorf("text %q, want %q", ed.Text(), want)
	}
}

func TestRenameFormatDefinition(t *testing.T) {
	h, ed, b, f := setup(t, "package a\n\nvar x=1\n\nvar y = x\n")
	f.handle("textDocument/prepareRename", func(json.RawMessage) (any, error) {
		return rng(2, 4, 2, 5), nil
	})
	f.handle("textDocument/rename", func(p json.RawMessage) (any, error) {
		var o struct{ NewName string }
		json.Unmarshal(p, &o)
		return map[string]any{"changes": map[lsp.URI]any{testURI: []any{
			map[string]any{"range": rng(2, 4, 2, 5), "newText": o.NewName},
			map[string]any{"range": rng(4, 8, 4, 9), "newText": o.NewName},
		}}}, nil
	})
	f.handle("textDocument/formatting", func(json.RawMessage) (any, error) {
		return []any{map[string]any{"range": rng(2, 9, 2, 10), "newText": " = "}}, nil
	})
	f.handle("textDocument/definition", func(json.RawMessage) (any, error) {
		return map[string]any{"uri": testURI, "range": rng(2, 4, 2, 9)}, nil
	})
	acts := b.Actions()
	ed.Select(15, 15)
	acts[2].Run() // Rename
	until(t, h, "rename prompt", func() bool { return treeHas(h, "New name") })
	h.Type("count")
	h.Press(window.KeyEnter, 0)
	until(t, h, "rename", func() bool { return strings.Contains(ed.Text(), "var y = count") })
	acts[3].Run() // Format
	until(t, h, "format", func() bool { return strings.Contains(ed.Text(), "var count = 1") })
	// Primary+click on the use goes to the definition.
	use := strings.LastIndex(ed.Text(), "count") + 1
	if !ed.OnTextClick(use, window.ModPrimary) || ed.OnTextClick(use, 0) {
		t.Error("OnTextClick consumes the wrong clicks")
	}
	until(t, h, "definition", func() bool { s, e := ed.Selection(); return s == 15 && e == 20 || s == 20 && e == 15 })
}

// gatedConn holds the client's writes while its gate is shut, as a
// server that is slow to read would.
type gatedConn struct {
	net.Conn
	mu      sync.Mutex
	gate    chan struct{} // nil: open
	blocked chan struct{} // gets a value when a write waits
}

func (g *gatedConn) Write(p []byte) (int, error) {
	g.mu.Lock()
	gate := g.gate
	g.mu.Unlock()
	if gate != nil {
		select {
		case g.blocked <- struct{}{}:
		default:
		}
		<-gate
	}
	return g.Conn.Write(p)
}

func (g *gatedConn) shut() {
	g.mu.Lock()
	g.gate = make(chan struct{})
	g.mu.Unlock()
}

func (g *gatedConn) open() {
	g.mu.Lock()
	close(g.gate)
	g.gate = nil
	g.mu.Unlock()
}

// TestRenameAfterFold checks that Rename takes the symbol at the caret
// when the client folded queued changes into a newer whole text before
// the request went out, so its answer's version is newer than the one
// asked at. The caret was mapped as if it were in that newer text.
func TestRenameAfterFold(t *testing.T) {
	ed := widget.NewCodeEditor()
	ed.SetText("var abc = 1\nvar xyz = abc\n")
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	g := &gatedConn{blocked: make(chan struct{}, 1)}
	caps := strings.Replace(testCaps, `"change": 2`, `"change": 1`, 1)
	c, f := newFakeConn(t, nil, caps, func(c net.Conn) net.Conn { g.Conn = c; return g })
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	f.handle("textDocument/prepareRename", func(json.RawMessage) (any, error) {
		return map[string]any{"defaultBehavior": true}, nil
	})
	renamed := make(chan lsp.Position, 1)
	f.handle("textDocument/rename", func(p json.RawMessage) (any, error) {
		var o struct{ Position lsp.Position }
		json.Unmarshal(p, &o)
		renamed <- o.Position
		return map[string]any{"changes": map[lsp.URI]any{}}, nil
	})
	buf := ed.Buffer()
	// Hold the writer in the didChange of one edit; the next edits wait
	// in the queue and, the server taking whole texts, fold into one.
	g.shut()
	buf.InsertString(buf.Len(), "\n")
	select {
	case <-g.blocked:
	case <-time.After(5 * time.Second):
		t.Fatal("the client did not write")
	}
	buf.InsertString(buf.Len(), "\n")
	ed.Select(17, 17)    // in xyz
	b.Actions()[2].Run() // Rename, asked at this version
	buf.InsertString(0, "// c\n")
	g.open()
	until(t, h, "rename prompt", func() bool { return treeHas(h, "New name") })
	offered := false
	for _, n := range h.Tree().Nodes {
		offered = offered || n.Text != nil && n.Text.Value == "xyz"
	}
	if !offered {
		t.Error("the prompt does not offer xyz")
	}
	h.Type("count")
	h.Press(window.KeyEnter, 0)
	select {
	case p := <-renamed:
		if p != (lsp.Position{Line: 2, Character: 5}) {
			t.Errorf("rename asked at %+v, want line 2 character 5", p)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("no rename request")
	}
}

func TestDetachRestoresHooks(t *testing.T) {
	ed := widget.NewCodeEditor()
	called := false
	ed.OnRest = func(int) { called = true }
	h := widgettest.New(t, ed, nil)
	c, _ := newFake(t, nil)
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	if ed.CompleteOn != "." || ed.OnComplete == nil {
		t.Errorf("hooks not set: %q", ed.CompleteOn)
	}
	b.Detach()
	ed.OnRest(0)
	if !called || ed.CompleteOn != "" || ed.OnComplete != nil {
		t.Errorf("hooks not restored")
	}
}

func TestWorkspaceRestartAndApplyEdit(t *testing.T) {
	ed := widget.NewCodeEditor()
	ed.SetText("package a\n")
	h := widgettest.New(t, ed, nil)
	var mu sync.Mutex
	var fakes []*fake
	var statuses []string
	start := func(ctx context.Context, opt *lsp.Options) (*lsp.Client, error) {
		c, f := newFake(t, opt)
		mu.Lock()
		fakes = append(fakes, f)
		mu.Unlock()
		return c, nil
	}
	ws := NewWorkspace(h.Root(), start, &WorkspaceOptions{OnStatus: func(s Status, _ string) { statuses = append(statuses, s.String()) }})
	b, err := ws.Attach(ed, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	until(t, h, "ready", func() bool { return b.Document() != nil })
	mu.Lock()
	f := fakes[0]
	mu.Unlock()
	// The server's own edit.
	var res struct{ Applied bool }
	done := make(chan error, 1)
	go func() {
		done <- f.conn.Call(context.Background(), "workspace/applyEdit", map[string]any{"edit": map[string]any{
			"changes": map[lsp.URI]any{testURI: []any{map[string]any{"range": rng(1, 0, 1, 0), "newText": "// x\n"}}}}}, &res)
	}()
	until(t, h, "applyEdit", func() bool { return strings.HasSuffix(ed.Text(), "// x\n") })
	if err := <-done; err != nil || !res.Applied {
		t.Fatalf("applyEdit %v %+v", err, res)
	}
	// The server dies: the workspace starts it again after 1 s.
	f.conn.Close()
	until(t, h, "crash", func() bool { return b.Document() == nil })
	h.Advance(1100 * time.Millisecond)
	until(t, h, "restart", func() bool { return b.Document() != nil })
	mu.Lock()
	n := len(fakes)
	mu.Unlock()
	if n != 2 || strings.Join(statuses, " ") != "starting ready crashed restarting starting ready" {
		t.Errorf("%d servers, statuses %v", n, statuses)
	}
	if err := ws.Close(context.Background()); err != nil {
		t.Error(err)
	}
	if b.Document() != nil || statuses[len(statuses)-1] != "stopped" {
		t.Errorf("after Close: %v", statuses)
	}
}

func TestSignatureHelpAndQuickFix(t *testing.T) {
	h, ed, b, f := setup(t, "package a\n\nfunc g() { f }\n")
	f.handle("textDocument/signatureHelp", func(json.RawMessage) (any, error) {
		return map[string]any{"signatures": []any{map[string]any{"label": "f(a int, b string)",
			"parameters": []any{map[string]any{"label": "a int"}, map[string]any{"label": "b string"}}}}}, nil
	})
	f.handle("textDocument/codeAction", func(json.RawMessage) (any, error) {
		return []any{map[string]any{"title": "Add a comment", "kind": "quickfix", "edit": map[string]any{
			"changes": map[lsp.URI]any{testURI: []any{map[string]any{"range": rng(0, 0, 0, 0), "newText": "// c\n"}}}}}}, nil
	})
	at := strings.Index(ed.Text(), "f }") + 1
	ed.Select(at, at)
	h.Type("(")
	until(t, h, "signature help", func() bool { return treeHas(h, "a int") && ed.InfoShown(SigInfo) })
	b.Actions()[4].Run() // Quick Fix
	until(t, h, "quick fix menu", func() bool { return treeHas(h, "Add a comment") })
	h.Press(window.KeyDown, 0)
	h.Press(window.KeyEnter, 0)
	until(t, h, "quick fix", func() bool { return strings.HasPrefix(ed.Text(), "// c\n") })
}

func TestApplyEditFiles(t *testing.T) {
	_, ed, b, _ := setup(t, "package a\n")
	dir := t.TempDir()
	in := filepath.Join(dir, "x.txt")
	os.WriteFile(in, []byte("one\n"), 0o644)
	out := filepath.Join(t.TempDir(), "y.txt")
	os.WriteFile(out, []byte("two\n"), 0o644)
	edit := func(u lsp.URI) []any {
		return []any{map[string]any{"range": rng(0, 0, 0, 3), "newText": "ONE"}}
	}
	mk := func(us ...lsp.URI) *lsp.WorkspaceEdit {
		ch := map[lsp.URI]any{}
		for _, u := range us {
			ch[u] = edit(u)
		}
		raw, _ := json.Marshal(map[string]any{"changes": ch})
		var we lsp.WorkspaceEdit
		if err := json.Unmarshal(raw, &we); err != nil {
			t.Fatal(err)
		}
		return &we
	}
	read := func(p string) string { s, _ := os.ReadFile(p); return string(s) }
	// No folders: refused.
	if err := applyEdit(mk(lsp.FileURI(in)), b.c, b, 1, nil, nil, nil); err == nil || read(in) != "one\n" {
		t.Fatalf("no folders: %v %q", err, read(in))
	}
	// One file named twice: refused, nothing written.
	alias := lsp.URI(string(lsp.FileURI(dir)) + "/./x.txt")
	if err := applyEdit(mk(lsp.FileURI(in), alias), b.c, b, 1, nil, nil, []string{dir}); err == nil || read(in) != "one\n" {
		t.Fatalf("alias: %v %q", err, read(in))
	}
	// A file outside the folders refuses the whole edit.
	if err := applyEdit(mk(lsp.FileURI(in), lsp.FileURI(out)), b.c, b, 1, nil, nil, []string{dir}); err == nil || read(in) != "one\n" || read(out) != "two\n" {
		t.Fatalf("outside: %v", err)
	}
	// Inside, with the open document too.
	if err := applyEdit(mk(lsp.FileURI(in), testURI), b.c, b, b.doc.Version(), nil, nil, []string{dir}); err != nil || read(in) != "ONE\n" || ed.Text() != "ONEkage a\n" {
		t.Fatalf("inside: %v %q %q", err, read(in), ed.Text())
	}
	if b.applyWorkspaceEdit(nil, 1, nil, "Rename") {
		t.Error("a null edit applied")
	}
}

func TestLocalPathRefusesRemote(t *testing.T) {
	uris := []lsp.URI{"file://host/share/a.go", "file:////host/share/a.go", "file:///%5C%5Chost%5Cshare%5Ca.go", "FILE://host/x",
		"file:////%3F/UNC/host/share/a.go", "file:///%5C%3F%3F%5CUNC%5Chost%5Cshare%5Ca.go"}
	if runtime.GOOS == "windows" {
		uris = append(uris, "file:///%3F%3F/UNC/host/share/a.go", "file:///%3F%3F/unc/host/share/a.go",
			"file:///%3F%3F/C:/a.go", "file:///%5C%5C.%5Cpipe%5Cx", "file:///a.go")
	}
	for _, u := range uris {
		if _, err := localPath(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	if p, err := localPath(lsp.FileURI(filepath.Join(t.TempDir(), "a.go"))); err != nil || p == "" {
		t.Errorf("local path refused: %v", err)
	}
}

func TestOnThisComputer(t *testing.T) {
	for _, c := range []struct {
		path        string
		windows, ok bool
	}{
		{`C:\x\a.go`, true, true},
		{`z:\a.go`, true, true},
		{`C:\`, true, true},
		{`\\host\share\a.go`, true, false},
		{`\\?\UNC\host\share\a.go`, true, false},
		{`\\?\C:\a.go`, true, false},
		{`\\.\pipe\x`, true, false},
		{`\??\UNC\host\share\a.go`, true, false},
		{`\??\C:\a.go`, true, false},
		{`\Device\Mup\host\share`, true, false},
		{`//host/share`, true, false},
		{`/??/UNC/host/share`, true, false},
		{`\a.go`, true, false},
		{`C:a.go`, true, false},
		{`C:`, true, false},
		{`1:\a.go`, true, false},
		{`[:\a.go`, true, false},
		{`a.go`, true, false},
		{``, true, false},
		{`/home/me/a.go`, false, true},
		{`//host/share/a.go`, false, false},
		{`/\host\share\a.go`, false, false},
		{`\\host\share\a.go`, false, false},
	} {
		if got := onThisComputer(c.path, c.windows); got != c.ok {
			t.Errorf("onThisComputer(%q, windows %v) = %v", c.path, c.windows, got)
		}
	}
}

// A path that leaves a linked folder with ".." names the file that an edit
// would write, so an edit of a file that an editor holds is refused under
// that name too.
func TestEditThroughLinkParent(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "sub", "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "sub", "deep"), filepath.Join(root, "link")); err != nil {
		t.Skip(err)
	}
	held := filepath.Join(root, "sub", "x.go")
	if err := os.WriteFile(held, []byte("held\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bound := []*Binding{{uri: lsp.FileURI(held)}}
	for _, u := range []lsp.URI{lsp.FileURI(held), lsp.FileURI(root) + "/link/../x.go", lsp.FileURI(root) + "/link/%2E%2E/x.go"} {
		we := &lsp.WorkspaceEdit{Changes: map[lsp.URI][]lsp.TextEdit{u: {{NewText: "server "}}}}
		if err := applyEdit(we, nil, nil, 0, nil, bound, []string{root}); err == nil {
			t.Errorf("%s: applied", u)
		}
		if b, err := os.ReadFile(held); err != nil || string(b) != "held\n" {
			t.Errorf("%s: the file is now %q, %v", u, b, err)
		}
	}
}

// TestCutText checks that long toasts and hover text are cut at a rune
// start, not inside a UTF-8 character.
func TestCutText(t *testing.T) {
	long := strings.Repeat("a", 299) + strings.Repeat("é", 10)
	if s := firstLine(long); !utf8.ValidString(s) || s != strings.Repeat("a", 299)+"…" {
		t.Errorf("firstLine: %q", s)
	}
	if s := cutText("ab日本", 4); s != "ab…" {
		t.Errorf("cutText: %q", s)
	}
	if s := cutText("ab日本", 8); s != "ab日本" {
		t.Errorf("cutText, short enough: %q", s)
	}
	src := strings.Repeat("x", maxInfoText-1) + "日本"
	if b := newInfo(src); !utf8.ValidString(b.view.Markdown()) {
		t.Error("newInfo: text cut inside a character")
	}
}
