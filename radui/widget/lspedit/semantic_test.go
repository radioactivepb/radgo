package lspedit

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radlib/text/highlight/grammars"
	"git.radon.win/radon/radgo/radlib/text/highlight/themes"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/syntax"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

func semCaps(provider string) string {
	return `{"textDocumentSync": {"openClose": true, "change": 2}, "semanticTokensProvider": {
 "legend": {"tokenTypes": ["type", "function", "variable", "keyword"], "tokenModifiers": ["readonly"]}, ` + provider + `}}`
}

// semStyle colours each type its own way.
func semStyle(typ string, mods []string) widget.TextStyle {
	return widget.TextStyle{Color: gfx.RGB(uint8(typ[0]), uint8(len(mods)), 0)}
}

// semSetup shows an editor with text, bound to a server with caps. on
// sets the server's answers before the binding asks.
func semSetup(t *testing.T, text, provider string, copt *lsp.Options, opt *Options, on func(f *fake)) (*widgettest.Harness, *widget.CodeEditor, *Binding, *fake) {
	t.Helper()
	ed := widget.NewCodeEditor()
	ed.SetText(text)
	h := widgettest.New(t, ed, nil)
	ed.Focus()
	h.Frame()
	c, f := newFakeConn(t, copt, semCaps(provider), nil)
	on(f)
	b, err := Attach(h.Root(), ed, c, testURI, "go", opt)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(b.Detach)
	return h, ed, b, f
}

// shownTokens lists the editor's tokens as "text:type+modifiers".
func shownTokens(b *Binding) string {
	var out []string
	text := b.ed.Text()
	for _, k := range b.ed.Tokens() {
		kind := b.sem.kinds[k.Kind]
		out = append(out, strings.Join(append([]string{text[k.Start:k.End] + ":" + kind.typ}, kind.mods...), "+"))
	}
	return strings.Join(out, " ")
}

// count returns how many requests of method the server has had.
func (f *fake) count(method string) int {
	n := 0
	for _, m := range f.methods() {
		if m == method {
			n++
		}
	}
	return n
}

const (
	semFull  = "textDocument/semanticTokens/full"
	semDelta = "textDocument/semanticTokens/full/delta"
	semRange = "textDocument/semanticTokens/range"
)

// waitTokens waits until the editor shows want.
func waitTokens(t *testing.T, h *widgettest.Harness, b *Binding, want string) {
	t.Helper()
	got := ""
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		h.Frame()
		if got = shownTokens(b); got == want {
			return
		}
	}
	t.Fatalf("tokens %q, want %q", got, want)
}

// TestSemanticTokens follows one document: the first answer, typing, whose
// colours stay before the server answers, a delta, a refresh and Detach.
func TestSemanticTokens(t *testing.T) {
	h, ed, b, f := semSetup(t, "func foo(x int)\n", `"full": {"delta": true}`, nil, &Options{SemanticStyle: semStyle}, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			return map[string]any{"resultId": "1", "data": []int{0, 5, 3, 1, 0, 0, 4, 1, 2, 1}}, nil
		})
	})
	waitTokens(t, h, b, "foo:function x:variable+readonly")
	f.handle(semDelta, func(p json.RawMessage) (any, error) {
		if !strings.Contains(string(p), `"previousResultId":"1"`) {
			return nil, fmt.Errorf("params %s", p)
		}
		return map[string]any{"resultId": "2", "edits": []any{map[string]any{"start": 2, "deleteCount": 1, "data": []int{5}},
			map[string]any{"start": 6, "deleteCount": 1, "data": []int{6}}}}, nil
	})
	// Two letters typed on the name: they have its colour at once, and
	// nothing is asked while the user types.
	ed.Select(8, 8)
	h.Type("d")
	h.Advance(200 * time.Millisecond)
	h.Type("s")
	if got := shownTokens(b); got != "foods:function x:variable+readonly" {
		t.Errorf("while typing: %q", got)
	}
	h.Advance(200 * time.Millisecond)
	if n := f.count(semDelta); n != 0 {
		t.Errorf("%d asks while typing", n)
	}
	h.Advance(100 * time.Millisecond)
	until(t, h, "the delta", func() bool { return b.sem.prev != nil && f.count(semDelta) == 1 && !b.sem.busy })
	waitTokens(t, h, b, "foods:function x:variable+readonly")
	// The server has more to say.
	f.handle(semDelta, func(json.RawMessage) (any, error) {
		return map[string]any{"resultId": "3", "data": []int{0, 5, 5, 0, 0}}, nil
	})
	if err := f.conn.Call(t.Context(), "workspace/semanticTokens/refresh", nil, nil); err != nil {
		t.Fatal(err)
	}
	until(t, h, "the refresh", func() bool { return b.sem.timer != nil })
	h.Advance(300 * time.Millisecond)
	waitTokens(t, h, b, "foods:type")
	b.Detach()
	if ed.Tokens() != nil || ed.OnScroll != nil {
		t.Error("the tokens or the scroll hook stay after Detach")
	}
	ed.Replace(0, 0, "x")
	h.Advance(time.Second)
}

