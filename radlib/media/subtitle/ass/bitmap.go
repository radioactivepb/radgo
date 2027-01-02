package ass

import (
	"encoding/binary"
	"image"
)

// This file follows libass' ass_bitmap.c (ISC licence, see NOTICE).

// bitmap is a coverage picture whose first pixel is at x, y. A bitmap in a
// cache isn't changed any more.
type bitmap struct {
	x, y, w, h int
	pix        []uint8
	id         uint64 // names it in keys, once it is in one
}

func newBitmap(x, y, w, h int) *bitmap {
	return &bitmap{x: x, y: y, w: w, h: h, pix: make([]uint8, w*h)}
}

func (b *bitmap) resize(w, h int) {
	b.w, b.h = w, h
	if n := w * h; cap(b.pix) < n {
		b.pix = make([]uint8, n)
	} else {
		b.pix = b.pix[:n]
	}
}

func (b *bitmap) clone() *bitmap {
	c := *b
	c.id = 0
	c.pix = append([]uint8(nil), b.pix...)
	return &c
}

// overlap calls f with the rows that b and o, moved by dx, dy, share.
func (b *bitmap) overlap(o *bitmap, dx, dy int, f func(d, s []uint8)) {
	ox, oy := o.x+dx, o.y+dy
	x0, x1 := max(b.x, ox), min(b.x+b.w, ox+o.w)
	y0, y1 := max(b.y, oy), min(b.y+b.h, oy+o.h)
	if x0 >= x1 {
		return
	}
	for y := y0; y < y1; y++ {
		f(b.pix[(y-b.y)*b.w+x0-b.x:][:x1-x0], o.pix[(y-oy)*o.w+x0-ox:][:x1-x0])
	}
}

// add adds o, moved by dx, dy, and saturates.
func (b *bitmap) add(o *bitmap, dx, dy int) {
	b.overlap(o, dx, dy, func(d, s []uint8) {
		// Most of a picture is empty.
		for ; len(d) >= 8 && len(s) >= 8; d, s = d[8:], s[8:] {
			v := binary.LittleEndian.Uint64(s)
			if v == 0 {
				continue
			}
			if binary.LittleEndian.Uint64(d) == 0 {
				binary.LittleEndian.PutUint64(d, v)
				continue
			}
			for i, v := range s[:8] {
				d[i] = uint8(min(uint(d[i])+uint(v), 255))
			}
		}
		s = s[:len(d)]
		for i, v := range s {
			d[i] = uint8(min(uint(d[i])+uint(v), 255))
		}
	})
}

// fixOutline takes the letters themselves out of their border, so that
// translucent letters don't show it through.
func (b *bitmap) fixOutline(g *bitmap) {
	b.overlap(g, 0, 0, func(d, s []uint8) {
		s = s[:len(d)]
		for i, v := range s {
			if v != 0 {
				if o := d[i]; o > v {
					d[i] = o - v/2
				} else {
					d[i] = 0
				}
			}
		}
	})
}

// shift moves the picture right and down by less than a pixel, in 64ths. Its
// last column and row must be free.
func (b *bitmap) shift(sx, sy int) {
	if sx != 0 {
		for y := range b.h {
			row := b.pix[y*b.w:][:b.w]
			for x := len(row) - 1; x > 0; x-- {
				v := uint8(uint(row[x-1]) * uint(sx) >> 6)
				row[x-1] -= v
				row[x] += v
			}
		}
	}
	if sy != 0 {
		for y := b.h - 1; y > 0; y-- {
			a, c := b.pix[(y-1)*b.w:][:b.w], b.pix[y*b.w:][:b.w]
			for x, u := range a {
				v := uint8(uint(u) * uint(sy) >> 6)
				a[x] -= v
				c[x] += v
			}
		}
	}
}

// box blurs n times with the kernel 1 2 1, 2 4 2, 1 2 1.
func (b *bitmap) box(n int) {
	if n <= 0 || b.w == 0 || b.h == 0 {
		return
	}
	tmp := make([]uint16, 2*b.w)
	if n > 1 {
		for i, v := range b.pix {
			b.pix[i] = (v>>1 + 1) >> 1
		}
		for range n - 1 {
			b.boxPass(tmp)
		}
		for i, v := range b.pix {
			w := v << 2
			if v > 32 {
				w--
			}
			b.pix[i] = w
		}
	}
	b.boxPass(tmp)
}

func (b *bitmap) boxPass(tmp []uint16) {
	w := b.w
	col, sum := tmp[:w], tmp[w:][:w]
	line := func(y int, f func(x int, v uint16)) {
		src := b.pix[y*w:][:w]
		pix := uint16(src[0])
		old := pix
		for x := 1; x < w; x++ {
			v := uint16(src[x])
			t := pix + v
			pix = v
			f(x-1, old+t)
			old = t
		}
		f(w-1, old+pix)
	}
	line(0, func(x int, v uint16) { col[x], sum[x] = v, v })
	for y := 1; y < b.h; y++ {
		dst := b.pix[(y-1)*w:][:w]
		line(y, func(x int, v uint16) {
			t := col[x] + v
			col[x] = v
			dst[x] = uint8((sum[x] + t) >> 4)
			sum[x] = t
		})
	}
	dst := b.pix[(b.h-1)*w:][:w]
	for x := range dst {
		dst[x] = uint8((sum[x] + col[x]) >> 4)
	}
}

// clip takes out what isn't in the shape m, moved to at, or with inverse what
// is. Without inverse, b must lie in m's bounds.
func (b *bitmap) clip(m *bitmap, at image.Point, inverse bool) {
	all, none := ^uint64(0), uint64(0)
	if inverse {
		all, none = none, all
	}
	b.overlap(m, at.X, at.Y, func(d, s []uint8) {
		some := func(d, s []uint8) {
			s = s[:len(d)]
			for i, v := range s {
				if inverse {
					v = 255 - v
				}
				d[i] = uint8((uint(d[i])*uint(v) + 255) >> 8)
			}
		}
		for ; len(d) >= 8 && len(s) >= 8; d, s = d[8:], s[8:] {
			if v := binary.LittleEndian.Uint64(s); v == none {
				binary.LittleEndian.PutUint64(d, 0)
			} else if v != all && binary.LittleEndian.Uint64(d) != 0 {
				some(d[:8], s)
			}
		}
		some(d, s)
	})
}

func (b *bitmap) bounds() image.Rectangle { return image.Rect(b.x, b.y, b.x+b.w, b.y+b.h) }
