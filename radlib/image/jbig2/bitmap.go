package jbig2

// bitmap is a picture with one byte for each pixel, 1 for black.
type bitmap struct {
	w, h int
	pix  []uint8
}

// maxSide bounds the sides of a bitmap, so that places can be added up.
const maxSide = 1 << 26

// newBitmap makes a white bitmap, and counts its pixels as work and memory.
func (d *decoder) newBitmap(w, h int) *bitmap {
	if w < 0 || h < 0 || w > maxSide || h > maxSide || int64(w)*int64(h) > d.maxPixels {
		tooLarge("a bitmap has too many pixels")
	}
	d.spend(area(w, h))
	d.hold(int64(w)*int64(h) + bitmapBytes)
	return &bitmap{w, h, make([]uint8, w*h)}
}

// bitmapBytes is about what a bitmap takes besides its pixels.
const bitmapBytes = 64

func (b *bitmap) bytes() int64 { return int64(len(b.pix)) + bitmapBytes }

// area is about how many pixels it takes time to go over: one with no width
// has rows all the same, and up to maxSide of them.
func area(w, h int) int64 { return int64(w+1) * int64(h+1) }

func (b *bitmap) row(y int) []uint8 { return b.pix[y*b.w:][:b.w] }

func (b *bitmap) at(x, y int) uint8 {
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return 0
	}
	return b.pix[y*b.w+x]
}

// cut returns a copy of the part of b that is w wide from x on.
func (d *decoder) cut(b *bitmap, x, w int) *bitmap {
	out := d.newBitmap(w, b.h)
	for y := range b.h {
		copy(out.row(y), b.row(y)[x:x+w])
	}
	return out
}

func (b *bitmap) fill() {
	for i := range b.pix {
		b.pix[i] = 1
	}
}

// Ways to lay a bitmap over another.
const (
	opOr = iota
	opAnd
	opXor
	opXnor
	opReplace
)

// lay puts s onto b with its upper left corner at x, y.
func (d *decoder) lay(b, s *bitmap, x, y, op int) {
	x0, x1 := max(0, -x), min(s.w, b.w-x)
	y0, y1 := max(0, -y), min(s.h, b.h-y)
	d.spend(16)
	if x0 >= x1 || y0 >= y1 {
		return
	}
	d.spend(int64(x1-x0) * int64(y1-y0))
	for j := y0; j < y1; j++ {
		from, to := s.row(j)[x0:x1], b.row(y + j)[x+x0:]
		to = to[:len(from)]
		switch op {
		case opOr:
			for i, v := range from {
				to[i] |= v
			}
		case opAnd:
			for i, v := range from {
				to[i] &= v
			}
		case opXor:
			for i, v := range from {
				to[i] ^= v
			}
		case opXnor:
			for i, v := range from {
				to[i] ^= v ^ 1
			}
		default:
			copy(to, from)
		}
	}
}