// TestSemanticTokensLateAnswer types while the server works: its answer is
// about the older text and must move to the current one, letters typed on
// a name included, and the server gets one request at a time.
func TestSemanticTokensLateAnswer(t *testing.T) {
	gate := make(chan struct{})
	asked := make(chan struct{}, 8)
	h, ed, b, f := semSetup(t, "a foo b\n", `"full": true`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			asked <- struct{}{}
			<-gate
			return map[string]any{"data": []int{0, 0, 1, 0, 0, 0, 2, 3, 1, 0, 0, 4, 1, 2, 0}}, nil
		})
	})
	<-asked
	ed.Select(5, 5)
	h.Type("d(")
	ed.Select(0, 0)
	h.Type("\n")
	h.Advance(300 * time.Millisecond) // the time to ask, but one ask waits
	h.Advance(300 * time.Millisecond)
	if n := f.count(semFull); n != 1 {
		t.Errorf("%d requests at once", n)
	}
	gate <- struct{}{}
	waitTokens(t, h, b, "a:type food:function b:variable")
	select {
	case <-asked: // for the text as it is now
	case <-time.After(5 * time.Second):
		t.Fatal("no request for the newer text")
	}
	// A line break in a name, and a name that went.
	ed.Replace(4, 4, "\n")
	ed.Replace(1, 2, "")
	gate <- struct{}{}
	f.handle(semFull, func(json.RawMessage) (any, error) { return nil, nil })
	h.Advance(300 * time.Millisecond)
	waitTokens(t, h, b, "")
}

// TestSemanticTokensRanged uses a server that gives the tokens of a range
// only, and scrolls.
func TestSemanticTokensRanged(t *testing.T) {
	const lines = 3000
	ranges := make(chan lsp.Range, 16)
	h, ed, b, f := semSetup(t, strings.Repeat("ab\n", lines), `"range": true`, nil, nil, func(f *fake) {
		f.handle(semRange, func(p json.RawMessage) (any, error) {
			var x struct{ Range lsp.Range }
			json.Unmarshal(p, &x)
			ranges <- x.Range
			var data []uint32
			for ln := x.Range.Start.Line; ln <= x.Range.End.Line; ln++ {
				d := uint32(1)
				if len(data) == 0 {
					d = ln
				}
				data = append(data, d, 0, 2, 0, 0)
			}
			return map[string]any{"data": data}, nil
		})
	})
	lineOf := func(k widget.CodeToken) int { return k.Start / 3 }
	until(t, h, "the first lines", func() bool { return len(ed.Tokens()) > 0 })
	n := len(ed.Tokens())
	if r := <-ranges; r.Start.Line != 0 || n < 200 || n > 400 || int(r.End.Line) != n-1 {
		t.Fatalf("%d tokens for %+v", n, r)
	}
	// A small scroll stays in what is there; a long one asks, and the
	// first lines keep their tokens.
	ed.ScrollTo(gfx.Point{Y: 3 * ed.LineHeight()})
	h.Advance(300 * time.Millisecond)
	if len(ranges) != 0 {
		t.Error("asked for lines that have tokens")
	}
	ed.ScrollTo(gfx.Point{Y: 2000 * ed.LineHeight()})
	h.Advance(300 * time.Millisecond)
	until(t, h, "the lines in view", func() bool { return len(ed.Tokens()) > n })
	toks := ed.Tokens()
	if !slices.IsSortedFunc(toks, func(a, b widget.CodeToken) int { return a.Start - b.Start }) || lineOf(toks[0]) != 0 || lineOf(toks[n]) > 2000 || lineOf(toks[len(toks)-1]) < 2010 {
		t.Errorf("tokens from line %d, then %d to %d", lineOf(toks[0]), lineOf(toks[n]), lineOf(toks[len(toks)-1]))
	}
	<-ranges
	// An edit asks again for the lines in view, which are now one line
	// further up in the text: the line that left the range keeps its
	// token.
	ed.Replace(0, 0, "\n")
	h.Advance(300 * time.Millisecond)
	until(t, h, "an ask after the edit", func() bool { return len(ranges) == 1 })
	until(t, h, "its answer", func() bool { return !b.sem.busy })
	if len(ed.Tokens()) != len(toks)+1 {
		t.Errorf("%d tokens after the edit, %d before", len(ed.Tokens()), len(toks))
	}
	if f.count(semFull) != 0 {
		t.Error("asked for the whole")
	}
}

