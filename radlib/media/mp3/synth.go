package mp3

import "math"

// The transforms follow the scalar code of minimp3
// (https://github.com/lieff/minimp3, CC0 1.0): the split of the 36 point
// IMDCT into two DCTs of 9 points and the DCT of 32 points. The windowing
// and the synthesis filter are written from the formulas of ISO 11172-3.

// midSide turns middle and side into left and right.
func midSide(l, r []float32) {
	r = r[:len(l)]
	for i, m := range l {
		s := r[i]
		l[i] = (m + s) * (1 / math.Sqrt2)
		r[i] = (m - s) * (1 / math.Sqrt2)
	}
}

// intensity handles a granule in which the upper bands have one spectrum,
// that of the left channel, and a position between left and right for each
// band, in the place of the scale factors of the right channel (11172-3,
// 2.4.3.4.9.3; 13818-3, 2.4.3.2). These are the bands above the last one
// in which the right channel is not zero, which r describes.
func (d *decoder) intensity(h *header, r *channelInfo) {
	left, right := &d.x[0], &d.x[1]
	n := d.nbands
	windows := 1
	if r.kind == 2 {
		windows = 3
	}
	// The last band with a value, for each window. In a mixed block every
	// window has its own here too, and a long band is an intensity band
	// only if all windows are. That is how FFmpeg and mpg123 read it;
	// minimp3 takes the highest for all.
	last := [3]int{-1, -1, -1}
	from := 0
	for k := range n {
		if from >= d.top[1] {
			break
		}
		to := int(d.bounds[k])
		for _, v := range right[from:to] {
			if v == 0 {
				continue
			}
			if k < r.long {
				last = [3]int{k, k, k}
			} else {
				last[(k-r.long)%3] = k
			}
			break
		}
		from = to
	}
	highest := max(last[0], last[1], last[2])
	// The top band has no factor of its own and takes the position of the
	// one below. If that is no intensity band the factor is no position; the
	// conformance streams of MPEG-2 have the middle then, and for MPEG-1
	// FFmpeg and mpg123 take the factor all the same.
	for w := range windows {
		top := n - windows + w
		if h.version == 1 || last[w] < top-windows {
			d.places[top] = d.places[top-windows]
		} else {
			d.places[top] = 0
		}
	}
	from = 0
	for k := range n {
		to := int(d.bounds[k])
		a, b := left[from:to], right[from:to]
		from = to
		p := int(d.places[k])
		used := highest
		if k >= r.long {
			used = last[(k-r.long)%3]
		}
		if k <= used || p == illegal {
			if h.ms {
				midSide(a, b)
			}
			continue
		}
		kl, kr := float32(1), float32(1)
		if h.version == 1 {
			kl = pan[p]
			kr = 1 - kl
		} else {
			// Every second position lowers one side by 1.5 or 3 dB more.
			fall := d.t.gain[gainBias-(p+1)>>1<<(r.compress&1)]
			if p&1 != 0 {
				kl = fall
			} else {
				kr = fall
			}
		}
		for i, v := range a {
			a[i], b[i] = v*kl, v*kr
		}
	}
	m := max(d.top[0], d.top[1])
	d.top = [2]int{m, m}
}

// pan is what the left channel gets at each position, t/(1+t) with
// t = tan(position*pi/12).
var pan = [7]float32{0, 0.21132486540518711775, 0.36602540378443864676, 0.5, 0.63397459621556135324, 0.78867513459481288225, 1}

// alias holds the coefficients of the alias reduction, cs and ca of table
// 3-B.9: 1/sqrt(1+c*c) and c/sqrt(1+c*c).
var alias = [8][2]float32{
	{0.85749292571254418689, -0.51449575542752651213},
	{0.88174199731770518178, -0.47173196856497227224},
	{0.94962864910273289204, -0.31337745420390185437},
	{0.98331459249179014599, -0.18191319961098117701},
	{0.99551781606758576429, -0.09457419252642064760},
	{0.99916055817814750453, -0.04096558288530404768},
	{0.99989919524444704626, -0.01419856857247115596},
	{0.99999315507028023572, -0.00369997467375967287},
}

