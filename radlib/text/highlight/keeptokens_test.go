package highlight

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/text/buffer"
)

// Only some lines' tokens are kept. Those of the others are made again and
// are right, after edits too, and asking for them doesn't undo what is done.
func TestHighlighterKeepsFewTokens(t *testing.T) {
	g, _ := testRegistry(t).Grammar("source.json")
	var s strings.Builder
	const n = 3 * keptTokens
	for i := range n {
		fmt.Fprintf(&s, "[\"a%d\", %d,\n", i%7, i)
	}
	buf := buffer.NewString(s.String())
	h := NewHighlighter(g, buf)
	h.Line(buf.LineCount() - 1)
	check := func(what string) {
		t.Helper()
		fresh := NewHighlighter(g, buf)
		for _, i := range []int{0, 1, 99, 100, 101, 102, keptTokens, n - 3, n - 1, buf.LineCount() - 1, 5} {
			if got, want := h.Line(i), fresh.Line(i); !reflect.DeepEqual(got, want) {
				t.Errorf("%s: line %d has tokens %v, want %v", what, i, got, want)
			}
		}
		if len(h.toks) > keptTokens {
			t.Errorf("%s: the tokens of %d lines are kept", what, len(h.toks))
		}
	}
	check("at first")
	work := h.work
	for i := range 200 {
		h.Line(i)
	}
	if h.work != work {
		t.Error("asking for old lines tokenized the text again")
	}
	buf.InsertString(buf.LineStart(100), "{\"k\":\n1},\n")
	check("after lines came")
	buf.Delete(buf.LineStart(100), buf.LineStart(102)-buf.LineStart(100))
	check("after lines went")
	buf.InsertString(buf.LineStart(50)+1, "\"")
	check("after an edit in a line")
}
