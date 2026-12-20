package sfnt

import (
	"encoding/binary"
	"errors"
	"testing"
)

// aliasFont builds a minimal font from the given tables.
func aliasFont(tabs map[string][]byte) []byte {
	be := binary.BigEndian
	head := make([]byte, 54)
	be.PutUint16(head[18:], 1000)
	maxp := make([]byte, 6)
	be.PutUint16(maxp[4:], 1)
	all := map[string][]byte{"head": head, "maxp": maxp, "hhea": make([]byte, 36)}
	for k, v := range tabs {
		all[k] = v
	}
	names := []string{}
	for _, k := range []string{"CFF ", "GPOS", "glyf", "head", "hhea", "loca", "maxp"} {
		if _, ok := all[k]; ok {
			names = append(names, k)
		}
	}
	out := make([]byte, 12+16*len(names))
	be.PutUint32(out, 0x00010000)
	if _, ok := all["CFF "]; ok {
		copy(out, "OTTO")
	}
	be.PutUint16(out[4:], uint16(len(names)))
	for i, k := range names {
		rec := out[12+16*i:]
		copy(rec, k)
		be.PutUint32(rec[8:], uint32(len(out)))
		be.PutUint32(rec[12:], uint32(len(all[k])))
		out = append(out, all[k]...)
	}
	return out
}

// aliasGPOS builds a GPOS table whose kern feature lists n lookups; the n
// lookup offsets all name one lookup with n subtables, whose offsets all
// name one PairPos format 1 subtable with n (null) pair sets.
func aliasGPOS(n int) []byte {
	be := binary.BigEndian
	u16 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint16(b, uint16(v)) }
	g := make([]byte, 10)
	be.PutUint16(g, 1)
	be.PutUint16(g[6:], 10) // featureList
	fl := u16(nil, 1)
	fl = append(fl, "kern"...)
	fl = u16(fl, 8)
	fl = u16(fl, 0)
	fl = u16(fl, n)
	for i := 0; i < n; i++ {
		fl = u16(fl, i)
	}
	g = append(g, fl...)
	be.PutUint16(g[8:], uint16(len(g))) // lookupList
	ll := u16(nil, n)
	for i := 0; i < n; i++ {
		ll = u16(ll, 2+2*n)
	}
	lk := u16(nil, 2) // PairPos
	lk = u16(lk, 0)
	lk = u16(lk, n)
	for i := 0; i < n; i++ {
		lk = u16(lk, 6+2*n)
	}
	st := u16(nil, 1) // format 1
	st = u16(st, 0)   // coverage: null
	st = u16(st, 0)
	st = u16(st, 0)
	st = u16(st, n)
	for i := 0; i < n; i++ {
		st = u16(st, 0)
	}
	g = append(g, ll...)
	g = append(g, lk...)
	return append(g, st...)
}

// aliasCFF builds a CID-keyed CFF table whose FDArray INDEX has count
// entries, every other one spanning the same payload of size bytes.
func aliasCFF(count, size int) []byte {
	be := binary.BigEndian
	i32 := func(b []byte, v int) []byte { return binary.BigEndian.AppendUint32(append(b, 29), uint32(v)) }
	const topLen = 3*5 + 2 + 5 + 1 + 5 + 2 + 5 + 2
	hdr := []byte{1, 0, 4, 4}
	pre := append(hdr, 0, 0)                      // Name INDEX
	pre = append(pre, 0, 1, 1, 1, byte(topLen+1)) // Top DICT INDEX
	csOff := len(pre) + topLen + 4
	fdaOff := csOff + 2
	var top []byte
	top = i32(top, 0)
	top = i32(top, 0)
	top = i32(top, 0)
	top = append(top, 12, 30) // ROS
	top = i32(top, csOff)
	top = append(top, 17)
	top = i32(top, fdaOff)
	top = append(top, 12, 36)
	top = i32(top, 0)
	top = append(top, 12, 37)
	if len(top) != topLen {
		panic(len(top))
	}
	d := append(pre, top...)
	d = append(d, 0, 0, 0, 0) // String INDEX, Global Subr INDEX
	d = append(d, 0, 0)       // CharStrings INDEX (empty)
	d = append(d, byte(count>>8), byte(count), 4)
	offs := make([]byte, 4*(count+1))
	// Offsets alternate 1, size+1, 1, ...: every even entry spans the
	// whole payload and every odd one is empty (count is odd).
	for i := 0; i <= count; i++ {
		be.PutUint32(offs[4*i:], uint32(1+(i&1)*size))
	}
	d = append(d, offs...)
	for i := 0; i < size/2; i++ {
		d = append(d, 139, 0) // operand 0, operator version
	}
	return d
}

// Issue #381: lookup, subtable and pair set offsets of a GPOS table may
// all alias, and Parse checked every (lookup, subtable) pair: cubic. Now
// each distinct lookup is read and each distinct subtable checked once.
func TestGPOSKernAliasedOffsets(t *testing.T) {
	const n = 1000
	f, err := Parse(aliasFont(map[string][]byte{"glyf": {0}, "loca": {0, 0, 0, 0}, "GPOS": aliasGPOS(n)}))
	if err != nil {
		t.Fatal(err)
	}
	k := f.gpos
	if len(k.lookups) != 1 || k.lookups[0].count != n || len(k.lookups[0].subs) != 1 {
		t.Fatalf("got %d lookups, want 1 named %d times with 1 distinct subtable", len(k.lookups), n)
	}
}

// Issue #390: FDArray INDEX entries may alias, so every Font DICT could
// span the whole payload and Parse read count x payload bytes. Font DICTs
// over privateDictBudget times the table are now ErrMalformed.
func TestCFFFDArrayAliased(t *testing.T) {
	_, err := Parse(aliasFont(map[string][]byte{"CFF ": aliasCFF(4001, 8002)}))
	if !errors.Is(err, ErrMalformed) {
		t.Fatalf("Parse: %v, want ErrMalformed", err)
	}
}
