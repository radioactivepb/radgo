package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/fakeserver"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

const moreCaps = `{
 "textDocumentSync": {"openClose": true, "change": 2},
 "diagnosticProvider": {"identifier": "fake", "interFileDependencies": true, "workspaceDiagnostics": false},
 "inlayHintProvider": {"resolveProvider": true},
 "foldingRangeProvider": true,
 "codeLensProvider": {"resolveProvider": true},
 "documentSymbolProvider": {},
 "workspaceSymbolProvider": {"resolveProvider": true}
}`

// moreText has a two-byte and a four-byte character (one and two UTF-16
// units) and all three line ends LSP counts.
const moreText = "é := f(😀, x)\r\nfunc g() {\r  return\n}\n"

// rng is a range as the server sends it.
func rng(l1, c1, l2, c2 int) map[string]any {
	return map[string]any{"start": map[string]int{"line": l1, "character": c1}, "end": map[string]int{"line": l2, "character": c2}}
}

type obj = map[string]any

func cut(s Span) string { return moreText[s.Start:s.End] }

// params returns the params of the last message with method.
func params(t *testing.T, s *fakeserver.Server, method string) string {
	t.Helper()
	m, ok := s.Wait(method, 1, 5*time.Second)
	if !ok {
		t.Fatalf("no %s", method)
	}
	return string(m.Params)
}

func TestMoreCapabilities(t *testing.T) {
	k := decodeCapabilities(json.RawMessage(moreCaps))
	if !k.PullDiagnostics || k.diagnosticID != "fake" || !k.InlayHint || !k.InlayHintResolve || !k.FoldingRange ||
		!k.CodeLens || !k.CodeLensResolve || !k.DocumentSymbol || !k.WorkspaceSymbol || !k.WorkspaceSymbolResolve {
		t.Errorf("%+v", k)
	}
	k = decodeCapabilities(json.RawMessage(`{"inlayHintProvider": true, "codeLensProvider": {}, "workspaceSymbolProvider": true,
		"foldingRangeProvider": false, "documentSymbolProvider": null}`))
	if !k.InlayHint || k.InlayHintResolve || !k.CodeLens || k.CodeLensResolve || !k.WorkspaceSymbol || k.WorkspaceSymbolResolve ||
		k.FoldingRange || k.DocumentSymbol || k.PullDiagnostics {
		t.Errorf("%+v", k)
	}
}

// TestClientCapabilitiesPull checks that pull diagnostics are told to the
// server only when asked for.
func TestClientCapabilitiesPull(t *testing.T) {
	for _, pull := range []bool{false, true} {
		_, s := testPair(t, moreCaps, &Options{PullDiagnostics: pull})
		var p struct {
			Capabilities struct {
				Workspace    map[string]any `json:"workspace"`
				TextDocument map[string]any `json:"textDocument"`
			} `json:"capabilities"`
		}
		if err := json.Unmarshal([]byte(params(t, s, "initialize")), &p); err != nil {
			t.Fatal(err)
		}
		td, ws := p.Capabilities.TextDocument, p.Capabilities.Workspace
		if (td["diagnostic"] != nil) != pull || (ws["diagnostics"] != nil) != pull {
			t.Errorf("pull %v: %v, %v", pull, td["diagnostic"], ws["diagnostics"])
		}
		for _, k := range []string{"publishDiagnostics", "documentSymbol", "inlayHint", "foldingRange", "codeLens", "hover"} {
			if td[k] == nil {
				t.Errorf("pull %v: no textDocument.%s", pull, k)
			}
		}
	}
}