// TestSemanticTokensTooMany: a document with more tokens than the limit is
// asked about a view at a time, or not at all.
func TestSemanticTokensTooMany(t *testing.T) {
	many := func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			return map[string]any{"resultId": "1", "data": []int{0, 0, 1, 0, 0, 0, 1, 1, 0, 0, 0, 1, 1, 0, 0}}, nil
		})
		f.handle(semRange, func(json.RawMessage) (any, error) {
			return map[string]any{"data": []int{0, 0, 3, 1, 0}}, nil
		})
	}
	opt := &lsp.Options{MaxSemanticTokens: 2}
	h, ed, b, f := semSetup(t, "abc\n", `"range": true, "full": {"delta": true}`, opt, nil, many)
	waitTokens(t, h, b, "abc:function")
	ed.Replace(0, 0, " ")
	h.Advance(300 * time.Millisecond)
	until(t, h, "the next range", func() bool { return f.count(semRange) == 2 })
	if n := f.count(semFull); n != 1 {
		t.Errorf("asked %d times for the whole", n)
	}
	h, ed, b, f = semSetup(t, "abc\n", `"full": true`, opt, nil, many)
	until(t, h, "the answer", func() bool { return !b.sem.busy })
	ed.Replace(0, 0, " ")
	h.Advance(time.Second)
	if n := f.count(semFull); n != 1 || ed.Tokens() != nil {
		t.Errorf("asked %d times, tokens %v", n, ed.Tokens())
	}
	// It is asked again once it is smaller.
	f.handle(semFull, func(json.RawMessage) (any, error) { return map[string]any{"data": []int{0, 0, 2, 0, 0}}, nil })
	ed.Replace(0, 2, "")
	h.Advance(300 * time.Millisecond)
	waitTokens(t, h, b, "bc:type")
}

// TestSemanticTokensWholeRefused: gopls refuses the whole of a file of more
// than 100,000 bytes with an error of its own, but answers for ranges.
func TestSemanticTokensWholeRefused(t *testing.T) {
	refuse := true
	h, ed, b, f := semSetup(t, strings.Repeat("ab\n", 3000), `"range": true, "full": true`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			if refuse {
				return nil, &jsonrpc.Error{Code: 0, Message: "semantic tokens: range too large"}
			}
			return map[string]any{"data": []int{0, 0, 2, 1, 0}}, nil
		})
		f.handle(semRange, func(p json.RawMessage) (any, error) {
			var x struct{ Range lsp.Range }
			json.Unmarshal(p, &x)
			return map[string]any{"data": []uint32{x.Range.Start.Line, 0, 2, 0, 0}}, nil
		})
	})
	waitTokens(t, h, b, "ab:type")
	for n := range semRetries {
		until(t, h, "the answer", func() bool { return !b.sem.busy && f.count(semFull) == n+1 })
		h.Advance(semRetryDelay + 100*time.Millisecond)
	}
	until(t, h, "the range", func() bool { return b.sem.mode == semView && !b.sem.busy })
	ed.ScrollTo(gfx.Point{Y: 2000 * ed.LineHeight()})
	h.Advance(300 * time.Millisecond)
	waitTokens(t, h, b, "ab:type ab:type")
	if n := f.count(semFull); n != 1+semRetries {
		t.Errorf("asked %d times for the whole", n)
	}
	// The server may know more after a refresh. When it does not, one
	// refusal is enough.
	refresh := func() {
		if err := f.conn.Call(t.Context(), "workspace/semanticTokens/refresh", nil, nil); err != nil {
			t.Fatal(err)
		}
		until(t, h, "the refresh", func() bool { return b.sem.timer != nil })
		h.Advance(300 * time.Millisecond)
	}
	n := f.count(semRange)
	refresh()
	until(t, h, "the range again", func() bool { return b.sem.mode == semView && !b.sem.busy && f.count(semRange) == n+1 })
	refuse = false
	refresh()
	waitTokens(t, h, b, "ab:function")
}

