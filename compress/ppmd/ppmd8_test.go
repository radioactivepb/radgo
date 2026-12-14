package ppmd

import (
	"bytes"
	"encoding/binary"
	"io"
	"os"
	"testing"
)

func TestRoundTripI(t *testing.T) {
	text, err := os.ReadFile("../lzma/testdata/text.raw")
	if err != nil {
		t.Fatal(err)
	}
	inputs := [][]byte{nil, []byte("a"), []byte("hello hello hello"), text, bytes.Repeat([]byte{0}, 100000)}
	for _, in := range inputs {
		for _, o := range []WriterIOptions{{}, {Order: 2, MemSize: 1 << 12}, {Order: 16, MemSize: 1 << 16, Restore: RestoreCutOff}, {Order: 16, MemSize: 1 << 16}, {Level: 9}} {
			c, err := EncodeI(in, &o)
			if err != nil {
				t.Fatal(err)
			}
			z, _ := NewWriterI(&bytes.Buffer{}, &o)
			order, mem, restore := z.Params()
			out, err := DecodeI(c, order, mem, restore, -1)
			if err != nil || !bytes.Equal(out, in) {
				t.Fatalf("%+v len %d: %v (got %d bytes)", o, len(in), err, len(out))
			}
			out, err = DecodeI(c, order, mem, restore, int64(len(in)))
			if err != nil || !bytes.Equal(out, in) {
				t.Fatalf("sized %+v len %d: %v", o, len(in), err)
			}
			if testing.Verbose() && len(in) > 1000 {
				t.Logf("%+v: %d -> %d", o, len(in), len(c))
			}
		}
	}
}

// testdata/zip-o16m1-cut.ppmd is the method 98 data of a ZIP entry that
// 7-Zip 23.01 made from testdata/in.txt with -mm=PPMd -mo=16 -mmem=1m
// -mx=9: the two-byte header (order 16, 1 MiB, cut-off), then the stream.
func TestDecodeZip7Zip(t *testing.T) {
	want, _ := os.ReadFile("testdata/in.txt")
	src, err := os.ReadFile("testdata/zip-o16m1-cut.ppmd")
	if err != nil {
		t.Fatal(err)
	}
	if src[0] != 0x0f || src[1] != 0x10 {
		t.Fatalf("header %x", src[:2])
	}
	for _, size := range []int64{-1, int64(len(want))} {
		got, err := DecodeI(src[2:], 16, 1<<20, RestoreCutOff, size)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatalf("size %d: %v", size, err)
		}
	}
	enc, err := EncodeI(want, &WriterIOptions{Order: 16, MemSize: 1 << 20, Restore: RestoreCutOff})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(enc, src[2:]) {
		t.Fatalf("encoder output differs from 7-Zip's (%d vs %d bytes)", len(enc), len(src)-2)
	}
	if _, err := DecodeI(src[2:len(src)-3], 16, 1<<20, RestoreCutOff, -1); err == nil {
		t.Fatal("truncated stream accepted")
	}
}

// Small models restart or cut off every few hundred bytes.
// (MinMemSizeI: with 2 KiB the cut-off restore would loop forever, in
// 7-Zip's code as well.)
func TestSmallMemoryI(t *testing.T) {
	for name, in := range testInputs() {
		for _, restore := range []int{RestoreRestart, RestoreCutOff} {
			for _, order := range []int{2, 6, 16} {
				o := WriterIOptions{Order: order, MemSize: MinMemSizeI, Restore: restore}
				c, err := EncodeI(in, &o)
				if err != nil {
					t.Fatal(err)
				}
				out, err := DecodeI(c, order, MinMemSizeI, restore, -1)
				if err != nil || !bytes.Equal(out, in) {
					t.Fatalf("%s %+v: %v", name, o, err)
				}
			}
		}
	}
}

func FuzzDecodeI(f *testing.F) {
	src, _ := os.ReadFile("testdata/zip-o16m1-cut.ppmd")
	f.Add(src[2:min(len(src), 3000)], uint8(15), uint8(1), uint8(1))
	f.Add([]byte{0, 0, 0, 0, 1, 2, 3}, uint8(6), uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, order, mem, restore uint8) {
		o := int(order%15) + 2
		m := uint32(MinMemSizeI) << (mem % 6)
		z, err := NewReaderI(bytes.NewReader(b), o, m, int(restore%2), -1)
		if err != nil {
			return
		}
		buf := make([]byte, 4096)
		total := 0
		for total < 1<<20 {
			n, err := z.Read(buf)
			total += n
			if err != nil {
				return
			}
		}
	})
}

func FuzzRoundTripI(f *testing.F) {
	text, _ := os.ReadFile("testdata/in.txt")
	f.Add(text[:4000], uint8(14), uint8(0), uint8(1))
	f.Add([]byte("abababababab"), uint8(0), uint8(2), uint8(0))
	f.Fuzz(func(t *testing.T, b []byte, order, mem, restore uint8) {
		o := WriterIOptions{Order: int(order%15) + 2, MemSize: uint32(MinMemSizeI) << (mem % 4), Restore: int(restore % 2)}
		c, err := EncodeI(b, &o)
		if err != nil {
			t.Fatal(err)
		}
		out, err := DecodeI(c, o.Order, o.MemSize, o.Restore, -1)
		if err != nil || !bytes.Equal(out, b) {
			t.Fatalf("%+v: %v", o, err)
		}
	})
}

// TestNilOptions checks that nil options mean level 5, the same as the
// zero value, and that WriterI.Params reports the resolved defaults.
func TestNilOptions(t *testing.T) {
	src := []byte("nil options mean level five, nil options mean level five")
	a, pa, err := Encode(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	b, pb, err := Encode(src, &WriterOptions{})
	if err != nil || !bytes.Equal(a, b) || !bytes.Equal(pa, pb) {
		t.Fatalf("Encode(nil) differs from Encode(&WriterOptions{}): %v", err)
	}
	ai, err := EncodeI(src, nil)
	if err != nil {
		t.Fatal(err)
	}
	bi, err := EncodeI(src, &WriterIOptions{})
	if err != nil || !bytes.Equal(ai, bi) {
		t.Fatalf("EncodeI(nil) differs from EncodeI(&WriterIOptions{}): %v", err)
	}
	z, err := NewWriterI(io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	if order, mem, restore := z.Params(); order != 8 || mem != 16<<20 || restore != RestoreRestart {
		t.Fatalf("Params() = %d, %d, %d; want 8, 16 MiB, RestoreRestart", order, mem, restore)
	}
	w, err := NewWriter(io.Discard, nil)
	if err != nil {
		t.Fatal(err)
	}
	if p := w.Props(); p[0] != 6 || binary.LittleEndian.Uint32(p[1:]) != 16<<20 {
		t.Fatalf("Props() = %v; want order 6, 16 MiB", p)
	}
}
