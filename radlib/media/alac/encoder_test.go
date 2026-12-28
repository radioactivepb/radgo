package alac

import (
	"encoding/binary"
	"math/bits"
	"math/rand/v2"
)

// An encoder for tests. It does not try to make packets small; it uses every
// part of the format at random.

type bitWriter struct {
	b []byte
	n int
}

func (w *bitWriter) put(v uint32, n int) {
	for i := n - 1; i >= 0; i-- {
		if w.n%8 == 0 {
			w.b = append(w.b, 0)
		}
		w.b[w.n/8] |= byte(v>>i&1) << (7 - w.n%8)
		w.n++
	}
}

func (w *bitWriter) ones(n int) {
	for range n {
		w.put(1, 1)
	}
}

func (c config) bytes() []byte {
	b := binary.BigEndian.AppendUint32(nil, uint32(c.frames))
	b = append(b, 0, byte(c.depth), byte(c.factor), byte(c.mean), c.maxParam, byte(c.channels), 0, 255)
	b = binary.BigEndian.AppendUint32(b, 0)
	b = binary.BigEndian.AppendUint32(b, 0)
	return binary.BigEndian.AppendUint32(b, uint32(c.rate))
}

// golomb writes a number in the code of the given k; max is the bits of one
// that follows as it is, and m the factor of the prefix.
func (w *bitWriter) golomb(n uint32, k int, m uint32, max int) {
	q := n / m
	if q >= maxPrefix {
		w.ones(maxPrefix)
		w.put(n, max)
		return
	}
	w.ones(int(q))
	w.put(0, 1)
	if rest := n % m; rest > 0 {
		w.put(rest+1, k)
	} else {
		w.put(0, k-1)
	}
}

func (w *bitWriter) residuals(s []int32, size int, factor uint32, c *config) {
	mean := c.mean
	limit := int(c.maxParam)
	zero := uint32(0)
	for i := 0; i < len(s); {
		k := min(31-bits.LeadingZeros32(mean>>meanShift+3), limit)
		v := uint32(s[i]<<1 ^ s[i]>>31)
		n := v - zero
		w.golomb(n, k, 1<<k-1, size)
		i++
		mean += factor*v - uint32(uint64(factor)*uint64(mean)>>meanShift)
		if n > maxMean {
			mean = maxMean
		}
		zero = 0
		if mean >= 128 || i == len(s) {
			continue
		}
		run := uint32(0)
		for i < len(s) && s[i] == 0 && run < maxMean {
			i++
			run++
		}
		k = bits.LeadingZeros32(mean) - 24 + int(mean+16)>>6
		w.golomb(run, k, uint32(1<<k-1)&(1<<limit-1), runBits)
		if zero = 1; run >= maxMean {
			zero = 0
		}
		mean = 0
	}
}

// errorsOf turns samples into the errors of the predictor.
func errorsOf(s []int32, coef []int16, size, shift int) []int32 {
	e := make([]int32, len(s))
	cut := 32 - size
	order := len(coef)
	for j := range s {
		switch {
		case order == 0 || j == 0:
			e[j] = s[j]
		case order == 31 || j <= order:
			e[j] = (s[j] - s[j-1]) << cut >> cut
		default:
			// The decoder's own step, with an error of 0, gives the guess;
			// with the right one it changes the coefficients.
			step := append([]int32(nil), s[j-order-1:j+1]...)
			step[order+1] = 0
			predictStep(step, append([]int16(nil), coef...), size, shift)
			e[j] = (s[j] - step[order+1]) << cut >> cut
			step[order+1] = e[j]
			predictStep(step, coef, size, shift)
		}
	}
	return e
}

func predictStep(s []int32, coef []int16, size, shift int) { predictAny(s, coef, size, shift) }

// usual are the elements that Apple's encoder divides the channels into. It
// is the only way that FFmpeg reads.
var usual = [maxChannels + 1][]int{{}, {1}, {2}, {1, 2}, {1, 2, 1}, {1, 2, 2}, {1, 2, 2, 1}, {1, 2, 2, 1, 1}, {1, 2, 2, 2, 1}}

