package flac

import (
	"crypto/md5"
	"encoding/binary"
	"math"
	"math/bits"
	"math/rand/v2"
)

// This file is a small FLAC encoder for the tests. It does not try to
// compress well: it picks subframe types, predictors, partitions and
// parameters at random, so that streams hold everything the format
// allows, except predictors as long as the block, which the flac tool
// refuses. TestReferenceDecoder checks with the flac tool that what it
// writes is FLAC.

type bitWriter struct {
	b []byte
	n uint // bits used in the last byte, 0 to 7
}

func (w *bitWriter) bits(v uint64, k uint) {
	for i := int(k) - 1; i >= 0; i-- {
		if w.n == 0 {
			w.b = append(w.b, 0)
		}
		w.b[len(w.b)-1] |= byte(v>>i&1) << (7 - w.n)
		w.n = (w.n + 1) & 7
	}
}

func (w *bitWriter) unary(q uint64) {
	for ; q >= 32; q -= 32 {
		w.bits(0, 32)
	}
	w.bits(1, uint(q)+1)
}

func (w *bitWriter) align() { w.n = 0 }

// number writes v like UTF-8, extended to 7 bytes.
func (w *bitWriter) number(v uint64) {
	if v < 0x80 {
		w.bits(v, 8)
		return
	}
	n := 2
	for v>>(6*(n-1)+7-n) != 0 {
		n++
	}
	w.bits(uint64(0xff<<(8-n)&0xff)|v>>(6*(n-1)), 8)
	for i := n - 2; i >= 0; i-- {
		w.bits(0x80|v>>(6*i)&0x3f, 8)
	}
}

// synth describes a stream to make.
type synth struct {
	rng      *rand.Rand
	rate     int
	bps      int
	variable bool   // blocks of different sizes
	block    int    // block size, the largest one when variable
	minmax   [2]int // block sizes for STREAMINFO, when not the right ones
	noTotal  bool
	table    []seekPoint // written when not nil
	comments []string
	prefix   []byte // before "fLaC"

	pcm    [][]int32 // the samples, by channel
	starts []int     // offsets of the frames, and the end, in the result
	audio  int       // offset of the first frame
}

func newSynth(seed uint64, bps, channels, n int) *synth {
	s := &synth{rng: rand.New(rand.NewPCG(seed, 99)), rate: 44100, bps: bps, block: 192, pcm: make([][]int32, channels)}
	for c := range s.pcm {
		s.pcm[c] = signal(s.rng, bps, n)
	}
	return s
}

// signal returns n samples made of stretches of different kinds.
func signal(rng *rand.Rand, bps, n int) []int32 {
	out := make([]int32, 0, n)
	top := math.Ldexp(1, bps-1) - 1
	for len(out) < n {
		kind, amp, freq := rng.IntN(7), rng.Float64(), rng.Float64()*0.3
		zeros := rng.IntN(bps)
		for i := range min(50+rng.IntN(600), n-len(out)) {
			var v float64
			switch kind {
			case 0: // silence
			case 1: // a constant
				v = amp * top
			case 2, 3: // a tone with a little noise
				v = (math.Sin(float64(i)*freq)*0.99 + rng.Float64()*0.01) * amp * top
			case 4: // noise
				v = (rng.Float64()*2 - 1) * top
			case 5: // the ends of the range
				v = top
				if rng.IntN(2) == 0 {
					v = -top - 1
				}
			case 6: // low bits that are 0
				v = float64(int64((rng.Float64()*2-1)*amp*top) >> zeros << zeros)
			}
			out = append(out, int32(v))
		}
	}
	return out
}

// interleaved returns the samples in the order the Reader gives them.
func (s *synth) interleaved() []int32 {
	out := make([]int32, 0, len(s.pcm)*len(s.pcm[0]))
	for i := range s.pcm[0] {
		for _, ch := range s.pcm {
			out = append(out, ch[i])
		}
	}
	return out
}

