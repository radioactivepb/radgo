// Package imghash computes small fingerprints of images: perceptual
// hashes for finding near-duplicates, BlurHash strings for compact
// placeholders, and dominant colours for palettes and accent colours.
//
// AHash, DHash and PHash return a 64-bit Hash; two images that look
// alike have hashes a small Hamming distance apart:
//
//	a, b := imghash.PHash(img1), imghash.PHash(img2)
//	if a.Distance(b) <= 10 {
//		// probably the same picture, resized or recompressed
//	}
//
// EncodeBlurHash and DecodeBlurHash implement BlurHash
// (https://blurha.sh, MIT licensed), a short string (28 characters for
// 4×3 components) that decodes to a blurred placeholder:
//
//	s, err := imghash.EncodeBlurHash(img, 4, 3) // e.g. "LaJHjmVu8_~po#smR+a~xaoLWCRj"
//	placeholder, err := imghash.DecodeBlurHash(s, 32, 32, 1)
//
// Palette extracts the main colours of an image by median cut, Dominant
// returns the main one, and Accent picks a colourful palette entry and
// adjusts its lightness until it has enough contrast with a background,
// as music players do with cover art:
//
//	pal := imghash.Palette(cover, 6)
//	accent := imghash.Accent(pal, color.White, 4.5)
//
// All functions read straight (not premultiplied) 8-bit sRGB colour.
// The hashes and BlurHash ignore alpha, as the BlurHash reference does;
// Palette skips pixels less than half opaque. Nothing here allocates in
// proportion to the image's area (EncodeBlurHash keeps up to 9 numbers
// per pixel column, DecodeBlurHash per output column besides the image
// it returns), but the hashes and BlurHash read every pixel, so
// downscale very large images first if speed matters.
//
// # Status
//
// Experimental: new in 0.3.0 (#521). EncodeBlurHash and DecodeBlurHash
// were checked against the reference C implementation
// (github.com/woltapp/blurhash, commit 712a47f) and its published
// example. AHash, DHash and PHash follow the usual definitions (as in
// the Python imagehash library) but resample with a box filter, so their
// bits are not interchangeable with other libraries' hashes, and may
// change in a later release while the package is experimental; store
// the image or recompute rather than relying on stored hashes across
// versions. Palette and Accent results may also be tuned.
package imghash

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"math/bits"
	"sort"
)

// Hash is a 64-bit perceptual hash. Bit 63 holds the first (top-left)
// cell, row by row.
type Hash uint64

// Distance returns the Hamming distance between two hashes: the number
// of bits that differ, 0 (alike) to 64.
func (h Hash) Distance(o Hash) int { return bits.OnesCount64(uint64(h ^ o)) }

// String returns the hash as 16 lowercase hexadecimal digits.
func (h Hash) String() string { return fmt.Sprintf("%016x", uint64(h)) }

// AHash returns the average hash: the image reduced to 8×8 grey cells,
// one bit per cell set when the cell is brighter than the mean. It is
// the fastest hash and the weakest; it misses gamma and contrast changes
// less well than PHash. An empty image hashes to 0.
func AHash(img image.Image) Hash {
	g := lumaGrid(img, 8, 8)
	if g == nil {
		return 0
	}
	var sum float64
	for _, v := range g {
		sum += v
	}
	mean := sum / 64
	var h Hash
	for _, v := range g {
		h <<= 1
		if v > mean {
			h |= 1
		}
	}
	return h
}

// DHash returns the difference hash: the image reduced to 9×8 grey
// cells, one bit per neighbouring pair in a row, set when the right cell
// is brighter than the left. An empty image hashes to 0.
func DHash(img image.Image) Hash {
	g := lumaGrid(img, 9, 8)
	if g == nil {
		return 0
	}
	var h Hash
	for y := 0; y < 8; y++ {
		row := g[y*9 : y*9+9]
		for x := 0; x < 8; x++ {
			h <<= 1
			if row[x+1] > row[x] {
				h |= 1
			}
		}
	}
	return h
}

