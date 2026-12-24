package lsp

import (
	"encoding/json"
	"runtime"
	"strings"
	"testing"
)

const faultCaps = `{"textDocumentSync": {"openClose": true, "change": 2}, "diagnosticProvider": {},
 "inlayHintProvider": {"resolveProvider": true}, "codeLensProvider": {"resolveProvider": true},
 "documentSymbolProvider": true, "foldingRangeProvider": true}`

const faultRange = `{"start":{"line":0,"character":0},"end":{"line":0,"character":1}}`

func TestNullResolve(t *testing.T) {
	_, s, d, _ := openSem(t, faultCaps, "abc\n", nil, nil)
	s.Handle("textDocument/codeLens", answer(json.RawMessage(`[{"range":`+faultRange+`}]`)))
	s.Handle("codeLens/resolve", answer(nil))
	s.Handle("textDocument/inlayHint", answer(json.RawMessage(`[{"position":{"line":0,"character":0},"label":"x"}]`)))
	s.Handle("inlayHint/resolve", answer(nil))
	ctx := testCtx(t)
	ls, err := d.CodeLenses().Wait(ctx)
	if err != nil || len(ls) != 1 {
		t.Fatalf("lenses %v, %v", ls, err)
	}
	if l, err := d.ResolveCodeLens(&ls[0]).Wait(ctx); err == nil && l == nil {
		t.Error("nil lens and nil error")
	}
	hs, err := d.InlayHints(0, 1).Wait(ctx)
	if err != nil || len(hs) != 1 {
		t.Fatalf("hints %v, %v", hs, err)
	}
	if h, err := d.ResolveInlayHint(&hs[0]).Wait(ctx); err == nil && h == nil {
		t.Error("nil hint and nil error")
	}
}

func TestBadSymbolRange(t *testing.T) {
	_, s, d, _ := openSem(t, faultCaps, "abc\n", nil, nil)
	s.Handle("textDocument/documentSymbol", answer(json.RawMessage(`[{"name":"a","kind":1,"range":"bad"},{"name":"b","kind":1,"range":`+faultRange+`}]`)))
	got, err := d.Symbols().Wait(testCtx(t))
	if err != nil || len(got) != 1 || got[0].Name != "b" {
		t.Errorf("symbols %v, %v", got, err)
	}
}

func TestListMemory(t *testing.T) {
	_, s, d, _ := openSem(t, faultCaps, "x\n", nil, nil)
	huge := json.RawMessage("[" + strings.Repeat("1,", 7_000_000) + "1]")
	for _, m := range []string{"textDocument/inlayHint", "textDocument/foldingRange", "textDocument/codeLens"} {
		s.Handle(m, answer(huge))
	}
	s.Handle("textDocument/diagnostic", answer(json.RawMessage(`{"kind":"full","items":`+string(huge)+`}`)))
	ctx := testCtx(t)
	for name, ask := range map[string]func(){
		"hints":       func() { d.InlayHints(0, 1).Wait(ctx) },
		"folding":     func() { d.FoldingRanges().Wait(ctx) },
		"lenses":      func() { d.CodeLenses().Wait(ctx) },
		"diagnostics": func() { d.PullDiagnostics().Wait(ctx) },
	} {
		var a, z runtime.MemStats
		runtime.ReadMemStats(&a)
		ask()
		runtime.ReadMemStats(&z)
		// The fake server's own encoding is counted here too.
		mb := (z.TotalAlloc - a.TotalAlloc) >> 20
		t.Logf("%s: %d MB", name, mb)
		if mb > 400 {
			t.Errorf("%s: %d MB allocated for a 14 MB answer", name, mb)
		}
	}
}

func TestOddReportKind(t *testing.T) {
	_, s, d, _ := openSem(t, faultCaps, "abc\n", nil, nil)
	for _, body := range []string{`{"kind":"bogus"}`, `{}`} {
		s.Handle("textDocument/diagnostic", answer(json.RawMessage(body)))
		if r, err := d.PullDiagnostics().Wait(testCtx(t)); err == nil {
			t.Errorf("%s taken as a full report with %d diagnostics", body, len(r.Diagnostics))
		}
	}
}
