package jxl

import (
	"image"
)

// step is where the pixels of a picture go in an image: the first one, and how
// far apart those next to and below each other are.
type step struct{ at, x, y int }

// turned returns the size of an image in the right orientation (that of Exif)
// and where the pixels go, which are unit numbers apart.
func turned(orientation, w, h, unit int) (outW, outH int, s step) {
	outW, outH = w, h
	if orientation > 4 {
		outW, outH = h, w
	}
	row := outW * unit
	right, bottom := (outW-1)*unit, (outH-1)*row
	switch orientation {
	case 2:
		s = step{right, -unit, row}
	case 3:
		s = step{right + bottom, -unit, -row}
	case 4:
		s = step{bottom, unit, -row}
	case 5:
		s = step{0, row, unit}
	case 6:
		s = step{right, row, -unit}
	case 7:
		s = step{right + bottom, -row, -unit}
	case 8:
		s = step{bottom, -row, unit}
	default:
		s = step{0, unit, row}
	}
	return outW, outH, s
}

// image makes an image of a picture. With only8 it has 8 bits, no matter how
// many the picture has.
func (h *imageHeader) image(p *picture, only8 bool) image.Image {
	wide := !only8 && (h.depth.bits > 8 || h.depth.exponent > 0)
	p = h.addInks(p)
	a := h.alpha()
	size := 1
	if wide {
		size = 2
	}
	if a < 0 && h.color.space == spaceGray {
		w, ht, s := turned(h.orientation, p.w, p.h, size)
		pix := make([]byte, w*ht*size)
		bands(p.h, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				put(pix[:], s.at+y*s.y, s.x, p.color[0].row(y), wide)
			}
		})
		r := image.Rect(0, 0, w, ht)
		if wide {
			return &image.Gray16{Pix: pix, Stride: w * size, Rect: r}
		}
		return &image.Gray{Pix: pix, Stride: w * size, Rect: r}
	}
	w, ht, s := turned(h.orientation, p.w, p.h, 4*size)
	pix := make([]byte, w*ht*4*size)
	associated := a >= 0 && h.extra[a].associated
	bands(p.h, func(y0, y1 int) {
		limited := make([]float32, p.w)
		for y := y0; y < y1; y++ {
			at := s.at + y*s.y
			var alpha []float32
			if a >= 0 {
				alpha = p.extra[a].row(y)
			}
			for c := range p.color {
				row := p.color[c].row(y)
				if associated {
					for x, v := range row {
						limited[x] = min(v, alpha[x])
					}
					row = limited
				}
				put(pix, at+c*size, s.x, row, wide)
			}
			if a >= 0 {
				put(pix, at+3*size, s.x, alpha, wide)
				continue
			}
			for x, i := 0, at+3*size; x < p.w; x, i = x+1, i+s.x {
				for k := range size {
					pix[i+k] = 0xff
				}
			}
		}
	})
	r, stride := image.Rect(0, 0, w, ht), w*4*size
	switch {
	case wide && associated:
		return &image.RGBA64{Pix: pix, Stride: stride, Rect: r}
	case wide:
		return &image.NRGBA64{Pix: pix, Stride: stride, Rect: r}
	case associated:
		return &image.RGBA{Pix: pix, Stride: stride, Rect: r}
	}
	return &image.NRGBA{Pix: pix, Stride: stride, Rect: r}
}

// put writes numbers from 0 to 1 to every step-th place.
func put(pix []byte, at, step int, row []float32, wide bool) {
	if wide {
		for _, v := range row {
			n := level(v, 65535)
			pix[at], pix[at+1] = byte(n>>8), byte(n)
			at += step
		}
		return
	}
	for _, v := range row {
		pix[at] = byte(level(v, 255))
		at += step
	}
}

// level also takes what is no number for 0.
func level(v, top float32) uint32 {
	v = v*top + 0.5
	if !(v > 0) {
		return 0
	}
	return uint32(min(v, top))
}

// addInks puts spot colors on a picture, and the black of CMYK. What frames
// share stays as it is.
func (h *imageHeader) addInks(p *picture) *picture {
	copied := false
	for i := range h.extra {
		e := &h.extra[i]
		if e.kind != extraSpot && e.kind != extraBlack {
			continue
		}
		if !copied {
			q := *p
			for c := range q.color {
				q.color[c].pix = append([]float32(nil), q.color[c].pix...)
			}
			p, copied = &q, true
		}
		for c := range p.color {
			ink := p.extra[i].pix
			for x, v := range p.color[c].pix {
				if e.kind == extraBlack {
					p.color[c].pix[x] = v * ink[x]
					continue
				}
				m := e.spot[3] * ink[x]
				p.color[c].pix[x] = m*e.spot[c] + (1-m)*v
			}
		}
	}
	return p
}
