package gifanim

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"math"
	"runtime"
	"testing"
)

// allocated returns the bytes f allocates on the heap.
func allocated(f func()) uint64 {
	var a, b runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// bombFile builds a GIF of frames full-screen frames of side x side in one
// colour. One frame is encoded and its image block repeated.
func bombFile(t *testing.T, frames, side int) []byte {
	m := image.NewPaletted(image.Rect(0, 0, side, side), color.Palette{color.Black, color.White})
	var b bytes.Buffer
	if err := gif.Encode(&b, m, nil); err != nil {
		t.Fatal(err)
	}
	enc := b.Bytes()
	head := 13 + 3*2 // header, screen descriptor, 2-entry global table
	if enc[head] != 0x2C || enc[len(enc)-1] != 0x3B {
		t.Fatalf("unexpected encoder layout")
	}
	block := enc[head : len(enc)-1]
	out := append([]byte(nil), enc[:head]...)
	for i := 0; i < frames; i++ {
		out = append(out, block...)
	}
	return append(out, 0x3B)
}

// Issue #30 (security F2/F5): one-colour frames cost a few KiB of file
// each, and the old 2^28-pixel default let them hold 1 GiB. 40 frames of
// 2048 x 2048 (640 MiB as NRGBA) are now refused before any frame is
// decoded.
func TestDefaultBudgetRefusesBomb(t *testing.T) {
	data := bombFile(t, 40, 2048)
	var err error
	n := allocated(func() { _, _, err = (&Decoder{}).DecodeAll(data) })
	if err != ErrTooLarge {
		t.Fatalf("DecodeAll: %v, want ErrTooLarge", err)
	}
	if n > 1<<20 {
		t.Fatalf("DecodeAll allocated %d bytes before refusing", n)
	}

	// The budget is decoded bytes of the canvas plus frames: 1 + 3 areas
	// of 64 x 64 are 64 KiB.
	small := bombFile(t, 3, 64)
	if _, _, err := (&Decoder{MaxTotalBytes: 4*4*64*64 - 1}).DecodeAll(small); err != ErrTooLarge {
		t.Fatalf("over MaxTotalBytes: %v, want ErrTooLarge", err)
	}
	if a, _, err := (&Decoder{MaxTotalBytes: 4 * 4 * 64 * 64}).DecodeAll(small); err != nil || len(a.Frames) != 3 {
		t.Fatalf("within MaxTotalBytes: %v", err)
	}
	// MaxPixels alone keeps its old meaning for the total.
	if _, _, err := (&Decoder{MaxPixels: 4*64*64 - 1}).DecodeAll(small); err != ErrTooLarge {
		t.Fatalf("MaxPixels as total: %v, want ErrTooLarge", err)
	}
}

func TestDefaultMaxPixels(t *testing.T) {
	ok := []byte("GIF89a\x00\x20\x00\x20\x00\x00\x00;")
	if _, _, err := DecodeAll(ok); err == ErrTooLarge {
		t.Fatalf("8192 x 8192 refused as too large")
	}
	big := []byte("GIF89a\x00\x20\x01\x20\x00\x00\x00;")
	if _, _, err := DecodeAll(big); err != ErrTooLarge {
		t.Fatalf("8192 x 8193: %v, want ErrTooLarge", err)
	}
}

// A GIF frame may be larger than its screen. Each frame's area is checked
// against MaxPixels, before anything is decoded: a 64 x 64 screen with a
// second frame of 9000 x 9000 (81 M pixels) is refused under the defaults.
func TestFrameOverMaxPixels(t *testing.T) {
	data := bombFile(t, 2, 64)
	head := 13 + 3*2
	block := data[head : len(data)-1]
	block = block[:len(block)/2]
	big := append([]byte(nil), block...)
	binary.LittleEndian.PutUint16(big[5:], 9000)
	binary.LittleEndian.PutUint16(big[7:], 9000)
	file := append(append(append([]byte(nil), data[:head]...), block...), big...)
	file = append(file, 0x3B)
	var err error
	n := allocated(func() { _, _, err = (&Decoder{MaxTotalBytes: 1 << 40}).DecodeAll(file) })
	if err != ErrTooLarge {
		t.Fatalf("9000 x 9000 frame: %v, want ErrTooLarge", err)
	}
	if n > 1<<20 {
		t.Fatalf("DecodeAll allocated %d bytes before refusing", n)
	}
	if _, _, err := DecodeAll(file); err != ErrTooLarge {
		t.Fatalf("defaults: %v, want ErrTooLarge", err)
	}
	if _, _, err := (&Decoder{MaxPixels: 9000*9000 - 1, MaxTotalBytes: 1 << 40}).DecodeAll(file); err != ErrTooLarge {
		t.Fatalf("one pixel under: %v, want ErrTooLarge", err)
	}
}

// MaxPixels: math.MaxInt (no limit) must not overflow the derived total.
func TestMaxPixelsNoLimit(t *testing.T) {
	a, _, err := (&Decoder{MaxPixels: math.MaxInt64}).DecodeAll(bombFile(t, 3, 64))
	if err != nil || len(a.Frames) != 3 {
		t.Fatalf("MaxPixels math.MaxInt64: %v", err)
	}
}

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for MaxPixels and MaxTotalBytes.
func TestNegativeLimitsUnlimited(t *testing.T) {
	big := []byte("GIF89a\x00\x20\x01\x20\x00\x00\x00;") // 8192 x 8193, no frames
	if _, _, err := (&Decoder{MaxPixels: 0}).DecodeAll(big); err != ErrTooLarge {
		t.Fatalf("MaxPixels 0, 8192 x 8193: %v, want ErrTooLarge", err)
	}
	if _, _, err := (&Decoder{MaxPixels: -1}).DecodeAll(big); err == ErrTooLarge {
		t.Fatalf("MaxPixels -1, 8192 x 8193 refused as too large")
	}
	if _, _, err := (&Decoder{MaxTotalBytes: -1}).DecodeAll(big); err != ErrTooLarge {
		t.Fatalf("MaxTotalBytes -1, 8192 x 8193: %v, want ErrTooLarge", err)
	}
	// Canvas plus three 64 x 64 frames: over 4*MaxPixels, the total
	// MaxPixels alone sets, but not over a negative MaxTotalBytes.
	small := bombFile(t, 3, 64)
	if _, _, err := (&Decoder{MaxPixels: 64 * 64}).DecodeAll(small); err != ErrTooLarge {
		t.Fatalf("MaxPixels 64*64: %v, want ErrTooLarge", err)
	}
	for _, d := range []*Decoder{{MaxPixels: 64 * 64, MaxTotalBytes: -1}, {MaxPixels: -1}, {MaxPixels: -1, MaxTotalBytes: -1}} {
		if a, _, err := d.DecodeAll(small); err != nil || len(a.Frames) != 3 {
			t.Fatalf("%+v: %v", *d, err)
		}
	}
}
