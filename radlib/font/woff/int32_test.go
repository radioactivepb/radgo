package woff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"math"
	"testing"

	"git.radon.win/radon/radlib-go/v2/compress/brotli"
)

// Hostile WOFF and WOFF2 fields of 2^31 and over. With a 32-bit int
// (GOARCH=386) int(uint32) made them negative, which passed every
// "greater than" bounds check and panicked in a slice expression or make
// (found in issue #108 comment 2500). Each must give the error a 64-bit
// build gives, on every platform. Run with GOARCH=386 to cover the bug.

var be = binary.BigEndian

// woff1Entry is one WOFF 1.0 table directory entry.
type woff1Entry struct{ tag, off, comp, orig uint32 }

// woff1 builds a WOFF 1.0 file of size bytes with the given header
// fields and directory; data is copied in at offset 64 (past the header
// and a one-entry directory).
func woff1(size int, total, metaOff, metaLen, metaOrig, privOff, privLen uint32, es []woff1Entry, data []byte) []byte {
	b := make([]byte, size)
	copy(b, "wOFF")
	be.PutUint32(b[4:], 0x00010000)
	be.PutUint32(b[8:], uint32(size))
	be.PutUint16(b[12:], uint16(len(es)))
	be.PutUint32(b[16:], total)
	be.PutUint32(b[24:], metaOff)
	be.PutUint32(b[28:], metaLen)
	be.PutUint32(b[32:], metaOrig)
	be.PutUint32(b[36:], privOff)
	be.PutUint32(b[40:], privLen)
	for i, e := range es {
		d := b[44+20*i:]
		be.PutUint32(d, e.tag)
		be.PutUint32(d[4:], e.off)
		be.PutUint32(d[8:], e.comp)
		be.PutUint32(d[12:], e.orig)
	}
	copy(b[64:], data)
	return b
}

func zlibBytes(t *testing.T, p []byte) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zlib.NewWriter(&buf)
	zw.Write(p)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// decodeNoPanic runs DecodeOptions and turns a panic into a test error.
func decodeNoPanic(t *testing.T, name string, b []byte, maxSize int, want error) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s: panic: %v", name, r)
		}
	}()
	_, _, err := DecodeOptions(b, &Options{MaxSize: maxSize})
	if !errors.Is(err, want) {
		t.Errorf("%s: %v, want %v", name, err, want)
	}
}

func TestWOFF1FieldsPast2G(t *testing.T) {
	tag := tagOf("abcd")
	one := []woff1Entry{{tag, 64, 4, 4}} // a valid 4-byte table at 64
	meta := zlibBytes(t, []byte("<x/>"))
	// A file with a 2 GiB table (the size a 32-bit int wraps at) under a
	// limit just past it: ErrTooLarge. 1<<31 needs a 64-bit int; a 32-bit
	// one takes math.MaxInt, which is less.
	big := 1 << 30
	big = min(2*big, math.MaxInt)
	for _, c := range []struct {
		name string
		b    []byte
		max  int
		want error
	}{
		// Issue #108 comment 2500: compLength 0xFFFFFFFF.
		{"compLength", woff1(128, 28, 0, 0, 0, 0, 0, []woff1Entry{{tag, 64, 0xFFFFFFFF, 0}}, nil), 0, ErrCorrupt},
		{"compLength=origLength", woff1(128, 28, 0, 0, 0, 0, 0, []woff1Entry{{tag, 64, 0xFFFFFFFF, 0xFFFFFFFF}}, nil), 0, ErrCorrupt},
		{"origLength", woff1(128, 28, 0, 0, 0, 0, 0, []woff1Entry{{tag, 64, 4, 0xFFFFFFFF}}, nil), 0, ErrTooLarge},
		{"offset", woff1(128, 32, 0, 0, 0, 0, 0, []woff1Entry{{tag, 0xFFFFFFFC, 4, 4}}, nil), 0, ErrCorrupt},
		// totalSfntSize equal to the sum the directory wraps to in an
		// int32 (28 + 0x80000000), so only the size check can refuse it.
		{"origLength wraps the total", woff1(128, 0x8000001C, 0, 0, 0, 0, 0, []woff1Entry{{tag, 64, 4, 0x7FFFFFFF}}, nil), big, ErrTooLarge},
		{"metaOffset", woff1(128, 32, 0xFFFFFFFC, 4, 4, 0, 0, one, []byte("abcd")), 0, ErrCorrupt},
		{"metaLength", woff1(128, 32, 68, 0xFFFFFFFF, 4, 0, 0, one, []byte("abcd")), 0, ErrCorrupt},
		{"metaOrigLength", woff1(128, 32, 68, uint32(len(meta)), 0xFFFFFFFF, 0, 0, one, append([]byte("abcd"), meta...)), 0, ErrCorrupt},
		{"privOffset", woff1(128, 32, 0, 0, 0, 0xFFFFFFFC, 4, one, []byte("abcd")), 0, ErrCorrupt},
		{"privLength", woff1(128, 32, 0, 0, 0, 68, 0xFFFFFFFF, one, []byte("abcd")), 0, ErrCorrupt},
		{"length", func() []byte {
			b := woff1(128, 32, 0, 0, 0, 0, 0, one, []byte("abcd"))
			be.PutUint32(b[8:], 0xFFFFFF80) // -128 as an int32
			return b
		}(), 0, ErrCorrupt},
	} {
		decodeNoPanic(t, "woff1 "+c.name, c.b, c.max, c.want)
	}
	// The valid base file decodes, so each case above fails on its field.
	if _, err := Decode(woff1(128, 32, 68, uint32(len(meta)), 4, 0, 0, one, append([]byte("abcd"), meta...)), 0); err != nil {
		t.Errorf("woff1 base: %v", err)
	}
}

