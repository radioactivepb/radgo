package lsp

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/docsync"
	"git.radon.win/radon/radgo/radlib/net/lsp/internal/fakeserver"
	"git.radon.win/radon/radgo/radlib/text/buffer"
)

const semCaps = `{
 "textDocumentSync": {"openClose": true, "change": 2},
 "semanticTokensProvider": {
  "legend": {"tokenTypes": ["type", "function", "", "variable"], "tokenModifiers": ["declaration", "readonly"]},
  "range": {}, "full": {"delta": true}}
}`

func openSem(t *testing.T, caps, text string, opt *Options, dopt *DocumentOptions) (*Client, *fakeserver.Server, *Document, *buffer.Buffer) {
	t.Helper()
	c, s := testPair(t, caps, opt)
	b := buffer.NewString(text)
	d, err := c.Open(docURI, "go", b, dopt)
	if err != nil {
		t.Fatal(err)
	}
	return c, s, d, b
}

// tokText lists tokens as "text:type+modifiers".
func tokText(text string, toks []SemanticToken) string {
	var out []string
	for _, k := range toks {
		out = append(out, strings.Join(append([]string{text[k.Span.Start:k.Span.End] + ":" + k.Type}, k.Modifiers...), "+"))
	}
	return strings.Join(out, " ")
}

func answer(v any) fakeserver.Handler {
	return func(context.Context, json.RawMessage) (any, error) { return v, nil }
}

func TestSemanticTokens(t *testing.T) {
	text := "func f(é, 😀x T) {\r\n\treturn x\n}\n"
	_, s, d, b := openSem(t, semCaps, text, nil, nil)
	s.Handle("textDocument/semanticTokens/full", answer(map[string]any{"resultId": "1", "data": []uint32{
		0, 5, 1, 1, 1, // f
		0, 2, 1, 3, 3, // é
		0, 3, 3, 3, 4, // 😀x, an unknown modifier
		0, 4, 1, 0, 0, // T
		0, 1, 1, 9, 0, // a type not in the legend
		0, 1, 1, 2, 0, // a type with no name
		1, 1, 6, 3, 0,
		0, 7, 99, 3, 2, // cut at the end of the line
		90, 0, 1, 1, 0, // past the end of the text
	}}))
	p := d.SemanticTokens()
	b.InsertString(0, "// x\n") // the answer's Spans stay in the asked version
	r, err := p.Wait(testCtx(t))
	if err != nil || p.Version() != 1 {
		t.Fatalf("%v, version %d", err, p.Version())
	}
	want := "f:function+declaration é:variable+declaration+readonly 😀x:variable T:type return:variable x:variable+readonly"
	if got := tokText(text, r.Tokens); got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	// A range answer.
	s.Handle("textDocument/semanticTokens/range", func(_ context.Context, p json.RawMessage) (any, error) {
		var x struct{ Range Range }
		json.Unmarshal(p, &x)
		if x.Range != (Range{Position{2, 0}, Position{2, 9}}) {
			return nil, fmt.Errorf("params %s", p)
		}
		return map[string]any{"resultId": "r", "data": []uint32{2, 1, 6, 3, 0}}, nil
	})
	at := strings.Index(b.String(), "\treturn")
	r, err = d.SemanticTokensRange(at, at+9).Wait(testCtx(t))
	if err != nil || tokText(b.String(), r.Tokens) != "return:variable" {
		t.Errorf("range: %+v %v", r, err)
	}
	// The server gave the request up itself.
	s.Handle("textDocument/semanticTokens/full", func(context.Context, json.RawMessage) (any, error) {
		return nil, &jsonrpc.Error{Code: -32802, Message: "server cancelled"}
	})
	if _, err := d.SemanticTokens().Wait(testCtx(t)); !errors.Is(err, ErrCancelled) {
		t.Errorf("cancelled by the server: %v", err)
	}
	// null means none.
	s.Handle("textDocument/semanticTokens/full", answer(nil))
	if r, err := d.SemanticTokensDelta(r).Wait(testCtx(t)); r != nil || err != nil {
		t.Errorf("null: %+v %v", r, err)
	}
}

