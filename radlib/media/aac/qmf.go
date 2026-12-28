package aac

import (
	"git.radon.win/radon/radgo/radlib/media/internal/mdct"
)

type cpx = mdct.Cpx

// The filter banks of SBR: analysis splits the core's samples into 32 bands
// of complex values, one for every 32 samples, and synthesis makes 64
// samples from 64 bands. Both are an FFT and a window of ten periods.
//
// Inside, samples are those of 16-bit sound, since the format states levels
// for these.
var (
	analysisWindow  [320]float32
	synthesisWindow [640]float32
	fft32, fft64    *mdct.FFT
	// The factors before and after the FFT.
	analysisIn  [32]cpx
	analysisOut [32]cpx
	synthIn     [64]cpx
	synthOut    [64]cpx
)

func makeBanks() {
	for i := range 640 {
		k := min(i, 640-i)
		v := float64(qmfPrototype[k/2])
		if k&1 != 0 {
			v = between(k)
		}
		// The window of the standard has these signs, the smooth one has
		// not.
		if i>>6&2 != 0 {
			v = -v
		}
		synthesisWindow[i] = float32(v / 64 / 32768)
		if i&1 == 0 {
			analysisWindow[i/2] = float32(v * 2 * 32768)
		}
	}
	fft32, fft64 = mdct.NewFFT(32), mdct.NewFFT(64)
	for i := range analysisIn {
		analysisIn[i] = mdct.Root(float64(i) / 128)
		analysisOut[i] = mdct.Root((float64(i) + .5) / 256)
	}
	for i := range synthIn {
		synthIn[i] = mdct.Root((float64(i) + .5) * 255 / 256)
		synthOut[i] = mdct.Root(float64(i) / 256)
	}
}

// between is the window at an odd place: the polynomial through eight values
// around it. The window is smooth from 2 on.
func between(k int) float64 {
	if k == 1 {
		return float64(qmfPrototype[1])
	}
	const n = 8
	first := max(k-n+1, 2)
	sum := 0.0
	for i := range n {
		at := first + 2*i
		v := float64(qmfPrototype[min(at, 640-at)/2])
		for j := range n {
			if j != i {
				v *= float64(k-first-2*j) / float64(2*(i-j))
			}
		}
		sum += v
	}
	return sum
}

// analyze splits 1024 samples behind the last 288 ones, both in x, into 32
// rows.
func analyze(rows [][32]cpx, x *[288 + 1024]float32) {
	c := &analysisWindow
	var u [64]float32
	var z [32]cpx
	for l := range rows[:32] {
		in := (*[320]float32)(x[32*l:])
		for n := range u {
			u[n] = in[319-n]*c[n] + in[255-n]*c[64+n] + in[191-n]*c[128+n] + in[127-n]*c[192+n] + in[63-n]*c[256+n]
		}
		for n, t := range analysisIn {
			z[fft32.Order[n]&31] = cpx{Re: u[n], Im: -u[n+32]}.Mul(t)
		}
		fft32.Run(z[:])
		row := &rows[l]
		for k := 0; k < 32; k += 2 {
			v := z[k/2]
			v.Im = -v.Im
			row[k] = v.Mul(analysisOut[k])
			row[k+1] = z[31-k/2].Mul(analysisOut[k+1])
		}
	}
}

// synthesisState is what a channel keeps for its synthesis.
type synthesisState [9 * 128]float32

// synthesizer has the memory for synthesis that channels share.
type synthesizer struct {
	v [(9 + 32) * 128]float32 // the last row comes first
	z [64]cpx
}

// run makes 2048 samples from 32 rows, of which the bands from top on are 0.
func (s *synthesizer) run(out *[2048]float32, rows [][64]cpx, state *synthesisState) {
	copy(s.v[32*128:], state[:])
	for l := range rows[:32] {
		row := &rows[l]
		z := &s.z
		for k := range 32 {
			// The bands 2k, and from the top down the others.
			a, b := row[2*k].Mul(synthIn[2*k]), row[63-2*k].Mul(synthIn[63-2*k])
			a.Im = -a.Im
			z[fft64.Order[k]&63] = a
			z[fft64.Order[k+32]&63] = b
		}
		fft64.Run(z[:])
		v := s.v[(31-l)*128:]
		v = v[:10*128]
		lo, hi := v[:64], v[64:128]
		for n, t := range synthOut {
			p := z[n].Mul(t)
			lo[n], hi[n] = p.Re, p.Im
		}
		window(out[64*l:64*l+64], v)
	}
	copy(state[:], s.v[:])
}

// window adds up ten rows, of each one half.
func window(out, v []float32) {
	c := &synthesisWindow
	out = out[:64]
	v0, v1, v2, v3, v4 := v[0:64], v[192:256], v[256:320], v[448:512], v[512:576]
	v5, v6, v7, v8, v9 := v[704:768], v[768:832], v[960:1024], v[1024:1088], v[1216:1280]
	c0, c1, c2, c3, c4 := c[0:64], c[64:128], c[128:192], c[192:256], c[256:320]
	c5, c6, c7, c8, c9 := c[320:384], c[384:448], c[448:512], c[512:576], c[576:640]
	for i := range out {
		out[i] = v0[i]*c0[i] + v1[i]*c1[i] + v2[i]*c2[i] + v3[i]*c3[i] + v4[i]*c4[i] +
			v5[i]*c5[i] + v6[i]*c6[i] + v7[i]*c7[i] + v8[i]*c8[i] + v9[i]*c9[i]
	}
}