func TestPullDiagnostics(t *testing.T) {
	_, s, d, b := openSem(t, moreCaps, moreText, nil, nil)
	n := 0
	s.Handle("textDocument/diagnostic", func(context.Context, json.RawMessage) (any, error) {
		n++
		switch n {
		case 1:
			return obj{"kind": "full", "resultId": "r1", "items": []any{
				obj{"range": rng(0, 7, 0, 9), "message": "face", "severity": 1},
				"bad",
				obj{"range": rng(2, 2, 99, 0), "message": "past the end"},
			}}, nil
		case 2:
			return obj{"kind": "unchanged", "resultId": "r2"}, nil
		case 3:
			return obj{"kind": "", "items": []any{}}, nil // as gopls sends it
		case 4:
			return obj{"kind": "unchanged", "resultId": "r4"}, nil // nothing was named
		case 5:
			return nil, &jsonrpc.Error{Code: codeServerCancelled, Message: "not ready", Data: json.RawMessage(`{"retriggerRequest":true}`)}
		}
		return nil, nil
	})
	ctx := testCtx(t)
	r, err := d.PullDiagnostics(nil).Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p := params(t, s, "textDocument/diagnostic"); !strings.Contains(p, `"identifier":"fake"`) || strings.Contains(p, "previousResultId") {
		t.Errorf("params %s", p)
	}
	if r.Unchanged || len(r.Diagnostics) != 2 || cut(r.Diagnostics[0].Span) != "😀" || r.Diagnostics[0].Severity != SeverityError ||
		r.Diagnostics[1].Span.End != len(moreText) || cut(r.Diagnostics[1].Span) != "return\n}\n" {
		t.Fatalf("%+v", r)
	}
	// The text grows before the diagnostic: an unchanged report gives
	// positions as the server last did, in the new text.
	b.InsertString(0, "a")
	r2, err := d.PullDiagnostics(r).Wait(ctx)
	if err != nil || !r2.Unchanged || len(r2.Diagnostics) != 2 {
		t.Fatalf("%+v %v", r2, err)
	}
	if m, _ := s.Wait("textDocument/diagnostic", 2, 5*time.Second); !strings.Contains(string(m.Params), `"previousResultId":"r1"`) {
		t.Errorf("params %s", m.Params)
	}
	if sp := r2.Diagnostics[0].Span; b.String()[sp.Start:sp.End] != ", " && sp == r.Diagnostics[0].Span {
		t.Errorf("span %v was not converted again", sp)
	}
	if r.Diagnostics[0].Span.Start != strings.Index(moreText, "😀") {
		t.Error("prev was modified")
	}
	r3, err := d.PullDiagnostics(r2).Wait(ctx)
	if err != nil || r3.Unchanged || len(r3.Diagnostics) != 0 {
		t.Fatalf("%+v %v", r3, err)
	}
	// r3 has no result id: nothing is named, so "unchanged" is nonsense.
	if _, err := d.PullDiagnostics(r3).Wait(ctx); err == nil {
		t.Error("unchanged without a previous report")
	}
	if _, err := d.PullDiagnostics(nil).Wait(ctx); !errors.Is(err, ErrCancelled) {
		t.Errorf("server cancelled: %v", err)
	}
	if r, err := d.PullDiagnostics(nil).Wait(ctx); r != nil || err != nil {
		t.Errorf("null: %+v %v", r, err)
	}
}