// packet encodes interleaved samples. With plain set it leaves out what
// FFmpeg does not read.
func (c config) packet(r *rand.Rand, pcm []int32, plain bool) []byte {
	var w bitWriter
	parts := usual[c.channels]
	frames := len(pcm) / c.channels
	for next := 0; next < c.channels; {
		if !plain && r.IntN(4) == 0 {
			w.put(tagFill, 3)
			n := r.IntN(20)
			if n < 15 {
				w.put(uint32(n), 4)
			} else {
				w.put(15, 4)
				w.put(uint32(n-14), 8)
			}
			for range n {
				w.put(r.Uint32(), 8)
			}
		}
		if !plain && r.IntN(4) == 0 {
			w.put(tagData, 3)
			w.put(0, 4)
			align := r.IntN(2)
			w.put(uint32(align), 1)
			w.put(3, 8)
			if align == 1 && w.n%8 != 0 {
				w.put(0, 8-w.n%8)
			}
			w.put(r.Uint32(), 24)
		}
		n := 1
		if c.channels-next >= 2 && r.IntN(3) > 0 {
			n = 2
		}
		if plain {
			n, parts = parts[0], parts[1:]
		}
		var ch [2][]int32
		for i := range n {
			for f := range frames {
				ch[i] = append(ch[i], pcm[f*c.channels+int(order[c.channels][next+i])])
			}
		}
		next += n
		w.put(uint32(n-1), 3)
		w.put(0, 4+12)
		partial := frames != c.frames || r.IntN(4) == 0
		cut := 0
		stored := r.IntN(6) == 0
		if !stored {
			cut = 8 * r.IntN(3)
			for c.depth-cut+n-1 > 32 {
				cut += 8
			}
			if cut >= c.depth {
				cut = 8
			}
		}
		put1 := func(b bool) {
			if b {
				w.put(1, 1)
			} else {
				w.put(0, 1)
			}
		}
		put1(partial)
		w.put(uint32(cut/8), 2)
		put1(stored)
		if partial {
			w.put(uint32(frames), 32)
		}
		if stored {
			for f := range frames {
				for i := range n {
					w.put(uint32(ch[i][f]), c.depth)
				}
			}
			continue
		}
		size := c.depth - cut + n - 1
		low := [2][]int32{}
		for i := range n {
			for f, v := range ch[i] {
				low[i] = append(low[i], v&(1<<cut-1))
				ch[i][f] = v >> cut
			}
		}
		mixShift, mix := 0, 0
		if n == 2 {
			mixShift = r.IntN(4)
			mix = r.IntN(1<<mixShift + 1)
			if mix != 0 {
				for f := range ch[0] {
					l, rr := ch[0][f], ch[1][f]
					v := l - rr
					u := rr + int32(mix)*v>>mixShift
					ch[0][f], ch[1][f] = u, v
				}
			}
		}
		w.put(uint32(mixShift), 8)
		w.put(uint32(mix), 8)
		type params struct {
			mode, factor int
			errs         []int32
		}
		var ps [2]params
		for i := range n {
			p := params{mode: r.IntN(4) / 3 * 15, factor: 1 + r.IntN(7)}
			orderN := []int{0, 1, 4, 5, 6, 8, 13, 30, 31}[r.IntN(9)]
			coef := make([]int16, orderN)
			shift := 1 + r.IntN(12)
			for i := range coef {
				coef[i] = int16(r.IntN(400) - 200)
			}
			w.put(uint32(p.mode), 4)
			w.put(uint32(shift), 4)
			w.put(uint32(p.factor), 3)
			w.put(uint32(orderN), 5)
			for _, v := range coef {
				w.put(uint32(v), 16)
			}
			p.errs = errorsOf(ch[i], coef, size, shift)
			if p.mode != 0 {
				p.errs = errorsOf(p.errs, make([]int16, 31), size, 0)
			}
			ps[i] = p
		}
		if cut > 0 {
			for f := range frames {
				for i := range n {
					w.put(uint32(low[i][f]), cut)
				}
			}
		}
		for i := range n {
			w.residuals(ps[i].errs, size, c.factor*uint32(ps[i].factor)/4, &c)
		}
	}
	w.put(tagEnd, 3)
	return w.b
}
