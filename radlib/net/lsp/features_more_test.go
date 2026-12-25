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

const moreCaps = `{
 "textDocumentSync": {"openClose": true, "change": 2},
 "completionProvider": {},
 "diagnosticProvider": {"identifier": "fake", "interFileDependencies": true, "workspaceDiagnostics": false},
 "inlayHintProvider": {"resolveProvider": true},
 "foldingRangeProvider": true,
 "codeLensProvider": {"resolveProvider": true},
 "documentSymbolProvider": {},
 "workspaceSymbolProvider": true,
 "executeCommandProvider": {"commands": ["fake.run"]}
}`

// reply makes the server answer method with the JSON text raw.
func reply(s *fakeserver.Server, method, raw string) {
	s.Handle(method, func(context.Context, json.RawMessage) (any, error) { return json.RawMessage(raw), nil })
}

func rng(l1, c1, l2, c2 int) string {
	return fmt.Sprintf(`{"start":{"line":%d,"character":%d},"end":{"line":%d,"character":%d}}`, l1, c1, l2, c2)
}

func diagJSON(msg string, r string) string {
	return `{"message":"` + msg + `","source":"fake","severity":1,"range":` + r + `}`
}

// diagLog is OnDiagnostics calls as text: the version and each message
// with the text it is about.
func diagLog(b *buffer.Buffer, ch chan string) func(int32, bool, []Diagnostic) {
	return func(v int32, ok bool, ds []Diagnostic) {
		var out []string
		for _, d := range ds {
			out = append(out, d.Message+"="+b.String()[d.Span.Start:d.Span.End])
		}
		ch <- fmt.Sprintf("v%d %v %s", v, ok, strings.Join(out, " "))
	}
}

func expect(t *testing.T, ch chan string, want string) {
	t.Helper()
	select {
	case got := <-ch:
		if got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("no %q", want)
	}
}

func TestOfferedCapabilities(t *testing.T) {
	for _, c := range []struct{ snippets, pull bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		raw := offered(&Options{Snippets: c.snippets, PullDiagnostics: c.pull})
		var x struct {
			Workspace    map[string]json.RawMessage `json:"workspace"`
			TextDocument struct {
				Completion struct {
					CompletionItem struct {
						SnippetSupport bool `json:"snippetSupport"`
					} `json:"completionItem"`
				} `json:"completion"`
				Diagnostic     *struct{} `json:"diagnostic"`
				InlayHint      *struct{} `json:"inlayHint"`
				FoldingRange   *struct{} `json:"foldingRange"`
				CodeLens       *struct{} `json:"codeLens"`
				DocumentSymbol *struct{} `json:"documentSymbol"`
			} `json:"textDocument"`
		}
		if err := json.Unmarshal(raw, &x); err != nil {
			t.Fatal(err)
		}
		td := x.TextDocument
		if td.Completion.CompletionItem.SnippetSupport != c.snippets || (td.Diagnostic != nil) != c.pull ||
			(x.Workspace["diagnostics"] != nil) != c.pull || td.InlayHint == nil || td.FoldingRange == nil ||
			td.CodeLens == nil || td.DocumentSymbol == nil || x.Workspace["symbol"] == nil ||
			x.Workspace["inlayHint"] == nil || x.Workspace["codeLens"] == nil {
			t.Errorf("%+v: %s", c, raw)
		}
	}
}

