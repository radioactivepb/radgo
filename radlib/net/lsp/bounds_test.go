package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// A list far over MaxItems is not decoded before the limit applies.
func TestListLimitBeforeDecoding(t *testing.T) {
	const n = 1 << 20
	list := "[" + strings.Repeat("{},", n-1) + "{}]"
	got, edits := -1, 0
	c := &Client{opt: Options{MaxItems: DefaultMaxItems,
		OnDiagnostics: func(_ URI, _ int32, _ bool, ds []Diagnostic) { got = len(ds) },
		OnApplyEdit:   func(context.Context, string, *WorkspaceEdit) error { edits++; return nil },
	}, docs: map[URI]*Document{}}
	d := &Document{c: c}
	tooLarge := func(err error) error {
		if !errors.Is(err, ErrTooLarge) {
			return fmt.Errorf("err = %v, want ErrTooLarge", err)
		}
		return nil
	}
	apply := func(edit string) error {
		if r := c.applyEdit(context.Background(), json.RawMessage(`{"edit":`+edit+`}`)); r.Applied || edits != 0 {
			return errors.New("applied")
		}
		return nil
	}
	for _, x := range []struct {
		name string
		run  func() error
	}{
		{"diagnostics", func() error {
			c.publishDiagnostics(json.RawMessage(`{"uri":"file:///x","diagnostics":` + list + `}`))
			if got != DefaultMaxItems {
				return fmt.Errorf("%d diagnostics, want them cut at %d", got, DefaultMaxItems)
			}
			return nil
		}},
		{"changes", func() error { return apply(`{"changes":{"file:///x":` + list + `}}`) }},
		{"documentChanges", func() error { return apply(`{"documentChanges":` + list + `}`) }},
		{"documentChanges edits", func() error {
			return apply(`{"documentChanges":[{"textDocument":{"uri":"file:///x"},"edits":` + list + `}]}`)
		}},
		{"configuration", func() error {
			_, err := c.handle(context.Background(), &jsonrpc.Request{Method: "workspace/configuration", Params: json.RawMessage(`{"items":` + list + `}`)})
			if err == nil {
				return errors.New("answered")
			}
			return nil
		}},
		{"edits", func() error { _, err := d.decodeEdits(json.RawMessage(list), nil, 0); return tooLarge(err) }},
		{"code action", func() error {
			var a CodeAction
			return tooLarge(a.decode([]byte(`{"title":"x","edit":{"changes":{"file:///x":`+list+`}}}`), DefaultMaxItems))
		}},
	} {
		var a, b runtime.MemStats
		runtime.ReadMemStats(&a)
		err := x.run()
		runtime.ReadMemStats(&b)
		if err != nil {
			t.Errorf("%s: %v", x.name, err)
		}
		// Copies of the message, and MaxItems decoded elements.
		if mb := (b.TotalAlloc - a.TotalAlloc) >> 20; mb > 40 {
			t.Errorf("%s: a message of %d MiB allocated %d MiB", x.name, len(list)>>20, mb)
		}
	}
}

// The edits of a workspace edit count together, over all its documents.
func TestWorkspaceEditLimitIsForAll(t *testing.T) {
	const two = `[{"newText":"a"},{"newText":"b"}]`
	for _, s := range []string{
		`{"changes":{"file:///x":` + two + `,"file:///y":` + two + `}}`,
		`{"documentChanges":[{"textDocument":{"uri":"file:///x"},"edits":` + two + `},{"textDocument":{"uri":"file:///y"},"edits":` + two + `}]}`,
	} {
		var w WorkspaceEdit
		if err := w.decode([]byte(s), 3); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: err = %v, want ErrTooLarge", s, err)
		}
		if err := w.decode([]byte(s), 4); err != nil || w.edits() != 4 {
			t.Errorf("%s: %d edits, %v", s, w.edits(), err)
		}
	}
}