// transform turns the spectrum of a channel into 18 samples for each of
// the 32 subbands, in place: x[18*subband+time].
func (d *decoder) transform(h *header, c *channelInfo, ch int) {
	x := &d.x[ch]
	over := &d.overlap[ch]
	bands := (d.top[ch] + 17) / 18 // subbands that are not zero
	mixed := 0                     // subbands with the long window whatever the block type is
	if c.mixed {
		mixed = 2
		if h.bands == bands8000 {
			mixed = 4
		}
	}
	long := 32 // subbands with long blocks
	if c.kind == 2 {
		long = mixed
		bands = d.reorder(h, c, ch)
	}

	for sb := 1; sb < min(long, bands+1); sb++ {
		lo, hi := (*[8]float32)(x[18*sb-8:]), (*[8]float32)(x[18*sb:])
		for i, a := range &alias {
			u, v := lo[7-i], hi[i]
			lo[7-i] = u*a[0] - v*a[1]
			hi[i] = v*a[0] + u*a[1]
		}
	}
	if long > 0 && bands < long {
		bands++
	}

	for sb := range 32 {
		x, over := (*[18]float32)(x[18*sb:]), (*[18]float32)(over[18*sb:])
		switch {
		case sb >= bands:
			*x = *over
			*over = [18]float32{}
		case sb >= long:
			imdct12(x, over, sb&1 != 0)
		default:
			kind := c.kind
			if sb < mixed {
				kind = 0
			}
			imdct36(x, over, &d.t.long[kind][sb&1])
		}
	}
}

// reorder sorts the lines of short blocks, which come window by window in
// each scale factor band, by frequency: the values of the three windows
// for a frequency are then side by side. It returns the number of
// subbands that are not zero.
func (d *decoder) reorder(h *header, c *channelInfo, ch int) int {
	x := &d.x[ch]
	short := &shortBands[h.bands]
	var tmp [granule]float32
	from := 3 * int(short[c.firstShort])
	for k := c.firstShort; k < 13 && from < d.top[ch]; k++ {
		n := int(short[k+1] - short[k])
		a, b, c := x[from:from+n], x[from+n:from+2*n], x[from+2*n:from+3*n]
		out := tmp[:3*n]
		for i, v := range a {
			out[3*i], out[3*i+1], out[3*i+2] = v, b[i], c[i]
		}
		copy(x[from:], out)
		from += 3 * n
	}
	return (min(from, granule) + 17) / 18
}

// windows computes the tables for imdct36 and synth.
func (t *tables) windows() {
	for i := range 36 {
		long := math.Sin(math.Pi / 36 * (float64(i) + 0.5))
		short := func(i int) float64 { return math.Sin(math.Pi / 12 * (float64(i) + 0.5)) }
		start, stop := long, long
		switch {
		case i >= 30:
			start = 0
		case i >= 24:
			start = short(i - 18)
		case i >= 18:
			start = 1
		}
		switch {
		case i < 6:
			stop = 0
		case i < 12:
			stop = short(i - 6)
		case i < 18:
			stop = 1
		}
		for kind, v := range [4]float64{long, start, 0, stop} {
			if i < 9 {
				v = -v // the sign of the first quarter in imdct36
			}
			t.long[kind][0][i] = float32(v)
			if i&1 != 0 {
				v = -v
			}
			t.long[kind][1][i] = float32(v)
		}
	}
	for j := range 32 {
		for i := range 16 {
			// D[j+32*i] with its sign, see window.
			at := j + 32*i
			v := window[min(at, 512-at)]
			if at/64&1 != 0 {
				v = -v
			}
			t.win[j][i] = float32(v) / 65536
		}
	}
}

