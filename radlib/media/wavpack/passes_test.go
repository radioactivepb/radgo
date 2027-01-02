package wavpack

import (
	"math/rand/v2"
	"slices"
	"testing"
)

// The loops over a block do what one and pair do for a frame, for every
// term, with the state that they leave.
func TestPasses(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	value := func() int32 {
		if rng.IntN(8) == 0 {
			return 0
		}
		return rng.Int32() >> rng.IntN(31)
	}
	weight := func() int32 { return rng.Int32N(2049) - 1024 }
	for _, term := range []int{1, 2, 3, 4, 5, 6, 7, 8, 17, 18, -1, -2, -3} {
		for _, mono := range []bool{true, false} {
			if mono && term < 0 {
				continue
			}
			for range 200 {
				p := decorr{term: term, delta: rng.IntN(8), weightA: weight(), weightB: weight()}
				for i := range 8 {
					p.samplesA[i], p.samplesB[i] = value(), value()
				}
				data := make([]int32, 2*rng.IntN(40))
				for i := range data {
					data[i] = value()
				}
				want, q := slices.Clone(data), p
				if mono {
					for m, v := range want {
						want[m] = one(term, q.delta, m, &q.weightA, &q.samplesA, v)
					}
				} else {
					for m := range len(want) / 2 {
						want[2*m], want[2*m+1] = q.pair(m, want[2*m], want[2*m+1])
					}
				}
				p.unpass(data, mono)
				if !slices.Equal(data, want) || p != q {
					t.Fatalf("term %d, mono %v: %v and %+v, want %v and %+v", term, mono, data, p, want, q)
				}
			}
		}
	}
}

// codeSign reads what code and bit read, to past the end of a stream, and
// get and ones stay in step with them.
func TestCodeSign(t *testing.T) {
	rng := rand.New(rand.NewPCG(3, 4))
	for range 2000 {
		b := make([]byte, rng.IntN(64))
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
		var r, q bitReader
		r.reset(b)
		q.reset(b)
		for range 40 {
			switch rng.IntN(3) {
			case 0:
				if a, b := r.ones(limitOnes), q.ones(limitOnes); a != b {
					t.Fatalf("ones: %d, want %d", a, b)
				}
			default:
				max := rng.Uint32() >> (1 + rng.IntN(31))
				code, sign := r.codeSign(max)
				wantCode, wantSign := q.code(max), q.bit()
				if code != wantCode || sign != wantSign {
					t.Fatalf("codeSign(%d) of %x: %d %d, want %d %d", max, b, code, sign, wantCode, wantSign)
				}
			}
			if r.overrun() != q.overrun() {
				t.Fatalf("overrun of %x: %v", b, r.overrun())
			}
		}
	}
}

// Bits come in the order of the stream, eight bytes at a time or one.
func TestBits(t *testing.T) {
	rng := rand.New(rand.NewPCG(5, 6))
	for range 2000 {
		b := make([]byte, rng.IntN(64))
		for i := range b {
			b[i] = byte(rng.Uint32())
		}
		var r bitReader
		r.reset(b)
		for at := 0; at < 8*len(b)+64; {
			n := rng.IntN(33)
			var want uint32
			for i := range n {
				if k := at + i; k < 8*len(b) {
					want |= uint32(b[k/8]>>(k%8)&1) << i
				}
			}
			if got := r.get(uint(n)); got != want {
				t.Fatalf("%d bits at %d of %x: %x, want %x", n, at, b, got, want)
			}
			at += n
			if r.overrun() != (at > 8*len(b)) {
				t.Fatalf("overrun at %d of %d bits: %v", at, 8*len(b), r.overrun())
			}
		}
	}
}
