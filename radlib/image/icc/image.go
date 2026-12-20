package icc

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"runtime"
	"sync"
)

// ToSRGB converts img, decoded from a file whose embedded ICC profile is
// profile, to sRGB with the perceptual intent. It returns img unchanged
// when profile is empty. See Transform.Image for the image types handled.
func ToSRGB(img image.Image, profile []byte) (image.Image, error) {
	if len(profile) == 0 {
		return img, nil
	}
	p, err := Parse(profile)
	if err != nil {
		return nil, err
	}
	t, err := NewTransform(p, SRGB(), Perceptual, 0)
	if err != nil {
		return nil, err
	}
	return t.Image(img)
}

// Image converts img from the transform's source space and returns a new
// image:
//
//   - an RGB source accepts any image; *image.Paletted keeps its pixels
//     and gets a converted palette, and 16-bit images stay 16-bit;
//   - a GRAY source accepts *image.Gray, *image.Gray16, and other images
//     through their luminance (grey+alpha PNGs decode to *image.NRGBA);
//   - a CMYK source accepts *image.CMYK.
//
// An RGB destination gives *image.NRGBA or *image.NRGBA64 (alpha is
// kept), GRAY gives *image.Gray or *image.Gray16 (or *image.NRGBA when the
// source has alpha), CMYK gives *image.CMYK.
func (t *Transform) Image(img image.Image) (image.Image, error) {
	switch t.src {
	case SpaceRGB:
		if p, ok := img.(*image.Paletted); ok {
			return t.paletted(p)
		}
	case SpaceGray, SpaceCMYK:
	default:
		return nil, fmt.Errorf("%w: images in %v", ErrUnsupported, t.src)
	}
	switch t.dst {
	case SpaceRGB, SpaceGray, SpaceCMYK:
	default:
		return nil, fmt.Errorf("%w: images in %v", ErrUnsupported, t.dst)
	}
	b := img.Bounds()
	deep := is16(img)
	alpha := hasAlpha(img)
	var out image.Image
	switch {
	case t.dst == SpaceCMYK:
		out = image.NewCMYK(b)
	case t.dst == SpaceGray && !alpha && deep:
		out = image.NewGray16(b)
	case t.dst == SpaceGray && !alpha:
		out = image.NewGray(b)
	case deep:
		out = image.NewNRGBA64(b)
	default:
		out = image.NewNRGBA(b)
	}
	if t.src == SpaceCMYK {
		if _, ok := img.(*image.CMYK); !ok {
			return nil, errors.New("icc: a CMYK profile needs an *image.CMYK")
		}
	}
	rows := b.Dy()
	workers := runtime.GOMAXPROCS(0)
	if b.Dx()*rows < 1<<16 || workers < 2 {
		workers = 1
	}
	if workers > rows {
		workers = rows
	}
	var wg sync.WaitGroup
	for w := 0; w < workers; w++ {
		y0 := b.Min.Y + rows*w/workers
		y1 := b.Min.Y + rows*(w+1)/workers
		wg.Add(1)
		go func() {
			defer wg.Done()
			if deep {
				t.rows16(img, out, y0, y1)
			} else {
				t.rows8(img, out, y0, y1)
			}
		}()
	}
	wg.Wait()
	return out, nil
}

func is16(img image.Image) bool {
	switch img.(type) {
	case *image.RGBA64, *image.NRGBA64, *image.Gray16:
		return true
	}
	return false
}

func hasAlpha(img image.Image) bool {
	switch img.(type) {
	case *image.Gray, *image.Gray16, *image.CMYK, *image.YCbCr:
		return false
	}
	return true
}

// rows8 converts rows [y0, y1) through 8-bit samples.
func (t *Transform) rows8(img image.Image, out image.Image, y0, y1 int) {
	b := img.Bounds()
	w := b.Dx()
	src := make([]byte, w*t.nIn)
	dst := make([]byte, w*t.nOut)
	alpha := make([]byte, w)
	for y := y0; y < y1; y++ {
		t.read8(img, y, src, alpha)
		t.Bytes(dst, src)
		write8(out, y, dst, alpha, t.nOut)
	}
}