// imdct36 computes the IMDCT of a long block, applies the window w, adds
// the end of the last block and keeps its own. w holds the signs that turn
// the odd samples of odd subbands around, as the synthesis filter needs.
func imdct36(x, over *[18]float32, w *[36]float32) {
	co := [9]float32{-x[0], x[1] + x[2], -(x[3] + x[4]), x[5] + x[6], -(x[7] + x[8]), x[9] + x[10], -(x[11] + x[12]), x[13] + x[14], -(x[15] + x[16])}
	si := [9]float32{x[17], x[16] - x[15], x[13] - x[14], x[12] - x[11], x[9] - x[10], x[8] - x[7], x[5] - x[6], x[4] - x[3], x[1] - x[2]}
	dct9(&co)
	dct9(&si)
	for i := range 9 {
		c, s := co[i], si[i]
		if i&1 != 0 {
			s = -s
		}
		a := c*twiddle9[i][1] + s*twiddle9[i][0]
		b := c*twiddle9[i][0] - s*twiddle9[i][1]
		x[i] = over[i] + a*w[i]
		x[17-i] = over[17-i] + a*w[17-i]
		over[i] = b * w[18+i]
		over[17-i] = b * w[35-i]
	}
}

// twiddle9 holds the cosine and sine of (2*i+19)*pi/72 crosswise.
var twiddle9 = [9][2]float32{
	{0.73727733681012404138, 0.67559020761566024435},
	{0.79335334029123516458, 0.60876142900872063942},
	{0.84339144581288572060, 0.53729960834682380366},
	{0.88701083317822171172, 0.46174861323503391304},
	{0.92387953251128675613, 0.38268343236508977173},
	{0.95371695074822692114, 0.30070579950427311671},
	{0.97629600711993336260, 0.21643961393810287796},
	{0.99144486137381041114, 0.13052619222005159155},
	{0.99904822158185779824, 0.04361938736533599920},
}

// dct9 is a DCT-III of 9 points.
func dct9(y *[9]float32) {
	s0, s2, s4, s6, s8 := y[0], y[2], y[4], y[6], y[8]
	t0 := s0 + s6*0.5
	s0 -= s6
	t4 := (s4 + s2) * 0.93969262078590838405
	t2 := (s8 + s2) * 0.76604444311897803520
	s6 = (s4 - s8) * 0.17364817766693034885
	s4 += s8 - s2
	s2 = s0 - s4*0.5
	y[4] = s4 + s0
	s8 = t0 - t2 + s6
	s0 = t0 - t4 + t2
	s4 = t0 + t4 - s6

	s1, s3, s5, s7 := y[1], y[3], y[5], y[7]
	s3 *= 0.86602540378443864676
	t0 = (s5 + s1) * 0.98480775301220805937
	t4 = (s5 - s7) * 0.34202014332566873304
	t2 = (s1 + s7) * 0.64278760968653932632
	s1 = (s1 - s5 - s7) * 0.86602540378443864676
	s5 = t0 - s3 - t2
	s7 = t4 - s3 - t0
	s3 = t4 + s3 - t2

	y[0] = s4 - s7
	y[1] = s2 + s1
	y[2] = s0 - s3
	y[3] = s8 + s5
	y[5] = s8 - s5
	y[6] = s0 + s3
	y[7] = s2 - s1
	y[8] = s4 + s7
}

// imdct12 is imdct36 for three short blocks, whose lines are interleaved
// in x. odd is set in odd subbands.
func imdct12(x, over *[18]float32, odd bool) {
	in := *x
	out := [36]float32{}
	for w := range 3 {
		co := dct3(-in[w], in[6+w]+in[3+w], in[12+w]+in[9+w])
		si := dct3(in[15+w], in[12+w]-in[9+w], in[6+w]-in[3+w])
		si[1] = -si[1]
		out := (*[12]float32)(out[6+6*w:])
		for i := range 3 {
			tw := &twiddle9[1+3*i]
			a := co[i]*tw[1] + si[i]*tw[0]
			b := co[i]*tw[0] - si[i]*tw[1]
			// The window is a sine, which has the same values.
			lo, hi := twiddle9[7-3*i][1], twiddle9[7-3*i][0]
			out[i] -= a * lo
			out[5-i] += a * hi
			out[6+i] += b * hi
			out[11-i] += b * lo
		}
	}
	if odd {
		for i := 7; i < 36; i += 2 {
			out[i] = -out[i]
		}
	}
	for i, v := range over {
		x[i] = v + out[i]
	}
	*over = [18]float32(out[18:])
}

