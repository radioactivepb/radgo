package widget

import "testing"

// A snippet completed on a closed fold's first line shows all of its
// lines, as a paste of the same text does.
func TestSnippetOpensClosedFold(t *testing.T) {
	c, _, _ := newTestCode(t, "package x\n\nfunc a() {\n\tone()\n\ttwo()\n}\n\nfunc b() {\n\tthree()\n}\n")
	c.SetFoldRanges([]FoldRange{{Start: 2, End: 4}})
	c.Fold(2)
	p := c.buf.LineEnd(2)
	c.Select(p, p)
	c.InsertSnippet(p, p, codeSnip("if «1:cond» {\n\t«0:»\n}"))
	for ln := 3; ln <= 4; ln++ {
		if c.lineHidden(ln) {
			t.Errorf("line %d of the snippet is hidden in the closed fold", ln)
		}
	}
}
