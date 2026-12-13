package text

import (
	"bytes"
	"image"
	"image/png"
	"testing"

	"git.radon.win/radon/radui-go/gfx"
)

// Issue #78: a bitmap colour glyph's PNG was decoded on every draw that
// missed the Renderer's cache. It is now decoded once per Font, and
// drawing it again, at the same or another size, decodes nothing.
func TestBitmapDecodedOnce(t *testing.T) {
	fo, err := Open("testdata/bitmap.ttf", 0)
	if err != nil {
		t.Fatal(err)
	}
	id := fo.Sfnt().GlyphIndex('A')
	draw := func(size float64) *gfx.Surface {
		s := gfx.NewSurface(220, 220)
		if !fo.DrawColorGlyph(s, id, size, 0, size*0.9, gfx.RGB(0, 0, 0)) {
			t.Fatal("not drawn in colour")
		}
		return s
	}
	n0 := pngDecodes.Load()
	first := draw(100)
	n1 := pngDecodes.Load()
	if n1 == n0 {
		t.Fatal("first draw decoded nothing")
	}
	again := draw(100)
	if n := pngDecodes.Load(); n != n1 {
		t.Errorf("second draw decoded %d PNGs, want 0", n-n1)
	}
	if !bytes.Equal(first.Pix, again.Pix) {
		t.Error("second draw differs from the first")
	}
	// A renderer that draws the glyph rotated (uncached) decodes
	// nothing; a small size (another strike, or a reduction) decodes
	// once at most.
	r := NewRenderer()
	s := gfx.NewSurface(220, 220)
	s.SetTransform(gfx.Rotate(0.3))
	r.DrawString(s, NewFace(100, fo), "A", 40, 90, gfx.RGB(0, 0, 0))
	if n := pngDecodes.Load(); n != n1 {
		t.Errorf("rotated draw decoded %d PNGs, want 0", n-n1)
	}
	small := draw(12)
	n2 := pngDecodes.Load()
	if n2-n1 > 1 {
		t.Errorf("draw at 12 px decoded %d PNGs", n2-n1)
	}
	if !bytes.Equal(draw(12).Pix, small.Pix) || pngDecodes.Load() != n2 {
		t.Error("second draw at 12 px decoded again or differs")
	}
}

// The cache keeps at most its byte bound, dropping the least recently
// used bitmaps first.
func TestBitmapCacheBound(t *testing.T) {
	c := bitmapCache{max: 3 * 40 * 40 * 4}
	bufs := make([][]byte, 10)
	for i := range bufs {
		bufs[i] = make([]byte, 8)
		c.put(bitmapKey{data: &bufs[i][0], n: 8, k: 1}, gfx.NewSurface(40, 40))
		if c.bytes > c.max {
			t.Fatalf("after %d: %d bytes, bound %d", i+1, c.bytes, c.max)
		}
		// Keep the first one in use: it is never the oldest.
		if _, ok := c.get(bitmapKey{data: &bufs[0][0], n: 8, k: 1}); !ok {
			t.Fatalf("after %d: the bitmap in use was dropped", i+1)
		}
	}
	if len(c.m) != 3 || c.ll.Len() != 3 {
		t.Errorf("%d entries (%d listed), want 3", len(c.m), c.ll.Len())
	}
	if _, ok := c.get(bitmapKey{data: &bufs[1][0], n: 8, k: 1}); ok {
		t.Error("an old bitmap was kept")
	}
	// One bigger than the bound is not kept at all.
	c.put(bitmapKey{data: &bufs[9][0], n: 8, k: 2}, gfx.NewSurface(80, 80))
	if c.bytes > c.max || len(c.m) != 3 {
		t.Errorf("oversized bitmap: %d bytes, %d entries", c.bytes, len(c.m))
	}
}

// A bitmap PNG more than maxBitmapSide pixels a side is refused before
// it is decoded (it was 4096, 64 MiB a decode).
func TestBitmapSideCap(t *testing.T) {
	enc := func(w, h int) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	n := pngDecodes.Load()
	if s, err := decodePNG(enc(maxBitmapSide+1, 1)); s != nil || err == nil {
		t.Error("a wide PNG decoded")
	}
	if s, err := decodePNG(enc(1, maxBitmapSide+1)); s != nil || err == nil {
		t.Error("a tall PNG decoded")
	}
	if pngDecodes.Load() != n {
		t.Error("an oversized PNG was decoded")
	}
	if s, err := decodePNG(enc(maxBitmapSide, maxBitmapSide)); err != nil || s.W != maxBitmapSide {
		t.Errorf("a PNG at the cap: %v", err)
	}
	if maxBitmapSide*maxBitmapSide*4 > maxBitmapCache {
		t.Error("one bitmap at the cap does not fit the cache")
	}
}