func TestInlayHints(t *testing.T) {
	_, s, d, b := openSem(t, moreCaps, moreText, nil, nil)
	s.Handle("textDocument/inlayHint", answer([]any{
		obj{"position": obj{"line": 0, "character": 7}, "label": "a:", "kind": 2, "paddingRight": true, "data": 1},
		obj{"position": obj{"line": 0, "character": 2}, "kind": 1, "label": []any{
			obj{"value": "[]"},
			obj{"value": "T", "tooltip": "a type", "location": obj{"uri": docURI, "range": rng(1, 5, 1, 6)}},
			obj{"value": "U", "location": obj{"uri": "file:///elsewhere.go", "range": rng(1, 5, 1, 6)}},
		}, "textEdits": []any{obj{"range": rng(0, 2, 0, 2), "newText": "int "}}},
		obj{"label": "no position"},
		obj{"position": obj{"line": 0, "character": 0}},
	}))
	s.Handle("inlayHint/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		var m obj
		json.Unmarshal(p, &m)
		m["tooltip"] = obj{"kind": "markdown", "value": "resolved"}
		m["position"] = obj{"line": 3, "character": 0} // ignored
		return m, nil
	})
	ctx := testCtx(t)
	hs, err := d.InlayHints(0, len(moreText)).Wait(ctx)
	if err != nil || len(hs) != 2 {
		t.Fatalf("%+v %v", hs, err)
	}
	if p := params(t, s, "textDocument/inlayHint"); !strings.Contains(p, `"range":{"start":{"line":0,"character":0},"end":{"line":4,"character":0}}`) {
		t.Errorf("params %s", p)
	}
	a, h := hs[0], hs[1]
	if a.Label != "a:" || a.Parts != nil || a.Kind != HintParameter || !a.PaddingRight || a.PaddingLeft || a.Offset != strings.Index(moreText, "😀") {
		t.Errorf("%+v", a)
	}
	if h.Label != "[]TU" || len(h.Parts) != 3 || h.Kind != HintType || h.Offset != len("é ") || h.Parts[1].Tooltip.Value != "a type" ||
		!h.Parts[1].Location.HasSpan || cut(h.Parts[1].Location.Span) != "g" || h.Parts[2].Location.HasSpan || len(h.TextEdits) != 1 {
		t.Errorf("%+v", h)
	}
	r, err := d.ResolveInlayHint(&a).Wait(ctx)
	if err != nil || r.Tooltip == nil || r.Tooltip.Value != "resolved" || r.Offset != a.Offset || r.Position != a.Position || r.Label != "a:" {
		t.Fatalf("%+v %v", r, err)
	}
	if p := params(t, s, "inlayHint/resolve"); !strings.Contains(p, `"data":1`) {
		t.Errorf("resolve params %s", p)
	}
	// After a change the hint is stale.
	b.InsertString(0, "x")
	if _, err := d.ResolveInlayHint(&a).Wait(ctx); !errors.Is(err, ErrContentModified) {
		t.Errorf("stale resolve: %v", err)
	}
	// A hint the program made is given back.
	mine := InlayHint{Label: "mine"}
	if r, err := d.ResolveInlayHint(&mine).Wait(ctx); err != nil || r.Label != "mine" {
		t.Errorf("%+v %v", r, err)
	}
}

func TestFoldingRanges(t *testing.T) {
	_, s, d, _ := openSem(t, moreCaps, moreText, nil, nil)
	s.Handle("textDocument/foldingRange", answer([]any{
		obj{"startLine": 1, "startCharacter": 10, "endLine": 3, "endCharacter": 0, "kind": "region", "collapsedText": "…"},
		obj{"startLine": 1, "endLine": 2},
		obj{"startLine": 3, "endLine": 1},
		obj{"startLine": 1},
		obj{"startLine": -1, "endLine": 2},
		obj{"startLine": 7, "endLine": uint32(math.MaxUint32)},
	}))
	fs, err := d.FoldingRanges().Wait(testCtx(t))
	if err != nil || len(fs) != 3 {
		t.Fatalf("%+v %v", fs, err)
	}
	if f := fs[0]; f.StartLine != 1 || f.EndLine != 3 || f.Kind != FoldRegion || f.CollapsedText != "…" || cut(f.Span) != "\r  return\n" {
		t.Errorf("%+v %q", f, cut(f.Span))
	}
	if f := fs[1]; f.Kind != "" || cut(f.Span) != "" || f.Span.Start != strings.Index(moreText, "\r  return") {
		// line 1 ends before the lone CR, line 2 is "  return"
		if cut(f.Span) != "\r  return" {
			t.Errorf("%+v %q", f, cut(f.Span))
		}
	}
	if f := fs[2]; f.EndLine != math.MaxUint32 || f.Span != (Span{len(moreText), len(moreText)}) {
		t.Errorf("%+v", f)
	}
}

