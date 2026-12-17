package woff

import (
	"bytes"
	"encoding/binary"
	"runtime"
	"testing"

	"git.radon.win/radon/radlib-go/v2/compress/brotli"
	"git.radon.win/radon/radlib-go/v2/internal/testutil"
)

// b128 encodes v as a WOFF2 UIntBase128.
func b128(v uint32) []byte {
	var out []byte
	var tmp []byte
	for {
		tmp = append([]byte{byte(v & 0x7f)}, tmp...)
		v >>= 7
		if v == 0 {
			break
		}
	}
	for i := range tmp {
		if i < len(tmp)-1 {
			tmp[i] |= 0x80
		}
	}
	return append(out, tmp...)
}

// Regression test for #274: a simple glyph whose contour point counts sum
// far past 65536 made reconstructGlyf allocate 24 bytes per claimed point
// before the contour-end check rejected it (1.2 GiB from a 1 MB file).
func TestWOFF2GlyfPointCountBeforeAlloc(t *testing.T) {
	ncont := 100 // x 65535 points
	if testutil.RaceEnabled {
		ncont = 30
	}
	total := ncont * 65535
	var nc, np []byte
	nc = binary.BigEndian.AppendUint16(nc, uint16(ncont))
	for i := 0; i < ncont; i++ {
		np = append(np, 253, 0xff, 0xff)
	}
	flags := make([]byte, total)
	glyph := make([]byte, total+1) // triplets (0,0) + isize u255 = 0
	bbox := make([]byte, 4)
	streams := [][]byte{nc, np, flags, glyph, nil, bbox, nil}
	var g []byte
	g = binary.BigEndian.AppendUint16(g, 0)
	g = binary.BigEndian.AppendUint16(g, 0)
	g = binary.BigEndian.AppendUint16(g, 1) // numGlyphs
	g = binary.BigEndian.AppendUint16(g, 0)
	for _, s := range streams {
		g = binary.BigEndian.AppendUint32(g, uint32(len(s)))
	}
	for _, s := range streams {
		g = append(g, s...)
	}
	// loca (short) 2 entries = 4 bytes
	comp, err := brotli.Encode(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	var dir []byte
	dir = append(dir, 10) // glyf, transform version 0
	dir = append(dir, b128(uint32(len(g)))...)
	dir = append(dir, b128(uint32(len(g)))...)
	dir = append(dir, 11) // loca
	dir = append(dir, b128(4)...)
	dir = append(dir, b128(0)...)
	need := len(g)/100 + 1
	hdr := 48 + len(dir) + len(comp)
	pad4 := func(n int) int { return (n + 3) &^ 3 }
	compEnd := hdr
	privOff := pad4(compEnd)
	privLen := 0
	if privOff+0 < need+100 {
		privLen = need + 100 - privOff
	}
	length := privOff + privLen
	var h []byte
	h = append(h, "wOF2"...)
	h = binary.BigEndian.AppendUint32(h, 0x00010000)
	h = binary.BigEndian.AppendUint32(h, uint32(length))
	h = binary.BigEndian.AppendUint16(h, 2)
	h = binary.BigEndian.AppendUint16(h, 0)
	h = binary.BigEndian.AppendUint32(h, 1<<20)
	h = binary.BigEndian.AppendUint32(h, uint32(len(comp)))
	h = binary.BigEndian.AppendUint32(h, 0)
	h = binary.BigEndian.AppendUint32(h, 0)
	h = binary.BigEndian.AppendUint32(h, 0)
	h = binary.BigEndian.AppendUint32(h, 0)
	h = binary.BigEndian.AppendUint32(h, uint32(privOff))
	h = binary.BigEndian.AppendUint32(h, uint32(privLen))
	f := bytes.Join([][]byte{h, dir, comp}, nil)
	f = append(f, make([]byte, length-len(f))...)
	t.Logf("file %d bytes, uncompressed %d", len(f), len(g))
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err = Decode(f, 0)
	runtime.ReadMemStats(&m1)
	alloc := m1.TotalAlloc - m0.TotalAlloc
	t.Logf("err=%v alloc=%d MiB", err, alloc>>20)
	if err != ErrCorrupt {
		t.Fatalf("Decode: %v, want ErrCorrupt", err)
	}
	// The decompressed stream itself is len(g); the old code added 24
	// bytes per claimed point on top.
	if limit := 4*uint64(len(g)) + 16<<20; alloc > limit {
		t.Fatalf("Decode allocated %d MiB for a %d-byte glyf stream", alloc>>20, len(g))
	}
}

// Regression test for #277: a 72-byte WOFF 1.0 file declaring a 200 MiB
// table backed by 8 bytes of zlib data made Decode allocate 200 MiB (twice)
// before inflating failed. No zlib stream expands more than 1032:1.
func TestWOFF1DeclaredSizeBeyondZlibRatio(t *testing.T) {
	const orig = 200 << 20
	var b []byte
	b = append(b, "wOFF"...)
	b = binary.BigEndian.AppendUint32(b, 0x00010000)
	b = binary.BigEndian.AppendUint32(b, 0) // length, patched
	b = binary.BigEndian.AppendUint16(b, 1)
	b = binary.BigEndian.AppendUint16(b, 0)
	b = binary.BigEndian.AppendUint32(b, 12+16+orig) // totalSfntSize
	b = append(b, make([]byte, 24)...)               // version, meta, priv
	// directory entry: tag, offset, compLen, origLen, checksum
	b = append(b, "abcd"...)
	b = binary.BigEndian.AppendUint32(b, 64)
	b = binary.BigEndian.AppendUint32(b, 8)
	b = binary.BigEndian.AppendUint32(b, orig)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = append(b, make([]byte, 64-len(b))...)
	b = append(b, make([]byte, 8)...) // 8 bytes of garbage "zlib" data
	binary.BigEndian.PutUint32(b[8:], uint32(len(b)))
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err := Decode(b, 0)
	runtime.ReadMemStats(&m1)
	alloc := m1.TotalAlloc - m0.TotalAlloc
	if err != ErrCorrupt {
		t.Fatalf("Decode: %v, want ErrCorrupt", err)
	}
	if alloc > 1<<20 {
		t.Fatalf("%d-byte file made Decode allocate %d MiB", len(b), alloc>>20)
	}
}

// Issue #397: a 53-byte WOFF2 file made Decode allocate MaxSize (256 MiB
// by default) for the metadata block before any byte was decompressed.
func TestWOFF2MetadataDeclaredSize(t *testing.T) {
	b := make([]byte, 53)
	copy(b, "wOF2")
	be := binary.BigEndian
	be.PutUint32(b[4:], 0x00010000)
	be.PutUint32(b[8:], uint32(len(b)))
	be.PutUint16(b[12:], 1)       // numTables
	be.PutUint32(b[16:], 100)     // totalSfntSize
	be.PutUint32(b[20:], 1)       // totalCompressedSize
	be.PutUint32(b[28:], 52)      // metaOffset
	be.PutUint32(b[32:], 1)       // metaLength
	be.PutUint32(b[36:], 256<<20) // metaOrigLength
	b[48], b[49] = 1, 1           // table: head, origLength 1
	var m0, m1 runtime.MemStats
	runtime.ReadMemStats(&m0)
	_, err := Decode(b, 0)
	runtime.ReadMemStats(&m1)
	mb := (m1.TotalAlloc - m0.TotalAlloc) >> 20
	t.Logf("len=%d err=%v allocated=%d MiB", len(b), err, mb)
	if mb > 16 {
		t.Fatalf("Decode of a %d-byte file allocated %d MiB", len(b), mb)
	}
}

// brotliGrow (the #397 metadata path) decodes exactly the declared size
// and refuses a stream that decodes to more or less.
func TestBrotliGrow(t *testing.T) {
	xml := bytes.Repeat([]byte(`<metadata version="1.0"><uniqueid id="x"/></metadata>`), 1000)
	src, err := brotli.Encode(xml, nil)
	if err != nil {
		t.Fatal(err)
	}
	got, err := brotliGrow(src, len(xml))
	if err != nil || !bytes.Equal(got, xml) {
		t.Fatalf("brotliGrow: %d bytes, %v; want the %d-byte input", len(got), err, len(xml))
	}
	for _, n := range []int{len(xml) - 1, len(xml) + 1, 0} {
		if _, err := brotliGrow(src, n); err != ErrCorrupt {
			t.Errorf("brotliGrow(size %d of %d): %v, want ErrCorrupt", n, len(xml), err)
		}
	}
}
