package opus

// resampler turns the 8, 12 or 16 kHz of the SILK layer into 48 kHz: twice
// the rate with all-pass filters, and from there with a short table of
// interpolation filters. The RFC leaves this open except for the delay
// (section 4.2.9); the filters are those of appendix A, so that the sound is
// the one the test vectors have.
type resampler struct {
	khz   int
	delay int
	all   [2][3]int32 // the state of the all-pass filters, Q10
	input [7]int16    // the last samples, as many as the delay
	past  [8]int16    // the last samples at twice the rate
	work  [8 + 640]int16
}

// inputDelays are for 8, 12 and 16 kHz.
var inputDelays = [3]int{0, 4, 7}

// allPass has the filters for the even and the odd samples, in Q16.
var allPass = [2][3]int32{{1746, 14986, 39083}, {6854, 25769, 55542}}

// interpolation has the first half of the filter for each twelfth of a
// sample, in Q15. The second half is the first half of the opposite one.
var interpolation = [12][4]int32{
	{189, -600, 617, 30567},
	{117, -159, -1070, 29704},
	{52, 221, -2392, 28276},
	{-4, 529, -3350, 26341},
	{-48, 758, -3956, 23973},
	{-80, 905, -4235, 21254},
	{-99, 972, -4222, 18278},
	{-107, 967, -3957, 15143},
	{-103, 896, -3487, 11950},
	{-91, 773, -2865, 8798},
	{-71, 611, -2143, 5784},
	{-46, 425, -1375, 2996},
}

// start empties the filters and sets the rate.
func (r *resampler) start(khz int) {
	*r = resampler{khz: khz, delay: inputDelays[khz/4-2]}
}

// run adds the samples of src, at most 320, at 48 kHz to each stride-th of
// dst.
func (r *resampler) run(dst []float32, src []int16, stride int) {
	w := r.work[:8+2*len(src)]
	copy(w, r.past[:])
	r.double(w[8:], src)
	copy(r.past[:], w[2*len(src):])
	n := r.delay
	if len(src) < n {
		copy(r.input[:], r.input[len(src):n])
		copy(r.input[n-len(src):n], src)
	} else {
		copy(r.input[:n], src[len(src)-n:])
	}

	// Output i is at i*khz/48 samples of src, or at i*khz/24 of w: at counts
	// its whole samples and twelfth its rest, in twenty-fourths.
	at, rest := 0, 0
	for i := range len(src) * 48 / r.khz {
		x := (*[8]int16)(w[at:])
		phase := uint(rest) / 2
		a, b := &interpolation[phase], &interpolation[11-phase]
		v := int32(x[0])*a[0] + int32(x[1])*a[1] + int32(x[2])*a[2] + int32(x[3])*a[3] +
			int32(x[4])*b[3] + int32(x[5])*b[2] + int32(x[6])*b[1] + int32(x[7])*b[0]
		dst[i*stride] += float32(clamp16((v>>14+1)>>1)) * (1.0 / 32768)
		if rest += r.khz; rest >= 24 {
			rest -= 24
			at++
		}
	}
}

// double puts src, delayed, into w at twice its rate: each sample through
// one chain of all-pass filters for the even output and through another
// for the odd one. The state of the two stays in registers, and each
// product waits only for the filter before it, not for the other chain.
func (r *resampler) double(w []int16, src []int16) {
	a0, a1, a2 := r.all[0][0], r.all[0][1], r.all[0][2]
	b0, b1, b2 := r.all[1][0], r.all[1][1], r.all[1][2]
	d := min(r.delay, len(src))
	for i := range src {
		var v int16
		if i < d {
			v = r.input[i]
		} else {
			v = src[i-d]
		}
		x := int32(v) << 10

		// The even output through one chain.
		t := mulQ16(x-a0, allPass[0][0])
		y := a0 + t
		a0 = x + t
		t = mulQ16(y-a1, allPass[0][1])
		a1, y = y+t, a1+t
		t = mulQ16(y-a2, allPass[0][2])
		a2, y = y+t, a2+t

		// The odd one through the other.
		u := mulQ16(x-b0, allPass[1][0])
		z := b0 + u
		b0 = x + u
		u = mulQ16(z-b1, allPass[1][1])
		b1, z = z+u, b1+u
		u = mulQ16(z-b2, allPass[1][2])
		b2, z = z+u, b2+u

		out := (*[2]int16)(w[2*i:])
		out[0], out[1] = clamp16((y>>9+1)>>1), clamp16((z>>9+1)>>1)
	}
	r.all = [2][3]int32{{a0, a1, a2}, {b0, b1, b2}}
}
