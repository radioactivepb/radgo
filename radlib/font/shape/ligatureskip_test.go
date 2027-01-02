package shape

import (
	"encoding/binary"
	"math/rand/v2"
	"reflect"
	"testing"
)

// ligatures builds a lookup that joins first with each of rest.
func ligatures(flags int, first uint32, rest [][]uint32) []byte {
	var l []byte
	u16 := func(v int) { l = binary.BigEndian.AppendUint16(l, uint16(v)) }
	for _, v := range []int{4, flags, 1, 8} {
		u16(v)
	}
	// At 8: format 1, its coverage at 8 and one set at 14.
	for _, v := range []int{1, 8, 1, 14, 1, 1, int(first)} {
		u16(v)
	}
	u16(len(rest))
	off := 2 + 2*len(rest)
	for _, r := range rest {
		u16(off)
		off += 4 + 2*len(r)
	}
	for i, r := range rest {
		u16(20 + i) // the ligature's glyph
		u16(len(r) + 1)
		for _, g := range r {
			u16(int(g))
		}
	}
	return l
}

// Looking at the next glyph first finds the same ligatures as trying each,
// also those with a joiner in them, as emoji of families have, and across
// joiners and marks that a ligature passes over.
func TestLigatureSkip(t *testing.T) {
	defer func(n int) { ligatureScan = n }(ligatureScan)
	r := rand.New(rand.NewPCG(1, 2))
	same := func(f *Font, letters []rune, n int) {
		t.Helper()
		for range n {
			rs := make([]rune, 1+r.IntN(9))
			for i := range rs {
				rs[i] = letters[r.IntN(len(letters))]
			}
			ligatureScan = 1 << 30
			want := ShapeString(f, string(rs), nil)
			ligatureScan = 0
			if got := ShapeString(f, string(rs), nil); !reflect.DeepEqual(got, want) {
				t.Fatalf("%q is shaped as\n%+v, want\n%+v", string(rs), got, want)
			}
		}
	}
	same(loadTestFont(t), []rune("fffiiltjh A\u200d\u200c\u0301\u0327لاآمَّـ"), 3000)

	letters := []rune("aabcd\u200d\u200c\u0301")
	for _, flags := range []int{0, 8} { // 8: marks are passed over
		f := loadTestFont(t)
		var gs []uint32
		for _, c := range letters[2:] {
			g, _ := f.nominalGlyph(c)
			gs = append(gs, g)
		}
		first, _ := f.nominalGlyph('a')
		var rest [][]uint32
		for range 60 {
			var l []uint32
			for range 1 + r.IntN(4) {
				l = append(l, gs[r.IntN(len(gs))])
			}
			rest = append(rest, l)
		}
		f.gsub = parseLayout(gsubOneLookup(1, ligatures(flags, first, rest)), false)
		same(f, letters, 5000)
	}
}
