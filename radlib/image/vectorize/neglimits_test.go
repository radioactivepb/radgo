package vectorize

import (
	"errors"
	"image"
	"strings"
	"testing"
)

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for MaxPixels and MaxShapes.
func TestNegativeLimitsUnlimited(t *testing.T) {
	// Bounds over DefaultMaxPixels with a short Pix: the size check comes
	// first, so a limit gives ErrTooLarge and no limit gets as far as the
	// malformed-image check, without allocating the image.
	big := &image.Gray{Pix: make([]uint8, 16), Stride: 16384, Rect: image.Rect(0, 0, 16384, 8193)}
	if _, err := Trace(big, &Options{MaxPixels: 0}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxPixels 0, 16384x8193: %v, want ErrTooLarge", err)
	}
	if _, err := Trace(big, &Options{MaxPixels: -1}); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("MaxPixels -1, 16384x8193: %v, want the malformed-image error", err)
	}
	if _, err := Trace(big, &Options{MaxShapes: -1}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxShapes -1 alone, 16384x8193: %v, want ErrTooLarge", err)
	}

	// Noise that traces to more than one shape.
	noise := blank(120, 120)
	for i := range noise.Pix {
		if (i*7919)%13 < 6 {
			noise.Pix[i] = 0
		}
	}
	if _, err := Trace(noise, &Options{MaxShapes: 1}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxShapes 1: %v, want ErrTooLarge", err)
	}
	if _, err := Trace(noise, &Options{MaxShapes: -1}); err != nil {
		t.Fatalf("MaxShapes -1: %v", err)
	}
}
