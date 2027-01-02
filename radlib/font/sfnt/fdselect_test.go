package sfnt

import (
	"encoding/binary"
	"math/rand"
	"os"
	"path/filepath"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// fdSelectBytes builds an FDSelect in format 3 or 4, without its format
// byte, from range starts and FD indexes; firsts has one more entry, the
// sentinel.
func fdSelectBytes(format int, firsts []int, fds []int) []byte {
	var b []byte
	if format == 3 {
		b = binary.BigEndian.AppendUint16(b, uint16(len(fds)))
		for i, fd := range fds {
			b = binary.BigEndian.AppendUint16(b, uint16(firsts[i]))
			b = append(b, byte(fd))
		}
		return binary.BigEndian.AppendUint16(b, uint16(firsts[len(fds)]))
	}
	b = binary.BigEndian.AppendUint32(b, uint32(len(fds)))
	for i, fd := range fds {
		b = binary.BigEndian.AppendUint32(b, uint32(firsts[i]))
		b = binary.BigEndian.AppendUint16(b, uint16(fd))
	}
	return binary.BigEndian.AppendUint32(b, uint32(firsts[len(fds)]))
}

// TestFDSelectSearchMatchesScan (#198): the binary search over FDSelect
// formats 3 and 4 gives the scan's answer for every glyph, on ordered
// ranges (empty ones included), on unordered ones (which are scanned),
// and on truncated data and counts past the end.
func TestFDSelectSearchMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewSource(198))
	type tcase struct {
		name string
		sel  []byte
	}
	var cases []tcase
	for _, format := range []int{3, 4} {
		for k := 0; k < 200; k++ {
			n := rng.Intn(20)
			firsts := make([]int, n+1)
			fds := make([]int, n)
			x := rng.Intn(3)
			for i := range firsts {
				firsts[i] = x
				x += rng.Intn(4) // 0: empty range
				if i < n {
					fds[i] = rng.Intn(5)
				}
			}
			ordered := k%4 != 0
			if !ordered && n > 1 {
				i, j := rng.Intn(n+1), rng.Intn(n+1)
				firsts[i], firsts[j] = firsts[j], firsts[i]
			}
			sel := fdSelectBytes(format, firsts, fds)
			cases = append(cases, tcase{"random", sel})
			if k%5 == 0 && len(sel) > 3 {
				cases = append(cases, tcase{"truncated", sel[:len(sel)-1-rng.Intn(3)]})
			}
			if k%7 == 0 {
				big := append([]byte(nil), sel...)
				if format == 3 {
					binary.BigEndian.PutUint16(big, 0xFFFF)
				} else {
					binary.BigEndian.PutUint32(big, 0xFFFFFFFF)
				}
				cases = append(cases, tcase{"count past end", big})
			}
		}
	}
	sortedSeen := 0
	for _, tc := range cases {
		for _, format := range []int{3, 4} {
			sorted := fdSelectSorted(format, tc.sel)
			if sorted {
				sortedSeen++
			}
			for g := -1; g < 100; g++ {
				want := oldFDSelectLookup(format, tc.sel, g)
				if got := fdSelectLookup(format, tc.sel, g, sorted); got != want {
					t.Fatalf("%s format %d %x glyph %d: %d, old code gives %d", tc.name, format, tc.sel, g, got, want)
				}
			}
		}
	}
	if sortedSeen < len(cases)/2 {
		t.Errorf("only %d of %d cases searched", sortedSeen, 2*len(cases))
	}
}

// TestFDSelectSortedRealFonts: the CFF2 test fonts' FDSelects take the
// binary search, and their outlines are unchanged (TestCFF2Golden and
// TestCFF2TwoFontDicts compare those).
func TestFDSelectSortedRealFonts(t *testing.T) {
	c, err := parseCFF2(cff2TwoFD(4), 2, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !c.fdSorted {
		t.Error("format 4 FDSelect not searched")
	}
	c, err = parseCFF2(cff2TwoFD(3), 2, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if !c.fdSorted {
		t.Error("format 3 FDSelect not searched")
	}
}

// TestInstanceSharesHVAR (#198): Instance no longer parses HVAR again;
// every instance uses the store parsed with the font, and its advances
// are those of a freshly parsed store.
func TestInstanceSharesHVAR(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("testdata", "cff2-vf.otf"))
	if err != nil {
		t.Fatal(err)
	}
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	if f.vf == nil || f.vf.hvar == nil {
		t.Fatal("HVAR not parsed")
	}
	for _, w := range []float64{100, 350, 900} {
		in := f.Instance(map[string]float64{"wght": w})
		if in.vf != f.vf {
			t.Errorf("wght %v: instance parsed the variation tables again", w)
		}
		// The same instance with a freshly parsed HVAR.
		ref := *in
		vf := *f.vf
		vf.hvar = parseHVAR(f.tables[tag("HVAR")])
		ref.vf = &vf
		for g := 0; g < f.NumGlyphs(); g++ {
			a, _ := in.GlyphAdvance(GlyphID(g))
			r, _ := ref.GlyphAdvance(GlyphID(g))
			if a != r {
				t.Errorf("wght %v glyph %d: advance %d, want %d", w, g, a, r)
			}
		}
	}
}

// BenchmarkFDSelect4 looks up every glyph of a format 4 FDSelect with
// 20,000 ranges.
func BenchmarkFDSelect4(b *testing.B) {
	const n = 20000
	firsts := make([]int, n+1)
	fds := make([]int, n)
	for i := range firsts {
		firsts[i] = 3 * i
	}
	sel := fdSelectBytes(4, firsts, fds)
	sorted := fdSelectSorted(4, sel)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		fdSelectLookup(4, sel, (i*7919)%(3*n), sorted)
	}
}