func (t *Transform) read8(img image.Image, y int, src, alpha []byte) {
	b := img.Bounds()
	n := t.nIn
	switch m := img.(type) {
	case *image.NRGBA:
		if n == 3 {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < b.Dx(); x++ {
				src[3*x], src[3*x+1], src[3*x+2] = row[4*x], row[4*x+1], row[4*x+2]
				alpha[x] = row[4*x+3]
			}
			return
		}
	case *image.RGBA:
		if n == 3 {
			row := m.Pix[m.PixOffset(b.Min.X, y):]
			for x := 0; x < b.Dx(); x++ {
				a := row[4*x+3]
				alpha[x] = a
				for c := 0; c < 3; c++ {
					v := row[4*x+c]
					if a != 255 {
						if a == 0 {
							v = 0
						} else {
							v = uint8((uint32(v)*255 + uint32(a)/2) / uint32(a))
						}
					}
					src[3*x+c] = v
				}
			}
			return
		}
	case *image.Gray:
		row := m.Pix[m.PixOffset(b.Min.X, y):]
		for x := 0; x < b.Dx(); x++ {
			for c := 0; c < n; c++ {
				src[n*x+c] = row[x]
			}
			alpha[x] = 255
		}
		return
	case *image.CMYK:
		row := m.Pix[m.PixOffset(b.Min.X, y):]
		copy(src, row[:4*b.Dx()])
		for x := range alpha {
			alpha[x] = 255
		}
		return
	case *image.YCbCr:
		if n == 3 {
			for x := 0; x < b.Dx(); x++ {
				yi := m.YOffset(b.Min.X+x, y)
				ci := m.COffset(b.Min.X+x, y)
				src[3*x], src[3*x+1], src[3*x+2] = color.YCbCrToRGB(m.Y[yi], m.Cb[ci], m.Cr[ci])
				alpha[x] = 255
			}
			return
		}
	}
	for x := 0; x < b.Dx(); x++ {
		c := color.NRGBAModel.Convert(img.At(b.Min.X+x, y)).(color.NRGBA)
		alpha[x] = c.A
		if n == 1 {
			src[x] = color.GrayModel.Convert(color.NRGBA{c.R, c.G, c.B, 255}).(color.Gray).Y
		} else {
			src[3*x], src[3*x+1], src[3*x+2] = c.R, c.G, c.B
		}
	}
}

func write8(out image.Image, y int, dst, alpha []byte, n int) {
	switch m := out.(type) {
	case *image.NRGBA:
		row := m.Pix[m.PixOffset(m.Rect.Min.X, y):]
		for x := 0; x < m.Rect.Dx(); x++ {
			if n == 1 {
				row[4*x], row[4*x+1], row[4*x+2] = dst[x], dst[x], dst[x]
			} else {
				row[4*x], row[4*x+1], row[4*x+2] = dst[3*x], dst[3*x+1], dst[3*x+2]
			}
			row[4*x+3] = alpha[x]
		}
	case *image.Gray:
		copy(m.Pix[m.PixOffset(m.Rect.Min.X, y):], dst[:m.Rect.Dx()])
	case *image.CMYK:
		copy(m.Pix[m.PixOffset(m.Rect.Min.X, y):], dst[:4*m.Rect.Dx()])
	}
}

func (t *Transform) rows16(img image.Image, out image.Image, y0, y1 int) {
	b := img.Bounds()
	w := b.Dx()
	n := t.nIn
	src := make([]uint16, w*n)
	dst := make([]uint16, w*t.nOut)
	alpha := make([]uint16, w)
	for y := y0; y < y1; y++ {
		for x := 0; x < w; x++ {
			c := color.NRGBA64Model.Convert(img.At(b.Min.X+x, y)).(color.NRGBA64)
			alpha[x] = c.A
			if n == 1 {
				src[x] = color.Gray16Model.Convert(color.NRGBA64{c.R, c.G, c.B, 0xffff}).(color.Gray16).Y
			} else {
				src[3*x], src[3*x+1], src[3*x+2] = c.R, c.G, c.B
			}
		}
		t.Words(dst, src)
		for x := 0; x < w; x++ {
			switch m := out.(type) {
			case *image.NRGBA64:
				c := color.NRGBA64{A: alpha[x]}
				if t.nOut == 1 {
					c.R, c.G, c.B = dst[x], dst[x], dst[x]
				} else {
					c.R, c.G, c.B = dst[3*x], dst[3*x+1], dst[3*x+2]
				}
				m.SetNRGBA64(b.Min.X+x, y, c)
			case *image.Gray16:
				m.SetGray16(b.Min.X+x, y, color.Gray16{dst[x]})
			case *image.CMYK:
				m.SetCMYK(b.Min.X+x, y, color.CMYK{uint8(dst[4*x] >> 8), uint8(dst[4*x+1] >> 8), uint8(dst[4*x+2] >> 8), uint8(dst[4*x+3] >> 8)})
			}
		}
	}
}

// paletted converts a palette image's colours.
func (t *Transform) paletted(p *image.Paletted) (image.Image, error) {
	if t.dst != SpaceRGB {
		return nil, fmt.Errorf("%w: palette image to %v", ErrUnsupported, t.dst)
	}
	src := make([]byte, 3*len(p.Palette))
	alpha := make([]byte, len(p.Palette))
	for i, c := range p.Palette {
		n := color.NRGBAModel.Convert(c).(color.NRGBA)
		src[3*i], src[3*i+1], src[3*i+2], alpha[i] = n.R, n.G, n.B, n.A
	}
	dst := make([]byte, len(src))
	t.Bytes(dst, src)
	pal := make(color.Palette, len(p.Palette))
	for i := range pal {
		pal[i] = color.NRGBA{dst[3*i], dst[3*i+1], dst[3*i+2], alpha[i]}
	}
	q := *p
	q.Pix = append([]uint8(nil), p.Pix...)
	q.Palette = pal
	return &q, nil
}
