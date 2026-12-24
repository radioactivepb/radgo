package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// A related report must not take the place of the document's own later
// pull, and its places are in the text the server had when it was asked.
func TestRelatedReportOrder(t *testing.T) {
	c, s := testPair(t, moreCaps, &Options{PullDiagnostics: true})
	ctx := testCtx(t)
	hold, asked := make(chan struct{}), make(chan struct{}, 8)
	s.Handle("textDocument/diagnostic", func(_ context.Context, p json.RawMessage) (any, error) {
		if strings.Contains(string(p), "a.c") {
			asked <- struct{}{}
			<-hold
			return json.RawMessage(`{"kind":"full","items":[],"relatedDocuments":{"file:///a.h":{"kind":"full","resultId":"rel","items":[` +
				diagJSON("related", rng(0, 0, 0, 4)) + `]}}}`), nil
		}
		return json.RawMessage(`{"kind":"full","resultId":"own","items":[` + diagJSON("own", rng(0, 0, 0, 4)) + `]}`), nil
	})
	a, err := c.Open("file:///a.c", "c", buffer.NewString("x\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	hb, log := buffer.NewString("head\n"), make(chan string, 8)
	h, err := c.Open("file:///a.h", "c", hb, &DocumentOptions{OnDiagnostics: diagLog(hb, log)})
	if err != nil {
		t.Fatal(err)
	}
	// The header changes after the server took the pull of a.c.
	pa := a.PullDiagnostics()
	<-asked
	hb.InsertString(0, "// new\n")
	for deadline := time.Now().Add(10 * time.Second); h.ServerVersion() != 2; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the change was not sent")
		}
	}
	hold <- struct{}{}
	if _, err := pa.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-log:
		if got != "v1 true related=// n" { // Spans of version 1, shown on the text of version 2
			t.Errorf("related: %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no related diagnostics")
	}

	// The header's own pull, made after that of a.c, stands whichever
	// answer is taken last.
	seq := c.pullSeq.Add(1)
	if _, err := h.PullDiagnostics().Wait(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, log, "v2 true own=// n")
	a.relatedReports(&DiagnosticReport{}, map[URI]json.RawMessage{
		"file:///a.h": json.RawMessage(`{"kind":"full","resultId":"rel","items":[]}`)}, seq, map[*Document]int32{h: 1})
	h.diagMu.Lock()
	id := h.diag.resultID
	h.diagMu.Unlock()
	if id != "own" {
		t.Errorf("an older related report replaced the document's own: %q", id)
	}
}

