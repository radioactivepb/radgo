package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/fakeserver"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

const docURI = URI("file:///w/a.go")

func openDoc(t *testing.T, text string, opt *Options, dopt *DocumentOptions) (*Client, *fakeserver.Server, *Document, *buffer.Buffer) {
	t.Helper()
	c, s := testPair(t, testCaps, opt)
	s.TrackDocs()
	b := buffer.NewString(text)
	d, err := c.Open(docURI, "go", b, dopt)
	if err != nil {
		t.Fatal(err)
	}
	return c, s, d, b
}

// syncServer waits until the server has handled everything sent so far.
func syncServer(t *testing.T, c *Client) {
	t.Helper()
	var je *jsonrpc.Error
	if err := c.Call(testCtx(t), "x/sync", nil, nil); err != nil && !errors.As(err, &je) {
		t.Fatal(err)
	}
}

func TestDocumentSync(t *testing.T) {
	c, s, d, b := openDoc(t, "package a\n\nfunc 日本() {}\n", nil, nil)
	b.InsertString(0, "// x\n")
	b.Delete(5, 8)
	b.Apply([]buffer.Edit{{Off: 0, Len: 2, Text: []byte("/*")}, {Off: 4, Len: 0, Text: []byte(" */")}})
	b.Undo()
	b.ReplaceString(b.Len()-3, 2, "{ return }")
	syncServer(t, c)
	got, v := s.Text(string(docURI))
	if got != b.String() || v != d.Version() || v != 6 {
		t.Fatalf("server has %q v%d, buffer %q v%d", got, v, b.String(), d.Version())
	}
	if _, err := c.Open(docURI, "go", b, nil); err == nil {
		t.Error("second Open of the same URI succeeded")
	}
	d.Saved(false)
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	b.InsertString(0, "more")
	syncServer(t, c)
	ms := s.Methods()
	if n := len(ms); ms[n-3] != "textDocument/didSave" || ms[n-2] != "textDocument/didClose" {
		t.Errorf("methods end %v", ms[n-4:])
	}
	if _, err := d.Hover(0).Wait(testCtx(t)); !errors.Is(err, ErrClosed) {
		t.Errorf("Hover after Close: %v", err)
	}
}

func TestDocumentCompletion(t *testing.T) {
	c, s, d, b := openDoc(t, "fmt.Pr\n", &Options{MaxItems: 3}, nil)
	edit := map[string]any{"range": Range{Position{0, 4}, Position{0, 6}}, "newText": "Println"}
	s.Handle("textDocument/completion", func(_ context.Context, p json.RawMessage) (any, error) {
		var x struct {
			Position Position
			Context  CompletionContext
		}
		json.Unmarshal(p, &x)
		if x.Position != (Position{0, 6}) || x.Context.TriggerKind != TriggerInvoked {
			return nil, fmt.Errorf("params %s", p)
		}
		return map[string]any{"isIncomplete": true, "items": []any{
			map[string]any{"label": "Println", "textEdit": edit, "data": map[string]int{"id": 7},
				"labelDetails": map[string]string{"detail": "(a ...any)"}, "documentation": "prints"},
			map[string]any{"label": "Printf", "insertText": "Printf(${1:format})$0", "insertTextFormat": 2, "tags": []int{1}},
		}}, nil
	})
	pd := d.Completion(6, CompletionContext{TriggerKind: TriggerInvoked})
	b.InsertString(0, "x") // an edit before the answer: Spans stay in the asked version
	l, err := pd.Wait(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if !l.IsIncomplete || len(l.Items) != 2 || pd.Version() != 1 {
		t.Fatalf("list %+v version %d", l, pd.Version())
	}
	it := l.Items[0]
	if !it.HasSpan || it.Span != (Span{4, 6}) || it.Text() != "Println" || it.LabelDetail != "(a ...any)" ||
		it.Documentation == nil || it.Documentation.Value != "prints" {
		t.Errorf("item 0 %+v", it)
	}
	if n, ok := d.MapOffset(pd.Version(), it.Span.Start, buffer.Before); !ok || n != 5 {
		t.Errorf("MapOffset = %d %v", n, ok)
	}
	if it := l.Items[1]; it.HasSpan || it.Text() != "Printf(format)" || !it.Deprecated {
		t.Errorf("item 1 %+v text %q", it, it.Text())
	}
	// Resolve sends the item back as received.
	s.Handle("completionItem/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		var x map[string]any
		json.Unmarshal(p, &x)
		if fmt.Sprint(x["data"]) != "map[id:7]" {
			return nil, fmt.Errorf("resolve got %s", p)
		}
		x["additionalTextEdits"] = []any{map[string]any{"range": Range{}, "newText": "import \"fmt\"\n"}}
		return x, nil
	})
	r, err := d.ResolveCompletion(&it).Wait(testCtx(t))
	if err != nil || len(r.AdditionalTextEdits) != 1 {
		t.Fatalf("resolve %+v %v", r, err)
	}
	// Over MaxItems: ErrTooLarge.
	s.Handle("textDocument/completion", func(context.Context, json.RawMessage) (any, error) {
		return []any{map[string]string{"label": "a"}, map[string]string{"label": "b"}, map[string]string{"label": "c"}, map[string]string{"label": "d"}}, nil
	})
	if _, err := d.Completion(0, CompletionContext{TriggerKind: TriggerInvoked}).Wait(testCtx(t)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many items: %v", err)
	}
	_ = c
}