// TestSemanticTokensShrinksMeanwhile: the text gets small again while the
// server works on a version with too many tokens.
func TestSemanticTokensShrinksMeanwhile(t *testing.T) {
	gate := make(chan struct{}, 1)
	h, ed, b, f := semSetup(t, "abc abc abc\n", `"full": true`, &lsp.Options{MaxSemanticTokens: 2}, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			<-gate
			return map[string]any{"data": []int{0, 0, 3, 0, 0, 0, 4, 3, 0, 0, 0, 4, 3, 0, 0}}, nil
		})
	})
	until(t, h, "the ask", func() bool { return f.count(semFull) == 1 })
	ed.Replace(3, 11, "")
	f.handle(semFull, func(json.RawMessage) (any, error) { return map[string]any{"data": []int{0, 0, 3, 0, 0}}, nil })
	gate <- struct{}{}
	h.Advance(300 * time.Millisecond)
	waitTokens(t, h, b, "abc:type")
}

// TestSemanticTokensSlowWhole: a server that takes too long for the whole
// is asked for the lines in view, and a small deletion does not change
// that.
func TestSemanticTokensSlowWhole(t *testing.T) {
	gate := make(chan struct{})
	h, ed, b, f := semSetup(t, strings.Repeat("ab\n", 100), `"range": true, "full": true`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) { <-gate; return nil, nil })
		f.handle(semRange, func(json.RawMessage) (any, error) { return map[string]any{"data": []int{0, 0, 2, 0, 0}}, nil })
	})
	h.Advance(semPatience + time.Second)
	ed.Replace(3, 4, "")
	h.Advance(300 * time.Millisecond)
	until(t, h, "the ask for the lines in view", func() bool { return b.sem.mode == semView })
	close(gate) // the fake answers one request at a time
	waitTokens(t, h, b, "ab:type")
	ed.Replace(3, 4, "")
	h.Advance(300 * time.Millisecond)
	until(t, h, "the next range", func() bool { return !b.sem.busy && f.count(semRange) == 2 })
	if n := f.count(semFull); b.sem.mode != semView || n != 1 {
		t.Errorf("asked for the whole %d times", n)
	}
}

// TestSemanticTokensNoAnswer: a request that never gets its answer is
// cancelled and made again once the text has changed and it has waited
// long, each time longer.
func TestSemanticTokensNoAnswer(t *testing.T) {
	h, ed, b, _ := semSetup(t, "ab\n", `"full": true`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) { <-t.Context().Done(); return nil, nil })
	})
	h.Advance(semPatience + time.Second)
	if !b.sem.busy || b.sem.lost != 0 {
		t.Fatal("gave up on a request for the text as it is")
	}
	for i := range 2 {
		ed.Replace(0, 0, "x")
		h.Advance(300 * time.Millisecond)
		until(t, h, "a new request", func() bool { return b.sem.busy && !b.sem.slow && b.sem.lost == i+1 })
		h.Advance(semPatience<<(i+1) - time.Second)
		if b.sem.slow {
			t.Fatalf("request %d was slow too soon", i+2)
		}
		h.Advance(2 * time.Second)
		if !b.sem.slow {
			t.Fatalf("request %d is not slow yet", i+2)
		}
	}
}

// TestSemanticTokensDetachPaint checks that the colours go from the screen
// too.
func TestSemanticTokensDetachPaint(t *testing.T) {
	h, ed, b, _ := semSetup(t, "abc\n", `"full": true`, nil, &Options{SemanticStyle: semStyle}, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) { return map[string]any{"data": []int{0, 0, 3, 0, 0}}, nil })
	})
	red := func() int {
		h.Frame()
		img, r, n := h.Image(), ed.OffsetRect(0), 0
		for y := int(r.Y); y < int(r.Y+r.H); y++ {
			for x := int(r.X) + 3; x < int(r.X+3*r.W); x++ {
				if c := img.RGBAAt(x, y); int(c.R) > int(c.G)+40 {
					n++
				}
			}
		}
		return n
	}
	waitTokens(t, h, b, "abc:type")
	if red() == 0 {
		t.Fatal("the token is not painted")
	}
	b.Detach()
	if n := red(); n != 0 {
		t.Errorf("%d coloured pixels after Detach", n)
	}
}

