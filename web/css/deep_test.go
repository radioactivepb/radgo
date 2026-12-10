package css

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radlib-go/internal/testutil"
)

func TestDeepNesting(t *testing.T) {
	for _, s := range []string{
		strings.Repeat("(", 200000),
		strings.Repeat("a{", 200000),
		strings.Repeat("f(", 200000),
		"a{" + strings.Repeat("b{c:d;", 100000),
		strings.Repeat("@m{", 100000),
	} {
		start := time.Now()
		rules := ParseStylesheet(s)
		_ = rules
		vs := ParseComponentValues(s)
		_ = Serialize(vs)
		if d := time.Since(start); d > testutil.Scale(5*time.Second) {
			t.Errorf("%q...: %v", s[:4], d)
		}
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