func TestCodeLenses(t *testing.T) {
	c, s, d, _ := openSem(t, moreCaps, moreText, nil, nil)
	s.Handle("textDocument/codeLens", answer([]any{
		obj{"range": rng(1, 5, 1, 6), "data": obj{"n": 1}},
		obj{"range": rng(0, 0, 0, 1), "command": obj{"title": "run", "command": "fake.run", "arguments": []any{2}}},
		obj{"command": obj{"title": "no range"}},
	}))
	s.Handle("codeLens/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		var m obj
		json.Unmarshal(p, &m)
		m["command"] = obj{"title": "3 references", "command": ""}
		m["range"] = rng(0, 0, 0, 0) // ignored
		return m, nil
	})
	s.Handle("workspace/executeCommand", answer("ran"))
	ctx := testCtx(t)
	pl := d.CodeLenses()
	ls, err := pl.Wait(ctx)
	if err != nil || len(ls) != 2 || cut(ls[0].Span) != "g" || ls[0].Command != nil || string(ls[0].Data) != `{"n":1}` || ls[1].Command.Title != "run" {
		t.Fatalf("%+v %v", ls, err)
	}
	pr := d.ResolveCodeLens(&ls[0])
	r, err := pr.Wait(ctx)
	if err != nil || r.Command == nil || r.Command.Title != "3 references" || r.Span != ls[0].Span || r.Range != ls[0].Range {
		t.Fatalf("%+v %v", r, err)
	}
	if p := params(t, s, "codeLens/resolve"); !strings.Contains(p, `"data":{"n":1}`) {
		t.Errorf("resolve params %s", p)
	}
	pr = d.ResolveCodeLens(&ls[1])
	if r, err := pr.Wait(ctx); err != nil || r.Command.Command != "fake.run" || pr.Version() != pl.Version() {
		t.Fatalf("%+v %v", r, err)
	}
	if res, err := c.ExecuteCommand(ctx, *ls[1].Command); err != nil || string(res) != `"ran"` {
		t.Errorf("%s %v", res, err)
	}
}

func symText(list []DocumentSymbol) string {
	var out []string
	for _, s := range list {
		x := fmt.Sprintf("%s:%d=%s/%s", s.Name, s.Kind, cut(s.SelectionSpan), cut(s.Span))
		if s.Container != "" {
			x += " in " + s.Container
		}
		if s.Deprecated {
			x += " old"
		}
		if s.Children != nil {
			x += "{" + symText(s.Children) + "}"
		}
		out = append(out, x)
	}
	return strings.Join(out, ",")
}

func TestSymbols(t *testing.T) {
	_, s, d, _ := openSem(t, moreCaps, moreText, nil, nil)
	n := 0
	s.Handle("textDocument/documentSymbol", func(context.Context, json.RawMessage) (any, error) {
		n++
		if n == 1 {
			return []any{obj{"name": "g", "kind": 12, "detail": "func()", "range": rng(1, 0, 3, 1), "selectionRange": rng(1, 5, 1, 6),
				"tags": []int{1}, "children": []any{
					obj{"name": "é", "kind": 13, "range": rng(0, 0, 0, 1), "deprecated": true},
					obj{"name": "nowhere", "kind": 13},
				}}}, nil
		}
		return []any{
			obj{"name": "g", "kind": 12, "containerName": "p", "location": obj{"uri": docURI, "range": rng(1, 5, 1, 6)}},
			obj{"name": "far", "kind": 12, "location": obj{"uri": "file:///elsewhere.go", "range": rng(0, 0, 0, 1)}},
			obj{"name": 7, "kind": 12},
		}, nil
	})
	ctx := testCtx(t)
	got, err := d.Symbols().Wait(ctx)
	if want := "g:12=g/func g() {\r  return\n} old{é:13=é/é old}"; err != nil || symText(got) != want || got[0].Detail != "func()" {
		t.Errorf("tree %q, %v", symText(got), err)
	}
	got, err = d.Symbols().Wait(ctx)
	if want := "g:12=g/g in p"; err != nil || symText(got) != want {
		t.Errorf("flat %q, %v", symText(got), err)
	}
}

