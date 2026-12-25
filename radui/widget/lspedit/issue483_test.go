package lspedit

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/net/jsonrpc"
	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// lineTokens answers a range of the semantic tokens with a token on each
// line of it, in a text whose every line is "ab".
func lineTokens(p json.RawMessage) (any, error) {
	var x struct{ Range lsp.Range }
	json.Unmarshal(p, &x)
	var data []uint32
	for ln := x.Range.Start.Line; ln <= x.Range.End.Line; ln++ {
		d := uint32(1)
		if len(data) == 0 {
			d = ln
		}
		data = append(data, d, 0, 2, 0, 0)
	}
	return map[string]any{"data": data}, nil
}

// TestLinesInViewWithoutScroll: a taller window brings lines into view
// without a scroll, and they get their colours too (#483), with a server
// that answers for ranges only, or that refuses the whole of a large file.
func TestLinesInViewWithoutScroll(t *testing.T) {
	for _, provider := range []string{`"range": true`, `"range": true, "full": true`} {
		h, ed, b, f := semSetup(t, strings.Repeat("ab\n", 3000), provider, nil, nil, func(f *fake) {
			f.handle(semFull, func(json.RawMessage) (any, error) {
				return nil, &jsonrpc.Error{Code: 0, Message: "semantic tokens: range too large"}
			})
			f.handle(semRange, lineTokens)
		})
		if strings.Contains(provider, "full") {
			for n := range semRetries {
				until(t, h, "the answer", func() bool { return !b.sem.busy && f.count(semFull) == n+1 })
				h.Advance(semRetryDelay + 100*time.Millisecond)
			}
		}
		until(t, h, "the first lines", func() bool { return b.sem.mode == semView && !b.sem.busy && len(ed.Tokens()) > 0 })
		h.Advance(semDelay)
		scrolls := 0
		ed.OnScroll = func(p gfx.Point) { scrolls++; b.scrolled(p) }
		asks := f.count(semRange)

		h.Resize(600, 12000)
		last := int(12000/ed.LineHeight()) - 1
		h.Advance(semScrollDelay + semScrollDelay/10)
		until(t, h, provider+": colours for the lines a taller window shows", func() bool {
			toks := ed.Tokens()
			return len(toks) > 0 && toks[len(toks)-1].Start/3 >= last
		})
		if n := f.count(semRange); n != asks+1 {
			t.Errorf("%s: %d asks for the taller view, want 1", provider, n-asks)
		}
		if scrolls != 0 || ed.Offset() != (gfx.Point{}) {
			t.Errorf("%s: a resize counted as %d scrolls, offset %v", provider, scrolls, ed.Offset())
		}
		b.Detach()
	}
}

// TestLinesInViewScrollHook: the program's own OnScroll is called as
// before, and Detach puts it back.
func TestLinesInViewScrollHook(t *testing.T) {
	ed, scrolls := widget.NewCodeEditor(), 0
	ed.SetText(strings.Repeat("ab\n", 500))
	ed.OnScroll = func(gfx.Point) { scrolls++ }
	h := widgettest.New(t, ed, nil)
	c, _ := newFakeConn(t, nil, semCaps(`"range": true`), nil)
	b, err := Attach(h.Root(), ed, c, testURI, "go", nil)
	if err != nil {
		t.Fatal(err)
	}
	h.Resize(600, 2000)
	if scrolls != 0 {
		t.Errorf("OnScroll called %d times by a resize", scrolls)
	}
	ed.ScrollTo(gfx.Point{Y: 100 * ed.LineHeight()})
	if scrolls != 1 {
		t.Errorf("OnScroll called %d times by a scroll, want 1", scrolls)
	}
	b.Detach()
	ed.ScrollTo(gfx.Point{})
	if scrolls != 2 {
		t.Errorf("OnScroll called %d times after Detach, want 2", scrolls)
	}
}
