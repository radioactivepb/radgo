package lspedit

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// TestSnippetVarCut: a line or word too long for a snippet's variable is cut
// between characters, not inside one.
func TestSnippetVarCut(t *testing.T) {
	a := strings.Repeat("a", maxSnippetVar-1)
	// The é of the first line starts at the last byte taken, that of the
	// second just after the limit.
	_, ed, b, _ := viewSetup(t, a+"étail\n"+a+"bétail\n", nil, &Options{NoFolding: true}, nil)
	for line, want := range []string{a, a + "b"} {
		vars := b.snippetVars(ed.Buffer().LineStart(line))
		for _, name := range []string{"TM_CURRENT_LINE", "TM_CURRENT_WORD"} {
			if got, _ := vars(name); got != want {
				t.Errorf("line %d, %s: valid UTF-8 %v, %d bytes, want %d", line, name, utf8.ValidString(got), len(got), len(want))
			}
		}
	}
}
