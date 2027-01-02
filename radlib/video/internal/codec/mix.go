package codec

// Weigh computes dst = clip(0, hi, (w0*a + w1*b + rnd) >> shift) for w x h
// samples; a and b have rows of as and bs signed 16-bit numbers.
func Weigh(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	for h > 0 && w > 0 {
		n := samplesAtOnce(w)
		if n == 0 {
			weighGo(dst, ds, a, as, b, bs, w, h, w0, w1, rnd, shift, hi)
			return
		}
		_, _, _ = dst[(h-1)*ds+n-1], a[(h-1)*as+n-1], b[(h-1)*bs+n-1]
		weigh(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, n, h, int(w1<<16|w0&0xffff), int(rnd), int(shift), int(hi))
		if w -= n; w > 0 {
			dst, a, b = dst[n:], a[n:], b[n:]
		}
	}
}

// Average computes dst = clip(0, hi, (a + b + bias + 1<<(shift-1)) >> shift),
// which Weigh can do as well, but in half the time. bias is a multiple of
// 1<<shift, and hi so small that a sum that doesn't fit 16 bits with a sign
// is above it or below 0.
func Average(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, bias int32, shift uint, hi int32) {
	for h > 0 && w > 0 {
		n := samplesAtOnce(w)
		if n == 0 {
			weighGo(dst, ds, a, as, b, bs, w, h, 1, 1, bias+1<<(shift-1), shift, hi)
			return
		}
		_, _, _ = dst[(h-1)*ds+n-1], a[(h-1)*as+n-1], b[(h-1)*bs+n-1]
		average(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, n, h, 1<<(15-shift&15), int(bias>>shift), int(hi))
		if w -= n; w > 0 {
			dst, a, b = dst[n:], a[n:], b[n:]
		}
	}
}

// Blend computes dst = clip(0, hi, (m*a + (64-m)*b + rnd) >> shift) for w x h
// samples; the mask m has rows of ms samples.
func Blend(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	for h > 0 && w > 0 {
		n := samplesAtOnce(w)
		if n == 0 {
			blendGo(dst, ds, a, as, b, bs, m, ms, w, h, rnd, shift, hi)
			return
		}
		_, _, _, _ = dst[(h-1)*ds+n-1], a[(h-1)*as+n-1], b[(h-1)*bs+n-1], m[(h-1)*ms+n-1]
		blend(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, &m[0], 2*ms, n, h, int(rnd), int(shift), int(hi))
		if w -= n; w > 0 {
			dst, a, b, m = dst[n:], a[n:], b[n:], m[n:]
		}
	}
}

// DifferenceMask makes the mask of AV1's difference weight mask process
// (7.11.3.12) for two predictions: min(64, 38 + (|a-b| + rnd) >> shift), or 64
// less that with flip. The numbers of a and b are signed, and shift is at
// least 1.
func DifferenceMask(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, rnd int32, shift uint, flip bool) {
	from := 0
	if flip {
		from = 64
	}
	for h > 0 && w > 0 {
		n := samplesAtOnce(w)
		if n == 0 {
			for y := range h {
				d := dst[y*ds:][:w]
				p, q := a[y*as:][:len(d)], b[y*bs:][:len(d)]
				for x := range d {
					v := min(64, 38+(abs32(int32(int16(p[x]))-int32(int16(q[x])))+rnd)>>(shift&31))
					d[x] = uint16(abs32(int32(from) - v))
				}
			}
			return
		}
		_, _, _ = dst[(h-1)*ds+n-1], a[(h-1)*as+n-1], b[(h-1)*bs+n-1]
		differenceMask(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, n, h, int(rnd), int(shift), from)
		if w -= n; w > 0 {
			dst, a, b = dst[n:], a[n:], b[n:]
		}
	}
}

// Prepare computes dst = a<<shift + offset for w x h samples, in 16 bits.
func Prepare(dst []uint16, ds int, a []uint16, as, w, h int, shift uint, offset int) {
	for h > 0 && w > 0 {
		n := samplesAtOnce(w)
		if n == 0 {
			for y := range h {
				d := dst[y*ds:][:w]
				for x, v := range a[y*as:][:len(d)] {
					d[x] = v<<(shift&15) + uint16(offset)
				}
			}
			return
		}
		_, _ = dst[(h-1)*ds+n-1], a[(h-1)*as+n-1]
		prepare(&dst[0], 2*ds, &a[0], 2*as, n, h, 1<<shift, offset)
		if w -= n; w > 0 {
			dst, a = dst[n:], a[n:]
		}
	}
}
