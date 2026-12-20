package lspedit

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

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
	p1, p2 := net.Pipe()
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
				return map[string]any{"capabilities": json.RawMessage(testCaps)}, nil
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
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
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
	if b.applyWorkspaceEdit(nil, 1, "Rename") {
		t.Error("a null edit applied")
	}
}

func TestLocalPathRefusesRemote(t *testing.T) {
	for _, u := range []lsp.URI{"file://host/share/a.go", "file:////host/share/a.go", "file:///%5C%5Chost%5Cshare%5Ca.go", "FILE://host/x"} {
		if _, err := localPath(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
	if p, err := localPath(lsp.FileURI(filepath.Join(t.TempDir(), "a.go"))); err != nil || p == "" {
		t.Errorf("local path refused: %v", err)
	}
}