// oldFDSelectLookup is fdSelectLookup as it was before #198, verbatim: a
// linear scan with the original bounds. The tests compare against it.
func oldFDSelectLookup(format int, fdsel data, g int) int {
	switch format {
	case 0:
		if g < len(fdsel) {
			return int(fdsel[g])
		}
	case 3:
		n := int(fdsel.u16(0))
		for i := 0; i < n; i++ {
			first := int(fdsel.u16(2 + 3*i))
			next := int(fdsel.u16(2 + 3*(i+1)))
			if g >= first && g < next {
				return int(fdsel.u8(4 + 3*i))
			}
		}
	case 4: // CFF2: 32-bit range count and glyph IDs, 16-bit FD indexes
		n := int(fdsel.u32(0))
		for i := 0; i < n && 4+6*i+10 <= len(fdsel); i++ {
			first := int(fdsel.u32(4 + 6*i))
			next := int(fdsel.u32(4 + 6*(i+1)))
			if g >= first && g < next {
				return int(fdsel.u16(8 + 6*i))
			}
		}
	}
	return -1
}

// TestFDSelectRawBytesMatchOld compares fdSelectLookup with the old code
// on random raw bytes, short and long, with small and huge range counts,
// so that the bounds on truncated data are checked, not only well-formed
// FDSelects.
func TestFDSelectRawBytesMatchOld(t *testing.T) {
	rng := rand.New(rand.NewSource(198))
	iters := 10000
	// One goroutine: the race detector has nothing to find in more of them.
	if testing.Short() || testutil.RaceEnabled {
		iters = 2000
	}
	gs := []int{-1, 0, 1, 2, 3, 5, 8, 13, 100, 255, 256, 65535, 1 << 20, 1<<31 - 1}
	for it := 0; it < iters; it++ {
		sel := make([]byte, rng.Intn(40))
		for i := range sel {
			if rng.Intn(3) == 0 {
				sel[i] = byte(rng.Intn(256))
			} else {
				sel[i] = byte(rng.Intn(4))
			}
		}
		if len(sel) >= 4 && it%3 == 0 {
			binary.BigEndian.PutUint32(sel, uint32(rng.Intn(8)))
			if it%9 == 0 {
				binary.BigEndian.PutUint32(sel, 0xFFFFFFFF)
			}
		}
		for _, format := range []int{3, 4} {
			sorted := fdSelectSorted(format, sel)
			for _, g := range gs {
				want := oldFDSelectLookup(format, sel, g)
				if got := fdSelectLookup(format, sel, g, sorted); got != want {
					t.Fatalf("format %d %x glyph %d: %d, old code gives %d", format, sel, g, got, want)
				}
				if got := fdSelectLookup(format, sel, g, false); got != want {
					t.Fatalf("format %d %x glyph %d: scan %d, old code gives %d", format, sel, g, got, want)
				}
			}
		}
	}
}

// TestFDSelectFormat4RangeCount pins the number of format 4 ranges
// fdSelectRanges reads to what the old loop condition
// (4+6i+10 <= len) allowed, for every length. Lookups alone cannot tell
// a bound that is too large: the extra range reads zeros and never
// matches.
func TestFDSelectFormat4RangeCount(t *testing.T) {
	for _, count := range []uint32{0, 1, 2, 3, 7, 0xFFFF, 0x7FFFFFFF, 0xFFFFFFFF} {
		for l := 4; l < 80; l++ {
			sel := make([]byte, l)
			binary.BigEndian.PutUint32(sel, count)
			want := 0
			for i := 0; i < int(count) && 4+6*i+10 <= l; i++ {
				want++
			}
			if n, _, _, _, _ := fdSelectRanges(4, sel); max(n, 0) != want { // n < 0 on 386, the loop does not run
				t.Errorf("count %d len %d: %d ranges, old loop reads %d", count, l, n, want)
			}
		}
	}
}
