package regex

import (
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// The first-character set of a literal under i must hold exactly the
// characters that case-fold to it.
func TestFirstOfLiteralFold(t *testing.T) {
	buildEq()
	for _, unicode := range []bool{false, true} {
		inv := legacyInv
		if unicode {
			inv = foldInv
		}
		// Every character with an equivalent, and a few without.
		cs := []rune{0, '0', 'a', 'z', 0xe000, 0x10ffff}
		for target, members := range inv {
			cs = append(cs, target)
			cs = append(cs, members...)
		}
		cx := ctx{icase: true, unicode: unicode}
		for _, c := range cs {
			got := firstOf(&node{kind: nChar, c: c}, cx).set
			got.norm()
			s := &charSet{}
			s.add(c)
			want := &charSet{r: foldAll(s.r, unicode)}
			if len(got.r) != len(want.r) {
				t.Fatalf("unicode=%v U+%04X: got %v, want %v", unicode, c, got.r, want.r)
			}
			for i := range got.r {
				if got.r[i] != want.r[i] {
					t.Fatalf("unicode=%v U+%04X: got %v, want %v", unicode, c, got.r, want.r)
				}
			}
		}
	}
}

// Compiling used to walk the whole case-folding table for every literal
// of a pattern under i: 60,000 alternatives took 5 s, 80 times as long as
// without i.
func TestCompileIgnoreCaseScales(t *testing.T) {
	pat := strings.Repeat("abc|", 20000) + "x"
	start := time.Now()
	if _, err := Compile(pat, ""); err != nil {
		t.Fatal(err)
	}
	plain := time.Since(start)
	start = time.Now()
	if _, err := Compile(pat, "i"); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d > 10*plain+testutil.Scale(200*time.Millisecond) {
		t.Errorf("with i %v, without %v", d, plain)
	}
}