// Diagnostics of documents that are not open arrive in order, also when a
// callback holds the later ones up.
func TestRelatedNotOpenOrder(t *testing.T) {
	block, got := make(chan struct{}), make(chan int, 1000)
	c, s := testPair(t, moreCaps, &Options{PullDiagnostics: true,
		OnDiagnostics: func(_ URI, _ int32, _ bool, ds []Diagnostic) {
			<-block
			got <- len(ds)
		}})
	ctx := testCtx(t)
	d, err := c.Open("file:///a.c", "c", buffer.NewString("x\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const pulls = 200
	before := runtime.NumGoroutine()
	for i := 1; i <= pulls; i++ {
		reply(s, "textDocument/diagnostic", `{"kind":"full","items":[],"relatedDocuments":{"file:///b.h":{"kind":"full","items":[`+
			strings.TrimSuffix(strings.Repeat(diagJSON("x", rng(0, 0, 0, 1))+",", i), ",")+`]}}}`)
		if _, err := d.PullDiagnostics().Wait(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if n := runtime.NumGoroutine() - before; n > pulls/2 {
		t.Errorf("%d goroutines wait for a callback", n)
	}
	close(block)
	for last := 0; last != pulls; {
		select {
		case n := <-got:
			if n <= last {
				t.Fatalf("the answer of pull %d came after that of pull %d", n, last)
			}
			last = n
		case <-time.After(10 * time.Second):
			t.Fatalf("the last answer did not arrive, only %d", last)
		}
	}
}

// A late push about the document before it was opened again has a version
// this one never had: it must not hide what is pulled.
func TestPushOfUnknownVersion(t *testing.T) {
	c, s := testPair(t, moreCaps, &Options{PullDiagnostics: true})
	ctx := testCtx(t)
	b := buffer.NewString("one\n")
	log := make(chan string, 8)
	d, err := c.Open("file:///a.go", "go", b, &DocumentOptions{OnDiagnostics: diagLog(b, log)})
	if err != nil {
		t.Fatal(err)
	}
	s.Conn.Notify(ctx, "textDocument/publishDiagnostics", json.RawMessage(
		`{"uri":"file:///a.go","version":57,"diagnostics":[`+diagJSON("old", rng(0, 0, 0, 1))+`]}`))
	expect(t, log, "v57 false old=")
	reply(s, "textDocument/diagnostic", `{"kind":"full","items":[`+diagJSON("one", rng(0, 0, 0, 3))+`]}`)
	if _, err := d.PullDiagnostics().Wait(ctx); err != nil {
		t.Fatal(err)
	}
	expect(t, log, "v1 true one=one")
}

// A related document past MaxItems is not reported as one without
// diagnostics.
func TestRelatedCutToNothing(t *testing.T) {
	c, s := testPair(t, moreCaps, &Options{MaxItems: 2})
	d, err := c.Open("file:///a.go", "go", buffer.NewString("one\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	x := diagJSON("x", rng(0, 0, 0, 1))
	reply(s, "textDocument/diagnostic", `{"kind":"full","items":[`+x+`,`+x+`],"relatedDocuments":{
	 "file:///b":{"kind":"full","items":[`+x+`]},"file:///c":{"kind":"full","items":[]}}}`)
	r, err := d.PullDiagnostics().Wait(testCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	_, hasB := r.Related["file:///b"]
	_, hasC := r.Related["file:///c"]
	if hasB || !hasC {
		t.Errorf("related: %+v", r.Related)
	}
}

// Edits a hint had before it was resolved are about the older text: they
// must follow the changes since.
func TestResolveInlayHintMovesEdits(t *testing.T) {
	c, s := testPair(t, moreCaps, nil)
	ctx := testCtx(t)
	b := buffer.NewString("f(1)\n")
	d, err := c.Open("file:///a.go", "go", b, nil)
	if err != nil {
		t.Fatal(err)
	}
	hint := `{"position":{"line":0,"character":2},"label":"n:","textEdits":[{"range":` + rng(0, 2, 0, 2) + `,"newText":"n: "}]}`
	reply(s, "textDocument/inlayHint", `[`+hint+`]`)
	reply(s, "inlayHint/resolve", hint)
	hs, err := d.InlayHints(0, b.Len()).Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b.InsertString(0, "// é\n  ")
	p := d.ResolveInlayHint(&hs[0])
	r, err := p.Wait(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Apply(p.Version(), r.TextEdits); err != nil {
		t.Fatal(err)
	}
	if got := b.String(); got != "// é\n  f(n: 1)\n" {
		t.Errorf("applied: %q", got)
	}
	// A server that computed them anew is believed.
	reply(s, "inlayHint/resolve", `{"position":{"line":0,"character":0},"label":"n:","textEdits":[{"range":`+rng(1, 0, 1, 0)+`,"newText":"new"}]}`)
	if r, err = d.ResolveInlayHint(&hs[0]).Wait(ctx); err != nil || fmt.Sprint(r.TextEdits) != "[{{{1 0} {1 0}} new}]" {
		t.Errorf("new edits: %+v %v", r, err)
	}
	// Gone with the text around them.
	reply(s, "inlayHint/resolve", hint)
	b.Delete(0, b.Len())
	if r, err = d.ResolveInlayHint(&hs[0]).Wait(ctx); err != nil || len(r.TextEdits) != 0 {
		t.Errorf("deleted: %+v %v", r, err)
	}
}

// Lists of anything but objects are bounded before each element takes the
// memory of a symbol, and what is in strings does not count.
func TestSymbolsBounded(t *testing.T) {
	zeros := `[` + strings.Repeat(`0,`, 1<<20) + `0]`
	for _, raw := range []string{zeros, `[{"name":"a","children":` + zeros + `}]`} {
		if !manySymbols([]byte(raw), DefaultMaxItems) {
			t.Errorf("%.40s: not refused", raw)
		}
	}
	c, s := testPair(t, moreCaps, &Options{MaxItems: 1})
	ctx := testCtx(t)
	reply(s, "workspace/symbol", zeros)
	if _, err := c.WorkspaceSymbols(ctx, ""); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zeros: %v", err)
	}
	reply(s, "workspace/symbol", `[{"name":"\"`+strings.Repeat(`{,`, 1000)+`","location":{"uri":"file:///a"}}]`)
	if ws, err := c.WorkspaceSymbols(ctx, ""); err != nil || len(ws) != 1 {
		t.Errorf("a name with braces: %v %v", ws, err)
	}
}

// Many diagnostics on one long line cost no more than the text: neither
// placing them nor moving them reads the line again for each.
func TestDiagnosticsOnLongLine(t *testing.T) {
	c, s := testPair(t, moreCaps, &Options{PullDiagnostics: true})
	ctx := testCtx(t)
	b := buffer.NewString(strings.Repeat("é😀ab", 1<<18))
	type call struct {
		v     int32
		diags []Diagnostic
	}
	log := make(chan call, 8)
	d, err := c.Open("file:///a.js", "js", b, &DocumentOptions{OnDiagnostics: func(v int32, _ bool, ds []Diagnostic) { log <- call{v, ds} }})
	if err != nil {
		t.Fatal(err)
	}
	const n = 10000
	var sb strings.Builder
	for i := range n {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(diagJSON("x", rng(0, 5*(i+250000), 0, 5*(i+250000)+1)))
	}
	start := time.Now()
	s.Conn.Notify(ctx, "textDocument/publishDiagnostics", json.RawMessage(`{"uri":"file:///a.js","version":1,"diagnostics":[`+sb.String()+`]}`))
	b.InsertString(0, "😀\n é")
	reply(s, "textDocument/diagnostic", `{"kind":"full","items":[]}`)
	if got := <-log; got.v != 1 || len(got.diags) != n {
		t.Fatalf("pushed: v%d %d", got.v, len(got.diags))
	}
	if _, err := d.PullDiagnostics().Wait(ctx); err != nil {
		t.Fatal(err)
	}
	got := <-log
	if got.v != 2 || len(got.diags) != n {
		t.Fatalf("moved: v%d %d", got.v, len(got.diags))
	}
	text := b.String()
	for i, g := range got.diags {
		if want := uint32(2 + 5*(i+250000)); g.Range != (Range{Position{1, want}, Position{1, want + 1}}) || text[g.Span.Start:g.Span.End] != "é" {
			t.Fatalf("%d: %+v", i, g)
		}
	}
	if took := time.Since(start); took > 20*time.Second {
		t.Errorf("took %v", took)
	}
}
