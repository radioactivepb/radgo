package css

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// TestDeepNesting checks that deeply nested input parses in linear time:
// from n/8 to n levels the time may grow at most as n^1.6 (see
// testutil.CheckGrowth), so a slow or busy machine does not fail it.
func TestDeepNesting(t *testing.T) {
	for _, c := range []struct {
		name, unit, prefix string
		n                  int
	}{
		{"parens", "(", "", 100000},
		{"blocks", "a{", "", 100000},
		{"functions", "f(", "", 100000},
		{"declarations", "b{c:d;", "a{", 50000},
		{"at-rules", "@m{", "", 50000},
	} {
		t.Run(c.name, func(t *testing.T) {
			if testutil.RaceEnabled || testing.Short() {
				t.Skip("growth timing is skipped under -race and -short")
			}
			testutil.CheckGrowth(t, c.n/8, c.n, 1.6, func(n int) func() {
				s := c.prefix + strings.Repeat(c.unit, n)
				return func() {
					ParseStylesheet(s)
					_ = Serialize(ParseComponentValues(s))
				}
			})
		})
	}
}

// TestLinearBlocks checks that the parse time of long runs of blocks and
// declarations grows linearly: from 10000 to 80000 repeats it may grow at
// most as n^1.6 (8x expected, 28x allowed, 64x for quadratic code; see
// testutil.CheckGrowth). It measures growth, not time, so a slow or busy
// machine does not fail it.
func TestLinearBlocks(t *testing.T) {
	for _, unit := range []struct{ prefix, rep string }{
		{"a{", "x y{}"},
		{"a{", "a:b{} "},
		{"a{", "x y "},
		{"a{", "--a:{} "},
		{"", "a:b{} "},
	} {
		t.Run(unit.prefix+unit.rep, func(t *testing.T) {
			if testutil.RaceEnabled || testing.Short() {
				t.Skip("growth timing is skipped under -race and -short")
			}
			testutil.CheckGrowth(t, 10000, 80000, 1.6, func(n int) func() {
				s := unit.prefix + strings.Repeat(unit.rep, n)
				return func() {
					ParseStylesheet(s)
					ParseBlockContents(s)
					ParseDeclarations(s)
				}
			})
		})
	}
}
