package text

import "git.radon.win/radon/radgo/radui/gfx"

// Subpixel is the order of the colour stripes in a screen's pixels, for
// Renderer.Subpixel. Experimental: new in 0.4.
type Subpixel uint8

// Subpixel orders, left to right.
const (
	SubpixelNone Subpixel = iota // no stripes, or not known: grey text
	SubpixelRGB
	SubpixelBGR
)

// lcdFilter spreads each subpixel's coverage over its neighbours so that
// stem edges get only a faint colour: FreeType's default filter
// (FT_LCD_FILTER_DEFAULT), in 1/256.
var lcdFilter = [5]uint32{0x08, 0x4D, 0x56, 0x4D, 0x08}

// subpixelMask rasterizes p, in device pixels, at three times the
// horizontal resolution and filters it into an LCD mask, whose bytes are
// the coverages of each pixel's red, green and blue.
func subpixelMask(p *gfx.Path, bgr bool) *gfx.Mask {
	m := gfx.RasterizeMask(p, gfx.Affine{A: 3, D: 1}, 0.05)
	if m == nil {
		return nil
	}
	// The pixels the filter can reach: two subpixels past either end.
	x0, x1 := floorDiv(m.X-2, 3), floorDiv(m.X+m.W+1, 3)+1
	out := &gfx.Mask{LCD: true, X: x0, Y: m.Y, W: x1 - x0, H: m.H, Stride: 3 * (x1 - x0)}
	out.Pix = make([]uint8, out.Stride*out.H)
	off := m.X - 3*x0 // of the first covered subpixel, at least 2
	for y := range m.H {
		in, dst := m.Pix[y*m.Stride:][:m.W], out.Pix[y*out.Stride:][:out.Stride]
		for i := off - 2; i < off+m.W+2; i++ {
			sum := uint32(0)
			for k, w := range lcdFilter {
				if j := i - off + k - 2; j >= 0 && j < len(in) {
					sum += w * uint32(in[j])
				}
			}
			dst[i] = uint8(min(255, sum>>8))
		}
		if bgr {
			for i := 0; i < len(dst); i += 3 {
				dst[i], dst[i+2] = dst[i+2], dst[i]
			}
		}
	}
	return out
}

func floorDiv(a, b int) int {
	q := a / b
	if a%b < 0 {
		q--
	}
	return q
}
