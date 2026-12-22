package flac

import "math/bits"

// maxHeader is the size of the longest frame header, in bytes.
const maxHeader = 16

// header is a decoded frame header (RFC 9639 section 9.1).
type header struct {
	variable bool   // number counts samples, not frames
	number   uint64 // frame or sample number
	block    int    // samples per channel
	rate     int    // 0 when it is the one of STREAMINFO
	channels int
	stereo   int // how a stereo pair is stored: 0 or one of the constants
	bits     int // 0 when it is the one of STREAMINFO
	size     int // bytes of the header, CRC-8 included
}

// Forms of header.stereo: which channel holds the side signal, and what
// the other one is.
const (
	leftSide = 1 + iota
	sideRight
	midSide
)

// parseHeader decodes the frame header at the start of b. It returns 1
// for a good header, 0 when b is too short to tell, and -1 when b does
// not begin with a header.
func parseHeader(b []byte) (h header, ok int) {
	if len(b) == 0 {
		return h, 0
	}
	if b[0] != 0xff || len(b) > 1 && b[1]&0xfe != 0xf8 {
		return h, -1
	}
	if len(b) < 5 {
		return h, 0
	}
	h.variable = b[1]&1 != 0
	blockCode, rateCode := b[2]>>4, b[2]&15
	chanCode, bitsCode := b[3]>>4, b[3]>>1&7
	if blockCode == 0 || rateCode == 15 || chanCode > 10 || bitsCode == 3 || b[3]&1 != 0 {
		return h, -1
	}

	// The number is coded like UTF-8, extended to 7 bytes.
	n := bits.LeadingZeros8(^b[4])
	if n == 1 || n == 8 || n == 7 && !h.variable {
		return h, -1
	}
	i := 5
	h.number = uint64(b[4])
	if n > 0 {
		h.number &= 0x7f >> n
		for ; i < 4+n; i++ {
			if i >= len(b) {
				return h, 0
			}
			if b[i]&0xc0 != 0x80 {
				return h, -1
			}
			h.number = h.number<<6 | uint64(b[i]&0x3f)
		}
	}

	h.size = i + 1
	if blockCode == 6 {
		h.size++
	} else if blockCode == 7 {
		h.size += 2
	}
	if rateCode == 12 {
		h.size++
	} else if rateCode > 12 {
		h.size += 2
	}
	if len(b) < h.size {
		return h, 0
	}
	if crc8(b[:h.size-1]) != b[h.size-1] {
		return h, -1
	}

	switch {
	case blockCode == 1:
		h.block = 192
	case blockCode <= 5:
		h.block = 144 << blockCode
	case blockCode == 6:
		h.block = int(b[i]) + 1
		i++
	case blockCode == 7:
		h.block = int(b[i])<<8 + int(b[i+1]) + 1
		i += 2
	default:
		h.block = 1 << blockCode
	}
	switch rateCode {
	case 12:
		h.rate = int(b[i]) * 1000
	case 13, 14:
		h.rate = int(b[i])<<8 | int(b[i+1])
		if rateCode == 14 {
			h.rate *= 10
		}
	default:
		h.rate = [...]int{0, 88200, 176400, 192000, 8000, 16000, 22050, 24000, 32000, 44100, 48000, 96000}[rateCode]
	}
	if h.block > 65535 || rateCode >= 12 && h.rate == 0 {
		return h, -1
	}
	h.channels = int(chanCode) + 1
	if chanCode >= 8 {
		h.channels, h.stereo = 2, int(chanCode)-7
	}
	h.bits = [...]int{0, 8, 12, 0, 16, 20, 24, 32}[bitsCode]
	return h, 1
}

// frame holds the samples of one decoded frame.
type frame struct {
	ch   [8][]int32
	wide []int64 // the side channel of 32-bit audio, which has 33 bits
	res  []int32 // residuals for wide
}

// grow returns s with length n and undefined contents.
func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

// decode decodes the frame with header h that begins at in.buf[at].
// Samples have bps bits. It returns the index of the byte after the
// frame; the frame is bad when in.bad is set.
func (f *frame) decode(in *input, at int, h *header, bps int) (end int) {
	in.begin(at, at+h.size)
	for c := range h.channels {
		f.ch[c] = grow(f.ch[c], h.block)
		b := bps
		if h.stereo == leftSide && c == 1 || h.stereo == sideRight && c == 0 || h.stereo == midSide && c == 1 {
			b++
		}
		if b == 33 {
			f.wide, f.res = grow(f.wide, h.block), grow(f.res, h.block)
			subframe(in, f.wide, f.res, b)
		} else {
			subframe(in, f.ch[c], f.ch[c], b)
		}
		if in.bad != nil {
			return in.align()
		}
	}
	end = in.align()
	sum := uint16(in.uint(16))
	if in.bad != nil {
		return end
	}
	if crc16(in.buf[at:end]) != sum {
		in.fail("wrong CRC-16")
		return end
	}
	if !f.join(h, bps) {
		in.fail("a sample outside its range")
	}
	return end + 2
}

