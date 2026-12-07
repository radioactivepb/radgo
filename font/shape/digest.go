package shape

import (
	"math/bits"
	"sync/atomic"
)

// digest is HarfBuzz's set digest: a small Bloom-style filter over glyph
// IDs. mayHave never answers false for a glyph in the set, so a lookup can
// skip every glyph its subtables' first coverage cannot contain without
// binary-searching each coverage table.
type digest [3]uint64

var digestShifts = [3]uint{4, 0, 9}

func allDigest() digest { return digest{^uint64(0), ^uint64(0), ^uint64(0)} }

func (d *digest) add(g uint32) {
	for i, s := range digestShifts {
		d[i] |= 1 << ((g >> s) & 63)
	}
}

func (d *digest) addRange(a, b uint32) {
	if a > b {
		return
	}
	for i, s := range digestShifts {
		lo, hi := a>>s, b>>s
		if hi-lo >= 63 {
			d[i] = ^uint64(0)
			continue
		}
		// Bits lo..hi, wrapping around the 64-bit word.
		n := hi - lo + 1
		m := uint64(1)<<n - 1
		d[i] |= bits.RotateLeft64(m, int(lo&63))
	}
}

func (d *digest) union(o digest) {
	for i := range d {
		d[i] |= o[i]
	}
}

func (d *digest) mayHave(g uint32) bool {
	return d[0]&(1<<((g>>4)&63)) != 0 &&
		d[1]&(1<<(g&63)) != 0 &&
		d[2]&(1<<((g>>9)&63)) != 0
}

// coverageDigest returns a digest of every glyph coverageIndex can find in
// c. Small tables are added glyph by glyph; past the work budget the
// digest covers the table's whole glyph range.
func coverageDigest(c data, budget *atomic.Int64) digest {
	var d digest
	switch c.u16(0) {
	case 1:
		n := int(c.u16(2))
		if 4+2*n > len(c) {
			n = (len(c) - 4) / 2
		}
		if n <= 0 {
			return d
		}
		if budget.Add(-int64(n)) < 0 {
			return allDigest()
		}
		for i := 0; i < n; i++ {
			d.add(uint32(c.u16(4 + 2*i)))
		}
	case 2:
		n := int(c.u16(2))
		if 4+6*n > len(c) {
			n = (len(c) - 4) / 6
		}
		if n <= 0 {
			return d
		}
		if budget.Add(-int64(n)) < 0 {
			return allDigest()
		}
		for i := 0; i < n; i++ {
			r := 4 + 6*i
			d.addRange(uint32(c.u16(r)), uint32(c.u16(r+2)))
		}
	}
	return d
}

// subtableDigest returns the digest of the coverage that a subtable checks
// first, at the current glyph, before it can apply. It must read the same
// offsets as applyGSUB and applyGPOS.
func subtableDigest(isGPOS bool, typ uint16, st data, budget *atomic.Int64) digest {
	format := st.u16(0)
	ctx, chain := uint16(5), uint16(6)
	if isGPOS {
		ctx, chain = 7, 8
	}
	switch {
	case typ == ctx && format == 3:
		if st.u16(2) == 0 {
			return digest{}
		}
		return coverageDigest(st.off16(6), budget)
	case typ == chain && format == 3:
		o := 4 + 2*int(st.u16(2))
		if st.u16(o) == 0 {
			return digest{}
		}
		return coverageDigest(st.off16(o+2), budget)
	case typ == ctx || typ == chain:
		if format != 1 && format != 2 {
			return digest{}
		}
	}
	return coverageDigest(st.off16(2), budget)
}

// setDigests fills l's digests from its subtables.
func (l *lookup) setDigests(isGPOS bool, budget *atomic.Int64) {
	l.subDigests = make([]digest, len(l.subtables))
	for i, st := range l.subtables {
		l.subDigests[i] = subtableDigest(isGPOS, l.typ, st, budget)
		l.digest.union(l.subDigests[i])
	}
}
