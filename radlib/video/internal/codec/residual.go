package codec

// The residual of AV1 and VP9 in vector code: inverse transforms of 16-bit
// numbers, which gen_itx16.go compiles from the Go versions in the packages of
// the decoders. They are exact as long as no number in between leaves 16
// bits; Transform2D.Limit says for which coefficients that is certain.

// wordTransform is a one-dimensional transform of as many columns as a vector
// has words, from src to dst.
type wordTransform func(dst, src *int16)

// Pass is one of the two passes of an inverse transform.
type Pass struct {
	transform *[3]wordTransform // nil for a multiplication
	times     int               // the number, times times plus mul/32768
	mul       int
	gain      float64 // the most that one number of the input adds to one of the output
	inside    float64 // and to one in between
}

// The passes by size, 4<<i numbers.
var AV1DCT, AV1ADST, VP9DCT, VP9ADST = passes(av1DCTWords[:]), passes(av1ADSTWords[:]), passes(vp9DCTWords[:]), passes(vp9ADSTWords[:])

// AV1Identity are the identity transforms: multiplications by 5793/4096, 2,
// 11586/4096 and 4.
var AV1Identity = []Pass{
	{times: 1, mul: (5793 - 4096) * 8, gain: 1.415},
	{times: 2, gain: 2},
	{times: 2, mul: (11586 - 2*4096) * 8, gain: 2.829},
	{times: 4, gain: 4},
}

func passes(t [][3]wordTransform) []Pass {
	p := make([]Pass, len(t))
	for i := range t {
		// The generator prints the gains of the transforms.
		p[i] = Pass{transform: &t[i], gain: 1.01, inside: 1.415}
	}
	return p
}

// Transform2D is the inverse transform of a block.
type Transform2D struct {
	W, H           int // at least 4, at most 64
	Row, Column    Pass
	Rect           bool // the coefficients are multiplied by 2896/4096 first
	RowShift       uint // after the rows, with rounding
	Shift          uint // after the columns, with rounding
	FlipLR, FlipUD bool
}

// Limit is how large the sum of the absolute values of the coefficients may be
// for Residual.Add.
func (t *Transform2D) Limit() int {
	most := max(t.Row.gain, t.Row.inside)
	// Rounding adds up to a half in each row, and a few in the steps.
	across := t.Row.gain / float64(int(1)<<t.RowShift)
	most = max(most, across*max(t.Column.gain, t.Column.inside))
	return int((32767 - 400) / most)
}

// maxWordLanes is the largest number of words in a vector.
const maxWordLanes = 16

// Residual does inverse transforms.
type Residual struct {
	in  [32 * 32]int16 // coefficients, zero between transforms
	mid [(4 + 64) * maxWordLanes]int16
	col [64 * 32]int16
	out [64 * maxWordLanes]int16
}

// Put sets the coefficient at row and column, which are below 32.
func (r *Residual) Put(row, column int, v int16) {
	r.in[(row&^(wordLanes-1))<<5+column*wordLanes+row&(wordLanes-1)] = v
}

// Add adds the inverse transform of the coefficients that were put, which are in the
// first rows and columns only, to samples from 0 to hi. It is only for
// processors where HaveTransforms is true.
func (r *Residual) Add(t *Transform2D, rows, columns int, dst []uint16, stride int, hi int) {
	const l = wordLanes
	_ = dst[(t.H-1)*stride+t.W-1]
	rows = (rows + 7) &^ 7 // or more than there are, which are zero
	from := min(t.H, 32)
	used := max(8, from)
	if t.Column.transform != nil {
		used = 8 << which(rows)
	}
	for c := 0; rows < used && c < t.W; c += l {
		clear(r.col[c*32+rows*l:][:(used-rows)*l])
	}
	mid := r.mid[4*l:]
	for y := 0; y < rows; y += l {
		in := r.in[y*32:][:32*l]
		if t.Rect {
			scaleWords(&in[0], &in[0], columns, 2896*8, 0)
		}
		if f := t.Row.transform; f != nil {
			f[which(columns)](&mid[0], &in[0])
			if t.RowShift != 0 {
				scaleWords(&mid[0], &mid[0], t.W, 1<<(15-t.RowShift), 0)
			}
		} else {
			scaleWords(&mid[0], &in[0], t.W, t.Row.mul, t.Row.times)
			if t.RowShift != 0 {
				scaleWords(&mid[0], &mid[0], t.W, 1<<(15-t.RowShift), 0)
			}
		}
		clear(in[:columns*l])
		// The rows become columns, 8 by 8.
		for x := 0; x < t.W; x += 8 {
			from, step := (4+x)*l, 2*l
			if t.FlipLR {
				from, step = (4+t.W-1-x)*l, -2*l
			}
			for k := 0; k < l && y+k < rows; k += 8 {
				transposeWords(&r.col[(x&^(l-1))*32+(y+k)*l+x&(l-1)], 2*l, &r.mid[from+k], step)
			}
		}
	}
	for x := 0; x < t.W; x += l {
		if f := t.Column.transform; f != nil {
			f[which(rows)](&r.out[0], &r.col[x*32])
		} else {
			scaleWords(&r.out[0], &r.col[x*32], t.H, t.Column.mul, t.Column.times)
		}
		from, step := 0, 2*l
		if t.FlipUD {
			from, step = (t.H-1)*l, -2*l
		}
		addWords(&dst[x], 2*stride, &r.out[from], step, min(l, t.W), t.H, 1<<(15-t.Shift), hi)
	}
}

// which is the version of a transform for n numbers that may not be zero.
func which(n int) int {
	switch {
	case n <= 8:
		return 0
	case n <= 16:
		return 1
	}
	return 2
}

// AddFlat adds v to w x h samples from 0 to hi. w and h are multiples of 4.
func AddFlat(dst []uint16, stride, w, h, v, hi int) {
	_ = dst[(h-1)*stride+w-1]
	if hasVectors && (w < wordLanes || w&(wordLanes-1) == 0) {
		addFlat(&dst[0], 2*stride, w, h, max(-hi, min(hi, v)), hi)
		return
	}
	for y := range h {
		row := dst[y*stride:][:w]
		for x, p := range row {
			row[x] = uint16(max(0, min(hi, int(p)+v)))
		}
	}
}
