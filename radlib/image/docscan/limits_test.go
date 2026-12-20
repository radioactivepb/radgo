package docscan

import (
	"errors"
	"image"
	"strings"
	"testing"
)

// Issue #108 (DECISIONS.md, 2026-12-09): zero means the default and a
// negative value means no limit, for MaxPixels.
func TestNegativeMaxPixelsUnlimited(t *testing.T) {
	// Bounds over DefaultMaxPixels with a short Pix: the size check comes
	// first, so a limit gives ErrTooLarge and no limit gets as far as the
	// malformed-image check, without allocating the image.
	big := &image.Gray{Pix: make([]uint8, 16), Stride: 16384, Rect: image.Rect(0, 0, 16384, 8193)}
	if _, err := Process(big, &Options{MaxPixels: 0}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("MaxPixels 0, 16384x8193: %v, want ErrTooLarge", err)
	}
	if _, err := Process(big, &Options{MaxPixels: -1}); err == nil || !strings.Contains(err.Error(), "malformed") {
		t.Fatalf("MaxPixels -1, 16384x8193: %v, want the malformed-image error", err)
	}
	// The output is sized by the sheet, not capped at DefaultMaxPixels.
	if w, h := outputSize(1<<28, 1, noLimitPixels); w*h < 1<<28-1<<15 {
		t.Fatalf("outputSize with no limit: %dx%d", w, h)
	}
	// A small photo still processes.
	if _, err := Process(photo(), &Options{MaxPixels: -1}); err != nil {
		t.Fatalf("MaxPixels -1: %v", err)
	}
}
