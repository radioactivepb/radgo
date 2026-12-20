package highlight

import (
	"strings"
	"testing"

	"git.radon.win/radon/radlib-go/v2/text/buffer"
)

// TestMaxLineLengthNegativeUnlimited is issue #108 (DECISIONS.md,
// 2026-12-09): zero MaxLineLength means DefaultMaxLineLength, and a
// negative value means no limit, so a line longer than the default is
// tokenized.
func TestMaxLineLengthNegativeUnlimited(t *testing.T) {
	reg := testRegistry(t)
	g, _ := reg.Grammar("source.go")
	line := strings.Repeat("x := 1; ", DefaultMaxLineLength/8+1)
	for _, tc := range []struct {
		max       int
		tokenized bool
	}{{0, false}, {-1, true}} {
		h := NewHighlighter(g, buffer.NewString(line))
		h.MaxLineLength = tc.max
		if got := len(h.Line(0)) > 1; got != tc.tokenized {
			t.Errorf("MaxLineLength %d: line of %d bytes tokenized = %v, want %v", tc.max, len(line), got, tc.tokenized)
		}
	}
}