// woff2Table is one WOFF2 table directory entry: flag byte (known tag
// index and transform version), origLength and, when transformed,
// transformLength.
type woff2Table struct {
	flag             byte
	orig, transform  uint32
	transformPresent bool
}

func appendBase128(b []byte, v uint32) []byte {
	var tmp [5]byte
	n := 0
	for {
		tmp[4-n] = byte(v & 0x7f)
		n++
		v >>= 7
		if v == 0 {
			break
		}
	}
	s := tmp[5-n:]
	for i := range s[:len(s)-1] {
		s[i] |= 0x80
	}
	return append(b, s...)
}

// woff2File builds a WOFF2 file: header, directory, compressed block
// (compLen overrides its length field when non-zero), then private data
// of privLen zero bytes (to keep the size ratio check happy). hdr may
// change header fields before the length is written.
func woff2File(ts []woff2Table, comp []byte, compLen uint32, privLen int, hdr func([]byte)) []byte {
	b := make([]byte, 48)
	copy(b, "wOF2")
	be.PutUint32(b[4:], 0x00010000)
	be.PutUint16(b[12:], uint16(len(ts)))
	be.PutUint32(b[16:], 1024)
	for _, t := range ts {
		b = append(b, t.flag)
		b = appendBase128(b, t.orig)
		if t.transformPresent {
			b = appendBase128(b, t.transform)
		}
	}
	if compLen == 0 {
		compLen = uint32(len(comp))
	}
	be.PutUint32(b[20:], compLen)
	b = append(b, comp...)
	if privLen > 0 {
		for len(b)%4 != 0 {
			b = append(b, 0)
		}
		be.PutUint32(b[40:], uint32(len(b)))
		be.PutUint32(b[44:], uint32(privLen))
		b = append(b, make([]byte, privLen)...)
	}
	if hdr != nil {
		hdr(b)
	}
	be.PutUint32(b[8:], uint32(len(b)))
	return b
}