func TestPullDiagnostics(t *testing.T) {
	log := make(chan string, 32)
	other := make(chan string, 32)
	c, s := testPair(t, moreCaps, &Options{PullDiagnostics: true,
		OnDiagnostics: func(u URI, _ int32, ok bool, ds []Diagnostic) {
			other <- fmt.Sprintf("%s %v %d", u, ok, len(ds))
		}})
	ctx := testCtx(t)
	k := c.Capabilities()
	if !k.PullDiagnostics || !k.InterFileDiagnostics || k.DiagnosticIdentifier != "fake" {
		t.Errorf("capabilities: %+v", k)
	}
	b := buffer.NewString("éé one two\nthree\n")
	d, err := c.Open("file:///a.go", "go", b, &DocumentOptions{OnDiagnostics: diagLog(b, log)})
	if err != nil {
		t.Fatal(err)
	}
	hb := buffer.NewString("head\n")
	hlog := make(chan string, 8)
	if _, err := c.Open("file:///a.h", "go", hb, &DocumentOptions{OnDiagnostics: diagLog(hb, hlog)}); err != nil {
		t.Fatal(err)
	}
	one, two := diagJSON("one", rng(0, 3, 0, 6)), diagJSON("two", rng(0, 7, 0, 10))
	reply(s, "textDocument/diagnostic", `{"kind":"full","resultId":"r1","items":[`+one+`,"bad"],
	 "relatedDocuments":{"file:///a.h":{"kind":"full","resultId":"h1","items":[`+diagJSON("inh", rng(0, 0, 0, 4))+`]},
	  "file:///b.h":{"kind":"full","items":[`+two+`]},
	  "file:///c.h":{"kind":"unchanged","resultId":"c"}}}`)
	p := d.PullDiagnostics()
	r, err := p.Wait(ctx)
	if err != nil || r.Unchanged || len(r.Diagnostics) != 1 || r.Diagnostics[0].Span != (Span{5, 8}) || p.Version() != 1 {
		t.Fatalf("first: %+v %v", r, err)
	}
	if len(r.Related) != 2 || r.Related["file:///a.h"][0].Message != "inh" || r.Related["file:///b.h"][0].Message != "two" {
		t.Errorf("related: %+v", r.Related)
	}
	expect(t, log, "v1 true one=one")
	expect(t, hlog, "v1 true inh=head")
	expect(t, other, "file:///b.h false 1")
	m, _ := s.Wait("textDocument/diagnostic", 1, time.Second)
	if got := string(m.Params); !strings.Contains(got, `"identifier":"fake"`) || strings.Contains(got, "previousResultId") {
		t.Errorf("params: %s", got)
	}

	// A push joins what was pulled; what comes both ways is there once.
	push := func(v int, items ...string) {
		s.Conn.Notify(ctx, "textDocument/publishDiagnostics", json.RawMessage(
			fmt.Sprintf(`{"uri":"file:///a.go","version":%d,"diagnostics":[%s]}`, v, strings.Join(items, ","))))
	}
	push(1, one, two)
	expect(t, log, "v1 true one=one two=two")

	// After an edit, a push for the new text moves the pulled ones along.
	b.InsertString(0, "// x\n")
	push(2, diagJSON("new", rng(2, 0, 2, 5)))
	expect(t, log, "v2 true one=one new=three")

	// Unchanged: the same diagnostics, placed in the new text.
	reply(s, "textDocument/diagnostic", `{"kind":"unchanged","resultId":"r2"}`)
	r, err = d.PullDiagnostics().Wait(ctx)
	if err != nil || !r.Unchanged || len(r.Diagnostics) != 1 || r.Diagnostics[0].Message != "one" {
		t.Fatalf("unchanged: %+v %v", r, err)
	}
	m, _ = s.Wait("textDocument/diagnostic", 2, time.Second)
	if !strings.Contains(string(m.Params), `"previousResultId":"r1"`) {
		t.Errorf("params: %s", m.Params)
	}
	<-log
	// An empty kind is a full report (gopls), and no items clear.
	reply(s, "textDocument/diagnostic", `{"kind":"","items":[]}`)
	r, err = d.PullDiagnostics().Wait(ctx)
	if err != nil || r.Unchanged || len(r.Diagnostics) != 0 {
		t.Fatalf("empty: %+v %v", r, err)
	}
	m, _ = s.Wait("textDocument/diagnostic", 3, time.Second)
	if !strings.Contains(string(m.Params), `"previousResultId":"r2"`) {
		t.Errorf("params: %s", m.Params)
	}
	expect(t, log, "v2 true new=three")
	reply(s, "textDocument/diagnostic", `{"kind":"unchanged","resultId":"x"}`)
	if _, err := d.PullDiagnostics().Wait(ctx); err == nil {
		t.Error("unchanged without a previous result was taken")
	}
	s.Handle("textDocument/diagnostic", func(context.Context, json.RawMessage) (any, error) {
		return nil, &jsonrpc.Error{Code: codeServerCancelled, Message: "busy"}
	})
	if _, err := d.PullDiagnostics().Wait(ctx); !errors.Is(err, ErrCancelled) {
		t.Errorf("server cancelled: %v", err)
	}
}

