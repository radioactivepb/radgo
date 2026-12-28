package aac

import (
	"math"
	"math/cmplx"
	"math/rand/v2"
	"testing"
)

// TestBanks compares both filter banks with their definitions in the
// standard.
func TestBanks(t *testing.T) {
	if !highEfficiency {
		t.Skip("built without HE-AAC")
	}
	makeTables()
	rng := rand.New(rand.NewPCG(1, 1))
	var x [288 + 1024]float32
	for i := range x {
		x[i] = rng.Float32() - .5
	}
	rows := make([][32]cpx, 32)
	analyze(rows, &x)
	for _, l := range []int{0, 7, 31} {
		for k := range 32 {
			var want complex128
			for n := range 320 {
				want += complex(float64(x[32*l+319-n]*analysisWindow[n]), 0) *
					cmplx.Exp(complex(0, math.Pi/64*(float64(k)+.5)*(2*float64(n%64)-.5)))
			}
			if d := cmplx.Abs(want - complex(float64(rows[l][k].Re), float64(rows[l][k].Im))); d > .1 {
				t.Fatalf("row %d, band %d: %v, not %v", l, k, rows[l][k], want)
			}
		}
	}

	in := make([][64]cpx, 32)
	for l := range in {
		for k := range 64 {
			in[l][k] = cpx{Re: rng.Float32() - .5, Im: rng.Float32() - .5}
		}
	}
	var state synthesisState
	var s synthesizer
	var out [2048]float32
	s.run(&out, in, &state)
	at := func(l, n int) float64 {
		sum := 0.0
		if l < 0 {
			return 0
		}
		for k, v := range in[l] {
			sum += real(complex(float64(v.Re), float64(v.Im)) *
				cmplx.Exp(complex(0, math.Pi/128*(float64(k)+.5)*(2*float64(n)-255))))
		}
		return sum
	}
	for _, l := range []int{0, 5, 31} {
		for n := range 64 {
			want := 0.0
			for i := range 5 {
				want += float64(synthesisWindow[128*i+n])*at(l-2*i, n) + float64(synthesisWindow[128*i+64+n])*at(l-2*i-1, 64+n)
			}
			if d := math.Abs(want - float64(out[64*l+n])); d > 1e-10 {
				t.Fatalf("row %d, sample %d: %v, not %v", l, n, out[64*l+n], want)
			}
		}
	}
}

// TestUpsample holds the two banks, one behind the other, against the sound
// that went in: they make a sample two, 0.02 dB off at most.
func TestUpsample(t *testing.T) {
	if !highEfficiency {
		t.Skip("built without HE-AAC")
	}
	makeTables()
	var state synthesisState
	var s synthesizer
	var x [288 + 1024]float32
	var out []float32
	rows, wide := make([][32]cpx, 32), make([][64]cpx, 32)
	f := func(i float64) float64 { return .5*math.Sin(i*.1) + .3*math.Sin(i*1.3+1) }
	for p := range 4 {
		copy(x[:], x[1024:])
		for i := range 1024 {
			x[288+i] = float32(f(float64(1024*p + i)))
		}
		analyze(rows, &x)
		for l := range rows {
			copy(wide[l][:], rows[l][:])
		}
		var o [2048]float32
		s.run(&o, wide, &state)
		out = append(out, o[:]...)
	}
	best, delay := math.Inf(1), 0.0
	for d := 0.0; d < 700; d += .5 {
		e := 0.0
		for i := 3000; i < 3400; i++ {
			v := float64(out[i]) - f((float64(i)-d)/2)
			e += v * v
		}
		if e < best {
			best, delay = e, d
		}
	}
	if snr := 10 * math.Log10(.17*400/best); snr < 60 {
		t.Errorf("%.1f dB at a delay of %v", snr, delay)
	} else {
		t.Logf("%.1f dB at a delay of %v", snr, delay)
	}
}
