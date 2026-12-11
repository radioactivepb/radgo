package webp

import (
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

func bombFile(frames, side int) []byte {
	frame := anmfChunk(0, 0, side, side, 0, chunkBytes("VP8L", vp8lSolid(side, side, 0xff102030)))
	chunks := [][]byte{vp8xChunk(0x02, side, side), chunkBytes("ANIM", make([]byte, 6))}
	for i := 0; i < frames; i++ {
		chunks = append(chunks, frame)
	}
	return riffFile(chunks...)
}

// Issue #30 (security F2/F5): 16 frames of 4096 x 4096 in 780 bytes held
// 1 GiB under the old 2^28-pixel default. The default total budget now
// refuses them before any pixel is allocated.
func TestDefaultBudgetRefusesBomb(t *testing.T) {
	data := bombFile(16, 4096)
	if len(data) > 1024 {
		t.Fatalf("bomb is %d bytes", len(data))
	}
	var err error
	n := allocated(func() { _, _, err = (&Decoder{}).DecodeAll(data) })
	if err != ErrTooLarge {
		t.Fatalf("DecodeAll: %v, want ErrTooLarge", err)
	}
	if n > 1<<20 {
		t.Fatalf("DecodeAll allocated %d bytes before refusing", n)
	}
	// The budget is the decoded bytes: 3 frames of 256 x 256 are 768 KiB.
	data = bombFile(3, 256)
	if _, _, err := (&Decoder{MaxTotalBytes: 3*4*256*256 - 1}).DecodeAll(data); err != ErrTooLarge {
		t.Fatalf("over MaxTotalBytes: %v, want ErrTooLarge", err)
	}
	var a int
	n = allocated(func() {
		an, _, err := (&Decoder{MaxTotalBytes: 3 * 4 * 256 * 256}).DecodeAll(data)
		if err == nil {
			a = len(an.Frames)
		}
	})
	if a != 3 {
		t.Fatalf("within MaxTotalBytes: %d frames", a)
	}
	if n > 8*4*256*256 {
		t.Fatalf("3 frames of 256 KiB allocated %d bytes", n)
	}
}

// An 8192 x 8192 still fits the default MaxPixels; one more row does not.
func TestDefaultMaxPixels(t *testing.T) {
	ok := riffFile(vp8xChunk(0x02, 8192, 8192), chunkBytes("ANIM", make([]byte, 6)),
		anmfChunk(0, 0, 1, 1, 0, chunkBytes("VP8L", vp8lSolid(1, 1, 0xff000000))))
	if _, err := (&Decoder{}).Parse(ok); err != nil {
		t.Fatalf("8192 x 8192: %v", err)
	}
	big := riffFile(vp8xChunk(0x02, 8192, 8193), chunkBytes("ANIM", make([]byte, 6)),
		anmfChunk(0, 0, 1, 1, 0, chunkBytes("VP8L", vp8lSolid(1, 1, 0xff000000))))
	if _, err := (&Decoder{}).Parse(big); err != ErrTooLarge {
		t.Fatalf("8192 x 8193: %v, want ErrTooLarge", err)
	}
}

// MaxPixels alone keeps the old total: the frames' areas added together.
func TestMaxPixelsAsTotal(t *testing.T) {
	data := bombFile(3, 64)
	if _, _, err := (&Decoder{MaxPixels: 3*64*64 - 1}).DecodeAll(data); err != ErrTooLarge {
		t.Fatalf("MaxPixels 3*64*64-1: %v, want ErrTooLarge", err)
	}
	if a, _, err := (&Decoder{MaxPixels: 3 * 64 * 64}).DecodeAll(data); err != nil || len(a.Frames) != 3 {
		t.Fatalf("MaxPixels 3*64*64: %v", err)
	}
}

// MaxPixels: math.MaxInt (no limit) must not overflow the derived total.
func TestMaxPixelsNoLimit(t *testing.T) {
	a, _, err := (&Decoder{MaxPixels: math.MaxInt}).DecodeAll(bombFile(3, 64))
	if err != nil || len(a.Frames) != 3 {
		t.Fatalf("MaxPixels math.MaxInt: %v", err)
	}
}

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for MaxPixels and MaxTotalBytes.
func TestNegativeLimitsUnlimited(t *testing.T) {
	big := riffFile(vp8xChunk(0x02, 8192, 8193), chunkBytes("ANIM", make([]byte, 6)),
		anmfChunk(0, 0, 1, 1, 0, chunkBytes("VP8L", vp8lSolid(1, 1, 0xff000000))))
	if _, err := (&Decoder{MaxPixels: 0}).Parse(big); err != ErrTooLarge {
		t.Fatalf("MaxPixels 0, 8192 x 8193: %v, want ErrTooLarge", err)
	}
	if _, err := (&Decoder{MaxPixels: -1}).Parse(big); err != nil {
		t.Fatalf("MaxPixels -1, 8192 x 8193: %v", err)
	}
	// Three 64 x 64 frames: over 4*MaxPixels, the total MaxPixels alone
	// sets, but not over a negative MaxTotalBytes.
	data := bombFile(3, 64)
	if _, _, err := (&Decoder{MaxPixels: 64 * 64}).DecodeAll(data); err != ErrTooLarge {
		t.Fatalf("MaxPixels 64*64: %v, want ErrTooLarge", err)
	}
	for _, d := range []*Decoder{{MaxPixels: 64 * 64, MaxTotalBytes: -1}, {MaxPixels: -1}, {MaxPixels: -1, MaxTotalBytes: -1}} {
		if a, _, err := d.DecodeAll(data); err != nil || len(a.Frames) != 3 {
			t.Fatalf("%+v: %v", *d, err)
		}
	}
	// MaxTotalBytes -1 alone keeps the default MaxPixels for each frame.
	if _, err := (&Decoder{MaxTotalBytes: -1}).Parse(big); err != ErrTooLarge {
		t.Fatalf("MaxTotalBytes -1, 8192 x 8193: %v, want ErrTooLarge", err)
	}
}
