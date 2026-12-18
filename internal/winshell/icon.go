package winshell

import (
	"image"
)

// maxSamples bounds the source pixels averaged along each axis for one
// icon pixel, so a huge image costs at most size*size*maxSamples^2 reads.
const maxSamples = 16

// IconPixels returns img scaled to fit a size×size square, centred, as
// top-down rows of B, G, R, A bytes with straight (not premultiplied)
// alpha: the colour bitmap of a 32-bit Windows icon. Shrinking averages
// the source pixels under each icon pixel (at most maxSamples per axis);
// enlarging repeats pixels. A nil or empty img, or size < 1, gives a
// transparent square (nil when size < 1).
func IconPixels(img image.Image, size int) []byte {
	if size < 1 {
		return nil
	}
	out := make([]byte, size*size*4)
	if img == nil {
		return out
	}
	b := img.Bounds()
	sw, sh := b.Dx(), b.Dy()
	if sw <= 0 || sh <= 0 {
		return out
	}
	dw, dh := size, size
	if sw > sh {
		dh = max(1, (sh*size+sw/2)/sw)
	} else if sh > sw {
		dw = max(1, (sw*size+sh/2)/sh)
	}
	ox, oy := (size-dw)/2, (size-dh)/2
	for dy := 0; dy < dh; dy++ {
		y0, y1 := span(dy, dh, sh)
		for dx := 0; dx < dw; dx++ {
			x0, x1 := span(dx, dw, sw)
			var r, g, bl, a, n uint64
			ys, xs := step(y1-y0), step(x1-x0)
			for y := y0; y < y1; y += ys {
				for x := x0; x < x1; x += xs {
					pr, pg, pb, pa := img.At(b.Min.X+x, b.Min.Y+y).RGBA() // premultiplied, 16 bit
					r, g, bl, a, n = r+uint64(pr), g+uint64(pg), bl+uint64(pb), a+uint64(pa), n+1
				}
			}
			o := ((oy+dy)*size + ox + dx) * 4
			if a == 0 {
				continue
			}
			// Unpremultiply: colour/alpha, scaled to 8 bits.
			out[o+0] = byte(min(255, (bl*255+a/2)/a))
			out[o+1] = byte(min(255, (g*255+a/2)/a))
			out[o+2] = byte(min(255, (r*255+a/2)/a))
			out[o+3] = byte((a/n + 128) / 257)
		}
	}
	return out
}

// span returns the source range [lo, hi) under destination pixel d of n
// pixels when the source has s pixels; it is never empty.
func span(d, n, s int) (lo, hi int) {
	lo = d * s / n
	hi = (d + 1) * s / n
	if hi <= lo {
		hi = lo + 1
	}
	return lo, hi
}

// step is the stride that reads at most maxSamples of n pixels.
func step(n int) int { return max(1, (n+maxSamples-1)/maxSamples) }