func TestWorkspaceSymbols(t *testing.T) {
	c, s, _, _ := openSem(t, moreCaps, moreText, nil, nil)
	s.Handle("workspace/symbol", answer([]any{
		obj{"name": "A", "kind": 5, "containerName": "p", "location": obj{"uri": "file:///a.go", "range": rng(1, 2, 1, 3)}},
		obj{"name": "B", "kind": 6, "tags": []int{1}, "location": obj{"uri": "file:///b.go"}, "data": 2},
		obj{"name": "nowhere"},
	}))
	s.Handle("workspaceSymbol/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		var m obj
		json.Unmarshal(p, &m)
		m["location"] = obj{"uri": "file:///b.go", "range": rng(4, 0, 4, 1)}
		return m, nil
	})
	ctx := testCtx(t)
	ws, err := c.WorkspaceSymbols(ctx, "a b")
	if err != nil || len(ws) != 2 || ws[0].Name != "A" || ws[0].Kind != SymbolClass || ws[0].Container != "p" || !ws[0].HasRange ||
		ws[0].Location.Range.Start != (Position{1, 2}) || ws[1].HasRange || !ws[1].Deprecated || ws[1].Location.URI != "file:///b.go" {
		t.Fatalf("%+v %v", ws, err)
	}
	if p := params(t, s, "workspace/symbol"); p != `{"query":"a b"}` {
		t.Errorf("params %s", p)
	}
	r, err := c.ResolveWorkspaceSymbol(ctx, ws[1])
	if err != nil || !r.HasRange || r.Location.Range.Start.Line != 4 || string(r.Data) != "2" {
		t.Fatalf("%+v %v", r, err)
	}
	if r, err := c.ResolveWorkspaceSymbol(ctx, ws[0]); err != nil || r.Name != "A" {
		t.Errorf("%+v %v", r, err)
	}
	if n := strings.Count(strings.Join(s.Methods(), " "), "workspaceSymbol/resolve"); n != 1 {
		t.Errorf("%d resolves", n)
	}
	done, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := c.WorkspaceSymbols(done, "x"); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancelled: %v", err)
	}
}

func TestMoreUnsupported(t *testing.T) {
	c, s, d, _ := openSem(t, `{}`, moreText, nil, nil)
	ctx := testCtx(t)
	for name, err := range map[string]error{
		"diagnostics": second(d.PullDiagnostics(nil).Wait(ctx)),
		"hints":       second(d.InlayHints(0, 1).Wait(ctx)),
		"folding":     second(d.FoldingRanges().Wait(ctx)),
		"lenses":      second(d.CodeLenses().Wait(ctx)),
		"symbols":     second(d.Symbols().Wait(ctx)),
		"workspace":   second(c.WorkspaceSymbols(ctx, "")),
	} {
		if !errors.Is(err, ErrUnsupported) || !errors.Is(err, errors.ErrUnsupported) {
			t.Errorf("%s: %v", name, err)
		}
	}
	syncServer(t, c)
	if m := strings.Join(s.Methods(), " "); strings.Contains(m, "diagnostic") || strings.Contains(m, "symbol") {
		t.Errorf("sent: %s", m)
	}
}

func second[T any](_ T, err error) error { return err }

