package grammars

import (
	"strings"
	"testing"
)

// Twenty thousand open brackets nest twenty thousand scopes. Tokens keep
// a bounded number of names, or the copies at each level take gigabytes.
func TestDeepNesting(t *testing.T) {
	g := Grammar("json")
	if g == nil {
		t.Fatal("no json grammar")
	}
	lines := g.Tokenize(strings.Repeat(strings.Repeat("[", 20)+"\n", 1000))
	last := lines[len(lines)-2]
	if n := len(last[len(last)-1].Scopes); n == 0 || n > 128 {
		t.Fatalf("innermost token has %d scopes", n)
	}
}
