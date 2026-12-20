package regex

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// distinct returns n characters that are not adjacent code points, so a
// first set over them has n ranges (U+4E00, U+4E02, ...).
func distinct(n int) []string {
	cs := make([]string, n)
	for i := range cs {
		cs[i] = string(rune(0x4E00 + 2*i))
	}
	return cs
}

// widthShapes are patterns whose first sets grow with n.
var widthShapes = []struct {
	name string
	pat  func(n int) string
}{
	{"alternatives", func(n int) string { return strings.Join(distinct(n), "|") }},
	{"optional items", func(n int) string { return strings.Join(distinct(n), "?") + "?" }},
	{"optional items then a loop", func(n int) string { return "a*" + strings.Join(distinct(n), "?") + "?b" }},
	// Nullable repeats nested n/32 deep in front of a wide follow set: each
	// level adds its body's first set to the follow set.
	{"nested optional before a wide run", func(n int) string {
		d := n / 32
		return strings.Repeat("(?:a*", d) + strings.Repeat(")?", d) + strings.Join(distinct(n), "?") + "?c"
	}},
	// n nullable groups in front of a follow set of n/8 ranges (staying
	// under maxFirstRanges): each group's first set is already in the
	// follow set, so it must not be copied per group (review of #57:
	// 40,000 groups before 4,000 characters took 8.5 s).
	{"nullable groups before a wide run", func(n int) string {
		return strings.Repeat("(?:a*)?", n) + strings.Join(distinct(n/8), "?") + "?c"
	}},
	// Alternatives nested n/32 deep around a wide alternation.
	{"nested alternation around a wide one", func(n int) string {
		d := n / 32
		return strings.Repeat("a|(?:", d) + strings.Join(distinct(n), "|") + strings.Repeat(")", d)
	}},
}

// wideSmall returns the smaller width CheckGrowth compiles: 4,000, or
// 2,000 under -race, where the two tests below took 50 s (#143). The
// larger width is 8 times it either way.
func wideSmall() int {
	if testutil.RaceEnabled {
		return 2000
	}
	return 4000
}

// Compiling is linear in the width of a sequence or alternation (security
// R8: 100,000 distinct optional characters took 70 s and 77 GiB, 100,000
// distinct alternatives 11.5 s and 38.7 GiB, because the growing first
// set was copied once per item).
func TestWideCompileScales(t *testing.T) {
	for _, shape := range widthShapes {
		t.Run(shape.name, func(t *testing.T) {
			testutil.CheckGrowth(t, wideSmall(), 8*wideSmall(), linearGrowth(), func(n int) func() {
				pat := shape.pat(n)
				return func() {
					if _, err := Compile(pat, "u"); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

func TestWideCompileScalesOniguruma(t *testing.T) {
	for _, shape := range widthShapes {
		t.Run(shape.name, func(t *testing.T) {
			testutil.CheckGrowth(t, wideSmall(), 8*wideSmall(), linearGrowth(), func(n int) func() {
				pat := shape.pat(n)
				return func() {
					if _, err := CompileOniguruma(pat, OnigOptions{}); err != nil {
						t.Fatal(err)
					}
				}
			})
		})
	}
}

// A first set wider than maxFirstRanges turns the prefilter off; matching
// is the same either side of the bound, and ordinary patterns keep their
// prefilter.
func TestWideFirstSetMatches(t *testing.T) {
	for _, n := range []int{maxFirstRanges / 2, 3 * maxFirstRanges} {
		cs := distinct(n)
		in := "xx" + cs[n-1] + "yy" + cs[0] + cs[1] + "z" + string(rune(0x4E01)) + cs[n/2]
		alt := MustCompile(strings.Join(cs, "|"), "u")
		if got, want := alt.FindAllStringSubmatchIndex(in, -1), [][]int{{2, 5}, {7, 10}, {10, 13}, {17, 20}}; !equalLocs(got, want) {
			t.Errorf("n=%d alternatives: got %v, want %v", n, got, want)
		}
		opt := MustCompile("(?:"+strings.Join(cs, "?")+"?)z", "u")
		if got, want := opt.FindAllStringSubmatchIndex(in, -1), [][]int{{7, 14}}; !equalLocs(got, want) {
			t.Errorf("n=%d optional items: got %v, want %v", n, got, want)
		}
		if wide := n > maxFirstRanges; (alt.pf == nil) != wide {
			t.Errorf("n=%d: prefilter %v, want one only below the bound", n, alt.pf != nil)
		}
	}
	for _, pat := range []string{`foo|bar`, `\p{L}+x`, `(?:a?b?c?)d`, `[a-z]*=`, `k|\p{Lu}`} {
		if re := MustCompile(pat, "u"); re.pf == nil {
			t.Errorf("%s: no prefilter", pat)
		}
	}
}

func equalLocs(a, b [][]int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if len(a[i]) != 2 || a[i][0] != b[i][0] || a[i][1] != b[i][1] {
			return false
		}
	}
	return true
}

func TestSubsetOf(t *testing.T) {
	set := func(rs ...rune) *charSet {
		s := &charSet{}
		for i := 0; i < len(rs); i += 2 {
			s.addRange(rs[i], rs[i+1])
		}
		return s
	}
	for _, c := range []struct {
		s, o *charSet
		want bool
	}{
		{set(), set(), true},
		{set(), set('a', 'c'), true},
		{set('a', 'a'), set(), false},
		{set('b', 'c'), set('a', 'd'), true},
		{set('a', 'd'), set('a', 'b', 'c', 'd'), true}, // adjacent ranges merge
		{set('a', 'e'), set('a', 'b', 'd', 'e'), false},
		{set('x', 'x', 'a', 'a'), set('a', 'a', 'm', 'z'), true}, // dirty
		{set('a', 'a', 'q', 'q'), set('a', 'a', 'x', 'z'), false},
		{&charSet{strings: [][]rune{[]rune("ab")}, mayStr: true}, &charSet{strings: [][]rune{[]rune("ab")}, mayStr: true}, false},
		{&charSet{mayStr: true}, set('a', 'z'), false},
	} {
		if got := c.s.subsetOf(c.o); got != c.want {
			t.Errorf("%v subsetOf %v = %v, want %v", c.s.r, c.o.r, got, c.want)
		}
	}
}
