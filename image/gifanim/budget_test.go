package gifanim

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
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
