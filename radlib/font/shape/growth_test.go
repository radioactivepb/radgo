package shape

import (
	"encoding/binary"
	"math"
	"slices"
	"strings"
	"testing"
)

// multipleN is a MultipleSubst lookup turning g into n copies of itself.
func multipleN(g uint32, n int) []byte {
	l := multiple2(g)
	l = l[:len(l)-6]
	l = binary.BigEndian.AppendUint16(l, uint16(n))
	for range n {
		l = binary.BigEndian.AppendUint16(l, uint16(g))
	}
	return l
}

// Glyphs that a font makes far more of than there are characters are paid
// for from Options.WorkLeft for the memory they take, over all calls (#314).
func TestGrowthChargedToWork(t *testing.T) {
	const budget = 1 << 20
	f := loadTestFont(t)
	g, _ := f.nominalGlyph('a')
	shapeAll := func(text string, calls int) (glyphs, work int) {
		work = budget
		for range calls {
			glyphs += len(Shape(f, []rune(text), &Options{WorkLeft: &work}))
		}
		return glyphs, work
	}
	const calls = 256
	for _, n := range []int{100, 10000} {
		f.gsub = parseLayout(gsubOneLookup(1, multipleN(g, n)), false)
		glyphs, work := shapeAll("a", calls)
		if limit := calls*freeGrowth + budget/growthWork + n; glyphs > limit || glyphs < budget/growthWork/2 {
			t.Errorf("%d for each: %d glyphs, want at most %d and at least half as many", n, glyphs, limit)
		}
		if work > budget/2 {
			t.Errorf("%d for each: %d of %d work left", n, work, budget)
		}
	}
	// One long text is no way around it.
	f.gsub = parseLayout(gsubOneLookup(1, multipleN(g, 60)), false)
	const chars = 1 << 14
	if glyphs, _ := shapeAll(strings.Repeat("a", chars), 1); glyphs > chars*freeGrowth+budget/growthWork {
		t.Errorf("%d glyphs for one text of %d", glyphs, chars)
	}
	// A sequence longer than the limit on growth is dropped, and paid for
	// too: it takes as long each time.
	f.gsub = parseLayout(gsubOneLookup(1, multipleN(g, 65000)), false)
	if glyphs, work := shapeAll("a", 4); glyphs != 4 || work > budget/2 {
		t.Errorf("sequence too long: %d glyphs, %d of %d work left", glyphs, work, budget)
	}
	// Up to freeGrowth per character, growth costs little.
	f.gsub = parseLayout(gsubOneLookup(1, multipleN(g, freeGrowth)), false)
	if glyphs, work := shapeAll("aaaa", 100); glyphs != 400*freeGrowth || budget-work > 20*400 {
		t.Errorf("ordinary growth: %d glyphs for %d work", glyphs, budget-work)
	}
	// With as much work as an int holds, nothing but the limit of a call
	// bounds it, from the first call on.
	f.gsub = parseLayout(gsubOneLookup(1, multipleN(g, 10000)), false)
	work := math.MaxInt
	for range 50 {
		if n := len(Shape(f, []rune("a"), &Options{WorkLeft: &work})); n != 10000 {
			t.Fatalf("without a limit: %d glyphs", n)
		}
	}
}

// Long texts in real fonts come out whole with 64 work per character, which
// is what image/svg gives them.
func TestLongTextWithinWork(t *testing.T) {
	f := loadTestFont(t)
	text := []rune(strings.Repeat("The office’s naïve fjord 1/2 لا إله السلام عليكم ", 2000))
	want := Shape(f, text, nil)
	work := 64 * len(text)
	if got := Shape(f, text, &Options{WorkLeft: &work}); !slices.Equal(got, want) {
		t.Errorf("%d glyphs, want %d", len(got), len(want))
	}
	if work < 32*len(text) {
		t.Errorf("%d work left for %d characters", work, len(text))
	}
}
