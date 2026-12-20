package pdf

import (
	"math/rand"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/testutil"
)

// Nested or overlapping cidranges must not hide a range that contains the
// code.
func TestCIDRangeNested(t *testing.T) {
	c := parseCMap([]byte(`1 begincodespacerange <0000> <ffff> endcodespacerange
2 begincidrange
<0064> <00c8> 1000
<0032> <012c> 2000
endcidrange`), nil)
	for _, tc := range []struct {
		code uint32
		cid  uint32
		ok   bool
	}{
		{0x3c, 2000 + 0x3c - 0x32, true},   // only in the wide range
		{0x70, 2000 + 0x70 - 0x32, true},   // in both: one of them answers
		{0x100, 2000 + 0x100 - 0x32, true}, // above the narrow range
		{0x10, 0, false},
		{0x200, 0, false},
	} {
		cid, ok := c.lookupCID(tc.code, 2)
		if ok != tc.ok || ok && tc.code != 0x70 && cid != tc.cid {
			t.Errorf("lookupCID(%#x) = %d, %v; want %d, %v", tc.code, cid, ok, tc.cid, tc.ok)
		}
	}
}

// A wide range early in the list must not make every lookup scan the
// others: lookups go through non-overlapping segments and a binary search.
func TestCIDRangeManyWithWide(t *testing.T) {
	n := 100000
	if testutil.RaceEnabled {
		n = 10000
	}
	c := &cmap{}
	c.cidR = append(c.cidR, cidRange{0, 0xfffffff, 4, 5}) // wide and early
	for i := 0; i < n; i++ {
		lo := uint32(2 * i)
		c.cidR = append(c.cidR, cidRange{lo, lo, 4, 100000 + lo})
	}
	c.sortCID()
	if len(c.cidSeg) > 2*len(c.cidR) {
		t.Fatalf("%d segments for %d ranges", len(c.cidSeg), len(c.cidR))
	}
	for i := 1; i < len(c.cidSeg); i++ {
		p, g := c.cidSeg[i-1], c.cidSeg[i]
		if p.n == g.n && p.hi >= g.lo {
			t.Fatalf("segments %v and %v overlap", p, g)
		}
	}
	for _, code := range []uint32{0, 1, 2, 3, uint32(2*n - 2), uint32(2*n - 1), uint32(2 * n), 0xffff, 0xfffffff} {
		want := 5 + code // the wide range
		if code%2 == 0 && int(code) < 2*n {
			want = 100000 + code // the single-code range inside it wins
		}
		if cid, ok := c.lookupCID(code, 4); !ok || cid != want {
			t.Errorf("lookupCID(%d) = %d, %v; want %d", code, cid, ok, want)
		}
	}
	if _, ok := c.lookupCID(0x10000000, 4); ok {
		t.Error("code above all ranges found")
	}
	if _, ok := c.lookupCID(7, 2); ok {
		t.Error("two-byte code found in four-byte ranges")
	}
}

// Random nested, overlapping and equal-start ranges agree with a brute-force
// scan: among the ranges holding the code, the greatest start wins, and the
// later range wins a tie.
func TestCIDRangeRandomMatchesScan(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	for round := 0; round < 200; round++ {
		c := &cmap{}
		var orig []cidRange
		for i := rng.Intn(12) + 1; i > 0; i-- {
			lo := uint32(rng.Intn(64))
			hi := lo + uint32(rng.Intn(16))
			r := cidRange{lo, hi, 2, uint32(1000 * (len(orig) + 1))}
			orig = append(orig, r)
		}
		c.cidR = append(c.cidR, orig...)
		c.sortCID()
		for code := uint32(0); code < 96; code++ {
			want, wantOK := uint32(0), false
			best := -1
			for i, r := range orig {
				if code < r.lo || code > r.hi {
					continue
				}
				if best < 0 || r.lo >= orig[best].lo {
					best = i
				}
			}
			if best >= 0 {
				want, wantOK = orig[best].cid+code-orig[best].lo, true
			}
			got, ok := c.lookupCID(code, 2)
			if ok != wantOK || got != want {
				t.Fatalf("round %d ranges %v: lookupCID(%d) = %d, %v; want %d, %v", round, orig, code, got, ok, want, wantOK)
			}
		}
	}
}
