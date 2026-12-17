package deflate64

import (
	"bytes"
	"io"
	"testing"
	"testing/iotest"
)

// issue354BitWriter writes a DEFLATE bit stream (LSB first; Huffman codes
// are sent most significant bit first).
type issue354BitWriter struct {
	b []byte
	n uint
}

func (w *issue354BitWriter) bits(v uint32, n uint) {
	for i := uint(0); i < n; i++ {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (w.n % 8)
		w.n++
	}
}

func (w *issue354BitWriter) code(c uint32, n uint) {
	for i := int(n) - 1; i >= 0; i-- {
		w.bits(c>>uint(i)&1, 1)
	}
}

// TestIssue354LongMatchLostWhenInputTrickles: one fixed-Huffman block holding
// the literal 'a' and four Deflate64 matches of 65,538 bytes at distance 1.
// Decode gives 262,153 bytes. A Reader whose source hands over a byte at a
// time must give the same.
func TestIssue354LongMatchLostWhenInputTrickles(t *testing.T) {
	var w issue354BitWriter
	w.bits(1, 1)        // final block
	w.bits(1, 2)        // fixed Huffman
	w.code(0x30+'a', 8) // literal 'a'
	for i := 0; i < 4; i++ {
		w.code(0xC0+285-280, 8) // length symbol 285
		w.bits(0xFFFF, 16)      // 3 + 65535
		w.code(0, 5)            // distance symbol 0 (distance 1)
	}
	w.code(0, 7) // end of block
	want, err := Decode(w.b)
	if err != nil || len(want) != 1+4*65538 {
		t.Fatalf("Decode: %d bytes, %v", len(want), err)
	}
	got, err := io.ReadAll(NewReader(iotest.OneByteReader(bytes.NewReader(w.b))))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Reader over a trickling source gave %d bytes, Decode gave %d", len(got), len(want))
	}
}

// TestIssue354LongMatchLostAtInputBufferEdge: the same loss with an ordinary
// in-memory source. A long match straddles the Reader's 64 KiB input buffer
// edge while the output buffer has less room than the match needs.
func TestIssue354LongMatchLostAtInputBufferEdge(t *testing.T) {
	var w issue354BitWriter
	w.bits(1, 1)
	w.bits(1, 2)
	w.code(0x30+'a', 8)
	match := func() {
		w.code(0xC0+285-280, 8)
		w.bits(0xFFFF, 16)
		w.code(0, 5)
	}
	match()
	match()
	for i := 0; i < 58246; i++ {
		w.code(0x190+200-144, 9) // literal 200 (9-bit code)
	}
	match() // bits 524283..524312: crosses byte 65536
	w.code(0x30+'z', 8)
	w.code(0, 7)
	want, err := Decode(w.b)
	if err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(NewReader(bytes.NewReader(w.b)))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatalf("Reader gave %d bytes, Decode gave %d", len(got), len(want))
	}
}