// Without Options.PullDiagnostics the callback has pushed ones only, and
// the answers are bounded.
func TestPullDiagnosticsAlone(t *testing.T) {
	log := make(chan string, 8)
	c, s := testPair(t, moreCaps, &Options{MaxItems: 3})
	ctx := testCtx(t)
	b := buffer.NewString("one\n")
	d, err := c.Open("file:///a.go", "go", b, &DocumentOptions{OnDiagnostics: diagLog(b, log)})
	if err != nil {
		t.Fatal(err)
	}
	x := diagJSON("x", rng(0, 0, 0, 3))
	reply(s, "textDocument/diagnostic", `{"kind":"full","items":[`+x+`,`+x+`],"relatedDocuments":{"file:///b":{"kind":"full","items":[`+x+`,`+x+`,`+x+`]}}}`)
	r, err := d.PullDiagnostics().Wait(ctx)
	if err != nil || len(r.Diagnostics) != 2 || len(r.Related["file:///b"]) != 1 {
		t.Fatalf("bounded: %+v %v", r, err)
	}
	s.Conn.Notify(ctx, "textDocument/publishDiagnostics", json.RawMessage(`{"uri":"file:///a.go","diagnostics":[`+diagJSON("p", rng(0, 1, 0, 2))+`]}`))
	expect(t, log, "v1 true p=n")
}

func TestRefreshRequests(t *testing.T) {
	c, s := testPair(t, moreCaps, nil)
	ctx := testCtx(t)
	got := make(chan string, 8)
	say := func(w string) func() { return func() { got <- w } }
	if _, err := c.Open("file:///a.go", "go", buffer.NewString(""), &DocumentOptions{
		OnDiagnosticsRefresh: say("diagnostics"), OnInlayHintRefresh: say("hints"), OnCodeLensRefresh: say("lens"),
	}); err != nil {
		t.Fatal(err)
	}
	for _, m := range [][2]string{{"workspace/diagnostic/refresh", "diagnostics"}, {"workspace/inlayHint/refresh", "hints"}, {"workspace/codeLens/refresh", "lens"}} {
		if err := s.Conn.Call(ctx, m[0], nil, nil); err != nil {
			t.Fatal(err)
		}
		expect(t, got, m[1])
	}
}

