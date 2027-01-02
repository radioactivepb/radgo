package speex

import "math"

// The arithmetic follows libspeex's floating-point build: float32, and
// float64 where its constants make C calculate in double. Every product that
// is added to something is converted to float32 first, which keeps Go from
// fusing the two into one operation and giving other results on some
// processors.

func sqrt32(x float32) float32 { return float32(math.Sqrt(float64(x))) }

// rms returns the root of the mean square of x, a little above 0.
func rms(x []float32) float32 {
	var sum float32
	for _, v := range x {
		sum += float32(v * v)
	}
	return float32(math.Sqrt(.1 + float64(sum/float32(len(x)))))
}

// innerProd sums x*y in four interleaved parts, as the SSE code of libspeex
// does, whose results the common builds give. len(x) is a multiple of 8.
func innerProd(x, y []float32) float32 {
	var s0, s1, s2, s3 float32
	y = y[:len(x)]
	for i := 0; i+7 < len(x); i += 8 {
		a, b := x[i:i+8], y[i:i+8]
		s0 += float32(a[0] * b[0])
		s1 += float32(a[1] * b[1])
		s2 += float32(a[2] * b[2])
		s3 += float32(a[3] * b[3])
		s0 += float32(a[4] * b[4])
		s1 += float32(a[5] * b[5])
		s2 += float32(a[6] * b[6])
		s3 += float32(a[7] * b[7])
	}
	return (s0 + s2) + (s1 + s3)
}

// noise returns a value of the pseudo-random generator, spread like std.
func noise(std float32, seed *uint32) float32 {
	*seed = 1664525**seed + 1013904223
	f := float32(float64(math.Float32frombits(0x3f800000|*seed&0x007fffff)) - 1.5)
	return float32(3.4642 * float64(std) * float64(f))
}

// synthesis is the all-pole filter 1/A(z). x and y may be the same.
func synthesis(x, den, y, mem []float32) {
	ord := len(den)
	mem = mem[:ord]
	y = y[:len(x)]
	for i, v := range x {
		yi := v + mem[0]
		nyi := -yi
		for j := range ord - 1 {
			mem[j] = mem[j+1] + float32(den[j]*nyi)
		}
		mem[ord-1] = den[ord-1] * nyi
		y[i] = yi
	}
}

// The high-pass filters of the output: narrowband alone, and the low band of
// wideband.
var (
	highpassPoles = [2][3]float32{{1.00000, -1.92683, 0.93071}, {1.00000, -1.97226, 0.97332}}
	highpassZeros = [2][3]float32{{0.96446, -1.92879, 0.96446}, {0.98645, -1.97277, 0.98645}}
)

func highpass(x []float32, wideband bool, mem *[2]float32) {
	k := 0
	if wideband {
		k = 1
	}
	den, num := &highpassPoles[k], &highpassZeros[k]
	for i, v := range x {
		out := float32(num[0]*v) + mem[0]
		mem[0] = mem[1] + float32(num[1]*v) + float32(-den[1]*out)
		mem[1] = float32(num[2]*v) + float32(-den[2]*out)
		x[i] = out
	}
}

// cosine approximates cos for 0 to pi.
func cosine(x float32) float32 {
	const (
		c1 float32 = 0.9999932946
		c2 float32 = -0.4999124376
		c3 float32 = 0.0414877472
		c4 float32 = -0.0012712095
	)
	neg := false
	if float64(x) >= 1.5707963268 {
		x = float32(math.Pi - float64(x))
		neg = true
	}
	x *= x
	v := c1 + float32(x*(c2+float32(x*(c3+float32(c4*x)))))
	if neg {
		return -v
	}
	return v
}

// lspToLPC turns line spectral frequencies into the coefficients of the
// filter. The order is at most maxOrder.
func lspToLPC(freq, ak []float32) {
	order := len(freq)
	m := order >> 1
	var w [4*(maxOrder/2) + 2]float32
	var x [maxOrder]float32
	for i, f := range freq {
		x[i] = cosine(f)
	}
	xin1, xin2 := float32(1), float32(1)
	n4 := 4*(m-1) + 3
	for j := 0; j <= order; j++ {
		for i := range m {
			n1, n2, n3, n4 := 4*i, 4*i+1, 4*i+2, 4*i+3
			out1 := xin1 - float32(2*x[2*i]*w[n1]) + w[n2]
			out2 := xin2 - float32(2*x[2*i+1]*w[n3]) + w[n4]
			w[n2] = w[n1]
			w[n4] = w[n3]
			w[n1] = xin1
			w[n3] = xin2
			xin1, xin2 = out1, out2
		}
		out1 := xin1 + w[n4+1]
		out2 := xin2 - w[n4+2]
		if j > 0 {
			ak[j-1] = (out1 + out2) * 0.5
		}
		w[n4+1] = xin1
		w[n4+2] = xin2
		xin1, xin2 = 0, 0
	}
}

