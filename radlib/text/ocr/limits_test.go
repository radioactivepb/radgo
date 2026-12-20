package ocr

import (
	"context"
	"errors"
	"image"
	"image/color"
	"testing"
)

// bigImage has large bounds and no pixel data, for checking size limits.
type bigImage struct{ w, h int }

func (b bigImage) ColorModel() color.Model { return color.GrayModel }
func (b bigImage) Bounds() image.Rectangle { return image.Rect(0, 0, b.w, b.h) }
func (b bigImage) At(x, y int) color.Color { return color.White }

// TestNegativeLimitsMeanNoLimit is issue #108 (DECISIONS.md, 2026-12-09):
// zero MaxPixels and MaxWork mean the defaults, and a negative value
// means no limit (for MaxPixels, as many pixels as the engine's buffers
// can index).
func TestNegativeLimitsMeanNoLimit(t *testing.T) {
	img := bigImage{1 << 14, 1<<13 + 1} // just over DefaultMaxPixels (2^27)
	for _, tc := range []struct {
		max int
		ok  bool
	}{{0, false}, {-1, true}} {
		o := Options{MaxPixels: tc.max}.withDefaults()
		_, err := checkImage(img, o.MaxPixels)
		if (err == nil) != tc.ok {
			t.Errorf("MaxPixels %d: %v", tc.max, err)
		}
	}
	// Past the most pixels the int32 labels and the buffers can index.
	o := Options{MaxPixels: -1}.withDefaults()
	if _, err := checkImage(bigImage{1 << 16, 1 << 16}, o.MaxPixels); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPixels -1, 2^32 pixels: %v, want ErrTooLarge", err)
	}

	for _, tc := range []struct{ in, want int }{{0, DefaultMaxWork}, {-1, -1}, {9, 9}} {
		if got := (Options{MaxWork: tc.in}).withDefaults().MaxWork; got != tc.want {
			t.Errorf("MaxWork %d became %d, want %d", tc.in, got, tc.want)
		}
	}
	f := &finder{ctx: context.Background(), max: -1}
	if err := f.spend(DefaultMaxWork + 1); err != nil {
		t.Errorf("MaxWork -1: %v", err)
	}
}
