package screenshot

import (
	"errors"
	"image"
	"math/bits"
)

// zFormat describes ZPixmap pixel data from an X server: bits per
// pixel, byte order and the visual's channel masks.
type zFormat struct {
	bpp              int  // 24 or 32
	msb              bool // MSBFirst image byte order
	red, green, blue chanMask
}

// chanMask is one colour channel of a TrueColor visual.
type chanMask struct {
	shift, width int
}

func newChanMask(m uint32) (chanMask, bool) {
	if m == 0 {
		return chanMask{}, false
	}
	shift := bits.TrailingZeros32(m)
	width := bits.OnesCount32(m)
	if m>>shift != 1<<width-1 { // not contiguous
		return chanMask{}, false
	}
	return chanMask{shift, width}, true
}

// get returns the channel of pixel p scaled to 8 bits.
func (c chanMask) get(p uint32) uint8 {
	v := p >> c.shift & (1<<c.width - 1)
	if c.width >= 8 {
		return uint8(v >> (c.width - 8))
	}
	return uint8(v * 255 / (1<<c.width - 1))
}

var errFormat = errors.New("screenshot: X11 pixel format not supported (24 or 32 bits per pixel, TrueColor)")

func newZFormat(bpp int, msb bool, r, g, b uint32) (zFormat, error) {
	f := zFormat{bpp: bpp, msb: msb}
	var ok1, ok2, ok3 bool
	f.red, ok1 = newChanMask(r)
	f.green, ok2 = newChanMask(g)
	f.blue, ok3 = newChanMask(b)
	if (bpp != 24 && bpp != 32) || !ok1 || !ok2 || !ok3 || (r|g|b)>>bpp != 0 {
		return zFormat{}, errFormat
	}
	return f, nil
}

// decode writes h rows of w pixels from data (stride bytes a row) into
// dst starting at row y0, with alpha 255. data must hold h*stride bytes
// and stride must be at least w*bpp/8.
func (f zFormat) decode(dst *image.RGBA, x0, y0 int, data []byte, stride, w, h int) {
	n := f.bpp / 8
	for y := range h {
		src := data[y*stride : y*stride+w*n]
		out := dst.Pix[dst.PixOffset(x0, y0+y):][:4*w]
		for x := range w {
			b := src[x*n : x*n+n]
			var p uint32
			switch {
			case n == 4 && !f.msb:
				p = uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24
			case n == 4:
				p = uint32(b[3]) | uint32(b[2])<<8 | uint32(b[1])<<16 | uint32(b[0])<<24
			case !f.msb:
				p = uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16
			default:
				p = uint32(b[2]) | uint32(b[1])<<8 | uint32(b[0])<<16
			}
			o := out[4*x : 4*x+4]
			o[0], o[1], o[2], o[3] = f.red.get(p), f.green.get(p), f.blue.get(p), 0xff
		}
	}
}

// bgrx copies n rows of w B, G, R, X pixels into img from row y, with
// alpha 255.
func bgrx(img *image.RGBA, y int, pix []byte, w, n int) {
	for j := range n {
		src := pix[j*4*w : (j+1)*4*w]
		dst := img.Pix[(y+j)*img.Stride:][:4*w]
		for i := 0; i < len(src); i += 4 {
			dst[i], dst[i+1], dst[i+2], dst[i+3] = src[i+2], src[i+1], src[i], 0xff
		}
	}
}
