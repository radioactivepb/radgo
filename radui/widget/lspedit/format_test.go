package lspedit

import (
	"encoding/json"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/net/lsp"
	"git.radon.win/radon/radgo/radui/widget"
)

// A formatter that answers with one edit for the whole text and changes
// every line, by indentation or line ends, leaves the caret on its line
// and closed folds closed.
func TestFormatWholeTextKeepsCaretAndFolds(t *testing.T) {
	indented := "def a():\n  x = 1\n  if x:\n    y = 2\n    z = 3\n  return x\n\ndef b():\n  return 2\n"
	gofmt := "package a\n\nfunc a() {\n\tx := 1\n\t_ = x\n}\n\nfunc b() {\n}\n"
	for _, tc := range []struct {
		name, src, formatted, caretAt string
		fold                          widget.FoldRange
	}{
		{"reindent", indented, strings.ReplaceAll(indented, "  ", "    "), "x = 1", widget.FoldRange{Start: 2, End: 4}},
		{"CRLF to LF", strings.ReplaceAll(gofmt, "\n", "\r\n"), gofmt, "x := 1", widget.FoldRange{Start: 7, End: 8}},
		{"LF to CRLF", gofmt, strings.ReplaceAll(gofmt, "\n", "\r\n"), "x := 1", widget.FoldRange{Start: 7, End: 8}},
		{"both", strings.ReplaceAll(gofmt, "\n", "\r\n"), strings.ReplaceAll(gofmt, "\t", "  "), "x := 1", widget.FoldRange{Start: 7, End: 8}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, ed, b, f := setup(t, tc.src)
			f.handle("textDocument/formatting", func(json.RawMessage) (any, error) {
				return []lsp.TextEdit{{Range: rng(0, 0, strings.Count(tc.src, "\n"), 0), NewText: tc.formatted}}, nil
			})
			// Once in front of the word, once at the end of its line.
			at := strings.Index(tc.src, tc.caretAt)
			end := at + strings.IndexAny(tc.src[at:], "\r\n")
			for _, off := range []int{at, end} {
				ed.SetText(tc.src)
				ed.SetFoldRanges([]widget.FoldRange{tc.fold})
				ed.Fold(tc.fold.Start)
				ed.Select(off, off)
				line := ed.Buffer().LineOf(off)
				b.format()
				until(t, h, "format", func() bool { return ed.Text() == tc.formatted })
				got, _ := ed.Selection()
				if l := ed.Buffer().LineOf(got); l != line {
					t.Errorf("caret was on line %d, now on line %d", line, l)
				}
				rest := tc.formatted[got:]
				if off == at && !strings.HasPrefix(rest, tc.caretAt) {
					t.Errorf("caret is before %q", rest[:min(len(rest), 8)])
				}
				if off == end && !strings.HasPrefix(rest, "\r") && !strings.HasPrefix(rest, "\n") {
					t.Errorf("caret left the end of the line: before %q", rest[:min(len(rest), 8)])
				}
				if folded := ed.Folded(); len(folded) != 1 || folded[0] != tc.fold.Start {
					t.Errorf("Folded() = %v, ranges %v", folded, ed.FoldRanges())
				}
			}
		})
	}
}
