package grammars

import (
	"slices"
	"strings"
	"testing"
)

// Issue #535: a 20 KB CSS line of "/*" took 2.5 s, as a lookahead read
// to the end of the line for every token. The line's step budget now
// cuts it off: the line ends in one plain token and the state carries
// over unchanged, where the whole line would leave a comment open.
func TestBudget535CSSComment(t *testing.T) {
	g := Grammar("css")
	line := strings.Repeat("/*", 10000)
	toks, st := g.TokenizeLine(line, nil)
	if st != nil {
		t.Errorf("state after the stopped line = %v, want nil (unchanged)", st.Scopes())
	}
	if len(toks) == 0 || toks[len(toks)-1].End != len(line) {
		t.Fatalf("tokens do not cover the line: %d tokens", len(toks))
	}
	if last := toks[len(toks)-1]; !slices.Equal(last.Scopes, []string{"source.css"}) {
		t.Errorf("last token scopes %v, want only source.css", last.Scopes)
	}
}
