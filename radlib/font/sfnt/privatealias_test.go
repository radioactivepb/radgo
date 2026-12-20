package sfnt

import (
	"encoding/binary"
	"errors"
	"testing"

	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

func cffInt29(v int) []byte {
	return binary.BigEndian.AppendUint32([]byte{29}, uint32(int32(v)))
}

// cidCFFAliasedPrivate builds a CID CFF with nfd Font DICTs. Font DICT i
// names the Private DICT at p+i*stride of privSize-i*stride bytes, where p
// starts a privSize-byte run of zero bytes (operator "version", no
// operands): stride 0 aliases one Private DICT, stride 1 overlaps them.
func cidCFFAliasedPrivate(nfd, privSize, stride int) []byte {
	name := buildIndex([][]byte{[]byte("A")})
	str := buildIndex(nil)
	gsub := buildIndex(nil)
	cs := buildIndex([][]byte{{14}})
	fdSel := []byte{0, 0}
	top := func(fdArray, fdSelect, csOff int) []byte {
		var t []byte
		t = append(t, cffInt29(391)...)
		t = append(t, cffInt29(391)...)
		t = append(t, cffInt29(0)...)
		t = append(t, 12, 30)
		t = append(t, cffInt29(csOff)...)
		t = append(t, 17)
		t = append(t, cffInt29(fdArray)...)
		t = append(t, 12, 36)
		t = append(t, cffInt29(fdSelect)...)
		t = append(t, 12, 37)
		return buildIndex([][]byte{t})
	}
	fdDict := func(size, off int) []byte {
		var t []byte
		t = append(t, cffInt29(size)...)
		t = append(t, cffInt29(off)...)
		return append(t, 18)
	}
	fds := func(privOff int) []byte {
		var items [][]byte
		for i := 0; i < nfd; i++ {
			items = append(items, fdDict(privSize-i*stride, privOff+i*stride))
		}
		return buildIndex(items)
	}
	fdSelOff := 4 + len(name) + len(top(0, 0, 0)) + len(str) + len(gsub)
	csOff := fdSelOff + len(fdSel)
	fdArrOff := csOff + len(cs)
	privOff := fdArrOff + len(fds(0))
	out := []byte{1, 0, 4, 1}
	out = append(out, name...)
	out = append(out, top(fdArrOff, fdSelOff, csOff)...)
	out = append(out, str...)
	out = append(out, gsub...)
	out = append(out, fdSel...)
	out = append(out, cs...)
	out = append(out, fds(privOff)...)
	return append(out, make([]byte, privSize)...)
}

func ottoCFF(cff []byte, extra map[string][]byte) []byte {
	head := make([]byte, 54)
	binary.BigEndian.PutUint16(head[18:], 1000)
	tables := map[string][]byte{"head": head, "maxp": {0, 0, 0x50, 0, 0, 1}, "hhea": make([]byte, 36), "CFF ": cff}
	for k, v := range extra {
		tables[k] = v
	}
	return assemble(tables, true)
}

// Regression test for #275: Parse parsed the Private DICT once per Font
// DICT, so 65535 FDs naming one 1 MiB Private DICT took about 14 minutes,
// far past the default test timeout. It is now parsed once.
func TestCFFAliasedPrivateParsedOnce(t *testing.T) {
	nfd := 65535
	if testutil.RaceEnabled || testing.Short() {
		nfd = 4000
	}
	if _, err := Parse(ottoCFF(cidCFFAliasedPrivate(nfd, 1<<20, 0), nil)); err != nil {
		t.Fatal(err)
	}
}

// Overlapping Private DICTs (each one byte further on) would still cost
// FDs x table size; past the budget they are ErrMalformed.
func TestCFFOverlappingPrivateRejected(t *testing.T) {
	b := ottoCFF(cidCFFAliasedPrivate(100, 1<<16, 1), nil)
	if _, err := Parse(b); !errors.Is(err, ErrMalformed) {
		t.Fatalf("Parse: %v, want ErrMalformed", err)
	}
}

// Subset copied the aliased Private DICT once per FD: 100 FDs naming one
// 1 MiB Private DICT gave a 100 MiB subset. They now share one copy.
func TestSubsetAliasedPrivateShared(t *testing.T) {
	b := ottoCFF(cidCFFAliasedPrivate(100, 1<<20, 0), nil)
	f, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, renumber := range []bool{false, true} {
		var out []byte
		if renumber {
			out, _, err = f.SubsetRenumbered([]GlyphID{0})
		} else {
			out, err = f.Subset([]GlyphID{0})
		}
		if err != nil {
			t.Fatal(err)
		}
		if len(out) > 2*len(b) {
			t.Fatalf("renumber %v: %d-byte font gave a %d-byte subset", renumber, len(b), len(out))
		}
		g, err := Parse(out)
		if err != nil {
			t.Fatalf("renumber %v: Parse(subset): %v", renumber, err)
		}
		if g.NumGlyphs() != 1 {
			t.Fatalf("renumber %v: subset has %d glyphs", renumber, g.NumGlyphs())
		}
	}
}