// interpolate gives the frequencies of a subframe between those of two
// frames, kept margin apart so that the filter is stable.
func interpolate(old, new, out []float32, sub, subs int, margin float32) {
	n := len(out)
	t := (1 + float32(sub)) / float32(subs)
	for i := range out {
		out[i] = float32((1-t)*old[i]) + float32(t*new[i])
	}
	if out[0] < margin {
		out[0] = margin
	}
	if top := math.Pi - float64(margin); float64(out[n-1]) > top {
		out[n-1] = float32(top)
	}
	for i := 1; i < n-1; i++ {
		if out[i] < out[i-1]+margin {
			out[i] = out[i-1] + margin
		}
		if out[i] > out[i+1]-margin {
			out[i] = .5 * (out[i] + out[i+1] - margin)
		}
	}
}

// The filters that shift by a quarter of a sample, for interpPitch.
var shiftFilters = [3][7]float32{
	{-0.011915, 0.046995, -0.152373, 0.614108, 0.614108, -0.152373, 0.046995},
	{-0.0324855, 0.0859768, -0.2042986, 0.9640297, 0.2086420, -0.0302054, -0.0063646},
	{-0.0063646, -0.0302054, 0.2086420, 0.9640297, -0.2042986, 0.0859768, -0.0324855},
}

// interpPitch finds, near pitch, the fraction of a period that repeats
// buf[at:] best, and fills out with the signal that far back. A negative
// pitch looks forward.
func interpPitch(buf []float32, at int, out []float32, pitch int) {
	n := len(out)
	var corr [4][7]float32
	for i := range 7 {
		from := at - pitch - 3 + i
		corr[0][i] = innerProd(buf[at:at+n], buf[from:from+n])
	}
	for i := range 3 {
		for j := range 7 {
			var sum float32
			for k := max(3-j, 0); k < min(10-j, 7); k++ {
				sum += float32(shiftFilters[i][k] * corr[0][j+k-3])
			}
			corr[i+1][j] = sum
		}
	}
	maxI, maxJ, best := 0, 0, corr[0][0]
	for i := range 4 {
		for j := range 7 {
			if corr[i][j] > best {
				maxI, maxJ, best = i, j, corr[i][j]
			}
		}
	}
	back := pitch - maxJ + 3
	for i := range out {
		if maxI == 0 {
			out[i] = buf[at+i-back]
			continue
		}
		var sum float32
		for k := range 7 {
			sum += float32(buf[at+i-back+k-3] * shiftFilters[maxI-1][k])
		}
		out[i] = sum
	}
}

// enhance is the perceptual enhancement: a comb filter that strengthens what
// repeats with the pitch. It reads the excitation around buf[at:] and writes
// 80 samples to out.
func enhance(buf []float32, at int, out []float32, pitch int, gain float32) {
	const n, maxPitch = 80, 40
	var iexc [2 * n]float32
	first, second := iexc[:n], iexc[n:]
	exc := buf[at : at+n]
	interpPitch(buf, at, first, pitch)
	if pitch > maxPitch {
		interpPitch(buf, at, second, 2*pitch)
	} else {
		interpPitch(buf, at, second, -pitch)
	}
	mag0 := sqrt32(1000 + innerProd(first, first))
	mag1 := sqrt32(1000 + innerProd(second, second))
	mag := sqrt32(1 + innerProd(exc, exc))
	corr0 := max(innerProd(first, exc), 0)
	corr1 := max(innerProd(second, exc), 0)
	pgain1, pgain2 := float32(1), float32(1)
	if !(corr0 > mag0*mag) {
		pgain1 = corr0 / mag / mag0
	}
	if !(corr1 > mag1*mag) {
		pgain2 = corr1 / mag / mag1
	}
	gg1, gg2 := mag/mag0, mag/mag1
	c1 := float32(.4*float64(gain) + .07)
	c2 := float32(.5 + 1.72*(float64(c1)-.07))
	g1 := 1 - float32(c2*pgain1*pgain1)
	g2 := 1 - float32(c2*pgain2*pgain2)
	g1, g2 = c1/max(g1, c1), c1/max(g2, c1)
	w0, w1 := .6, .6
	if pitch > maxPitch {
		w0, w1 = .7, .3
	}
	gain0 := float32(w0 * float64(g1*gg1))
	gain1 := float32(w1 * float64(g2*gg2))
	out = out[:n]
	for i := range out {
		out[i] = exc[i] + (float32(gain0*first[i]) + float32(gain1*second[i]))
	}
	newEnergy := max(rms(out), 1)
	oldEnergy := min(max(rms(exc), 1), newEnergy)
	scale := oldEnergy / newEnergy
	for i := range out {
		out[i] = scale * out[i]
	}
}

