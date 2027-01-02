package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/sys/atomicfile"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// refApply applies byte edits (offsets in text) back to front.
func refApply(text []byte, es []buffer.Edit) []byte {
	es = slices.Clone(es)
	slices.SortStableFunc(es, func(a, b buffer.Edit) int { return b.Off - a.Off })
	out := slices.Clone(text)
	for _, e := range es {
		out = slices.Concat(out[:e.Off], e.Text, out[e.Off+e.Len:])
	}
	return out
}

// TestApply checks Apply against a reference applier, with edits made
// for an older version while the text changed elsewhere.
func TestApply(t *testing.T) {
	_, _, d, b := openDoc(t, "", nil, nil)
	pieces := []string{"a", "é", "日本", "😀", "\n", "\r\n", "\r", " ", "xyz"}
	for seed := range uint64(300) {
		r := rand.New(rand.NewPCG(seed, 3))
		var sb strings.Builder
		for range r.IntN(40) {
			sb.WriteString(pieces[r.IntN(len(pieces))])
		}
		b.SetText([]byte(sb.String()))
		from := d.Version()
		old := b.Bytes()
		tx := docsync.TextOf(b.Snapshot())
		// Edits on rune boundaries, not overlapping, in random order.
		var bounds []int
		for i := range old {
			if old[i]&0xC0 != 0x80 && !(i > 0 && old[i-1] == '\r' && old[i] == '\n') {
				bounds = append(bounds, i)
			}
		}
		bounds = append(bounds, len(old))
		var es []buffer.Edit
		var tes []TextEdit
		for i := 0; i < len(bounds); i += 1 + r.IntN(4) {
			j := min(i+r.IntN(3), len(bounds)-1)
			text := pieces[r.IntN(len(pieces))][:0]
			if r.IntN(2) == 0 {
				text = pieces[r.IntN(len(pieces))]
			}
			if bounds[i] == bounds[j] && text == "" {
				continue
			}
			es = append(es, buffer.Edit{Off: bounds[i], Len: bounds[j] - bounds[i], Text: []byte(text)})
			tes = append(tes, TextEdit{Range: Range{Position(tx.Pos(bounds[i])), Position(tx.Pos(bounds[j]))}, NewText: text})
			i = j
		}
		r.Shuffle(len(tes), func(i, j int) { tes[i], tes[j] = tes[j], tes[i]; es[i], es[j] = es[j], es[i] })
		// A later change at the very end does not stop the edits; an
		// insert at the same place goes after it.
		b.InsertString(b.Len(), "END")
		moved := slices.Clone(es)
		for i := range moved {
			if moved[i].Off == len(old) {
				moved[i].Off += 3
			}
		}
		want := refApply(append(slices.Clone(old), "END"...), moved)
		if err := d.Apply(from, tes); err != nil {
			t.Fatalf("seed %d: %v", seed, err)
		}
		if got := b.String(); got != string(want) {
			t.Fatalf("seed %d: got %q, want %q", seed, got, want)
		}
		if string(want) == string(old)+"END" {
			continue // the edits change nothing: no undo step
		}
		b.Undo()
		if got := b.String(); got != string(old)+"END" {
			t.Fatalf("seed %d: undo gives %q", seed, got)
		}
	}
}

