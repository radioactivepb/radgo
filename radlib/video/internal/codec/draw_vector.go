//go:build (amd64 || arm64) && !purego

package codec

import "unsafe"

//go:noescape
func scaleRow(dst *uint32, src *byte, p *pick, blocks int, words bool, round, shift uint32)

//go:noescape
func widenBytes(dst *uint32, src *byte, blocks int, shift uint32)

//go:noescape
func widenWords(dst *uint32, src *uint16, blocks int, shift uint32)

//go:noescape
func mixRow(dst, a, b *uint32, blocks int, v uint32)

//go:noescape
func addMixedRow(dst, a, b *uint32, blocks int, v uint32)

//go:noescape
func showRow(dst *byte, y, cb, cr *uint32, blocks int, c *Colours)

//go:noescape
func toneRow(dst *byte, y, cb, cr *uint32, blocks int, c *Tones)

//go:noescape
func fillBytes(dst *uint16, rows *[7]*byte, blocks int)

//go:noescape
func fillWords(dst *uint16, rows *[7]*byte, blocks int, down uint32)

// ScaleRow mixes the samples of src as p says, with 8 bits after the point,
// and rounds the last round bits of the results away. dst has room for whole
// blocks.
func ScaleRow(dst []uint32, src []byte, p *Picks, round uint) {
	_, _ = dst[8*len(p.blocks)-1], src[p.need-1]
	scaleRow(&dst[0], &src[0], &p.blocks[0], len(p.blocks), p.words, 1<<round>>1, uint32(round))
}

// WidenBytes sets dst to the samples of src, shifted left. It returns how many
// it has done: whole blocks.
func WidenBytes(dst []uint32, src []byte, shift uint) int {
	n := min(len(dst), len(src)) &^ 7
	if n > 0 {
		widenBytes(&dst[0], &src[0], n/8, uint32(shift))
	}
	return n
}

// WidenWords is WidenBytes for samples of 16 bits.
func WidenWords(dst []uint32, src []uint16, shift uint) int {
	n := min(len(dst), len(src)) &^ 7
	if n > 0 {
		widenWords(&dst[0], &src[0], n/8, uint32(shift))
	}
	return n
}

// MixRow sets each element of dst to a*(256-v) + b*v, and with add it adds
// that. The length of dst is of whole blocks.
func MixRow(dst, a, b []uint32, v uint32, add bool) {
	n := len(dst) / 8
	if n == 0 {
		return
	}
	_, _ = a[8*n-1], b[8*n-1]
	if add {
		addMixedRow(&dst[0], &a[0], &b[0], n, v)
	} else {
		mixRow(&dst[0], &a[0], &b[0], n, v)
	}
}

// ShowRow turns sums with 16 bits after the point into pixels, each of four
// bytes: blue, green, red and 255. It returns how many it has done: whole
// blocks.
func ShowRow(dst []byte, y, cb, cr []uint32, c *Colours) int {
	n := len(dst) / 32
	if n > 0 {
		_, _, _ = y[8*n-1], cb[8*n-1], cr[8*n-1]
		showRow(&dst[0], &y[0], &cb[0], &cr[0], n, c)
	}
	return 8 * n
}

// ToneRow is ShowRow for colours that go through tables, as yuv.Tables.Show says.
func ToneRow(dst []byte, y, cb, cr []uint32, c *Tones) int {
	n := len(dst) / 32
	if n > 0 {
		_, _, _ = y[8*n-1], cb[8*n-1], cr[8*n-1]
		toneRow(&dst[0], &y[0], &cb[0], &cr[0], n, c)
	}
	return 8 * n
}

// FillBytes makes up a row of samples from the rows
//
//	9*(r[0]+r[1]) - (r[2]+r[3]) + 4*r[4] - 2*(r[5]+r[6])
//
// with 4 bits after the point, and nothing below 0 or above 255. It returns how
// many it has done.
func FillBytes(dst []uint16, r *[7][]byte) int {
	n := len(dst) / 16
	if n > 0 {
		var rows [7]*byte
		for i, s := range r {
			rows[i] = &s[:16*n][0]
		}
		fillBytes(&dst[0], &rows, n)
	}
	return 16 * n
}

// FillWords is FillBytes for samples of 16 bits. The results are shifted right
// by down, and no more than 16 bits are left.
func FillWords(dst []uint16, r *[7][]uint16, down uint) int {
	n := len(dst) / 16
	if n > 0 {
		var rows [7]*byte
		for i, s := range r {
			rows[i] = (*byte)(unsafe.Pointer(&s[:16*n][0]))
		}
		fillWords(&dst[0], &rows, n, uint32(down))
	}
	return 16 * n
}