func TestDocumentHoverSignatureLocations(t *testing.T) {
	_, s, d, _ := openDoc(t, "f(a, b)\ng()\n", nil, nil)
	s.Handle("textDocument/hover", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"contents": []any{"plain", map[string]string{"language": "go", "value": "func f()"}},
			"range": Range{Position{0, 0}, Position{0, 1}}}, nil
	})
	h, err := d.Hover(0).Wait(testCtx(t))
	if err != nil || h.Contents.Kind != "markdown" || h.Contents.Value != "plain\n\n```go\nfunc f()\n```" || h.Span != (Span{0, 1}) {
		t.Fatalf("hover %+v %v", h, err)
	}
	s.Handle("textDocument/signatureHelp", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"signatures": []any{map[string]any{
			"label": "f(a int, b 日本)", "parameters": []any{map[string]any{"label": []int{2, 7}}, map[string]any{"label": "b 日本"}},
			"activeParameter": 1}}, "activeSignature": 5}, nil
	})
	sh, err := d.SignatureHelp(4, SignatureHelpContext{TriggerKind: SignatureTriggerChar, TriggerCharacter: ","}).Wait(testCtx(t))
	if err != nil || sh.ActiveSignature != 0 {
		t.Fatalf("signature %+v %v", sh, err)
	}
	sig := sh.Signatures[0]
	if sig.ActiveParameter != 1 || sig.Parameters[0].Label != "a int" || sig.Parameters[1].Start != 9 || sig.Parameters[1].End != 17 {
		t.Errorf("signature %+v", sig)
	}
	s.Handle("textDocument/definition", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"uri": "file:///w/a.go", "range": Range{Position{1, 0}, Position{1, 1}}}, nil
	})
	locs, err := d.Definition(0).Wait(testCtx(t))
	if err != nil || len(locs) != 1 || !locs[0].HasSpan || locs[0].Span != (Span{8, 9}) {
		t.Fatalf("definition %+v %v", locs, err)
	}
	s.Handle("textDocument/references", func(_ context.Context, p json.RawMessage) (any, error) {
		return []any{
			map[string]any{"targetUri": "file:///w/b.go", "targetRange": Range{}, "targetSelectionRange": Range{Position{2, 1}, Position{2, 3}}},
			map[string]any{"uri": "file:///w/a.go", "range": Range{}},
		}, nil
	})
	locs, err = d.References(0, true).Wait(testCtx(t))
	if err != nil || len(locs) != 2 || locs[0].HasSpan || locs[0].Range.Start != (Position{2, 1}) || !locs[1].HasSpan {
		t.Fatalf("references %+v %v", locs, err)
	}
	m, _ := s.Wait("textDocument/references", 1, time.Second)
	if string(m.Params) == "" || !json.Valid(m.Params) {
		t.Fatal("no params")
	}
	// The fake server has no declaration provider.
	if _, err := d.Declaration(0).Wait(testCtx(t)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("declaration: %v", err)
	}
	// A null answer is no answer.
	s.Handle("textDocument/hover", func(context.Context, json.RawMessage) (any, error) { return nil, nil })
	if h, err := d.Hover(0).Wait(testCtx(t)); h != nil || err != nil {
		t.Errorf("null hover: %+v %v", h, err)
	}
}

