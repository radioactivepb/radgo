package wavpack

import "math"

func applyWeight(weight, sample int32) int32 {
	return int32((int64(weight)*int64(sample) + 512) >> 10)
}

// updateWeight moves a weight towards what would have predicted better.
func updateWeight(weight *int32, delta int, source, result int32) {
	if source != 0 && result != 0 {
		s := (source ^ result) >> 31
		*weight = (int32(delta) ^ s) + (*weight - s)
	}
}

// updateClip is updateWeight for the passes between channels, whose weights
// stay within 1024.
func updateClip(weight *int32, delta int, source, result int32) {
	if source != 0 && result != 0 {
		s := (source ^ result) >> 31
		w := (*weight ^ s) + (int32(delta) - s)
		w = min(w, 1024)
		*weight = (w ^ s) - s
	}
}

// predict returns what a pass with a term over 8 expects from the two
// samples before.
func predict(term int, s *[8]int32) int32 {
	if term&1 != 0 {
		return 2*s[0] - s[1]
	}
	return (3*s[0] - s[1]) >> 1
}

// one undoes a pass on a sample of one channel; m counts frames.
func one(term, delta, m int, weight *int32, s *[8]int32, v int32) int32 {
	var from int32
	k := 0
	if term > 8 {
		from = predict(term, s)
		s[1] = s[0]
	} else {
		from = s[m&7]
		k = (m + term) & 7
	}
	out := applyWeight(*weight, from) + v
	updateWeight(weight, delta, from, v)
	s[k] = out
	return out
}

// mono runs all passes over the samples of one channel.
func (d *decoder) mono(buf []int32) {
	for i := range d.terms {
		p := &d.passes[i]
		term, delta, weight := p.term, p.delta, p.weightA
		for m, v := range buf {
			buf[m] = one(term, delta, m, &weight, &p.samplesA, v)
		}
		p.weightA = weight
	}
}

// pair runs one pass over frame m of two channels.
func (p *decorr) pair(m int, l, r int32) (int32, int32) {
	switch p.term {
	case -1: // left from the right before, then right from the new left
		out := l + applyWeight(p.weightA, p.samplesA[0])
		updateClip(&p.weightA, p.delta, p.samplesA[0], l)
		p.samplesA[0] = r + applyWeight(p.weightB, out)
		updateClip(&p.weightB, p.delta, out, r)
		return out, p.samplesA[0]
	case -2:
		out := r + applyWeight(p.weightB, p.samplesB[0])
		updateClip(&p.weightB, p.delta, p.samplesB[0], r)
		p.samplesB[0] = l + applyWeight(p.weightA, out)
		updateClip(&p.weightA, p.delta, out, l)
		return p.samplesB[0], out
	case -3:
		a := l + applyWeight(p.weightA, p.samplesA[0])
		updateClip(&p.weightA, p.delta, p.samplesA[0], l)
		b := r + applyWeight(p.weightB, p.samplesB[0])
		updateClip(&p.weightB, p.delta, p.samplesB[0], r)
		p.samplesB[0], p.samplesA[0] = a, b
		return a, b
	}
	return one(p.term, p.delta, m, &p.weightA, &p.samplesA, l), one(p.term, p.delta, m, &p.weightB, &p.samplesB, r)
}

// cross predicts the correction of frame m of two channels from the state
// before the passes run on the lossy samples.
func (d *decoder) cross(m int, left, right int32) (int32, int32) {
	for i := range d.terms {
		p := &d.passes[i]
		switch {
		case p.term > 8:
			left += applyWeight(p.weightA, predict(p.term, &p.samplesA))
			right += applyWeight(p.weightB, predict(p.term, &p.samplesB))
		case p.term > 0:
			left += applyWeight(p.weightA, p.samplesA[m&7])
			right += applyWeight(p.weightB, p.samplesB[m&7])
		case p.term == -1:
			left += applyWeight(p.weightA, p.samplesA[0])
			right += applyWeight(p.weightB, left)
		default:
			right += applyWeight(p.weightB, p.samplesB[0])
			if p.term == -3 {
				left += applyWeight(p.weightA, p.samplesA[0])
			} else {
				left += applyWeight(p.weightA, right)
			}
		}
	}
	return left, right
}