// TestMoreLimits checks Options.MaxItems on every new answer.
func TestMoreLimits(t *testing.T) {
	c, s, d, _ := openSem(t, moreCaps, moreText, &Options{MaxItems: 2}, nil)
	at := obj{"line": 0, "character": 0}
	sym := obj{"name": "s", "kind": 1, "range": rng(0, 0, 0, 1)}
	three := func(x any) fakeserver.Handler { return answer([]any{x, x, x}) }
	s.Handle("textDocument/diagnostic", answer(obj{"kind": "full", "items": []any{obj{"message": "a"}, obj{"message": "b"}, obj{"message": "c"}}}))
	s.Handle("textDocument/inlayHint", three(obj{"position": at, "label": "x"}))
	s.Handle("textDocument/foldingRange", three(obj{"startLine": 0, "endLine": 1}))
	s.Handle("textDocument/codeLens", three(obj{"range": rng(0, 0, 0, 1)}))
	s.Handle("textDocument/documentSymbol", answer([]any{obj{"name": "s", "kind": 1, "range": rng(0, 0, 0, 1), "children": []any{sym, sym}}}))
	s.Handle("workspace/symbol", three(obj{"name": "s", "location": obj{"uri": "file:///a"}}))
	ctx := testCtx(t)
	if r, err := d.PullDiagnostics(nil).Wait(ctx); err != nil || len(r.Diagnostics) != 2 {
		t.Errorf("diagnostics are cut: %+v %v", r, err)
	}
	for name, err := range map[string]error{
		"hints":     second(d.InlayHints(0, 1).Wait(ctx)),
		"folding":   second(d.FoldingRanges().Wait(ctx)),
		"lenses":    second(d.CodeLenses().Wait(ctx)),
		"symbols":   second(d.Symbols().Wait(ctx)),
		"workspace": second(c.WorkspaceSymbols(ctx, "")),
	} {
		if !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %v", name, err)
		}
	}
	// Parts and edits of one hint are bounded too.
	for _, h := range []obj{
		{"position": at, "label": []any{obj{"value": "a"}, obj{"value": "b"}, obj{"value": "c"}}},
		{"position": at, "label": "a", "textEdits": []any{obj{}, obj{}, obj{}}},
	} {
		s.Handle("textDocument/inlayHint", answer([]any{h}))
		if _, err := d.InlayHints(0, 1).Wait(ctx); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%v: %v", h, err)
		}
	}
	// A huge list of nothing is refused before it is decoded.
	s.Handle("textDocument/documentSymbol", answer(json.RawMessage("["+strings.Repeat("1,", 1000)+"1]")))
	if _, err := d.Symbols().Wait(ctx); !errors.Is(err, ErrTooLarge) {
		t.Errorf("dense symbols: %v", err)
	}
	if tooDense([]byte(`[{"name":"`+strings.Repeat(`,[\"`, 1000)+`"}]`), 2) {
		t.Error("commas in a string counted")
	}
	if tooDense([]byte("[1,1,1]"), math.MaxInt) {
		t.Error("overflow")
	}
}

func TestMoreRefresh(t *testing.T) {
	got := make(chan string, 8)
	note := func(s string) func() { return func() { got <- s } }
	_, s, _, _ := openSem(t, moreCaps, moreText, nil, &DocumentOptions{
		OnDiagnosticsRefresh: note("diagnostics"), OnInlayHintsRefresh: note("hints"),
		OnCodeLensRefresh: note("lenses"), OnFoldingRangesRefresh: note("folding"), OnSemanticTokensRefresh: note("tokens"),
	})
	ctx := testCtx(t)
	for _, w := range [][2]string{{"diagnostic", "diagnostics"}, {"inlayHint", "hints"}, {"codeLens", "lenses"}, {"foldingRange", "folding"}, {"semanticTokens", "tokens"}} {
		if err := s.Conn.Call(ctx, "workspace/"+w[0]+"/refresh", nil, nil); err != nil {
			t.Fatal(err)
		}
		if g := <-got; g != w[1] || len(got) != 0 {
			t.Errorf("%s: %s", w[0], g)
		}
	}
}