func TestDocumentDiagnosticsAndCancel(t *testing.T) {
	got := make(chan string, 4)
	c, s, d, b := openDoc(t, "ab\ncd😀x\n", nil, &DocumentOptions{
		OnDiagnostics: func(v int32, ok bool, ds []Diagnostic) { got <- fmt.Sprint(v, ok, ds[0].Span) },
	})
	b.InsertString(0, "z")
	syncServer(t, c)
	ctx := testCtx(t)
	diag := func(v any) {
		s.Conn.Notify(ctx, "textDocument/publishDiagnostics", map[string]any{"uri": "file:///w/a.go", "version": v,
			"diagnostics": []any{map[string]any{"message": "m", "range": Range{Position{1, 2}, Position{1, 5}}}}})
	}
	diag(1)   // for the first text: "ab\ncd😀x\n"
	diag(nil) // no version: the last one sent (2)
	diag(99)  // unknown
	for _, want := range []string{"1 true {5 10}", "2 true {6 11}", "99 false {0 0}"} {
		select {
		case g := <-got:
			if g != want {
				t.Errorf("diagnostics %s, want %s", g, want)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("no diagnostics")
		}
	}
	cancelled := make(chan struct{})
	s.Handle("textDocument/hover", func(ctx context.Context, _ json.RawMessage) (any, error) {
		<-ctx.Done()
		close(cancelled)
		return nil, ctx.Err()
	})
	wctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	p := d.Hover(0)
	if _, err := p.Wait(wctx); !errors.Is(err, ErrCancelled) {
		t.Errorf("Wait = %v", err)
	}
	select {
	case <-cancelled:
	case <-time.After(10 * time.Second):
		t.Fatal("the server request was not cancelled")
	}
	<-p.Done()
}

func TestStripSnippet(t *testing.T) {
	for in, want := range map[string]string{
		"Printf(${1:format}, ${2:a})$0": "Printf(format, a)",
		`a\$b ${1|one,two|} $TM ${x}`:   "a$b one $TM ",
		"${1:outer ${2:inner}}":         "outer inner",
		`\}\\`:                          `}\`,
	} {
		if got := stripSnippet(in); got != want {
			t.Errorf("stripSnippet(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestDocumentFullSyncRequest checks that a request made at a version the
// server never sees on its own (its change was folded into a newer whole
// text) is moved to the newer text instead of failing.
func TestDocumentFullSyncRequest(t *testing.T) {
	c, s := testPair(t, strings.Replace(testCaps, `"change": 2`, `"change": 1`, 1), nil)
	s.TrackDocs()
	b := buffer.NewString("abc def\n")
	d, err := c.Open(docURI, "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	gate := make(chan struct{})
	c.enqueue(func(*jsonrpc.Conn) { <-gate }) // hold the writer
	b.InsertString(0, "x")                    // v2
	ph := d.Hover(5)                          // "d" of def at v2
	b.InsertString(0, "yy")                   // v3: folds v2 into the whole text of v3
	s.Handle("textDocument/hover", func(_ context.Context, p json.RawMessage) (any, error) {
		var x struct{ Position Position }
		json.Unmarshal(p, &x)
		if x.Position != (Position{0, 7}) {
			return nil, fmt.Errorf("position %+v", x.Position)
		}
		return map[string]any{"contents": "def", "range": Range{Position{0, 7}, Position{0, 10}}}, nil
	})
	close(gate)
	h, err := ph.Wait(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if ph.Version() != 3 || h.Span != (Span{7, 10}) {
		t.Fatalf("version %d span %+v", ph.Version(), h.Span)
	}
	syncServer(t, c)
	if got, v := s.Text(string(docURI)); got != b.String() || v != 3 {
		t.Fatalf("server has %q v%d", got, v)
	}
}

// TestResolveKeepsEdit checks that a resolved item keeps the edit range
// the list gave it, and that the caller's item is not used after the call.
func TestResolveKeepsEdit(t *testing.T) {
	c, s, d, _ := openDoc(t, "fmt.Pr\n", nil, nil)
	s.Handle("textDocument/completion", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"items": []any{map[string]any{"label": "Println"}},
			"itemDefaults": map[string]any{"editRange": Range{Position{0, 4}, Position{0, 6}}}}, nil
	})
	l, err := d.Completion(6, CompletionContext{TriggerKind: TriggerInvoked}).Wait(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	it := l.Items[0]
	if !it.HasSpan || it.Span != (Span{4, 6}) {
		t.Fatalf("item %+v", it)
	}
	s.Handle("completionItem/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		var x map[string]any
		json.Unmarshal(p, &x)
		x["detail"] = "func(a ...any)"
		return x, nil
	})
	pr := d.ResolveCompletion(&it)
	it.Label = "changed" // the call copied the item
	r, err := pr.Wait(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if r.Label != "Println" || r.Detail != "func(a ...any)" || !r.HasSpan || r.Span != (Span{4, 6}) || r.Text() != "Println" {
		t.Fatalf("resolved %+v", r)
	}
	_ = c
}

func TestMarkupContentForms(t *testing.T) {
	for in, want := range map[string]string{
		`"plain"`:                             "plain",
		`{"kind":"markdown","value":"*m*"}`:   "*m*",
		`{"language":"go","value":"x"}`:       "```go\nx\n```",
		`["a",{"language":"go","value":"x"}]`: "a\n\n```go\nx\n```",
	} {
		var m MarkupContent
		if err := json.Unmarshal([]byte(in), &m); err != nil || m.Value != want {
			t.Errorf("%s: %q %v", in, m.Value, err)
		}
	}
	var m MarkupContent
	if err := json.Unmarshal([]byte(`[["a"]]`), &m); err == nil {
		t.Error("nested list accepted")
	}
	for _, n := range []int{17, 100000} {
		deep := strings.Repeat("${1:", n) + "x" + strings.Repeat("}", n) + "tail"
		if got := stripSnippet(deep); got != "xtail" {
			t.Errorf("snippet %d deep: %.40q", n, got)
		}
	}
}

// TestResolveUnsupported checks that an item comes back as it is, with
// the version of its completion request, when the server cannot resolve.
func TestResolveUnsupported(t *testing.T) {
	c, s := testPair(t, strings.Replace(testCaps, `"resolveProvider": true`, `"resolveProvider": false`, 1), nil)
	s.TrackDocs()
	b := buffer.NewString("fmt.Pr\n")
	d, err := c.Open(docURI, "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	s.Handle("textDocument/completion", func(context.Context, json.RawMessage) (any, error) {
		return []any{map[string]any{"label": "Println", "additionalTextEdits": []any{map[string]any{"range": Range{}, "newText": "x"}}}}, nil
	})
	l, err := d.Completion(6, CompletionContext{TriggerKind: TriggerInvoked}).Wait(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	b.InsertString(0, "// x\n")
	pr := d.ResolveCompletion(&l.Items[0])
	r, err := pr.Wait(testCtx(t))
	if err != nil || r.Label != "Println" || len(r.AdditionalTextEdits) != 1 || pr.Version() != 1 {
		t.Fatalf("resolved %+v version %d err %v", r, pr.Version(), err)
	}
}

// TestRequestBehindHistory checks that a request still goes out when the
// writer falls more than MaxHistory versions behind without folding.
func TestRequestBehindHistory(t *testing.T) {
	c, s, d, b := openDoc(t, "abc\n", &Options{MaxHistory: 2}, nil)
	gate := make(chan struct{})
	c.enqueue(func(*jsonrpc.Conn) { <-gate })
	ph := d.Hover(1)
	for range 6 {
		b.InsertString(b.Len(), "x")
	}
	s.Handle("textDocument/hover", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"contents": "abc", "range": Range{Position{0, 0}, Position{0, 3}}}, nil
	})
	close(gate)
	h, err := ph.Wait(testCtx(t))
	if err != nil || ph.Version() != 1 || h.Span != (Span{0, 3}) {
		t.Fatalf("hover %+v version %d err %v", h, ph.Version(), err)
	}
}
