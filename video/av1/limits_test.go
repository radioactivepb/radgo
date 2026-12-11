package av1

import (
	"testing"
)

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default (1<<28)
// and a negative value means no limit, for MaxPixels.
func TestNegativeMaxPixelsUnlimited(t *testing.T) {
	check := func(maxPixels, w, h int) error {
		d := &Decoder{MaxPixels: maxPixels, seq: &SequenceHeader{MaxWidth: 1 << 16, MaxHeight: 1 << 16}}
		d.fh.frameWidth, d.fh.upscaledWidth, d.fh.frameHeight = w, w, h
		return d.computeImageSize()
	}
	// 16384x16385 is over the default.
	if err := check(0, 16384, 16385); err == nil {
		t.Fatal("MaxPixels 0, 16384x16385: accepted")
	}
	if err := check(-1, 16384, 16385); err != nil {
		t.Fatalf("MaxPixels -1, 16384x16385: %v", err)
	}
	// The largest frame AV1 can code, 65536x65536, fits under no limit on
	// 64-bit; on 32-bit, no limit stops where the planes' sizes would
	// overflow an int.
	err := check(-1, 1<<16, 1<<16)
	if is64 := ^uint(0)>>63 == 1; is64 != (err == nil) {
		t.Fatalf("MaxPixels -1, 65536x65536 (64-bit %v): %v", is64, err)
	}
	if err := check(16384*16384, 16384, 16385); err == nil {
		t.Fatal("MaxPixels 16384*16384, 16384x16385: accepted")
	}
}