// join turns a coupled stereo pair into left and right, and checks that
// all samples fit bps bits.
func (f *frame) join(h *header, bps int) bool {
	a, b := f.ch[0], f.ch[1]
	if h.stereo != 0 {
		b = b[:len(a)]
	}
	switch {
	case h.stereo == 0:
	case bps == 32:
		f.joinWide(h.stereo)
	case h.stereo == leftSide:
		for i, l := range a {
			b[i] = l - b[i]
		}
	case h.stereo == sideRight:
		for i, r := range b {
			a[i] += r
		}
	case h.stereo == midSide:
		// With m = (l+r)>>1 and s = l-r: r = m - s>>1.
		for i, m := range a {
			s := b[i]
			r := m - s>>1
			a[i], b[i] = r+s, r
		}
	}
	if bps == 32 {
		return true
	}
	over := int32(0)
	for _, ch := range f.ch[:h.channels] {
		for _, v := range ch {
			over |= v ^ v>>31
		}
	}
	return over>>(bps-1) == 0
}

func (f *frame) joinWide(stereo int) {
	a, b := f.ch[0], f.ch[1]
	for i, s := range f.wide {
		switch stereo {
		case leftSide:
			b[i] = int32(int64(a[i]) - s)
		case sideRight:
			a[i] = int32(int64(b[i]) + s)
		case midSide:
			r := int64(a[i]) - s>>1
			a[i], b[i] = int32(r+s), int32(r)
		}
	}
}

// subframe decodes one channel of bps bits into dst. res has the length
// of dst and takes the residuals; for int32 samples it is dst itself.
func subframe[T int32 | int64](in *input, dst []T, res []int32, bps int) {
	h := in.uint(8)
	if h&0x80 != 0 {
		in.fail("a reserved bit is set")
	}
	wasted := 0
	if h&1 != 0 {
		wasted = int(min(in.unary(), 64)) + 1
	}
	if in.bad != nil {
		return
	}
	if bps -= wasted; bps < 1 {
		in.fail("no bits left in a sample")
		return
	}
	order, lpc := 0, false
	switch t := int(h >> 1 & 63); {
	case t == 0:
		v := T(in.int(uint(bps)) << wasted)
		for i := range dst {
			dst[i] = v
		}
		return
	case t == 1:
		for i := range dst {
			dst[i] = T(in.int(uint(bps)) << wasted)
			if in.bad != nil {
				return
			}
		}
		return
	case t >= 8 && t <= 12:
		order = t - 8
	case t >= 32:
		order, lpc = t-31, true
	default:
		in.fail("a reserved subframe type")
		return
	}
	if order > len(dst) {
		in.fail("a predictor longer than the block")
		return
	}
	for i := range dst[:order] {
		dst[i] = T(in.int(uint(bps)))
	}
	var coef [32]int64
	shift := 0
	if lpc {
		prec := uint(in.uint(4)) + 1
		shift = int(in.int(5))
		if prec == 16 || shift < 0 {
			in.fail("a reserved predictor precision or shift")
			return
		}
		for i := range coef[:order] {
			coef[i] = in.int(prec)
		}
	}
	residual(in, res, order)
	if in.bad != nil {
		return
	}
	if wide, ok := any(dst).([]int64); ok {
		for i := order; i < len(wide); i++ {
			wide[i] = int64(res[i])
		}
	}
	if lpc {
		predict(dst, order, &coef, uint(shift))
	} else {
		predictFixed(dst, order)
	}
	if wasted > 0 {
		for i := range dst {
			dst[i] <<= wasted
		}
	}
}

// residual decodes the residuals of a subframe into res[order:].
func residual(in *input, res []int32, order int) {
	method, po := in.uint(2), uint(in.uint(4))
	if method > 1 {
		in.fail("a reserved residual coding")
	}
	size := len(res) >> po
	if size<<po != len(res) || size < order {
		in.fail("partitions that do not fit the block")
	}
	paramBits := uint(4 + method)
	escape := uint64(1)<<paramBits - 1
	for from, to := order, size; to <= len(res); from, to = to, to+size {
		k := in.uint(paramBits)
		raw := uint(0)
		if k == escape {
			raw = uint(in.uint(5))
		}
		if in.bad != nil {
			return
		}
		part := res[from:to]
		switch {
		case k != escape:
			in.rice(part, uint(k))
		case raw == 0:
			clear(part)
		default:
			for i := range part {
				part[i] = int32(in.int(raw))
				if in.bad != nil {
					return
				}
			}
		}
	}
}

