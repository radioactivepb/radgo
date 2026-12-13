package regex

import (
	"errors"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"unicode/utf16"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// pairSearch looks c up in a packed pair table (foldData, upperData) the
// way the matcher did before caseMap: the reference for it.
func pairSearch(data string, c rune) (rune, bool) {
	n := len(data) / 6
	g := func(o int) rune { return rune(data[o])<<16 | rune(data[o+1])<<8 | rune(data[o+2]) }
	i := sort.Search(n, func(i int) bool { return g(6*i) >= c })
	if i < n && g(6*i) == c {
		return g(6*i + 3), true
	}
	return c, false
}

// The case maps agree with the pair tables at every code point.
func TestCaseMapMatchesPairs(t *testing.T) {
	for c := rune(0); c <= maxRune; c++ {
		f, _ := pairSearch(foldData, c)
		if got := simpleFold(c); got != f {
			t.Fatalf("simpleFold(%U) = %U, want %U", c, got, f)
		}
		u := c
		if c < 0x80 {
			if c >= 'a' && c <= 'z' {
				u = c - 32
			}
		} else {
			u, _ = pairSearch(upperData, c)
		}
		if got := legacyCanon(c); got != u {
			t.Fatalf("legacyCanon(%U) = %U, want %U", c, got, u)
		}
	}
	if simpleFold(-1) != -1 || simpleFold(maxRune+1) != maxRune+1 {
		t.Error("out of range code points must map to themselves")
	}
}

// Canonicalizing twice is canonicalizing once, so a class under i
// matches c exactly when c is in the class closed under case
// equivalence, which charTest builds at compile time.
func TestCanonIdempotent(t *testing.T) {
	for c := rune(0); c <= maxRune; c++ {
		if f := simpleFold(c); simpleFold(f) != f {
			t.Fatalf("simpleFold(simpleFold(%U)) = %U, want %U", c, simpleFold(f), f)
		}
		if f := legacyCanon(c); legacyCanon(f) != f {
			t.Fatalf("legacyCanon(legacyCanon(%U)) = %U, want %U", c, legacyCanon(f), f)
		}
	}
}

// A class test under i, folded at compile time, gives the same answer at
// every code point as looking up the equivalents of the character tested,
// which is what matching did before (security R6), for plain and
// inverted classes with and without u, small and large.
func TestClassFoldMatchesEquivalents(t *testing.T) {
	if testing.Short() {
		t.Skip("walks every code point")
	}
	sets := map[string]*charSet{
		"x":      {r: [][2]rune{{'x', 'x'}}},
		"k s":    {r: [][2]rune{{'k', 'k'}, {'s', 's'}}},
		"greek":  {r: [][2]rune{{0x391, 0x3a9}}},
		"Lu":     propSet("gc=Lu"),
		"mixed":  {r: [][2]rune{{'A', 'F'}, {0xb5, 0xb5}, {0x1e9e, 0x1e9e}, {0x2126, 0x2126}, {0x10400, 0x10410}}},
		"random": randomSet(rand.New(rand.NewSource(21)), 300),
	}
	for name, set := range sets {
		set.norm()
		for _, unicode := range []bool{false, true} {
			for _, invert := range []bool{false, true} {
				cx := ctx{icase: true, unicode: unicode, dir: 1}
				test, _ := (&compiler{}).charTest(&node{kind: nClass, set: set, invert: invert}, cx)
				for c := rune(0); c <= maxRune; c++ {
					want := set.contains(c)
					for _, e := range equivalents(c, unicode) {
						want = want || set.contains(e)
					}
					if got := test(c); got != (want != invert) {
						t.Fatalf("%s, u %v, invert %v: test(%U) = %v, want %v", name, unicode, invert, c, got, want != invert)
					}
				}
			}
		}
	}
}

func randomSet(r *rand.Rand, n int) *charSet {
	s := &charSet{}
	for range n {
		lo := rune(r.Intn(0x2000))
		if r.Intn(4) == 0 {
			lo = rune(r.Intn(maxRune))
		}
		s.addRange(lo, min(lo+rune(r.Intn(8)), maxRune))
	}
	return s
}

// rangeTest answers membership like charSet.contains for each size of
// set it handles differently.
func TestRangeTest(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for _, n := range []int{0, 1, 2, linearRanges, linearRanges + 1, 1000} {
		s := randomSet(r, n)
		s.norm()
		for _, invert := range []bool{false, true} {
			test, _ := rangeTest(s.r, invert)
			for c := rune(0); c < 0x2100; c++ {
				if got, want := test(c), s.contains(c) != invert; got != want {
					t.Fatalf("%d ranges, invert %v: test(%U) = %v, want %v", len(s.r), invert, c, got, want)
				}
			}
		}
	}
}

// A step costs about the same time on input outside ASCII as on ASCII
// (security R6, Addendum 18: a class under i looked up the case
// equivalents of every character it tested, so (?=[^x]*)[^x]q with i
// took 600 to 900 ns a step on é; a class of 20,000 ranges, a v-mode
// class of 3,000 strings with i and Oniguruma's \B 150 to 350 ns, against
// 20 to 50 for (?:a|b)*?c). Measured on amd64 after the fix: 1.5 to 3
// times the reference.
func TestStepCostNonASCII(t *testing.T) {
	in := func(s string) []uint16 { return utf16.Encode([]rune(strings.Repeat(s, 20000))) }
	ascii, e, cjk := in("a"), in("é"), in("一")
	run := func(re *Regexp, in []uint16) func() {
		re.BacktrackLimit, re.SearchLimit = 1<<20, 1<<20
		if testutil.RaceEnabled {
			re.BacktrackLimit, re.SearchLimit = 1<<19, 1<<19 // #143
		}
		return func() {
			if _, err := re.ExecUTF16(in, 0); !errors.Is(err, ErrBacktrackLimit) {
				t.Fatalf("/%.20s.../: err = %v, want ErrBacktrackLimit", re.Source(), err)
			}
		}
	}
	ref := run(MustCompile(`(?:a|b)*?c`, ""), ascii)
	var ranges, strs strings.Builder
	for k := range 20000 {
		ranges.WriteRune(rune(0x4e00 + 2*k))
	}
	R := "[" + ranges.String() + "]"
	for k := range 3000 {
		if k > 0 {
			strs.WriteByte('|')
		}
		strs.WriteString("éé" + string(rune(0x100+k)))
	}
	for _, c := range []struct {
		name string
		re   *Regexp
		in   []uint16
	}{
		{"inverted class i", MustCompile(`(?=[^x]*)[^x]q`, "i"), e},
		{"inverted class iu", MustCompile(`(?=[^x]*)[^x]q`, "iu"), e},
		{"class i", MustCompile(`(?=[é]*)[é]q`, "i"), e},
		{"literal i", MustCompile(`(?=é*)éq`, "i"), e},
		{"20,000 ranges", MustCompile(`(?=`+R+`*)`+R+`q`, ""), cjk},
		{"20,000 ranges i", MustCompile(`(?=`+R+`*)`+R+`q`, "i"), cjk},
		{"property iu", MustCompile(`(?=\p{L}*)\p{L}q`, "iu"), e},
		{"3,000 strings vi", MustCompile(`[\q{`+strs.String()+`}]q`, "vi"), e},
		{"Oniguruma \\B", MustCompileOniguruma(`(?:` + strings.Repeat(`\B`, 100) + `.)*x`), e},
		{"Oniguruma \\w", MustCompileOniguruma(`(?=\w*)\wq`), e},
		{"Oniguruma class i", MustCompileOniguruma(`(?i)(?=[^x]*)[^x]q`), e},
	} {
		t.Run(c.name, func(t *testing.T) { testutil.CheckRatio(t, 5, ref, run(c.re, c.in)) })
	}
}