func TestApplyConflictAndSplit(t *testing.T) {
	c, _, d, b := openDoc(t, "one\ntwo\nthree\nfour\n", nil, nil)
	from := d.Version()
	b.InsertString(5, "X") // inside "two"
	if err := d.CanApply(from, []TextEdit{{Range: Range{Position{1, 0}, Position{1, 3}}, NewText: "TWO"}}); !errors.Is(err, ErrContentModified) {
		t.Errorf("CanApply: %v", err)
	}
	if err := d.CanApply(from, []TextEdit{{Range: Range{Position{0, 0}, Position{0, 2}}}, {Range: Range{Position{0, 1}, Position{0, 3}}}}); !errors.Is(err, buffer.ErrOverlap) {
		t.Errorf("CanApply of overlapping edits: %v", err)
	}
	if ds := c.Documents(); len(ds) != 1 || ds[0] != d {
		t.Errorf("Documents = %v", ds)
	}
	err := d.Apply(from, []TextEdit{{Range: Range{Position{1, 0}, Position{1, 3}}, NewText: "TWO"}})
	if !errors.Is(err, ErrContentModified) || b.String() != "one\ntXwo\nthree\nfour\n" {
		t.Fatalf("conflict: %v, text %q", err, b.String())
	}
	b.SetText([]byte("one\ntwo\nthree\nfour\n"))
	m := b.NewMark(strings.Index(b.String(), "four")+2, buffer.Before)
	whole := []TextEdit{{Range: Range{Position{0, 0}, Position{4, 0}}, NewText: "one\n2\nthree\nfour\n"}}
	if err := d.Apply(d.Version(), whole); err != nil {
		t.Fatal(err)
	}
	if b.String() != "one\n2\nthree\nfour\n" || m.Offset() != strings.Index(b.String(), "four")+2 {
		t.Fatalf("split: %q, mark %d", b.String(), m.Offset())
	}
	// A whole-text edit still applies after a change on a line it
	// leaves alone.
	from = d.Version()
	b.InsertString(b.Len(), "five\n")
	whole = []TextEdit{{Range: Range{Position{0, 0}, Position{4, 0}}, NewText: "ONE\n2\nthree\nfour\n"}}
	if err := d.Apply(from, whole); err != nil || b.String() != "ONE\n2\nthree\nfour\nfive\n" {
		t.Fatalf("split after a change: %v %q", err, b.String())
	}
	// So is a shorter edit over several lines: a mark between the two
	// lines it changes stays, and a change to that line since does not
	// stop it.
	b.SetText([]byte("a\nb\nc\nd\ne\nf\ng\nh\ni\nj\n"))
	from = d.Version()
	m = b.NewMark(strings.Index(b.String(), "c")+1, buffer.Before)
	b.InsertString(strings.Index(b.String(), "c"), "C")
	short := []TextEdit{{Range: Range{Position{1, 0}, Position{4, 0}}, NewText: "B\nc\nD\n"}}
	if err := d.Apply(from, short); err != nil || b.String() != "a\nB\nCc\nD\ne\nf\ng\nh\ni\nj\n" {
		t.Fatalf("short split: %v %q", err, b.String())
	}
	if got, want := m.Offset(), strings.Index(b.String(), "c")+1; got != want {
		t.Fatalf("short split: mark %d, want %d", got, want)
	}
	// Inside a group that changed the text, Apply refuses.
	b.BeginGroup()
	b.InsertString(0, "x")
	if err := d.Apply(d.Version(), []TextEdit{{NewText: "y"}}); err == nil {
		t.Error("Apply inside a group")
	}
	b.EndGroup()
	if err := d.Apply(d.Version(), []TextEdit{{Range: Range{Position{0, 3}, Position{0, 1}}}}); err == nil {
		t.Error("backwards range applied")
	}
}

func TestApplyFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.txt")
	if err := os.WriteFile(p, []byte("héllo\r\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := ApplyFile(p, []TextEdit{
		{Range: Range{Position{1, 0}, Position{1, 5}}, NewText: "there"},
		{Range: Range{Position{0, 1}, Position{0, 2}}, NewText: "e"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(p); string(got) != "hello\r\nthere\n" {
		t.Fatalf("file %q", got)
	}
	if err := ApplyFile(filepath.Join(t.TempDir(), "missing"), nil); err == nil {
		t.Error("missing file: no error")
	}
	if err := ApplyFile(t.TempDir(), nil); !errors.Is(err, atomicfile.ErrNotRegular) {
		t.Errorf("folder: %v", err)
	}
}

func TestEditRequests(t *testing.T) {
	var d *Document
	edits := make(chan *WorkspaceEdit)
	applied := make(chan error)
	opt := &Options{OnApplyEdit: func(ctx context.Context, label string, e *WorkspaceEdit) error {
		edits <- e
		return <-applied
	}}
	c, s, d, b := openDoc(t, "package a\n\nvar x = 1\n", opt, nil)
	x := Range{Position{2, 4}, Position{2, 5}}
	s.Handle("textDocument/prepareRename", func(context.Context, json.RawMessage) (any, error) {
		return map[string]any{"range": x, "placeholder": "x"}, nil
	})
	s.Handle("textDocument/rename", func(_ context.Context, p json.RawMessage) (any, error) {
		var o struct{ NewName string }
		json.Unmarshal(p, &o)
		return map[string]any{"documentChanges": []any{map[string]any{
			"textDocument": map[string]any{"uri": docURI, "version": 1},
			"edits":        []any{map[string]any{"range": x, "newText": o.NewName}},
		}}}, nil
	})
	pr, err := d.PrepareRename(14).Wait(testCtx(t))
	if err != nil || !pr.HasSpan || pr.Span != (Span{15, 16}) || pr.Placeholder != "x" {
		t.Fatalf("prepare %+v %v", pr, err)
	}
	we, err := d.Rename(15, "y").Wait(testCtx(t))
	if err != nil || we.Versions[docURI] != 1 {
		t.Fatalf("rename %+v %v", we, err)
	}
	if err := d.Apply(we.Versions[docURI], we.Changes[docURI]); err != nil || b.String() != "package a\n\nvar y = 1\n" {
		t.Fatalf("apply rename: %v %q", err, b.String())
	}

	s.Handle("textDocument/formatting", func(_ context.Context, p json.RawMessage) (any, error) {
		var o struct{ Options FormattingOptions }
		json.Unmarshal(p, &o)
		if o.Options.TabSize != 4 {
			return nil, fmt.Errorf("options %s", p)
		}
		return []any{map[string]any{"range": Range{Position{2, 5}, Position{2, 6}}, "newText": ""}}, nil
	})
	pf := d.Format(FormattingOptions{TabSize: 4})
	es, err := pf.Wait(testCtx(t))
	if err != nil || d.Apply(pf.Version(), es) != nil || b.String() != "package a\n\nvar y= 1\n" {
		t.Fatalf("format %v %q", err, b.String())
	}
	s.Handle("textDocument/rangeFormatting", func(_ context.Context, p json.RawMessage) (any, error) {
		var o struct{ Range Range }
		json.Unmarshal(p, &o)
		if o.Range != (Range{Position{2, 0}, Position{2, 3}}) {
			return nil, fmt.Errorf("range %s", p)
		}
		return []any{}, nil
	})
	if es, err := d.FormatRange(11, 14, FormattingOptions{}).Wait(testCtx(t)); err != nil || len(es) != 0 {
		t.Fatalf("range format %v %v", es, err)
	}

	// Code actions: a full one, a bare command, one with a file
	// operation, and one to resolve.
	s.Handle("textDocument/codeAction", func(_ context.Context, p json.RawMessage) (any, error) {
		var o struct {
			Context struct {
				Diagnostics []Diagnostic
				Only        []string
				TriggerKind CodeActionTriggerKind
			}
		}
		json.Unmarshal(p, &o)
		if strings.Contains(string(p), `"diagnostics":[]`) && o.Context.TriggerKind == CodeActionAutomatic {
			return []any{}, nil
		}
		if d := o.Context.Diagnostics; len(d) != 1 || d[0].CodeDescription == nil || d[0].CodeDescription.Href != "https://x.test/m" || o.Context.TriggerKind != CodeActionInvoked || fmt.Sprint(o.Context.Only) != "[quickfix]" {
			return nil, fmt.Errorf("context %s", p)
		}
		return []any{
			map[string]any{"title": "fix", "kind": "quickfix", "isPreferred": true, "edit": map[string]any{
				"changes": map[URI]any{docURI: []any{map[string]any{"range": Range{Position{2, 5}, Position{2, 5}}, "newText": " "}}}}},
			map[string]any{"title": "run", "command": "fake.cmd", "arguments": []any{1}},
			map[string]any{"title": "move", "edit": map[string]any{"documentChanges": []any{map[string]any{"kind": "rename", "oldUri": docURI, "newUri": "file:///w/b.go"}}}},
			map[string]any{"title": "lazy", "data": 42},
		}, nil
	})
	s.Handle("codeAction/resolve", func(_ context.Context, p json.RawMessage) (any, error) {
		var o map[string]any
		json.Unmarshal(p, &o)
		if fmt.Sprint(o["data"]) != "42" {
			return nil, fmt.Errorf("resolve %s", p)
		}
		o["edit"] = map[string]any{"changes": map[URI]any{docURI: []any{map[string]any{"range": Range{Position{0, 0}, Position{0, 0}}, "newText": "// x\n"}}}}
		return o, nil
	})
	pa := d.CodeActions(15, 16, CodeActionContext{Diagnostics: []Diagnostic{{Message: "m", CodeDescription: &CodeDescription{Href: "https://x.test/m"}}}, Only: []string{"quickfix"}})
	as, err := pa.Wait(testCtx(t))
	if err != nil || len(as) != 4 {
		t.Fatalf("actions %+v %v", as, err)
	}
	if a := as[0]; a.Title != "fix" || !a.IsPreferred || a.Edit == nil || len(a.Edit.Changes[docURI]) != 1 {
		t.Errorf("action 0 %+v", a)
	}
	if a := as[1]; a.Command == nil || a.Command.Command != "fake.cmd" || a.Kind != "" {
		t.Errorf("action 1 %+v", a)
	}
	if a := as[2]; a.Disabled == "" || a.Edit != nil {
		t.Errorf("action 2 %+v", a)
	}
	pr0 := d.ResolveCodeAction(&as[0])
	if r, err := pr0.Wait(testCtx(t)); err != nil || r.Title != "fix" || pr0.Version() != pa.Version() {
		t.Errorf("resolve of a full action: %+v %v version %d", r, err, pr0.Version())
	}
	if as, err := d.CodeActions(0, 0, CodeActionContext{TriggerKind: CodeActionAutomatic}).Wait(testCtx(t)); err != nil || len(as) != 0 {
		t.Errorf("no diagnostics: %v %v", as, err)
	}
	if r, err := d.ResolveCodeAction(&as[1]).Wait(testCtx(t)); err != nil || r.Command == nil {
		t.Errorf("resolve of a bare command: %+v %v", r, err)
	}
	r3, err := d.ResolveCodeAction(&as[3]).Wait(testCtx(t))
	if err != nil || r3.Edit == nil || len(r3.Edit.Changes[docURI]) != 1 {
		t.Fatalf("resolve %+v %v", r3, err)
	}

	// The server applies an edit of its own.
	go func() {
		e := <-edits
		applied <- d.Apply(d.ServerVersion(), e.Changes[docURI])
	}()
	var res struct {
		Applied       bool   `json:"applied"`
		FailureReason string `json:"failureReason"`
	}
	err = s.Conn.Call(testCtx(t), "workspace/applyEdit", map[string]any{"label": "l", "edit": map[string]any{
		"changes": map[URI]any{docURI: []any{map[string]any{"range": Range{Position{0, 0}, Position{0, 0}}, "newText": "//\n"}}}}}, &res)
	if err != nil || !res.Applied || !strings.HasPrefix(b.String(), "//\npackage") {
		t.Fatalf("applyEdit %+v %v %q", res, err, b.String())
	}
	_ = c
}

func TestWorkspaceEditTwice(t *testing.T) {
	var w WorkspaceEdit
	in := `{"documentChanges": [{"textDocument": {"uri": "file:///a", "version": 1}, "edits": []},
		{"textDocument": {"uri": "file:///a", "version": 1}, "edits": []}]}`
	if err := json.Unmarshal([]byte(in), &w); err == nil {
		t.Error("a document named twice was accepted")
	}
}

// A server's many edits to one long line cost the edits and the line,
// not their product.
func TestApplyLongLine(t *testing.T) {
	const n = 5000
	b := buffer.NewString(strings.Repeat(`{"é":1,"b":2},------`, n) + "\nend\n")
	es := make([]TextEdit, n)
	for i := range es {
		// Out of order, as a server may send them.
		c := uint32((n-1-i)*20 + 7)
		es[i] = TextEdit{Range: Range{Position{0, c}, Position{0, c}}, NewText: " "}
	}
	tx := docsync.TextOf(b.Snapshot())
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	bes, err := bufferEdits(tx, es)
	runtime.ReadMemStats(&m1)
	if err != nil {
		t.Fatal(err)
	}
	if got := (m1.TotalAlloc - m0.TotalAlloc) >> 20; got > 20 {
		t.Errorf("%d edits to a %d byte line allocated %d MB", n, b.Len(), got)
	}
	for i := range es {
		// Each 20 units before it are 21 bytes, and so are its own 7.
		if want := (n-1-i)*21 + 8; bes[i].Off != want || bes[i].Len != 0 {
			t.Fatalf("edit %d at %d+%d, want %d", i, bes[i].Off, bes[i].Len, want)
		}
	}
	es = []TextEdit{{Range: Range{Position{1, 2}, Position{1, 1}}}}
	if _, err := bufferEdits(tx, es); err == nil {
		t.Error("a range that ends before it starts was taken")
	}
}

// splitEdit's edits give the new text whatever it changes: white space,
// line ends, lines that come and go, a missing last line end.
func TestSplitEditRandom(t *testing.T) {
	words := []string{"a", "bb", "é", "👍", "=", " ", "  ", "\t", "\r", "\n", "\r\n", "\n\n", "x\xff"}
	for seed := range uint64(3000) {
		r := rand.New(rand.NewPCG(seed, 3))
		text := func(n int) string {
			var sb strings.Builder
			for range n {
				sb.WriteString(words[r.IntN(len(words))])
			}
			return sb.String()
		}
		head, old, tail := text(r.IntN(3)), text(1+r.IntN(30)), text(r.IntN(3))
		new := old
		for range r.IntN(8) {
			i := r.IntN(len(new) + 1)
			j := min(len(new), i+r.IntN(5))
			new = strings.ToValidUTF8(new[:i], "") + text(r.IntN(4)) + strings.ToValidUTF8(new[j:], "")
		}
		if new == "" {
			continue
		}
		b := buffer.NewString(head + old + tail)
		es := splitEdit(b.Snapshot(), buffer.Edit{Off: len(head), Len: len(old), Text: []byte(new)})
		if err := checkOverlap(es); err != nil {
			t.Fatalf("seed %d: %v: %q to %q: %+v", seed, err, old, new, es)
		}
		if err := b.Apply(es); err != nil {
			t.Fatalf("seed %d: %v: %q to %q: %+v", seed, err, old, new, es)
		}
		if got := b.String(); got != head+new+tail {
			t.Fatalf("seed %d: %q to %q gives %q", seed, old, new, got)
		}
	}
}
