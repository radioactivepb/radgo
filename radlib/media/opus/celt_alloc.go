package opus

// allocator divides the bits of a CELT frame among the bands (RFC 6716,
// section 4.3.3). All amounts are in 1/8 bit, except those of fine, which
// are in bits per channel. Where the text leaves the rounding open, it is
// that of compute_allocation in rate.c of appendix A.
type allocator struct {
	boost  [bands]int // wanted by the encoder
	limit  [bands]int // the most a band can use
	pulses [bands]int // for the shape
	fine   [bands]int // for the energy
	later  [bands]bool

	coded     int // bands before this one have a shape
	balance   int // what is left over
	intensity int // the first band with intensity stereo
	dual      bool
}

const (
	eighths     = 3 // bits are counted in 1/2^3
	maxFineBits = 8
)

// run divides total among the bands from start to end. lm is the log2 of
// the frame size in 2.5 ms.
func (a *allocator) run(d *rangeDecoder, start, end, lm, channels, trim, total int) {
	const one = 1 << eighths
	stereo := channels - 1
	total = max(total, 0)
	skipBit := 0
	if total >= one {
		skipBit = one
	}
	total -= skipBit
	intensityBits, dualBits := 0, 0
	if stereo == 1 {
		intensityBits = int(log2Frac[end-start])
		if intensityBits > total {
			intensityBits = 0
		} else {
			total -= intensityBits
			if total >= one {
				dualBits = one
			}
			total -= dualBits
		}
	}

	// Find the two qualities of the table that total lies between.
	least := channels * one
	var thresh, tilt, low, step [bands]int
	for j := start; j < end; j++ {
		width := bandEdge[j+1] - bandEdge[j]
		thresh[j] = max(least, 3*width<<lm<<eighths>>4)
		tilt[j] = channels * width * (trim - 5 - lm) * (end - j - 1) << (lm + eighths) >> 6
		if width<<lm == 1 {
			tilt[j] -= least
		}
	}
	at := func(q, j int) int {
		v := channels * (bandEdge[j+1] - bandEdge[j]) * int(allocation[j][q]) << lm >> 2
		if v > 0 {
			v = max(0, v+tilt[j])
		}
		return v
	}
	lo, hi := 1, len(allocation[0])-1
	for lo <= hi {
		mid := (lo + hi) >> 1
		sum, done := 0, false
		for j := end - 1; j >= start; j-- {
			v := at(mid, j) + a.boost[j]
			if v >= thresh[j] || done {
				done = true
				sum += min(v, a.limit[j])
			} else if v >= least {
				sum += least
			}
		}
		if sum > total {
			hi = mid - 1
		} else {
			lo = mid + 1
		}
	}
	hi, lo = lo, lo-1
	skipStart := start
	for j := start; j < end; j++ {
		v, w := at(lo, j), a.limit[j]
		if hi < len(allocation[0]) {
			w = at(hi, j)
		} else if w > 0 {
			w = max(0, w+tilt[j])
		}
		if lo > 0 {
			v += a.boost[j]
		}
		w += a.boost[j]
		if a.boost[j] > 0 {
			skipStart = j
		}
		low[j], step[j] = v, max(0, w-v)
	}

	// Go on between the two in steps of 1/64.
	const steps = 6
	f, top := 0, 1<<steps
	for range steps {
		mid := (f + top) >> 1
		sum, done := 0, false
		for j := end - 1; j >= start; j-- {
			v := low[j] + mid*step[j]>>steps
			if v >= thresh[j] || done {
				done = true
				sum += min(v, a.limit[j])
			} else if v >= least {
				sum += least
			}
		}
		if sum > total {
			top = mid
		} else {
			f = mid
		}
	}
	sum, done := 0, false
	for j := end - 1; j >= start; j-- {
		v := low[j] + f*step[j]>>steps
		if v >= thresh[j] {
			done = true
		} else if !done {
			if v >= least {
				v = least
			} else {
				v = 0
			}
		}
		v = min(v, a.limit[j])
		a.pulses[j] = v
		sum += v
	}

	// Skip bands from the end, as the encoder says or as there are too few
	// bits.
	coded := end
	for ; ; coded-- {
		j := coded - 1
		if j <= skipStart {
			total += skipBit
			break
		}
		width := bandEdge[coded] - bandEdge[start]
		left := total - sum
		per := left / width
		left -= width * per
		w := bandEdge[coded] - bandEdge[j]
		have := a.pulses[j] + per*w + max(left-(bandEdge[j]-bandEdge[start]), 0)
		if have >= max(thresh[j], least+one) {
			if d.bit(1) {
				break
			}
			sum += one
			have -= one
		}
		sum -= a.pulses[j] + intensityBits
		if intensityBits > 0 {
			intensityBits = int(log2Frac[j-start])
		}
		sum += intensityBits
		if have >= least {
			sum += least
			a.pulses[j] = least
		} else {
			a.pulses[j] = 0
		}
	}
	a.coded = coded

	a.intensity = 0
	if intensityBits > 0 {
		a.intensity = start + int(d.uint(uint32(coded+1-start)))
	}
	if a.intensity <= start {
		total += dualBits
		dualBits = 0
	}
	a.dual = dualBits > 0 && d.bit(1)

	// Spread what is left evenly over the bins.
	width := bandEdge[coded] - bandEdge[start]
	left := total - sum
	per := left / width
	left -= width * per
	for j := start; j < coded; j++ {
		w := bandEdge[j+1] - bandEdge[j]
		a.pulses[j] += per*w + min(left, w)
		left -= min(left, w)
	}
	a.divide(start, end, lm, channels)
}

// divide splits the bits of each band between its energy and its shape.
func (a *allocator) divide(start, end, lm, channels int) {
	const (
		one        = 1 << eighths
		fineOffset = 21
	)
	stereo := channels - 1
	balance := 0
	for j := start; j < a.coded; j++ {
		n := (bandEdge[j+1] - bandEdge[j]) << lm
		v := a.pulses[j] + balance
		over := 0
		if n > 1 {
			over = max(v-a.limit[j], 0)
			v -= over
			// A stereo band that is not coded as two has a degree of
			// freedom more.
			den := channels * n
			if channels == 2 && n > 2 && !a.dual && j < a.intensity {
				den++
			}
			logs := den * (bandLog[j] + lm<<eighths)
			offset := logs>>1 - den*fineOffset
			if n == 2 {
				offset += den << eighths >> 2
			}
			if v+offset < den*2<<eighths {
				offset += logs >> 2
			} else if v+offset < den*3<<eighths {
				offset += logs >> 3
			}
			fine := max(0, (v+offset+den<<(eighths-1))/(den<<eighths))
			if channels*fine > v>>eighths {
				fine = v >> stereo >> eighths
			}
			fine = min(fine, maxFineBits)
			a.later[j] = fine*(den<<eighths) >= v+offset
			a.fine[j] = fine
			v -= channels * fine << eighths
		} else {
			over = max(0, v-channels<<eighths)
			v -= over
			a.fine[j] = 0
			a.later[j] = true
		}
		if over > 0 {
			more := min(over>>(stereo+eighths), maxFineBits-a.fine[j])
			a.fine[j] += more
			more = more * channels << eighths
			a.later[j] = more >= over-balance
			over -= more
		}
		a.pulses[j] = v
		balance = over
	}
	a.balance = balance
	for j := a.coded; j < end; j++ {
		a.fine[j] = a.pulses[j] >> stereo >> eighths
		a.pulses[j] = 0
		a.later[j] = a.fine[j] < 1
	}
}