func TestSemanticTokensDelta(t *testing.T) {
	text := "aa bb cc dd\n"
	_, s, d, _ := openSem(t, semCaps, text, nil, nil)
	full := []uint32{0, 0, 2, 0, 0, 0, 3, 2, 0, 0, 0, 3, 2, 0, 0}
	s.Handle("textDocument/semanticTokens/full", answer(map[string]any{"resultId": "1", "data": full}))
	ask := func(prev *SemanticTokens) (*SemanticTokens, error) {
		return d.SemanticTokensDelta(prev).Wait(testCtx(t))
	}
	first, err := ask(nil)
	if err != nil || tokText(text, first.Tokens) != "aa:type bb:type cc:type" {
		t.Fatalf("%+v %v", first, err)
	}
	var id string
	var reply any
	s.Handle("textDocument/semanticTokens/full/delta", func(_ context.Context, p json.RawMessage) (any, error) {
		var x struct{ PreviousResultID string }
		json.Unmarshal(p, &x)
		id = x.PreviousResultID
		return reply, nil
	})
	edit := func(start, del uint32, data ...uint32) map[string]any {
		return map[string]any{"start": start, "deleteCount": del, "data": data}
	}
	// Edits, last first: both refer to the numbers of the first answer.
	reply = map[string]any{"resultId": "2", "edits": []any{edit(15, 0, 0, 3, 2, 3, 0), edit(3, 1, 1)}}
	second, err := ask(first)
	if err != nil || id != "1" || tokText(text, second.Tokens) != "aa:function bb:type cc:type dd:variable" {
		t.Fatalf("previous %q: %+v %v", id, second, err)
	}
	if tokText(text, first.Tokens) != "aa:type bb:type cc:type" || !slices.Equal(first.data, full) {
		t.Error("the delta changed the previous answer")
	}
	// The whole instead of edits, then no edits at all.
	reply = map[string]any{"resultId": "3", "data": []uint32{0, 3, 2, 1, 0}}
	third, err := ask(second)
	if err != nil || id != "2" || tokText(text, third.Tokens) != "bb:function" {
		t.Fatalf("previous %q: %+v %v", id, third, err)
	}
	reply = map[string]any{"resultId": "4", "edits": []any{}}
	if r, err := ask(third); err != nil || tokText(text, r.Tokens) != "bb:function" {
		t.Errorf("no edits: %+v %v", r, err)
	}
	for name, es := range map[string][]any{
		"overlap":      {edit(0, 3), edit(2, 1)},
		"outside":      {edit(4, 2)},
		"far outside":  {edit(1<<32-1, 1<<32-1)},
		"broken token": {edit(0, 1)},
	} {
		reply = map[string]any{"resultId": "5", "edits": es}
		if r, err := ask(third); err == nil || errors.Is(err, ErrTooLarge) {
			t.Errorf("%s: %+v %v", name, r, err)
		}
	}
	// An answer with no tokens can be built on.
	reply = map[string]any{"resultId": "6", "edits": []any{edit(0, 5)}}
	none, err := ask(third)
	if err != nil || len(none.Tokens) != 0 {
		t.Fatalf("%+v %v", none, err)
	}
	reply = map[string]any{"resultId": "7", "edits": []any{edit(0, 0, full...)}}
	if r, err := ask(none); err != nil || id != "6" || tokText(text, r.Tokens) != "aa:type bb:type cc:type" {
		t.Errorf("from none: %+v %v", r, err)
	}
	// An answer of another document is not built on.
	id = ""
	if r, err := ask(&SemanticTokens{doc: &Document{}, resultID: "x"}); err != nil || id != "" || len(r.Tokens) != 3 {
		t.Errorf("another document's: previous %q %+v %v", id, r, err)
	}
}

func TestSemanticTokensLimits(t *testing.T) {
	_, s, d, _ := openSem(t, semCaps, "a b c\n", &Options{MaxSemanticTokens: 2}, nil)
	data := []uint32{0, 0, 1, 0, 0, 0, 2, 1, 0, 0, 0, 2, 1, 0, 0}
	s.Handle("textDocument/semanticTokens/full", answer(map[string]any{"resultId": "1", "data": data}))
	if _, err := d.SemanticTokens().Wait(testCtx(t)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("three tokens: %v", err)
	}
	s.Handle("textDocument/semanticTokens/full", answer(map[string]any{"resultId": "1", "data": data[:10]}))
	r, err := d.SemanticTokens().Wait(testCtx(t))
	if err != nil || len(r.Tokens) != 2 {
		t.Fatalf("two tokens: %+v %v", r, err)
	}
	s.Handle("textDocument/semanticTokens/full/delta", answer(map[string]any{"edits": []any{map[string]any{"start": 10, "deleteCount": 0, "data": data[10:]}}}))
	if _, err := d.SemanticTokensDelta(r).Wait(testCtx(t)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("a delta to three tokens: %v", err)
	}
	// Far too many numbers are refused before they are decoded: they are
	// not even numbers.
	if _, _, err := semanticData([]byte(`{"data":[`+strings.Repeat("x,", 1000)+`0]}`), false, nil, 2); !errors.Is(err, ErrTooLarge) {
		t.Errorf("many commas: %v", err)
	}
}