func brotliBytes(t *testing.T, p []byte) []byte {
	t.Helper()
	c, err := brotli.Encode(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// glyfSrc builds a transformed glyf table with one glyph from its seven
// streams.
func glyfSrc(numGlyphs uint16, lens *[7]uint32, streams [7][]byte) []byte {
	b := be.AppendUint16(nil, 0)
	b = be.AppendUint16(b, 0) // options
	b = be.AppendUint16(b, numGlyphs)
	b = be.AppendUint16(b, 0) // indexFormat
	for i, s := range streams {
		n := uint32(len(s))
		if lens != nil && lens[i] != 0 {
			n = lens[i]
		}
		b = be.AppendUint32(b, n)
	}
	for _, s := range streams {
		b = append(b, s...)
	}
	return b
}

func TestWOFF2FieldsPast2G(t *testing.T) {
	const tagIdxHead = 1 // knownTags[1] = "head"
	plain := []woff2Table{{flag: tagIdxHead, orig: 4}}
	comp4 := brotliBytes(t, []byte("abcd"))

	// One glyph with 0xFFFE contours of 65535 points each: the point
	// count, 65534 * 65535, wraps a 32-bit int to a negative value.
	nPoints := make([]byte, 0, 3*0xFFFE)
	for i := 0; i < 0xFFFE; i++ {
		nPoints = append(nPoints, 253, 0xFF, 0xFF)
	}
	manyPoints := glyfSrc(1, nil, [7][]byte{{0xFF, 0xFE}, nPoints, nil, nil, nil, make([]byte, 4), nil})
	// A glyf stream length of 0xFFFFFFFF.
	streamLen := glyfSrc(1, &[7]uint32{0xFFFFFFFF}, [7][]byte{})
	glyfLoca := func(src []byte) []woff2Table {
		return []woff2Table{
			{flag: 10, orig: 1000, transform: uint32(len(src)), transformPresent: true},
			{flag: 11, orig: 6, transform: 0, transformPresent: true},
		}
	}

	big := 1 << 30
	big = min(2*big, math.MaxInt)
	for _, c := range []struct {
		name string
		b    []byte
		max  int
		want error
	}{
		{"totalCompressedSize", woff2File(plain, comp4, 0xFFFFFFFF, 0, nil), 0, ErrCorrupt},
		// With no data after it, pad4(start - 1) is the padded file end.
		{"totalCompressedSize, empty block", woff2File(plain, nil, 0xFFFFFFFF, 0, nil), 0, ErrCorrupt},
		{"origLength", woff2File([]woff2Table{{flag: tagIdxHead, orig: 0xFFFFFFFF}}, comp4, 0, 0, nil), 0, ErrTooLarge},
		{"origLength wraps", woff2File([]woff2Table{{flag: tagIdxHead, orig: 0x7FFFFFFF}, {flag: 2, orig: 0x7FFFFFFF}}, comp4, 0, 0, nil), big, ErrTooLarge},
		{"transformLength", woff2File([]woff2Table{{flag: 10, orig: 4, transform: 0xFFFFFFFF, transformPresent: true}, {flag: 11, orig: 4, transformPresent: true}}, comp4, 0, 0, nil), 0, ErrTooLarge},
		{"metaOffset", woff2File(plain, comp4, 0, 0, func(b []byte) {
			be.PutUint32(b[24:], 0xFFFFFFFC)
			be.PutUint32(b[28:], 4)
		}), 0, ErrCorrupt},
		{"metaLength", woff2File(plain, comp4, 0, 0, func(b []byte) {
			be.PutUint32(b[24:], uint32(pad4(len(b))))
			be.PutUint32(b[28:], 0xFFFFFFFF)
		}), 0, ErrCorrupt},
		{"privOffset", woff2File(plain, comp4, 0, 0, func(b []byte) {
			be.PutUint32(b[36:], 0xFFFFFFFC)
			be.PutUint32(b[40:], 4)
		}), 0, ErrCorrupt},
		{"privLength", woff2File(plain, comp4, 0, 4, func(b []byte) {
			be.PutUint32(b[44:], 0xFFFFFFFF)
		}), 0, ErrCorrupt},
		{"glyf stream length", woff2File(glyfLoca(streamLen), brotliBytes(t, streamLen), 0, 0, nil), 0, ErrCorrupt},
		{"glyf point count", woff2File(glyfLoca(manyPoints), brotliBytes(t, manyPoints), 0, 4096, nil), 0, ErrCorrupt},
	} {
		decodeNoPanic(t, "woff2 "+c.name, c.b, c.max, c.want)
	}
}
