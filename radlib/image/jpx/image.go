package jpx

import (
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
)

// Image returns p as an image.Image of its own memory. Without opacity that
// is an *image.Gray, *image.RGBA or *image.CMYK, or for more than 8 bits an
// *image.Gray16 or *image.RGBA64 (CMYK is rounded to 8 bits). With opacity it
// is an *image.NRGBA or *image.NRGBA64, or an *image.RGBA or *image.RGBA64 if
// the colours are premultiplied; CMYK is converted as image/color does.
//
// Channels whose meaning is not known (SpaceUnknown) are taken as grey if
// there is one, as RGB if there are three and as CMYK if there are four. For
// other numbers, and for SpaceOther, the error is ErrUnsupported.
func (p *Picture) Image() (image.Image, error) {
	space := p.Space
	if space == SpaceUnknown {
		for _, s := range []Space{SpaceGray, SpaceRGB, SpaceCMYK} {
			if p.Colors == s.channels() {
				space = s
			}
		}
	}
	if space.channels() == 0 {
		return nil, fmt.Errorf("%w: a picture of %d channels in a colour space that is not known", ErrUnsupported, p.Colors)
	}
	top := uint32(1)<<p.Depth - 1
	size, channels := p.SampleBytes(), p.Channels()
	r := image.Rect(0, 0, p.Width, p.Height)
	n := p.Width * p.Height
	// each gives the samples of one pixel after another, up to 65535.
	each := func(f func(i int, v []uint32)) {
		v := make([]uint32, channels)
		src := p.Pix
		for i := range n {
			for c := range v {
				if size == 2 {
					v[c] = uint32(binary.BigEndian.Uint16(src[2*c:]))
				} else {
					v[c] = uint32(src[c])
				}
				v[c] = (v[c]*65535 + top/2) / top
			}
			src = src[channels*size:]
			f(i, v)
		}
	}
	put := func(pix []byte, v ...uint32) {
		for c, v := range v {
			if size == 2 {
				binary.BigEndian.PutUint16(pix[2*c:], uint16(v))
			} else {
				pix[c] = to8(v)
			}
		}
	}
	switch {
	case !p.Alpha && space == SpaceGray:
		var out image.Image
		var pix []byte
		if size == 2 {
			m := image.NewGray16(r)
			out, pix = m, m.Pix
		} else {
			m := image.NewGray(r)
			out, pix = m, m.Pix
		}
		each(func(i int, v []uint32) { put(pix[i*size:], v[0]) })
		return out, nil
	case !p.Alpha && space == SpaceCMYK:
		m := image.NewCMYK(r)
		each(func(i int, v []uint32) {
			for c, v := range v {
				m.Pix[4*i+c] = to8(v)
			}
		})
		return m, nil
	}
	var out image.Image
	var pix []byte
	switch associated := !p.Alpha || p.Premultiplied && space != SpaceCMYK; {
	case size == 2 && associated:
		m := image.NewRGBA64(r)
		out, pix = m, m.Pix
	case size == 2:
		m := image.NewNRGBA64(r)
		out, pix = m, m.Pix
	case associated:
		m := image.NewRGBA(r)
		out, pix = m, m.Pix
	default:
		m := image.NewNRGBA(r)
		out, pix = m, m.Pix
	}
	each(func(i int, v []uint32) {
		a := uint32(65535)
		if p.Alpha {
			if a = v[p.Colors]; p.Premultiplied {
				for c := range v[:p.Colors] {
					v[c] = min(v[c], a) // more is not valid
					if space == SpaceCMYK && a > 0 {
						v[c] = v[c] * 65535 / a
					}
				}
			}
		}
		switch space {
		case SpaceGray:
			put(pix[4*i*size:], v[0], v[0], v[0], a)
		case SpaceRGB:
			put(pix[4*i*size:], v[0], v[1], v[2], a)
		default:
			r, g, b := color.CMYKToRGB(to8(v[0]), to8(v[1]), to8(v[2]), to8(v[3]))
			put(pix[4*i*size:], uint32(r)*257, uint32(g)*257, uint32(b)*257, a)
		}
	})
	return out, nil
}

// to8 rounds a sample of 16 bits to 8.
func to8(v uint32) uint8 { return uint8((v + 128) / 257) }