// shape removes the encoder's noise shaping from a corrected sample.
func (d *decoder) shape(ch int, corrected, correction int32) int32 {
	d.shapingAcc[ch] += d.shapingDelta[ch]
	weight := d.shapingAcc[ch] >> 16
	t := -applyWeight(weight, d.shapingError[ch])
	if d.h.flags&newShaping != 0 && weight < 0 && t != 0 {
		if t == d.shapingError[ch] {
			if t < 0 {
				t++
			} else {
				t--
			}
		}
		d.shapingError[ch] = t - correction
	} else {
		d.shapingError[ch] = -correction
	}
	return corrected - t
}

// decode fills dst, whose length is the block's frames times its channels, 1
// or 2. With corrected set the block has its correction. Floating-point
// samples come as their bits. It reports whether the checksum agrees.
func (d *decoder) decode(dst []int32, corrected bool) bool {
	flags := d.h.flags
	frames := d.h.frames
	mono := flags&monoData != 0
	crc := uint32(math.MaxUint32)
	data := dst[:frames]
	if !mono {
		data = dst[:2*frames]
	}
	limit := int64(1)<<((flags>>magShift)&31) + 2

	var corr *bitReader
	if corrected {
		corr = &d.wvc
	}
	switch {
	case !corrected:
		for i := range data {
			v, _, ok := d.w.next(&d.wv, nil, i&1&bit(!mono), flags)
			if !ok {
				return false
			}
			data[i] = v
		}
		if mono {
			d.mono(data)
			for _, v := range data {
				crc = crc*3 + uint32(v)
			}
		} else {
			for i := range d.terms {
				p := &d.passes[i]
				for m := range frames {
					data[2*m], data[2*m+1] = p.pair(m, data[2*m], data[2*m+1])
				}
			}
			for i := 0; i < len(data); i += 2 {
				l, r := data[i], data[i+1]
				if flags&jointStereo != 0 {
					r -= l >> 1
					l += r
					data[i], data[i+1] = l, r
				}
				crc = crc*9 + uint32(l)*3 + uint32(r)
			}
		}
	case mono:
		for m := range data {
			v, c, ok := d.w.next(&d.wv, corr, 0, flags)
			if !ok {
				return false
			}
			for i := range d.terms {
				p := &d.passes[i]
				v = one(p.term, p.delta, m, &p.weightA, &p.samplesA, v)
			}
			if flags&hybridShape != 0 {
				v = d.shape(0, v+c, c)
			} else {
				v += c
			}
			crc = crc*3 + uint32(v)
			data[m] = v
		}
	default:
		for m := range frames {
			l, cl, ok := d.w.next(&d.wv, corr, 0, flags)
			if !ok {
				return false
			}
			r, cr, ok := d.w.next(&d.wv, corr, 1, flags)
			if !ok {
				return false
			}
			var exactL, exactR int32
			if flags&crossDecorr != 0 {
				exactL, exactR = d.cross(m, l+cl, r+cr)
				if flags&jointStereo != 0 {
					exactR -= exactL >> 1
					exactL += exactR
				}
			}
			for i := range d.terms {
				l, r = d.passes[i].pair(m, l, r)
			}
			if flags&crossDecorr == 0 {
				exactL, exactR = l+cl, r+cr
				if flags&jointStereo != 0 {
					exactR -= exactL >> 1
					exactL += exactR
				}
			}
			if flags&jointStereo != 0 {
				r -= l >> 1
				l += r
			}
			if flags&hybridShape != 0 {
				l = d.shape(0, exactL, exactL-l)
				r = d.shape(1, exactR, exactR-r)
			} else {
				l, r = exactL, exactR
			}
			crc = crc*9 + uint32(l)*3 + uint32(r)
			data[2*m], data[2*m+1] = l, r
		}
	}
	if d.wv.overrun() || corrected && d.wvc.overrun() || crc != d.h.crc {
		return false
	}
	// A lossy block may pass its limit; finish clips it.
	if flags&hybrid == 0 || corrected {
		for _, v := range data {
			if int64(v) > limit || int64(v) < -limit {
				return false
			}
		}
	}
	if !d.finish(data, corrected) {
		return false
	}
	if flags&falseStereo != 0 && flags&monoFlag == 0 {
		for i := frames - 1; i >= 0; i-- {
			dst[2*i], dst[2*i+1] = data[i], data[i]
		}
	}
	return true
}

func bit(b bool) int {
	if b {
		return 1
	}
	return 0
}

