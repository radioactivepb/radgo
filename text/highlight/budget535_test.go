package highlight

import (
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/text/buffer"
)

// budget535Table is a Go line of about n bytes, a table of numbers that
// ends by opening a block comment. The Go grammar's work on such a line
// grows faster than its length: 10 KB take more than
// DefaultMaxLineSteps.
func budget535Table(n int) string {
	var b strings.Builder
	b.WriteString("var t = [...]int{")
	for i := 0; b.Len() < n; i++ {
		b.WriteString(strconv.Itoa(i))
		b.WriteString(", ")
	}
	b.WriteString("} /* open")
	return b.String()
}

// Issue #535: the regex searches of one line share a step budget; past
// it the rest of the line is one token with the scopes open there and
// the state is left as it was.
func TestBudget535LineStepBudget(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	line := budget535Table(1000)

	full, fullSt, used := g.tokenizeLineSteps(line, nil, 0)
	if fullSt == nil || !slices.Contains(fullSt.Scopes(), "comment.block.go") {
		t.Fatalf("unbudgeted line does not leave a comment open: %v", fullSt)
	}
	toks, st, _ := g.tokenizeLineSteps(line, nil, used/2)
	if st != nil {
		t.Errorf("state after a stopped first line = %v, want nil (unchanged)", st.Scopes())
	}
	if len(toks) < 3 || len(toks) >= len(full) {
		t.Fatalf("%d tokens (unbudgeted %d): want the start tokenized and the rest cut", len(toks), len(full))
	}
	last := toks[len(toks)-1]
	if last.End != len(line) || !slices.Equal(last.Scopes, []string{"source.go"}) {
		t.Errorf("last token %d-%d %v, want one source.go token to the end of the line", last.Start, last.End, last.Scopes)
	}
	// The tokens before the cut are the unbudgeted ones.
	for i, tk := range toks[:len(toks)-1] {
		if tk.Start != full[i].Start || tk.End != full[i].End || !slices.Equal(tk.Scopes, full[i].Scopes) {
			t.Fatalf("token %d = %+v, unbudgeted %+v", i, tk, full[i])
		}
	}
	for i := 1; i < len(toks); i++ {
		if toks[i].Start != toks[i-1].End {
			t.Fatalf("gap between tokens %d and %d", i-1, i)
		}
	}
	// A budget the line fits in changes nothing.
	if toks, st, _ := g.tokenizeLineSteps(line, nil, used+1); len(toks) != len(full) || !st.Equal(fullSt) {
		t.Errorf("budget used+1: %d tokens, want %d, and the same state", len(toks), len(full))
	}

	// Inside a block comment the cut keeps the comment open, as an
	// over-long line does, and the rest of the line keeps its scopes.
	_, open := g.TokenizeLine("/*", nil)
	_, _, used = g.tokenizeLineSteps("*/ "+line, open, 0)
	toks, st, _ = g.tokenizeLineSteps("*/ "+line, open, used/2)
	if st != open {
		t.Errorf("stopped line after an open comment changed the state to %v", st.Scopes())
	}
	if last := toks[len(toks)-1]; slices.Contains(last.Scopes, "comment.block.go") {
		t.Errorf("rest of the line after the closed comment has scopes %v", last.Scopes)
	}
}

// TokenizeLine applies DefaultMaxLineSteps, and a Highlighter with a
// negative MaxLineLength does not.
func TestBudget535Default(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	line := budget535Table(10000)
	if len(line) > DefaultMaxLineLength {
		t.Fatalf("test line is %d bytes, over the length limit", len(line))
	}
	toks, st := g.TokenizeLine(line, nil)
	if st != nil || len(toks) < 10 || !slices.Equal(toks[len(toks)-1].Scopes, []string{"source.go"}) {
		t.Fatalf("TokenizeLine: %d tokens, state %v; want the line cut by the step budget", len(toks), st)
	}

	buf := buffer.New([]byte(line + "\nx"))
	h := NewHighlighter(g, buf)
	defer h.Close()
	h.MaxLineLength = -1
	got := h.Line(0)
	if last := got[len(got)-1]; !slices.Contains(last.Scopes, "comment.block.go") ||
		!slices.Contains(h.State(0).Scopes(), "comment.block.go") {
		t.Errorf("Highlighter with MaxLineLength -1: last token %v, state %v; want the whole line tokenized",
			last.Scopes, h.State(0).Scopes())
	}
}

// Ordinary lines stay far below the budget.
func TestBudget535OrdinaryLines(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	data, err := os.ReadFile("testdata/sample.go")
	if err != nil {
		t.Fatal(err)
	}
	var st *State
	most := 0
	for _, l := range strings.Split(string(data), "\n") {
		var n int
		_, st, n = g.tokenizeLineSteps(l, st, DefaultMaxLineSteps)
		most = max(most, n)
	}
	if most == 0 || most > DefaultMaxLineSteps/100 {
		t.Errorf("most steps on one line of sample.go = %d, want 0 < n <= %d", most, DefaultMaxLineSteps/100)
	}
}
