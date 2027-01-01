package ac3

// The bands of the bit allocation, table 6.12: bandStart[i] is the first
// value of band i, and bandOf the band of each value.
var bandStart, bandOf = func() (start [51]int16, of [256]uint8) {
	for i := range start {
		switch {
		case i < 28:
			start[i] = int16(i)
		case i < 35:
			start[i] = int16(28 + 3*(i-28))
		case i < 41:
			start[i] = int16(49 + 6*(i-35))
		case i < 45:
			start[i] = int16(85 + 12*(i-41))
		default:
			start[i] = int16(133 + 24*(i-45))
		}
		if i > 0 {
			for j := start[i-1]; j < start[i]; j++ {
				of[j] = uint8(i - 1)
			}
		}
	}
	return
}()

// quantizers and hybridQuantizers are tables 6.16 and E.2.1: which quantizer
// a value has by how far its power is over the mask.
var (
	quantizers       = steps(0, 1, 6, 8, 11, 13, 15, 19, 23, 27, 31, 35, 39, 43, 47, 55)
	hybridQuantizers = steps(0, 1, 2, 3, 4, 5, 6, 7, 8, 12, 15, 19, 23, 27, 31, 35, 39, 43, 47, 55)
)

// steps makes a table whose value i begins at from[i].
func steps(from ...int) (t [64]uint8) {
	for v, at := range from {
		for i := at; i < len(t); i++ {
			t[i] = uint8(v)
		}
	}
	return
}

// allocation is all that the bit allocation of a channel depends on, apart
// from the exponents.
type allocation struct {
	start, end           int16
	rate, halvings       int8
	none                 bool // no bits at all
	hybrid               bool
	slowDecay, fastDecay int32
	slowGain, fastGain   int32
	knee, floor          int32
	offset               int32    // from the signal-to-noise ratio
	slowLeak, fastLeak   int32    // at the start of the coupling channel
	delta                [50]int8 // added to the mask from the first band on, in steps of 6 dB
}

// run sets which quantizer each value has, clause 6.2.2.
func (a *allocation) run(quant, exp *[256]uint8) {
	start, end := int(a.start), int(a.end)
	if a.none || start >= end {
		clear(quant[:])
		return
	}
	first, last := int(bandOf[start]), int(bandOf[end-1])+1

	// The power of each band. One more is looked at.
	var power [52]int32
	for b, i := first, start; b < last; b++ {
		stop := min(int(bandStart[b+1]), end)
		p := 3072 - int32(exp[i])<<7
		for i++; i < stop; i++ {
			q := 3072 - int32(exp[i])<<7
			d := p - q
			if d < 0 {
				p, d = q, -d
			}
			p += int32(logAdd[min(d>>1, 255)])
		}
		power[b] = p
	}

	// What it hides around it.
	var excite [50]int32
	fast, slow := a.fastLeak, a.slowLeak
	b := first
	if first == 0 {
		low := int32(0)
		falling := true // up to the first band with more power than the last
		for b = 0; b < min(last, 22); b++ {
			p := power[b]
			if last != 7 || b != 6 { // not for the last band of the LFE channel
				next := power[b+1]
				switch {
				case b >= 20:
					low = max(0, low-128)
				case p+256 == next:
					low = 320
					if b < 7 {
						low = 384
					}
				case p > next:
					low = max(0, low-64)
				}
			}
			if falling && b < 7 {
				fast, slow = p-a.fastGain, p-a.slowGain
				excite[b] = fast - low
				falling = b < 2 || last == 7 && b == 6 || p > power[b+1]
				continue
			}
			fast = max(fast-a.fastDecay, p-a.fastGain)
			slow = max(slow-a.slowDecay, p-a.slowGain)
			excite[b] = max(fast-low, slow)
		}
	}
	for ; b < last; b++ {
		fast = max(fast-a.fastDecay, power[b]-a.fastGain)
		slow = max(slow-a.slowDecay, power[b]-a.slowGain)
		excite[b] = max(fast, slow)
	}

	table := &quantizers
	if a.hybrid {
		table = &hybridQuantizers
	}
	threshold := &hearing[a.rate]
	for b, i := first, start; b < last; b++ {
		m := excite[b]
		if p := power[b]; p < a.knee {
			m += (a.knee - p) >> 2
		}
		m = max(m, int32(threshold[b>>a.halvings])) + int32(a.delta[b-first])<<7
		m = max(m-a.offset-a.floor, 0)&0x1fe0 + a.floor
		stop := min(int(bandStart[b+1]), end)
		for ; i < stop; i++ {
			quant[i] = table[min(max((3072-int32(exp[i])<<7-m)>>5, 0), 63)]
		}
	}
}