// finish turns the predictor's output into samples: it puts back the bits
// that the block stores apart, and the float or shifted form.
func (d *decoder) finish(data []int32, corrected bool) bool {
	flags := d.h.flags
	lossy := flags&hybrid != 0 && !corrected
	shift := int(flags>>shiftShift) & 31
	if flags&floatData != 0 {
		return d.floats(data)
	}
	if flags&int32Data != 0 {
		sent, zeros, ones, dups := uint(d.sentBits), int(d.zeros), int(d.ones), int(d.dups)
		// widen appends to a value the low bits that are all zeros, all
		// ones, or copies of the lowest one.
		widen := func(v int32) int32 {
			switch {
			case zeros != 0:
				return v << zeros
			case ones != 0:
				return (v+1)<<ones - 1
			case dups != 0:
				return (v+v&1)<<dups - v&1
			}
			return v
		}
		switch {
		case d.wvx.open:
			crc := uint32(math.MaxUint32)
			for i, v := range data {
				v = widen(v<<sent | int32(d.wvx.get(sent)))
				crc = crc*9 + uint32(v&0xffff)*3 + uint32(v>>16)&0xffff
				data[i] = v
			}
			if crc != d.crcX || d.wvx.overrun() {
				return false
			}
		case sent == 0 && zeros+ones+dups != 0:
			// The lossy samples of 32-bit files are clipped before
			// their lowest bits are put back.
			for ; lossy && flags&bytesStored == 3 && shift < 8 && zeros+ones+dups > 0; shift++ {
				switch {
				case zeros > 0:
					zeros--
				case ones > 0:
					ones--
				default:
					dups--
				}
			}
			for i, v := range data {
				data[i] = widen(v)
			}
		default:
			shift += zeros + int(sent) + ones + dups
		}
	}
	shift &= 31
	if lossy {
		// The lossy samples may pass the range of the format.
		width := 8 * (int(flags&bytesStored) + 1)
		lo, hi := int32(math.MinInt32)>>(32-width)>>shift, int32(math.MaxInt32)>>(32-width)>>shift
		for i, v := range data {
			data[i] = min(max(v, lo), hi) << shift
		}
	} else if shift != 0 {
		for i, v := range data {
			data[i] = v << shift
		}
	}
	return true
}

// Ways in which the bits that a float32 has below its value are stored.
const (
	floatShiftOnes  = 1
	floatShiftSame  = 2
	floatShiftSent  = 4
	floatZerosSent  = 8
	floatNegZeros   = 0x10
	floatExceptions = 0x20
)

// floats makes the bits of float32 samples of the values of a block. The
// wvx stream holds what the values alone do not say.
func (d *decoder) floats(data []int32) bool {
	x, have := &d.wvx, d.wvx.open
	flags := d.floatFlags
	crc := uint32(math.MaxUint32)
	for i, v := range data {
		exp := int(d.floatExp)
		var mantissa, sign uint32
		var outExp int
		switch {
		case v == 0:
			if have && flags&floatZerosSent != 0 {
				if x.bit() != 0 {
					mantissa = x.get(23)
					if exp >= 25 {
						outExp = int(x.get(8))
					}
					sign = x.bit()
				} else if flags&floatNegZeros != 0 {
					sign = x.bit()
				}
			}
		default:
			v <<= d.floatShift & 31
			if v < 0 {
				v, sign = -v, 1
			}
			switch {
			case have && v == 0x1000000:
				if x.bit() != 0 {
					mantissa = x.get(23)
				}
				outExp = 255
			default:
				shifted := 0
				if !have && v >= 0x1000000 {
					for v&0xf000000 != 0 {
						v >>= 1
						exp++
					}
				} else if exp != 0 {
					for v&0x800000 == 0 {
						if exp--; exp == 0 {
							break
						}
						shifted++
						v <<= 1
					}
				}
				if shifted &= 31; shifted != 0 {
					low := int32(uint32(1)<<shifted - 1)
					switch {
					case flags&floatShiftOnes != 0, have && flags&floatShiftSame != 0 && x.bit() != 0:
						v |= low
					case have && flags&floatShiftSent != 0:
						v |= int32(x.get(uint(shifted))) & low
					}
				}
				mantissa, outExp = uint32(v)&0x7fffff, exp
			}
		}
		outExp &= 0xff
		crc = crc*27 + mantissa*9 + uint32(outExp)*3 + sign
		data[i] = int32(mantissa | uint32(outExp)<<23 | sign<<31)
	}
	return !have || crc == d.crcX && !x.overrun()
}