func block(kind byte, last bool, body []byte) []byte {
	if last {
		kind |= 0x80
	}
	return append([]byte{kind, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
}

func (s *synth) encode() []byte {
	n := len(s.pcm[0])
	var frames []byte
	s.starts = []int{0}
	for pos, num := 0, 0; pos < n; num++ {
		size := s.block
		if s.variable {
			size = 1 + s.rng.IntN(s.block)
			if s.rng.IntN(4) == 0 {
				size = min(192<<s.rng.IntN(5), s.block)
			}
		}
		size = min(size, n-pos)
		at := uint64(num)
		if s.variable {
			at = uint64(pos)
		}
		frames = append(frames, s.frame(at, pos, size)...)
		pos += size
		s.starts = append(s.starts, len(frames))
	}

	be := binary.BigEndian
	info := be.AppendUint16(nil, uint16(s.block))
	if s.variable {
		info = be.AppendUint16(nil, 16)
	}
	info = be.AppendUint16(info, uint16(s.block))
	if s.minmax != [2]int{} {
		info = be.AppendUint16(be.AppendUint16(nil, uint16(s.minmax[0])), uint16(s.minmax[1]))
	}
	info = append(info, make([]byte, 6)...)
	total := uint64(n)
	if s.noTotal {
		total = 0
	}
	info = be.AppendUint64(info, uint64(s.rate)<<44|uint64(len(s.pcm)-1)<<41|uint64(s.bps-1)<<36|total)
	sum := md5.New()
	var b [4]byte
	for _, v := range s.interleaved() {
		binary.LittleEndian.PutUint32(b[:], uint32(v))
		sum.Write(b[:(s.bps+7)/8])
	}
	info = sum.Sum(info)

	out := append([]byte(nil), s.prefix...)
	out = append(out, "fLaC"...)
	out = append(out, block(0, false, info)...)
	if s.table != nil {
		var t []byte
		for _, p := range s.table {
			t = be.AppendUint64(t, uint64(p.sample))
			t = be.AppendUint64(t, uint64(p.offset))
			t = be.AppendUint16(t, 0)
		}
		out = append(out, block(3, false, t)...)
	}
	if s.comments != nil {
		le := binary.LittleEndian
		c := append(le.AppendUint32(nil, 5), "synth"...)
		c = le.AppendUint32(c, uint32(len(s.comments)))
		for _, x := range s.comments {
			c = append(le.AppendUint32(c, uint32(len(x))), x...)
		}
		out = append(out, block(4, false, c)...)
	}
	out = append(out, block(1, true, make([]byte, s.rng.IntN(50)))...)
	s.audio = len(out)
	for i := range s.starts {
		s.starts[i] += s.audio
	}
	return append(out, frames...)
}

// frame encodes the samples from pos on.
func (s *synth) frame(num uint64, pos, size int) []byte {
	rng := s.rng
	w := &bitWriter{}
	w.bits(0x7ffc, 15)
	w.bits(uint64(btoi(s.variable)), 1)

	blockCode, extra := uint64(7), uint(16)
	if size <= 256 && rng.IntN(2) == 0 {
		blockCode, extra = 6, 8
	}
	if size == 192 && rng.IntN(2) == 0 {
		blockCode, extra = 1, 0
	}
	for c := range 16 {
		if (c >= 8 && size == 1<<c || c >= 2 && c <= 5 && size == 144<<c) && rng.IntN(2) == 0 {
			blockCode, extra = uint64(c), 0
		}
	}
	rateCode := uint64(0)
	switch {
	case s.rate == 44100 && rng.IntN(2) == 0:
		rateCode = 9
	case s.rate <= 65535 && rng.IntN(2) == 0:
		rateCode = 13
	case s.rate%10 == 0 && s.rate <= 655350 && rng.IntN(2) == 0:
		rateCode = 14
	case s.rate%1000 == 0 && s.rate <= 255000:
		rateCode = 12
	}
	w.bits(blockCode, 4)
	w.bits(rateCode, 4)

	ch := make([][]int64, len(s.pcm))
	width := make([]int, len(ch))
	for c := range ch {
		ch[c], width[c] = make([]int64, size), s.bps
		for i, v := range s.pcm[c][pos : pos+size] {
			ch[c][i] = int64(v)
		}
	}
	chanCode := uint64(len(ch) - 1)
	if len(ch) == 2 && rng.IntN(5) > 0 {
		mode := rng.IntN(3)
		chanCode = uint64(8 + mode)
		for i, l := range ch[0] {
			r := ch[1][i]
			switch mode {
			case 0:
				ch[1][i] = l - r
			case 1:
				ch[0][i] = l - r
			case 2:
				ch[0][i], ch[1][i] = (l+r)>>1, l-r
			}
		}
		width[btoi(mode != 1)]++
	}
	w.bits(chanCode, 4)
	bitsCode := map[int]uint64{8: 1, 12: 2, 16: 4, 20: 5, 24: 6, 32: 7}[s.bps]
	if rng.IntN(4) == 0 {
		bitsCode = 0
	}
	w.bits(bitsCode, 3)
	w.bits(0, 1)
	w.number(num)
	w.bits(uint64(size-1), extra)
	switch rateCode {
	case 12:
		w.bits(uint64(s.rate/1000), 8)
	case 13:
		w.bits(uint64(s.rate), 16)
	case 14:
		w.bits(uint64(s.rate/10), 16)
	}
	w.bits(uint64(slowCRC(w.b, 8, 0x07)), 8)
	for c := range ch {
		s.subframe(w, ch[c], width[c])
	}
	w.align()
	w.bits(uint64(slowCRC(w.b, 16, 0x8005)), 16)
	return w.b
}

func btoi(b bool) int {
	if b {
		return 1
	}
	return 0
}

// slowCRC computes a CRC bit by bit.
func slowCRC(b []byte, width uint, poly uint32) uint32 {
	c := uint32(0)
	for _, x := range b {
		c ^= uint32(x) << (width - 8)
		for range 8 {
			c <<= 1
			if c>>width != 0 {
				c ^= 1<<width | poly
			}
		}
	}
	return c
}

func (s *synth) subframe(w *bitWriter, x []int64, bps int) {
	rng := s.rng
	all := int64(0)
	same := true
	for _, v := range x {
		all |= v
		same = same && v == x[0]
	}
	wasted := 0
	if all != 0 && rng.IntN(4) > 0 {
		wasted = min(bits.TrailingZeros64(uint64(all)), bps-1)
	}
	y := make([]int64, len(x))
	for i, v := range x {
		y[i] = v >> wasted
	}
	head := func(kind int) {
		w.bits(uint64(kind), 7)
		w.bits(uint64(btoi(wasted > 0)), 1)
		if wasted > 0 {
			w.unary(uint64(wasted - 1))
		}
		bps -= wasted
	}
	if same && rng.IntN(8) > 0 {
		head(0)
		w.bits(uint64(y[0]), uint(bps))
		return
	}
	res := make([]int64, len(y))
	switch rng.IntN(8) {
	case 0:
	case 1, 2, 3: // fixed
		order := rng.IntN(min(4, len(y)-1) + 1)
		coef := [][]int64{{}, {1}, {2, -1}, {3, -3, 1}, {4, -6, 4, -1}}[order]
		if residuals(res, y, coef, 0) {
			head(8 + order)
			for _, v := range y[:order] {
				w.bits(uint64(v), uint(bps))
			}
			s.residual(w, res, order)
			return
		}
	default: // linear
		if len(y) == 1 {
			break
		}
		order := 1 + rng.IntN(min(32, len(y)-1))
		if rng.IntN(2) == 0 {
			order = min(order, 12)
		}
		prec := 1 + rng.IntN(15)
		shift := rng.IntN(16)
		lim := int64(1) << (prec - 1)
		coef := make([]int64, order)
		for i := range coef {
			coef[i] = int64(rng.IntN(5) - 2)
		}
		coef[0] += 2 << shift
		if order > 1 {
			coef[1] -= 1 << shift
		}
		if rng.IntN(6) == 0 { // the largest sums
			for i := range coef {
				coef[i] = lim - 1 - int64(rng.IntN(2))*(2*lim-1)
			}
		}
		for i := range coef {
			coef[i] = max(min(coef[i], lim-1), -lim)
		}
		if residuals(res, y, coef, shift) {
			head(31 + order)
			for _, v := range y[:order] {
				w.bits(uint64(v), uint(bps))
			}
			w.bits(uint64(prec-1), 4)
			w.bits(uint64(shift), 5)
			for _, c := range coef {
				w.bits(uint64(c), uint(prec))
			}
			s.residual(w, res, order)
			return
		}
	}
	head(1)
	for _, v := range y {
		w.bits(uint64(v), uint(bps))
	}
}

// residuals computes what a predictor leaves. It returns false when that
// does not fit 32 bits.
func residuals(res, y, coef []int64, shift int) bool {
	for i := len(coef); i < len(y); i++ {
		p := int64(0)
		for j, c := range coef {
			p += c * y[i-1-j]
		}
		res[i] = y[i] - p>>shift
		if res[i] != int64(int32(res[i])) || res[i] == math.MinInt32 {
			return false
		}
	}
	return true
}

func (s *synth) residual(w *bitWriter, res []int64, order int) {
	rng := s.rng
	po := 0
	for po < 15 && len(res)>>(po+1)<<(po+1) == len(res) && len(res)>>(po+1) >= order && len(res)>>(po+1) > 0 && rng.IntN(4) > 0 {
		po++
	}
	method := uint(rng.IntN(2))
	for _, v := range res[order:] {
		if v != int64(int32(v)<<1>>1) { // needs parameter 30
			method = 1
		}
	}
	size := len(res) >> po
	// Rice codes of large residuals with a small parameter are very long,
	// so such partitions are escaped.
	w.bits(uint64(method), 2)
	w.bits(uint64(po), 4)
	for p := range 1 << po {
		part := res[p*size : (p+1)*size]
		if p == 0 {
			part = part[order:]
		}
		sum, all := uint64(0), uint64(0)
		for _, v := range part {
			z := uint64(v<<1 ^ v>>63)
			sum, all = sum+z, max(all, z)
		}
		k := 0
		if len(part) > 0 {
			k = bits.Len64(sum / uint64(len(part)))
		}
		k = max(k+rng.IntN(3)-1, 0)
		if all >= 1<<31 {
			k = 30
		} else if k > 14 && method == 0 || k > 30 || rng.IntN(16) == 0 {
			w.bits(1<<(4+method)-1, 4+method)
			raw := uint(bits.Len64(all))
			w.bits(uint64(raw), 5)
			for _, v := range part {
				w.bits(uint64(v), raw)
			}
			continue
		}
		w.bits(uint64(k), 4+method)
		for _, v := range part {
			z := uint64(v<<1 ^ v>>63)
			w.unary(z >> k)
			w.bits(z, uint(k))
		}
	}
}