// TestPositions checks the positions of an answer, converted together,
// against Text.Offset one by one.
func TestPositions(t *testing.T) {
	tx := docsync.TextOf(buffer.NewString(moreText).Snapshot())
	var all []Position
	for l := range uint32(7) {
		for c := range uint32(16) {
			all = append(all, Position{6 - l, (c * 7) % 16}, Position{l, math.MaxUint32})
		}
	}
	got := make([]int, len(all))
	var ps positions
	for i, p := range all {
		ps.add(p, &got[i])
	}
	ps.resolve(tx)
	for i, p := range all {
		if want := tx.Offset(docsync.Position(p)); got[i] != want {
			t.Fatalf("%+v: %d, want %d", p, got[i], want)
		}
	}
}

// FuzzAnswers checks that any answer of the new requests decodes or
// fails, within the limits and with Spans inside the text.
func FuzzAnswers(f *testing.F) {
	at := `{"line":0,"character":3}`
	r := `{"start":{"line":1,"character":0},"end":{"line":9,"character":99}}`
	for _, s := range []string{
		`{"kind":"full","resultId":"1","items":[{"range":` + r + `,"message":"m"}]}`,
		`{"kind":"unchanged","resultId":"2"}`,
		`[{"position":` + at + `,"label":[{"value":"v","location":{"uri":"file:///w/main.go","range":` + r + `}}],"textEdits":[{}]}]`,
		`[{"startLine":0,"startCharacter":4,"endLine":2}]`,
		`[{"range":` + r + `,"command":{"title":"t","command":"c"},"data":[1]}]`,
		`[{"name":"n","kind":1,"range":` + r + `,"children":[{"name":"c","location":{"uri":"file:///w/main.go","range":` + r + `}}]}]`,
		`[{"name":"n","location":{"uri":"file:///x"},"tags":[1]}]`,
		`[[[[[[{}]]]]]]`,
	} {
		f.Add(moreText, []byte(s))
	}
	const limit = 4
	d := &Document{c: &Client{opt: Options{MaxItems: limit}}, key: URI("file:///w/main.go").Normalize()}
	f.Fuzz(func(t *testing.T, text string, raw []byte) {
		if !json.Valid(raw) || isNull(raw) {
			return // jsonrpc gives only JSON, and null is handled before
		}
		tx := docsync.TextOf(buffer.NewString(text).Snapshot())
		in := func(spans ...Span) {
			for _, s := range spans {
				if s.Start < 0 || s.End < s.Start || s.End > len(text) {
					t.Fatalf("span %+v of %d bytes", s, len(text))
				}
			}
		}
		few := func(n int) {
			if n > limit {
				t.Fatalf("%d items", n)
			}
		}
		if r, err := d.decodeReport(raw, tx, true, nil); err == nil {
			few(len(r.Diagnostics))
			for _, g := range r.Diagnostics {
				in(g.Span)
			}
		}
		if hs, err := d.decodeInlayHints(raw, tx, 1); err == nil {
			few(len(hs))
			for _, h := range hs {
				few(len(h.Parts))
				few(len(h.TextEdits))
				in(Span{h.Offset, h.Offset})
				for _, p := range h.Parts {
					if p.Location != nil && p.Location.HasSpan {
						in(p.Location.Span)
					}
				}
			}
		}
		if fs, err := d.decodeFoldingRanges(raw, tx, 1); err == nil {
			few(len(fs))
			for _, x := range fs {
				in(x.Span)
			}
		}
		if ls, err := d.decodeCodeLenses(raw, tx, 1); err == nil {
			few(len(ls))
			for _, l := range ls {
				in(l.Span)
			}
		}
		if ss, err := d.decodeSymbols(raw, tx, 1); err == nil {
			n := 0
			var walk func([]DocumentSymbol)
			walk = func(l []DocumentSymbol) {
				for _, s := range l {
					n++
					in(s.Span, s.SelectionSpan)
					walk(s.Children)
				}
			}
			walk(ss)
			few(n)
		}
		if ws, err := decodeWorkspaceSymbols(raw, limit); err == nil {
			few(len(ws))
		}
	})
}
