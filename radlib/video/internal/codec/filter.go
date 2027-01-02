package codec

// samplesAtOnce is how many of w samples in a row the next kernel does: as
// many vectors as fit, or a part of one, and 0 for the last one of a row.
func samplesAtOnce(w int) int {
	switch {
	case !hasVectors:
		return 0
	case w >= wordLanes:
		return w &^ (wordLanes - 1)
	case w >= 8:
		return 8
	case w >= 4:
		return 4
	case w >= 2:
		return 2
	}
	return 0
}

// usedTaps is how many taps in the middle of a filter to compute: 4, 6 or 8.
// The others are 0. Most filters for pictures have fewer than 8.
func usedTaps(f *[8]int16) int {
	switch {
	case f[0]|f[7] != 0:
		return 8
	case f[1]|f[6] != 0:
		return 6
	}
	return 4
}

// FilterH computes, for w x h samples,
//
//	dst[x] = clip(lo, hi, (sum of f[k]*src[x+k] + rnd) >> shift)
//
// where the samples of src are signed 16-bit numbers. Where they end too soon
// after the last one that is needed for vectors to read, it is done in Go.
func FilterH(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	if h <= 0 {
		return
	}
	taps := usedTaps(f)
	for w > 0 {
		n := samplesAtOnce(w)
		if n == 0 || cap(src) < (h-1)*ss+max(n, 8)+7 {
			filterHGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
			return
		}
		_, _ = dst[(h-1)*ds+n-1], src[(h-1)*ss+n+6]
		first := 4 - taps/2
		switch taps {
		case 4:
			filterH4(&dst[0], 2*ds, &src[first], 2*ss, n, h, &f[first], int(rnd), int(shift), int(lo), int(hi))
		case 6:
			filterH6(&dst[0], 2*ds, &src[first], 2*ss, n, h, &f[first], int(rnd), int(shift), int(lo), int(hi))
		default:
			filterH8(&dst[0], 2*ds, &src[first], 2*ss, n, h, &f[first], int(rnd), int(shift), int(lo), int(hi))
		}
		if w -= n; w > 0 {
			dst, src = dst[n:], src[n:]
		}
	}
}

// FilterV is FilterH down the columns: tap k reads src[k*ss+x].
func FilterV(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	if h <= 0 {
		return
	}
	taps := usedTaps(f)
	for w > 0 {
		n := samplesAtOnce(w)
		if n == 0 || cap(src) < (h+6)*ss+max(n, 8) {
			filterVGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
			return
		}
		_, _ = dst[(h-1)*ds+n-1], src[(h+6)*ss+n-1]
		first := 4 - taps/2
		switch taps {
		case 4:
			filterV4(&dst[0], 2*ds, &src[first*ss], 2*ss, n, h, &f[first], int(rnd), int(shift), int(lo), int(hi))
		case 6:
			filterV6(&dst[0], 2*ds, &src[first*ss], 2*ss, n, h, &f[first], int(rnd), int(shift), int(lo), int(hi))
		default:
			filterV8(&dst[0], 2*ds, &src[first*ss], 2*ss, n, h, &f[first], int(rnd), int(shift), int(lo), int(hi))
		}
		if w -= n; w > 0 {
			dst, src = dst[n:], src[n:]
		}
	}
}
