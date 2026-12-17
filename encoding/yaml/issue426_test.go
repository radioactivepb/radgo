package yaml

import (
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// Issue #426: while a plain scalar continued over a line break, every tab
// left of the scalar's indentation started a lookahead over all the
// blanks after it, so a line of n tabs was scanned n times. The lookahead
// now runs once per line.
func TestIssue426PlainScalarTabLine(t *testing.T) {
	testutil.CheckGrowth(t, 5000, 40000, 1.6, func(n int) func() {
		in := []byte(strings.Repeat(" ", n) + "a: b\n" + strings.Repeat("\t", n) + "\n")
		return func() {
			var v any
			if err := Unmarshal(in, &v); err != nil {
				t.Fatal(err)
			}
		}
	})
}

// The rule the lookahead enforces is unchanged: a tab in the indentation
// is an error when content follows it on the line, wherever the tab is.
func TestIssue426TabIndentStillRefused(t *testing.T) {
	for _, in := range []string{
		"  a: b\n\tc\n",
		"    a: b\n\t\t\tc\n",
		"    a: b\n \t \tc\n",
		"    a: b\n\t\n\t\t\n\t\tc\n",
	} {
		var v any
		if err := Unmarshal([]byte(in), &v); err == nil {
			t.Errorf("%q: no error, got %v", in, v)
		}
	}
	for _, in := range []string{
		"    a: b\n\t\t\n",
		"    a: b\n\t \t# c\n",
		"    a: b\n\t\n\t\t\n",
	} {
		var v any
		if err := Unmarshal([]byte(in), &v); err != nil {
			t.Errorf("%q: %v", in, err)
		}
	}
}