// PHash returns the perceptual hash: the image reduced to 32×32 grey
// cells, a 2-D DCT, and one bit per coefficient of the lowest 8×8
// frequencies, set when it is above their median. It survives scaling,
// recompression, gamma and small edits best of the three. An empty image
// hashes to 0.
func PHash(img image.Image) Hash {
	const n = 32
	g := lumaGrid(img, n, n)
	if g == nil {
		return 0
	}
	// cos table: c[k*n+x] = cos(pi*(2x+1)*k / 2n), for the 8 rows we keep.
	var c [8 * n]float64
	for k := 0; k < 8; k++ {
		for x := 0; x < n; x++ {
			c[k*n+x] = math.Cos(math.Pi * float64((2*x+1)*k) / (2 * n))
		}
	}
	// Rows first: tmp[y][k] for k < 8, then columns.
	var tmp [n * 8]float64
	for y := 0; y < n; y++ {
		for k := 0; k < 8; k++ {
			var s float64
			for x := 0; x < n; x++ {
				s += g[y*n+x] * c[k*n+x]
			}
			tmp[y*8+k] = s
		}
	}
	var d [64]float64
	for v := 0; v < 8; v++ {
		for u := 0; u < 8; u++ {
			var s float64
			for y := 0; y < n; y++ {
				s += tmp[y*8+u] * c[v*n+y]
			}
			d[v*8+u] = s
		}
	}
	sorted := d
	sort.Float64s(sorted[:])
	med := (sorted[31] + sorted[32]) / 2
	var h Hash
	for _, v := range d {
		h <<= 1
		if v > med {
			h |= 1
		}
	}
	return h
}

// lumaGrid reduces img to tw×th cells of BT.601 luma (0 to 255), each
// the mean of the source pixels it covers (at least one pixel, so small
// images are enlarged by repetition). It returns nil for an empty image.
func lumaGrid(img image.Image, tw, th int) []float64 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	at := pixelReader(img)
	g := make([]float64, tw*th)
	for cy := 0; cy < th; cy++ {
		y0, y1 := span(cy, th, h)
		for cx := 0; cx < tw; cx++ {
			x0, x1 := span(cx, tw, w)
			var sum float64
			for y := y0; y < y1; y++ {
				for x := x0; x < x1; x++ {
					r, gg, bb, _ := at(b.Min.X+x, b.Min.Y+y)
					sum += 0.299*float64(r) + 0.587*float64(gg) + 0.114*float64(bb)
				}
			}
			g[cy*tw+cx] = sum / (float64(y1-y0) * float64(x1-x0))
		}
	}
	return g
}

// span returns the source range [lo, hi) of cell i of n over size pixels,
// never empty.
func span(i, n, size int) (lo, hi int) {
	// In 64 bits: size times n overflows int on 32-bit systems for
	// large bounds.
	lo = int(int64(i) * int64(size) / int64(n))
	hi = int(((int64(i)+1)*int64(size) + int64(n) - 1) / int64(n))
	if hi <= lo {
		hi = lo + 1
	}
	if hi > size {
		hi = size
		if lo >= hi {
			lo = hi - 1
		}
	}
	return lo, hi
}

// pixelReader returns a function giving the straight 8-bit RGBA colour
// at (x, y), with fast paths for the common concrete image types.
func pixelReader(img image.Image) func(x, y int) (r, g, b, a uint8) {
	switch m := img.(type) {
	case *image.NRGBA:
		return func(x, y int) (uint8, uint8, uint8, uint8) {
			i := m.PixOffset(x, y)
			p := m.Pix[i : i+4 : i+4]
			return p[0], p[1], p[2], p[3]
		}
	case *image.RGBA:
		return func(x, y int) (uint8, uint8, uint8, uint8) {
			i := m.PixOffset(x, y)
			p := m.Pix[i : i+4 : i+4]
			if p[3] == 255 {
				return p[0], p[1], p[2], 255
			}
			c := color.NRGBAModel.Convert(color.RGBA{p[0], p[1], p[2], p[3]}).(color.NRGBA)
			return c.R, c.G, c.B, c.A
		}
	case *image.YCbCr:
		return func(x, y int) (uint8, uint8, uint8, uint8) {
			yi, ci := m.YOffset(x, y), m.COffset(x, y)
			r, g, b := color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
			return r, g, b, 255
		}
	case *image.Gray:
		return func(x, y int) (uint8, uint8, uint8, uint8) {
			v := m.Pix[m.PixOffset(x, y)]
			return v, v, v, 255
		}
	}
	return func(x, y int) (uint8, uint8, uint8, uint8) {
		c := color.NRGBAModel.Convert(img.At(x, y)).(color.NRGBA)
		return c.R, c.G, c.B, c.A
	}
}