func TestInlayHints(t *testing.T) {
	c, s := testPair(t, moreCaps, nil)
	ctx := testCtx(t)
	b := buffer.NewString("é😀 := f(1)\nx\n")
	d, err := c.Open("file:///a.go", "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply(s, "textDocument/inlayHint", `[
	 {"position":{"line":1,"character":1},"label":"int","kind":1,"paddingLeft":true,"tooltip":"t"},
	 {"position":{"line":0,"character":9},"label":[{"value":"n"},{"value":":","location":{"uri":"file:///a.go","range":`+rng(1, 0, 1, 1)+`}}],"kind":2,"data":7,
	  "textEdits":[{"range":`+rng(0, 9, 0, 9)+`,"newText":"n:"}]},
	 {"label":"no place"}, 5]`)
	hs, err := d.InlayHints(0, b.Len()).Wait(ctx)
	if err != nil || len(hs) != 2 {
		t.Fatalf("hints: %+v %v", hs, err)
	}
	if h := hs[0]; h.Offset != b.Len()-1 || h.Text() != "int" || h.Kind != InlayType || !h.PaddingLeft || h.Tooltip.Value != "t" {
		t.Errorf("first: %+v", h)
	}
	h := hs[1]
	if h.Offset != strings.Index(b.String(), "1)") || h.Text() != "n:" || h.Kind != InlayParameter || len(h.TextEdits) != 1 ||
		!h.Label[1].Location.HasSpan || h.Label[1].Location.Span != (Span{b.Len() - 2, b.Len() - 1}) {
		t.Errorf("second: %+v", h)
	}
	m, _ := s.Wait("textDocument/inlayHint", 1, time.Second)
	if !strings.Contains(string(m.Params), `"range":`+rng(0, 0, 2, 0)) {
		t.Errorf("params: %s", m.Params)
	}
	s.Handle("inlayHint/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		if !strings.Contains(string(p), `"data":7`) {
			return nil, &jsonrpc.Error{Code: 1, Message: "not the hint: " + string(p)}
		}
		return json.RawMessage(`{"position":{"line":0,"character":0},"label":"n:","tooltip":"the count"}`), nil
	})
	r, err := d.ResolveInlayHint(&h).Wait(ctx)
	if err != nil || r.Tooltip.Value != "the count" || r.Offset != h.Offset || r.Position != h.Position {
		t.Errorf("resolve: %+v %v", r, err)
	}

	// Too many, and too many parts.
	c2, s2 := testPair(t, moreCaps, &Options{MaxItems: 2})
	d2, err := c2.Open("file:///a.go", "go", buffer.NewString("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	one := `{"position":{"line":0,"character":0},"label":"a"}`
	reply(s2, "textDocument/inlayHint", `[`+one+`,`+one+`,`+one+`]`)
	if _, err := d2.InlayHints(0, 1).Wait(ctx); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many: %v", err)
	}
	// Those outside the range do not count, as gopls gives the whole file's.
	far := `{"position":{"line":7,"character":0},"label":"far"}`
	reply(s2, "textDocument/inlayHint", `[`+far+`,`+one+`,`+far+`,5,`+one+`,`+far+`]`)
	if hs, err := d2.InlayHints(0, 1).Wait(ctx); err != nil || len(hs) != 2 || hs[0].Text() != "a" || hs[1].Text() != "a" {
		t.Errorf("too many outside the range: %+v %v", hs, err)
	}
	reply(s2, "textDocument/inlayHint", `[{"position":{"line":0,"character":0},"label":[`+strings.Repeat(`{"value":"a"},`, 30)+`{"value":"a"}]}]`)
	if _, err := d2.InlayHints(0, 1).Wait(ctx); !errors.Is(err, ErrTooLarge) {
		t.Errorf("too many parts: %v", err)
	}
}

func TestFoldingRanges(t *testing.T) {
	c, s := testPair(t, moreCaps, nil)
	ctx := testCtx(t)
	b := buffer.NewString("a {\n  b {\n  }\n}\n")
	d, err := c.Open("file:///a.go", "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply(s, "textDocument/foldingRange", `[
	 {"startLine":1,"endLine":2,"kind":"region","collapsedText":"..."},
	 {"startLine":0,"startCharacter":3,"endLine":3,"endCharacter":0},
	 {"startLine":3,"endLine":1}, {"startLine":1}, {"startLine":-1,"endLine":1},
	 {"startLine":9,"endLine":99,"kind":"comment"}]`)
	fs, err := d.FoldingRanges().Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, f := range fs {
		got = append(got, fmt.Sprintf("%d-%d %q %s%s", f.StartLine, f.EndLine, b.String()[f.Span.Start:f.Span.End], f.Kind, f.CollapsedText))
	}
	want := []string{`0-3 "\n  b {\n  }\n" `, `1-2 "\n  }" region...`, `4-4 "" comment`}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("folds %q, want %q", got, want)
	}
}

func TestCodeLens(t *testing.T) {
	var d *Document
	applied := make(chan string, 1)
	b := buffer.NewString("func TestX() {}\n")
	c, s := testPair(t, moreCaps, &Options{OnApplyEdit: func(_ context.Context, label string, e *WorkspaceEdit) error {
		applied <- label
		return d.Apply(d.ServerVersion(), e.Changes[d.URI()])
	}})
	ctx := testCtx(t)
	d, err := c.Open("file:///a.go", "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply(s, "textDocument/codeLens", `[{"range":`+rng(0, 5, 0, 10)+`,"data":"d1"},
	 {"range":`+rng(0, 0, 0, 0)+`,"command":{"title":"2 refs","command":""}}, {"command":{}}]`)
	ls, err := d.CodeLenses().Wait(ctx)
	if err != nil || len(ls) != 2 || ls[0].Command != nil || ls[0].Span != (Span{5, 10}) || ls[1].Command.Title != "2 refs" {
		t.Fatalf("lenses: %+v %v", ls, err)
	}
	s.Handle("codeLens/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		if !strings.Contains(string(p), `"data":"d1"`) {
			return nil, &jsonrpc.Error{Code: 1, Message: "not the lens: " + string(p)}
		}
		return json.RawMessage(`{"range":` + rng(0, 0, 0, 0) + `,"command":{"title":"run","command":"fake.run","arguments":[{"n":1}]}}`), nil
	})
	l, err := d.ResolveCodeLens(&ls[0]).Wait(ctx)
	if err != nil || l.Command == nil || l.Command.Command != "fake.run" || l.Span != (Span{5, 10}) {
		t.Fatalf("resolve: %+v %v", l, err)
	}
	// A resolved lens is not asked about again.
	if r, err := d.ResolveCodeLens(l).Wait(ctx); err != nil || r.Command.Title != "run" {
		t.Errorf("again: %+v %v", r, err)
	}
	// Running it: the server edits while the command runs.
	s.Handle("workspace/executeCommand", func(ctx context.Context, p json.RawMessage) (any, error) {
		if !strings.Contains(string(p), `"arguments":[{"n":1}]`) {
			return nil, &jsonrpc.Error{Code: 1, Message: "arguments: " + string(p)}
		}
		var res applyResult
		err := s.Conn.Call(ctx, "workspace/applyEdit", json.RawMessage(
			`{"label":"ran","edit":{"changes":{"file:///a.go":[{"range":`+rng(0, 0, 0, 0)+`,"newText":"// ran\n"}]}}}`), &res)
		if err == nil && !res.Applied {
			err = errors.New(res.FailureReason)
		}
		return nil, err
	})
	if _, err := c.ExecuteCommand(ctx, *l.Command); err != nil {
		t.Fatal(err)
	}
	if <-applied != "ran" || !strings.HasPrefix(b.String(), "// ran\n") {
		t.Errorf("applied: %q", b.String())
	}
}

func TestSymbols(t *testing.T) {
	c, s := testPair(t, moreCaps, nil)
	ctx := testCtx(t)
	b := buffer.NewString("type T struct {\n\té int\n}\n")
	d, err := c.Open("file:///a.go", "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	reply(s, "textDocument/documentSymbol", `[{"name":"T","kind":23,"range":`+rng(0, 0, 2, 1)+`,"selectionRange":`+rng(0, 5, 0, 6)+`,"tags":[1],
	  "children":[{"name":"é","detail":"int","kind":8,"range":`+rng(1, 1, 1, 6)+`,"selectionRange":`+rng(1, 1, 1, 2)+`},{"name":"nowhere","kind":8}]},
	 {"name":"odd","kind":"x","range":`+rng(0, 0, 0, 4)+`}]`)
	syms, err := d.Symbols().Wait(ctx)
	if got := symbolNames(b.String(), syms); err != nil || got != "T=T{é=é} odd=type" {
		t.Fatalf("tree: %q %v", got, err)
	}
	if x := syms[0]; x.Kind != SymbolStruct || !x.Deprecated || x.Span != (Span{0, b.Len() - 1}) ||
		x.Children[0].Kind != SymbolField || x.Children[0].Detail != "int" {
		t.Errorf("tree: %+v", x)
	}
	reply(s, "textDocument/documentSymbol", `[{"name":"é","kind":8,"containerName":"T","deprecated":true,"location":{"uri":"file:///a.go","range":`+rng(1, 1, 1, 6)+`}}]`)
	syms, err = d.Symbols().Wait(ctx)
	if got := symbolNames(b.String(), syms); err != nil || got != "é=é int" || syms[0].ContainerName != "T" || !syms[0].Deprecated || syms[0].Range != syms[0].SelectionRange {
		t.Errorf("flat: %q %+v %v", got, syms, err)
	}

	// Too deep, too many.
	deep := strings.Repeat(`{"name":"a","range":`+rng(0, 0, 0, 1)+`,"children":[`, maxSymbolDepth+1) + strings.Repeat(`]}`, maxSymbolDepth+1)
	reply(s, "textDocument/documentSymbol", `[`+deep+`]`)
	if _, err := d.Symbols().Wait(ctx); !errors.Is(err, ErrTooLarge) {
		t.Errorf("deep: %v", err)
	}
	c2, s2 := testPair(t, moreCaps, &Options{MaxItems: 2})
	d2, err := c2.Open("file:///a.go", "go", buffer.NewString("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	one := `{"name":"a","range":` + rng(0, 0, 0, 1) + `}`
	for i, a := range []string{
		`[` + one + `,` + one + `,` + one + `]`,
		`[{"name":"a","range":` + rng(0, 0, 0, 1) + `,"children":[` + one + `,` + one + `]}]`,
		`[` + strings.Repeat(`{},`, 100) + `{}]`,
	} {
		reply(s2, "textDocument/documentSymbol", a)
		if _, err := d2.Symbols().Wait(ctx); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%.60s: %v", a, err)
		}
		reply(s2, "workspace/symbol", strings.ReplaceAll(a, `"children"`, `"x"`))
		if ws, err := c2.WorkspaceSymbols(ctx, ""); !errors.Is(err, ErrTooLarge) && i != 1 { // a flat list of one
			t.Errorf("workspace %.60s: %v %v", a, ws, err)
		}
	}

	reply(s, "workspace/symbol", `[{"name":"T","kind":23,"containerName":"main","location":{"uri":"file:///a.go","range":`+rng(0, 5, 0, 6)+`}},
	 {"name":"U","kind":5,"location":{"uri":"file:///u.go"},"data":1},{"name":"lost"}]`)
	ws, err := c.WorkspaceSymbols(ctx, "T")
	if err != nil || len(ws) != 2 || ws[0].Name != "T" || ws[0].ContainerName != "main" || ws[0].Location.Range.Start.Character != 5 ||
		ws[1].Location.URI != "file:///u.go" || ws[1].Location.Range != (Range{}) || string(ws[1].Data) != "1" {
		t.Errorf("workspace: %+v %v", ws, err)
	}
	m, _ := s.Wait("workspace/symbol", 1, time.Second)
	if string(m.Params) != `{"query":"T"}` {
		t.Errorf("params: %s", m.Params)
	}
	reply(s, "workspace/symbol", `null`)
	if ws, err := c.WorkspaceSymbols(ctx, "T"); err != nil || len(ws) != 0 {
		t.Errorf("null: %v %v", ws, err)
	}
}

func TestMoreUnsupported(t *testing.T) {
	c, _ := testPair(t, `{}`, nil)
	ctx := testCtx(t)
	d, err := c.Open("file:///a.go", "go", buffer.NewString("x"), nil)
	if err != nil {
		t.Fatal(err)
	}
	_, e1 := d.PullDiagnostics().Wait(ctx)
	_, e2 := d.InlayHints(0, 1).Wait(ctx)
	_, e3 := d.FoldingRanges().Wait(ctx)
	_, e4 := d.CodeLenses().Wait(ctx)
	_, e5 := d.Symbols().Wait(ctx)
	_, e6 := c.WorkspaceSymbols(ctx, "")
	for i, e := range []error{e1, e2, e3, e4, e5, e6} {
		if !errors.Is(e, ErrUnsupported) {
			t.Errorf("%d: %v", i, e)
		}
	}
	// Resolving without a resolver gives the same back.
	h, err := d.ResolveInlayHint(&InlayHint{Offset: 3}).Wait(ctx)
	l, err2 := d.ResolveCodeLens(&CodeLens{Span: Span{1, 2}}).Wait(ctx)
	if err != nil || err2 != nil || h.Offset != 3 || l.Span != (Span{1, 2}) {
		t.Errorf("resolve: %+v %v %+v %v", h, err, l, err2)
	}
}

func TestCompletionSnippet(t *testing.T) {
	it := CompletionItem{Label: "f", InsertText: "f(${1:x})$0", InsertTextFormat: 2}
	s, err := it.Snippet(nil)
	if err != nil || s.Text != "f(x)" || stopTexts(s) != "1:x 0:" || it.Text() != "f(x)" {
		t.Errorf("%q %q %v", s.Text, stopTexts(s), err)
	}
	it = CompletionItem{Label: "$1", TextEdit: &TextEdit{NewText: "a$1"}}
	s, err = it.Snippet(nil)
	if err != nil || s.Text != "a$1" || stopTexts(s) != "0:" || s.Stops[0].Ranges[0] != (Span{3, 3}) {
		t.Errorf("plain: %+v %v", s, err)
	}
}