func dct3(a, b, c float32) [3]float32 {
	m := b * 0.86602540378443864676
	n := a - c*0.5
	return [3]float32{n + m, a + c, n - m}
}

// synth runs the synthesis filter over the subband samples of a granule
// and puts the output in pcm. n is how many time slots there are, 18 except
// in Layer I, which has 12; the 18 of the output are always computed, and
// those past n have no meaning.
//
// The standard keeps the last 16 vectors V of 64 values, of which only 32
// are different: with the DCT-II s of the subband samples they are
// V[i] = s[16+i] up to 16 and -s[|48-i|] above. history keeps s, for each
// index the values of 33 time slots side by side.
//
// The same steps are taken for each of the 18 time slots, so amd64 and
// arm64 do the DCT and most of the windowing for four of them at a time,
// with SIMD instructions that every such processor has (synth_amd64.s,
// synth_arm64.s). Other machines use dct32 and windowRow.
func (d *decoder) synth(ch, g, n int) {
	x := &d.x[ch]
	h := &d.history[ch]
	dct32Slots(x, h)
	pcm := d.pcm[g*2*granule+ch:]
	win := &d.t.win

	s0, s16 := &h[0], &h[16]
	for t := range 18 {
		a, b := (*[16]float32)(s16[t:]), (*[16]float32)(s0[t:])
		w := &win[0]
		pcm[64*t] = a[15]*w[0] - a[14]*w[1] + a[13]*w[2] - a[12]*w[3] +
			a[11]*w[4] - a[10]*w[5] + a[9]*w[6] - a[8]*w[7] +
			a[7]*w[8] - a[6]*w[9] + a[5]*w[10] - a[4]*w[11] +
			a[3]*w[12] - a[2]*w[13] + a[1]*w[14] - a[0]*w[15]
		w = &win[16]
		pcm[64*t+32] = -(b[14]*w[1] + b[12]*w[3] + b[10]*w[5] + b[8]*w[7] +
			b[6]*w[9] + b[4]*w[11] + b[2]*w[13] + b[0]*w[15])
	}
	for j := 1; j < 16; j++ {
		// Row j gives the samples 2*j and 64-2*j of each time slot.
		windowSlots((*[17*64 + 1]float32)(pcm[2*j:]), (*[17*64 + 1]float32)(pcm[64-2*j:]),
			&h[16+j], &h[16-j], &win[j], &win[32-j])
	}
	for i := range h {
		copy(h[i][:15], h[i][n:])
	}
}

// windowRow computes one sample of lo and one of hi in each of 18 time
// slots, 64 values apart, from the history of two DCT outputs: w weighs
// them for lo, v for hi.
func windowRow(lo, hi *[17*64 + 1]float32, up, down *[33]float32, w, v *[16]float32) {
	for t := range 18 {
		a, b := (*[16]float32)(up[t:]), (*[16]float32)(down[t:])
		lo[64*t] = a[15]*w[0] - b[14]*w[1] + a[13]*w[2] - b[12]*w[3] +
			a[11]*w[4] - b[10]*w[5] + a[9]*w[6] - b[8]*w[7] +
			a[7]*w[8] - b[6]*w[9] + a[5]*w[10] - b[4]*w[11] +
			a[3]*w[12] - b[2]*w[13] + a[1]*w[14] - b[0]*w[15]
		hi[64*t] = -(a[15]*v[0] + b[14]*v[1] + a[13]*v[2] + b[12]*v[3] +
			a[11]*v[4] + b[10]*v[5] + a[9]*v[6] + b[8]*v[7] +
			a[7]*v[8] + b[6]*v[9] + a[5]*v[10] + b[4]*v[11] +
			a[3]*v[12] + b[2]*v[13] + a[1]*v[14] + b[0]*v[15])
	}
}