func TestSemanticTokensUnsupported(t *testing.T) {
	_, _, d, _ := openSem(t, `{"textDocumentSync": 2, "semanticTokensProvider": {"legend": null, "range": false, "full": null}}`, "a\n", nil, nil)
	if _, err := d.SemanticTokens().Wait(testCtx(t)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("full: %v", err)
	}
	if _, err := d.SemanticTokensRange(0, 1).Wait(testCtx(t)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("range: %v", err)
	}
	// "full": true has no delta: the whole is asked for each time.
	_, s, d, _ := openSem(t, `{"semanticTokensProvider": {"legend": {"tokenTypes": ["type"], "tokenModifiers": []}, "full": true}}`, "a\n", nil, nil)
	s.Handle("textDocument/semanticTokens/full", answer(map[string]any{"resultId": "1", "data": []int{0, 0, 1, 0, 1}}))
	r, err := d.SemanticTokens().Wait(testCtx(t))
	for range 2 {
		if err != nil || tokText("a\n", r.Tokens) != "a:type" {
			t.Fatalf("%+v %v", r, err)
		}
		r, err = d.SemanticTokensDelta(r).Wait(testCtx(t))
	}
}

func TestSemanticTokensRefresh(t *testing.T) {
	ch := make(chan struct{}, 1)
	_, s, d, _ := openSem(t, semCaps, "a\n", nil, &DocumentOptions{OnSemanticTokensRefresh: func() { ch <- struct{}{} }})
	if err := s.Conn.Call(testCtx(t), "workspace/semanticTokens/refresh", nil, nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ch:
	default:
		t.Error("the refresh was answered before the document was told")
	}
	d.Close()
	if err := s.Conn.Call(testCtx(t), "workspace/semanticTokens/refresh", nil, nil); err != nil {
		t.Fatal(err)
	}
	if len(ch) != 0 {
		t.Error("a closed document was told")
	}
}

// TestSemanticTokensLegendLimits checks that a huge legend and many sets of
// modifiers stay small.
func TestSemanticTokensLegendLimits(t *testing.T) {
	long := strings.Repeat("m", 1<<10)
	types, mods := make([]string, 5000), make([]string, 100)
	for i := range types {
		types[i] = "t"
	}
	for i := range mods {
		mods[i] = "m"
	}
	types[1], mods[1] = long, long
	raw, _ := json.Marshal(map[string]any{"semanticTokensProvider": map[string]any{"full": true,
		"legend": map[string]any{"tokenTypes": types, "tokenModifiers": mods}}})
	c := decodeCapabilities(raw)
	if len(c.SemanticTokenTypes) != 1000 || len(c.SemanticTokenModifiers) != 32 || c.SemanticTokenTypes[1] != "" || c.SemanticTokenModifiers[1] != "" {
		t.Fatalf("%d types, %d modifiers", len(c.SemanticTokenTypes), len(c.SemanticTokenModifiers))
	}
	const n = 10_000
	var data []uint32
	for i := range n {
		data = append(data, 0, uint32(min(i, 1)), 1, 0, uint32(i)<<2)
	}
	toks := semanticTokens(data, docsync.TextOf(buffer.NewString(strings.Repeat("a", n)).Snapshot()), c.SemanticTokenTypes, c.SemanticTokenModifiers)
	sets := map[*string]bool{}
	for _, k := range toks {
		if len(k.Modifiers) > 0 {
			sets[&k.Modifiers[0]] = true
		}
	}
	if len(toks) != n || len(sets) != maxModifierSets-1 {
		t.Errorf("%d tokens, %d sets of modifiers", len(toks), len(sets))
	}
}

// TestSemanticTokensLongLine checks that tokens on one long line are found
// in one pass over it, also when each claims to reach far past its end.
// Reading the line again for each would take minutes.
func TestSemanticTokensLongLine(t *testing.T) {
	const n = 100_000
	text := strings.Repeat("é ", n)
	data := make([]uint32, 0, 5*n)
	for i := range n {
		data = append(data, 0, uint32(min(i, 1)*2), 1<<32-1, 0, 0)
	}
	start := time.Now()
	toks := semanticTokens(data, docsync.TextOf(buffer.NewString(text).Snapshot()), []string{"t"}, nil)
	if len(toks) != n || toks[n-1].Span != (Span{3 * (n - 1), 3 * n}) || toks[0].Span != (Span{0, 3}) {
		t.Fatalf("%d tokens, last %+v", len(toks), toks[len(toks)-1])
	}
	t.Log(time.Since(start))
}