// predictFixed adds the prediction of a fixed predictor to the residuals
// in s[order:]. Sums that pass the range of T wrap, which cancels out:
// the result fits.
func predictFixed[T int32 | int64](s []T, order int) {
	if order == 0 || order == len(s) {
		return
	}
	r := s[order:]
	switch order {
	case 1:
		a := s[0]
		for i, v := range r {
			a += v
			r[i] = a
		}
	case 2:
		a := s[1]
		d := a - s[0]
		for i, v := range r {
			d += v
			a += d
			r[i] = a
		}
	case 3:
		a := s[2]
		d := a - s[1]
		e := d - (s[1] - s[0])
		for i, v := range r {
			e += v
			d += e
			a += d
			r[i] = a
		}
	case 4:
		a := s[3]
		d := a - s[2]
		e := d - (s[2] - s[1])
		f := e - ((s[2] - s[1]) - (s[1] - s[0]))
		for i, v := range r {
			f += v
			e += f
			d += e
			a += d
			r[i] = a
		}
	}
}

// predict adds the prediction of a linear predictor to the residuals in
// s[order:]. coef[0] is for the sample just before; the coefficients
// from order on are 0. The sum of 32 products of 33 and 15 bits fits 53
// bits.
func predict[T int32 | int64](s []T, order int, coef *[32]int64, shift uint) {
	shift &= 63
	// The unrolled loops take 4, 8, 12 or 32 samples of history, so the
	// first few come from the plain loop.
	n := 32
	switch {
	case order <= 4:
		n = 4
	case order <= 8:
		n = 8
	case order <= 12:
		n = 12
	}
	for i := order; i < min(n, len(s)); i++ {
		p := int64(0)
		for j, c := range coef[:order] {
			p += c * int64(s[i-1-j])
		}
		s[i] += T(p >> shift)
	}
	if n >= len(s) {
		return
	}
	c := coef
	switch n {
	case 4:
		for ; len(s) > 4; s = s[1:] {
			h := (*[5]T)(s)
			h[4] += T((int64(h[3])*c[0] + int64(h[2])*c[1] + int64(h[1])*c[2] + int64(h[0])*c[3]) >> shift)
		}
	case 8:
		for ; len(s) > 8; s = s[1:] {
			h := (*[9]T)(s)
			h[8] += T((int64(h[7])*c[0] + int64(h[6])*c[1] + int64(h[5])*c[2] + int64(h[4])*c[3] +
				int64(h[3])*c[4] + int64(h[2])*c[5] + int64(h[1])*c[6] + int64(h[0])*c[7]) >> shift)
		}
	case 12:
		for ; len(s) > 12; s = s[1:] {
			h := (*[13]T)(s)
			h[12] += T((int64(h[11])*c[0] + int64(h[10])*c[1] + int64(h[9])*c[2] + int64(h[8])*c[3] +
				int64(h[7])*c[4] + int64(h[6])*c[5] + int64(h[5])*c[6] + int64(h[4])*c[7] +
				int64(h[3])*c[8] + int64(h[2])*c[9] + int64(h[1])*c[10] + int64(h[0])*c[11]) >> shift)
		}
	case 32:
		for ; len(s) > 32; s = s[1:] {
			h := (*[33]T)(s)
			h[32] += T((int64(h[31])*c[0] + int64(h[30])*c[1] + int64(h[29])*c[2] + int64(h[28])*c[3] +
				int64(h[27])*c[4] + int64(h[26])*c[5] + int64(h[25])*c[6] + int64(h[24])*c[7] +
				int64(h[23])*c[8] + int64(h[22])*c[9] + int64(h[21])*c[10] + int64(h[20])*c[11] +
				int64(h[19])*c[12] + int64(h[18])*c[13] + int64(h[17])*c[14] + int64(h[16])*c[15] +
				int64(h[15])*c[16] + int64(h[14])*c[17] + int64(h[13])*c[18] + int64(h[12])*c[19] +
				int64(h[11])*c[20] + int64(h[10])*c[21] + int64(h[9])*c[22] + int64(h[8])*c[23] +
				int64(h[7])*c[24] + int64(h[6])*c[25] + int64(h[5])*c[26] + int64(h[4])*c[27] +
				int64(h[3])*c[28] + int64(h[2])*c[29] + int64(h[1])*c[30] + int64(h[0])*c[31]) >> shift)
		}
	}
}
