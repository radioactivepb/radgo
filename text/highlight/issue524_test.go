package highlight

import (
	"bytes"
	"html"
	"slices"
	"strings"
	"testing"
)

// Issue #524: Tokenize, TokenizeLine and WriteHTML tokenized a line of
// any length, in time quadratic in the length (200 KB of minified
// JavaScript on one line: 30 s). Only the Highlighter had the
// DefaultMaxLineLength cap. Now a longer line is one token with the
// scopes open at its start, and the state does not change.
func TestIssue524LongLineIsOneToken(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	long := strings.Repeat("a < b; ", DefaultMaxLineLength/7+1)

	toks, st := g.TokenizeLine(long, nil)
	if len(toks) != 1 || toks[0].Start != 0 || toks[0].End != len(long) ||
		!slices.Equal(toks[0].Scopes, []string{"source.go"}) || st != nil {
		t.Errorf("first line over the limit: %d tokens, first %+v, state %v; want one source.go token and a nil state",
			len(toks), toks[:min(len(toks), 1)], st)
	}
	// A line of exactly the limit is still tokenized.
	if toks, _ := g.TokenizeLine(long[:DefaultMaxLineLength], nil); len(toks) < 2 {
		t.Errorf("line of DefaultMaxLineLength bytes: %d tokens, want it tokenized", len(toks))
	}
	// Inside a block comment the long line keeps the comment's scopes and
	// the comment stays open after it.
	_, open := g.TokenizeLine("/*", nil)
	toks, st = g.TokenizeLine(long, open)
	if len(toks) != 1 || !slices.Contains(toks[0].Scopes, "comment.block.go") || st != open {
		t.Errorf("long line in a comment: %d tokens, scopes %v, state kept = %v", len(toks), toks[0].Scopes, st == open)
	}
	if toks, _ := g.TokenizeLine("*/ x", st); len(toks) < 2 || slices.Contains(toks[len(toks)-1].Scopes, "comment.block.go") {
		t.Errorf("line after the long one did not close the comment: %+v", toks)
	}

	lines := g.Tokenize("x := 1\n" + long + "\r\ny := 2")
	if len(lines) != 3 || len(lines[0]) < 2 || len(lines[1]) != 1 || lines[1][0].End != len(long) || len(lines[2]) < 2 {
		t.Errorf("Tokenize: %d lines; want the long line as one token and its neighbours tokenized", len(lines))
	}

	var b bytes.Buffer
	th := testTheme(t, "dark-plus.json")
	if err := WriteHTML(&b, g, th, "x := 1\n"+long+"\ny := 2"); err != nil {
		t.Fatal(err)
	}
	// One style for the whole line: its text is not cut by <span> tags.
	if !strings.Contains(b.String(), html.EscapeString(long)) {
		t.Error("WriteHTML split the long line into styled spans")
	}
	if !strings.Contains(b.String(), "<span") {
		t.Error("WriteHTML did not style the short lines")
	}
}