// Many ranges on one long line are converted in one pass over it.
func TestLongLineRanges(t *testing.T) {
	const size, n = 1 << 20, 10000
	line := strings.Repeat("a", size)
	at := func(i int) Range { // in no order
		c := uint32(size - 2 - 2*(i*7919%n))
		return Range{Position{0, c}, Position{0, c + 1}}
	}
	es := make([]TextEdit, n)
	list := make([]string, n)
	items := make([]string, n)
	for i := range es {
		es[i] = TextEdit{Range: at(i), NewText: "b"}
		r, _ := json.Marshal(at(i))
		list[i] = fmt.Sprintf(`{"uri":%q,"range":%s}`, docURI, r)
		items[i] = fmt.Sprintf(`{"label":"x","textEdit":{"range":%s,"newText":"b"}}`, r)
	}
	// One pass takes milliseconds; one for each range takes over 10 s.
	const most = 5 * time.Second
	timed := func(what string, f func()) {
		start := time.Now()
		if f(); time.Since(start) > most {
			t.Errorf("%s took %v", what, time.Since(start))
		}
	}

	p := filepath.Join(t.TempDir(), "min.js")
	if err := os.WriteFile(p, []byte(line), 0o644); err != nil {
		t.Fatal(err)
	}
	timed("ApplyFile", func() {
		if err := ApplyFile(p, es); err != nil {
			t.Error(err)
		}
	})
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Repeat("a", size-2*n) + strings.Repeat("ba", n)
	if string(got) != edited {
		t.Error("ApplyFile gave another text")
	}

	_, s, d, b := openDoc(t, line, nil, nil)
	s.Handle("textDocument/references", func(context.Context, json.RawMessage) (any, error) {
		return json.RawMessage("[" + strings.Join(list, ",") + "]"), nil
	})
	s.Handle("textDocument/completion", func(context.Context, json.RawMessage) (any, error) {
		return json.RawMessage("[" + strings.Join(items, ",") + "]"), nil
	})
	want := func(i int) Span { c := int(at(i).Start.Character); return Span{c, c + 1} }
	timed("References", func() {
		locs, err := d.References(0, true).Wait(testCtx(t))
		if err != nil || len(locs) != n {
			t.Fatalf("%d locations, %v", len(locs), err)
		}
		for i, l := range locs {
			if !l.HasSpan || l.Span != want(i) {
				t.Fatalf("location %d: span %v, want %v", i, l.Span, want(i))
			}
		}
	})
	timed("Completion", func() {
		l, err := d.Completion(0, CompletionContext{TriggerKind: TriggerInvoked}).Wait(testCtx(t))
		if err != nil || len(l.Items) != n {
			t.Fatalf("completion: %v", err)
		}
		for i, it := range l.Items {
			if !it.HasSpan || it.Span != want(i) {
				t.Fatalf("item %d: span %v, want %v", i, it.Span, want(i))
			}
		}
	})
	// Also the changes sent to the server.
	timed("Apply", func() {
		if err := d.Apply(d.Version(), es); err != nil || b.String() != edited {
			t.Errorf("Apply: %v", err)
		}
	})
}

// offsetsOf agrees with Text.Offset, whatever the text and the order.
func TestOffsetsOf(t *testing.T) {
	for _, s := range []string{"", "a", "ab\r\n日本😀x\ny", "a\rb\r\nc\n", "x\xff😀\n\n"} {
		text := docsync.TextOf(buffer.NewString(s).Snapshot())
		var rs []Range
		for l := range uint32(5) {
			for c := range uint32(8) {
				rs = append(rs, Range{Position{l, c}, Position{4 - l, 7 - c}})
			}
		}
		for i, got := range offsetsOf(text, len(rs), func(i int) Range { return rs[i] }) {
			want := Span{text.Offset(docsync.Position(rs[i].Start)), text.Offset(docsync.Position(rs[i].End))}
			if got != want {
				t.Errorf("%q: %v = %v, want %v", s, rs[i], got, want)
			}
		}
	}
}