// dct32 computes the DCT-II of every 18th value of y and puts it in
// column t of out. Its factors are 1/(2*cos(n*pi/64)).
func dct32(y *[31*18 + 1]float32, out *[32][33]float32, t int) {
	var s [4][8]float32
	for i := range 8 {
		f := &secants[i]
		x0, x1, x2, x3 := y[i*18], y[(15-i)*18], y[(16+i)*18], y[(31-i)*18]
		t0 := x0 + x3
		t1 := x1 + x2
		t2 := (x1 - x2) * f[0]
		t3 := (x0 - x3) * f[1]
		s[0][i] = t0 + t1
		s[1][i] = (t0 - t1) * f[2]
		s[2][i] = t3 + t2
		s[3][i] = (t3 - t2) * f[2]
	}
	for i := range s {
		x := &s[i]
		x0, x1, x2, x3, x4, x5, x6, x7 := x[0], x[1], x[2], x[3], x[4], x[5], x[6], x[7]
		xt := x0 - x7
		x0 += x7
		x7 = x1 - x6
		x1 += x6
		x6 = x2 - x5
		x2 += x5
		x5 = x3 - x4
		x3 += x4
		x4 = x0 - x3
		x0 += x3
		x3 = x1 - x2
		x1 += x2
		x[0] = x0 + x1
		x[4] = (x0 - x1) * (1 / math.Sqrt2)
		x5 += x6
		x6 = (x6 + x7) * (1 / math.Sqrt2)
		x7 += xt
		x3 = (x3 + x4) * (1 / math.Sqrt2)
		x5 -= x7 * 0.19891236737965800691 // turn by pi/8
		x7 += x5 * 0.38268343236508977173
		x5 -= x7 * 0.19891236737965800691
		x0 = xt - x6
		xt += x6
		x[1] = (xt + x7) * 0.50979557910415916894
		x[2] = (x4 + x3) * 0.54119610014619698440
		x[3] = (x0 - x5) * 0.60134488693504528054
		x[5] = (x0 + x5) * 0.89997622313641570464
		x[6] = (x4 - x3) * 1.30656296487637652786
		x[7] = (xt - x7) * 2.56291544774150617881
	}
	for i := range 7 {
		o := (*[4][33]float32)(out[4*i:])
		m := s[3][i] + s[3][i+1]
		o[0][t] = s[0][i]
		o[1][t] = s[2][i] + m
		o[2][t] = s[1][i] + s[1][i+1]
		o[3][t] = s[2][i+1] + m
	}
	out[28][t] = s[0][7]
	out[29][t] = s[2][7] + s[3][7]
	out[30][t] = s[1][7]
	out[31][t] = s[3][7]
}

// secants holds the factors for the first step of dct32: 1/(2*cos(x)) with
// x = (31-2*i)*pi/64, (1+2*i)*pi/64 and (1+2*i)*pi/32.
var secants = [8][3]float32{
	{10.19000812354803287008, 0.50060299823519627260, 0.50241928618815567820},
	{3.40760841846871898042, 0.50547095989754364798, 0.52249861493968885462},
	{2.05778100995341084456, 0.51544730992262455249, 0.56694403481635768927},
	{1.48416461631416618516, 0.53104259108978413284, 0.64682178335999007679},
	{1.16943993343288465958, 0.55310389603444454210, 0.78815462345125020249},
	{0.97256823786196078263, 0.58293496820613388554, 1.06067768599034706334},
	{0.83934964541552681272, 0.62250412303566482475, 1.72244709823833419549},
	{0.74453627100229857749, 0.67480834145500567800, 5.10114861868915525633},
}