// qmfTaps join the two halves of the band.
var qmfTaps = [64]float32{
	3.596189e-05, -0.0001123515, -0.0001104587, 0.0002790277, 0.0002298438, -0.0005953563, -0.0003823631, 0.00113826,
	0.0005308539, -0.001986177, -0.0006243724, 0.003235877, 0.0005743159, -0.004989147, -0.0002584767, 0.007367171,
	-0.0004857935, -0.01050689, 0.001894714, 0.01459396, -0.004313674, -0.01994365, 0.00828756, 0.02716055,
	-0.01485397, -0.03764973, 0.026447, 0.05543245, -0.05095487, -0.09779096, 0.1382363, 0.4600981,
	0.4600981, 0.1382363, -0.09779096, -0.05095487, 0.05543245, 0.026447, -0.03764973, -0.01485397,
	0.02716055, 0.00828756, -0.01994365, -0.004313674, 0.01459396, 0.001894714, -0.01050689, -0.0004857935,
	0.007367171, -0.0002584767, -0.004989147, 0.0005743159, 0.003235877, -0.0006243724, -0.001986177, 0.0005308539,
	0.00113826, -0.0003823631, -0.0005953563, 0.0002298438, 0.0002790277, -0.0001104587, -0.0001123515, 3.596189e-05,
}

// maxBand is the most samples of each of the two bands that synthesizeBands
// joins.
const maxBand = 320

// synthesizeBands makes y, of twice the length of low and high, from the two
// bands. mem1 and mem2 keep the filter's past, at their odd places. y may
// begin where low does.
func synthesizeBands(low, high, y []float32, mem1, mem2 *[64]float32) {
	const m2 = 32
	n2 := len(low)
	var xx1, xx2 [m2 + maxBand]float32
	for i := range n2 {
		xx1[i] = low[n2-1-i]
		xx2[i] = high[n2-1-i]
	}
	for i := range m2 {
		xx1[n2+i] = mem1[2*i+1]
		xx2[n2+i] = mem2[2*i+1]
	}
	a := &qmfTaps
	for i := 0; i < n2; i += 2 {
		var y0, y1, y2, y3 float32
		x10, x20 := xx1[n2-2-i], xx2[n2-2-i]
		for j := 0; j < m2; j += 2 {
			a0, a1 := a[2*j], a[2*j+1]
			x11, x21 := xx1[n2-1+j-i], xx2[n2-1+j-i]
			y0 += float32(a0 * (x11 - x21))
			y1 += float32(a1 * (x11 + x21))
			y2 += float32(a0 * (x10 - x20))
			y3 += float32(a1 * (x10 + x20))
			a0, a1 = a[2*j+2], a[2*j+3]
			x10, x20 = xx1[n2+j-i], xx2[n2+j-i]
			y0 += float32(a0 * (x10 - x20))
			y1 += float32(a1 * (x10 + x20))
			y2 += float32(a0 * (x11 - x21))
			y3 += float32(a1 * (x11 + x21))
		}
		y[2*i] = 2 * y0
		y[2*i+1] = 2 * y1
		y[2*i+2] = 2 * y2
		y[2*i+3] = 2 * y3
	}
	for i := range m2 {
		mem1[2*i+1] = xx1[i]
		mem2[2*i+1] = xx2[i]
	}
}
