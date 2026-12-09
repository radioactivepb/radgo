package css

import (
	"strings"
	"testing"
	"time"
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
		if d := time.Since(start); d > 5*time.Second*raceTimeScale {
			t.Errorf("%q...: %v", s[:4], d)
		}
	}
}

func TestLinearBlocks(t *testing.T) {
	// Three seconds without -race (about 1 s measured); raceTimeScale times
	// that under -race, which slows these cases about 3-5x.
	limit := 3 * time.Second * raceTimeScale
	for _, s := range []string{
		"a{" + strings.Repeat("x y{}", 200000),
		"a{" + strings.Repeat("a:b{} ", 200000),
		"a{" + strings.Repeat("x y ", 200000),
		"a{" + strings.Repeat("--a:{} ", 200000),
		strings.Repeat("a:b{} ", 200000),
	} {
		start := time.Now()
		ParseStylesheet(s)
		ParseBlockContents(s)
		ParseDeclarations(s)
		if d := time.Since(start); d > limit {
			t.Errorf("%q...: %v", s[:8], d)
		}
	}
}