// FuzzSemanticTokens checks the decoder on any numbers: tokens in order,
// not overlapping, inside one line and at character starts, and placed as
// Text.Offset places them.
func FuzzSemanticTokens(f *testing.F) {
	enc := func(ns ...uint32) (b []byte) {
		for _, n := range ns {
			b = binary.LittleEndian.AppendUint32(b, n)
		}
		return b
	}
	f.Add("func é(😀 T) {\r\n\tx\n}\n", enc(0, 5, 1, 0, 1, 0, 2, 2, 1, 2, 1, 1, 1, 0, 3), uint8(0))
	f.Add("a\rb\r\n\xff\xe2c", enc(1, 0, 9, 0, 0, 1, 0, 2, 1, 0, 0, 1, 1, 0, 0), uint8(5))
	f.Add("abc\n", enc(0, 1<<32-1, 1<<32-1, 0, 0, 1<<32-1, 1<<32-1, 1<<32-1, 1<<32-1, 1<<32-1), uint8(3))
	f.Fuzz(func(t *testing.T, text string, b []byte, cut uint8) {
		nums := make([]uint32, len(b)/4)
		for i := range nums {
			nums[i] = binary.LittleEndian.Uint32(b[4*i:])
		}
		tx := docsync.TextOf(buffer.NewString(text).Snapshot())
		types, mods := []string{"t", "u"}, []string{"m", "n"}
		toks := semanticTokens(nums, tx, types, mods)
		at := 0
		for _, k := range toks {
			s, e := k.Span.Start, k.Span.End
			if s < at || e <= s || e > len(text) || strings.ContainsAny(text[s:e], "\n") {
				t.Fatalf("token %+v after %d in %q", k, at, text)
			}
			if utf8.ValidString(text) && !utf8.ValidString(text[s:e]) {
				t.Fatalf("token %+v splits a character of %q", k, text)
			}
			if tx.Offset(tx.Pos(s)) != s || tx.Offset(tx.Pos(e)) != e {
				t.Fatalf("token %+v is not at positions of %q", k, text)
			}
			at = e
		}
		// Against a decoder that looks each token up on its own.
		var want []Span
		line, col := uint64(0), uint64(0)
		for i := 0; i+5 <= len(nums); i += 5 {
			if nums[i] > 0 {
				line, col = line+uint64(nums[i]), 0
			}
			col += uint64(nums[i+1])
			end := col + uint64(nums[i+2])
			if i+10 <= len(nums) && nums[i+5] == 0 {
				end = min(end, col+uint64(nums[i+6]))
			}
			pos := func(c uint64) int {
				return tx.Offset(docsync.Position{Line: uint32(min(line, 1<<32-1)), Character: uint32(min(c, 1<<32-1))})
			}
			if s, e := pos(col), pos(end); s < e && nums[i+3] < 2 && line < 1<<32 {
				want = append(want, Span{s, e})
			}
		}
		got := make([]Span, 0, len(toks))
		for _, k := range toks {
			got = append(got, k.Span)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%q %v:\ngot  %v\nwant %v", text, nums, got, want)
		}
		// Splitting the numbers into a base and edits gives them back.
		k := min(int(cut), len(nums))
		out, err := applySemanticEdits(nums[:k], []semanticEdit{{Start: uint32(k), Data: nums[k:]}, {Start: 0, DeleteCount: uint32(k), Data: nums[:k]}}, len(nums))
		if err != nil || !slices.Equal(out, nums) {
			t.Fatalf("edits at %d: %v %v", k, out, err)
		}
	})
}

// FuzzSemanticAnswer checks that any answer decodes or fails, within the
// limit.
func FuzzSemanticAnswer(f *testing.F) {
	f.Add([]byte(`{"resultId":"1","data":[0,0,1,0,0]}`))
	f.Add([]byte(`{"edits":[{"start":0,"deleteCount":5,"data":[1,2,3,4,5]},{"start":10,"deleteCount":0}]}`))
	f.Add([]byte(`{"edits":[{"start":4294967295,"deleteCount":4294967295}]}`))
	base := []uint32{0, 0, 1, 0, 0, 0, 2, 1, 0, 0}
	f.Fuzz(func(t *testing.T, raw []byte) {
		for _, delta := range []bool{false, true} {
			_, data, err := semanticData(raw, delta, base, 4)
			if err == nil && (len(data)%5 != 0 || len(data) > 20) {
				t.Fatalf("%d numbers", len(data))
			}
		}
	})
}