// TestSemanticTokensBigFile asks for the lines in view first.
func TestSemanticTokensBigFile(t *testing.T) {
	gate := make(chan struct{})
	h, _, b, f := semSetup(t, strings.Repeat("ab\n", semBigFile), `"range": true, "full": true`, nil, nil, func(f *fake) {
		f.handle(semRange, func(json.RawMessage) (any, error) { return map[string]any{"data": []int{0, 0, 2, 0, 0}}, nil })
		f.handle(semFull, func(json.RawMessage) (any, error) {
			<-gate
			return map[string]any{"data": []int{0, 0, 2, 1, 0, 1, 0, 2, 1, 0}}, nil
		})
	})
	waitTokens(t, h, b, "ab:type")
	close(gate)
	waitTokens(t, h, b, "ab:function ab:function")
	if n := f.count(semRange); n != 1 {
		t.Errorf("%d range requests", n)
	}
}

// TestSemanticTokensErrors: a delta that fails is followed by a request for
// the whole, and a server that only fails is left alone after a few asks.
func TestSemanticTokensErrors(t *testing.T) {
	h, ed, b, f := semSetup(t, "abc\n", `"full": {"delta": true}`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			return map[string]any{"resultId": "1", "data": []int{0, 0, 3, 0, 0}}, nil
		})
		f.handle(semDelta, func(json.RawMessage) (any, error) {
			return map[string]any{"edits": []any{map[string]any{"start": 99, "deleteCount": 1}}}, nil
		})
	})
	waitTokens(t, h, b, "abc:type")
	ed.Replace(0, 0, "x")
	h.Advance(300 * time.Millisecond)
	until(t, h, "the bad delta", func() bool { return f.count(semDelta) == 1 && !b.sem.busy })
	if got := shownTokens(b); got != "xabc:type" {
		t.Errorf("after the bad delta: %q", got)
	}
	h.Advance(semRetryDelay + 100*time.Millisecond)
	waitTokens(t, h, b, "xab:type")
	if n := f.count(semFull); n != 2 {
		t.Errorf("%d requests for the whole", n)
	}
	h, _, b, f = semSetup(t, "abc\n", `"full": true`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			return nil, &jsonrpc.Error{Code: -32801, Message: "content modified"}
		})
	})
	for range 10 {
		until(t, h, "an answer", func() bool { return !b.sem.busy && f.count(semFull) > 0 })
		h.Advance(semRetryDelay + 100*time.Millisecond)
	}
	if n := f.count(semFull); n != 1+semRetries {
		t.Errorf("asked %d times", n)
	}
}

func TestSemanticTokensOff(t *testing.T) {
	h, ed, _, f := semSetup(t, "abc\n", `"full": true`, nil, &Options{NoSemanticTokens: true}, func(*fake) {})
	ed.Replace(0, 0, "x")
	h.Advance(time.Second)
	if n := f.count(semFull); n != 0 {
		t.Errorf("asked %d times", n)
	}
}

// TestSemanticLook checks the default looks: the highlighter's theme, also
// after it changes, and nothing for what the highlighter does as well.
func TestSemanticLook(t *testing.T) {
	h, ed, b, _ := semSetup(t, "x y if\n", `"full": true`, nil, nil, func(f *fake) {
		f.handle(semFull, func(json.RawMessage) (any, error) {
			return map[string]any{"data": []int{0, 0, 1, 2, 1, 0, 2, 1, 1, 0, 0, 2, 2, 3, 0}}, nil
		})
	})
	waitTokens(t, h, b, "x:variable+readonly y:function if:keyword")
	look := func() string {
		var out []string
		for i := range b.sem.kinds {
			c := b.semLook(i).Color
			out = append(out, fmt.Sprintf("%02x%02x%02x", c.R, c.G, c.B))
		}
		return strings.Join(out, " ")
	}
	light := "0070c1 795e26 af00db"
	if got := look(); got != light {
		t.Errorf("no styler: %s, want %s", got, light)
	}
	hl := syntax.New(grammars.ForFile("a.go", ""), themes.DarkPlus())
	ed.SetStyler(hl)
	if got, want := look(), "4fc1ff dcdcaa 000000"; got != want {
		t.Errorf("Dark+: %s, want %s", got, want)
	}
	hl.SetTheme(themes.LightPlus())
	if got, want := look(), "0070c1 795e26 000000"; got != want {
		t.Errorf("Light+: %s, want %s", got, want)
	}
	if st := ThemeStyle(themes.DarkPlus())("nonsense", []string{"readonly"}); st != (widget.TextStyle{}) {
		t.Errorf("an unknown type: %+v", st)
	}
}
