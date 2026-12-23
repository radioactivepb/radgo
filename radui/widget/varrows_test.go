package widget

import (
	"math"
	"math/rand"
	"testing"
)

// naiveRows is the reference for varRows: a plain slice, summed each
// time.
type naiveRows struct{ h []float64 } // < 0 not measured

func (n *naiveRows) height(i int, est float64) float64 {
	if n.h[i] >= 0 {
		return n.h[i]
	}
	return est
}

func (n *naiveRows) top(i int, est float64) float64 {
	var s float64
	for k := 0; k < i; k++ {
		s += n.height(k, est)
	}
	return s
}

// checkVarRows compares every query of v with the reference.
func checkVarRows(t testing.TB, v *varRows, ref *naiveRows, est float64) {
	t.Helper()
	if v.n() != len(ref.h) {
		t.Fatalf("n = %d, want %d", v.n(), len(ref.h))
	}
	measured, total := 0, 0.0
	for i := 0; i <= len(ref.h); i++ {
		if got, want := v.top(i, est), ref.top(i, est); got != want {
			t.Fatalf("top(%d) = %v, want %v", i, got, want)
		}
		if i < len(ref.h) {
			if got, want := v.height(i, est), ref.height(i, est); got != want {
				t.Fatalf("height(%d) = %v, want %v", i, got, want)
			}
			if ref.h[i] >= 0 {
				measured++
				total += ref.h[i]
			}
		}
	}
	if v.measured != measured || v.total != total {
		t.Fatalf("measured, total = %d, %v; want %d, %v", v.measured, v.total, measured, total)
	}
	// index(y) is the last row whose top is at or above y.
	for i := 0; i < len(ref.h); i++ {
		top, h := ref.top(i, est), ref.height(i, est)
		if h == 0 {
			continue // an empty row holds no y of its own
		}
		for _, y := range []float64{top, top + h/2, top + h - 1.0/64} {
			if got := v.index(y, est); got != i {
				t.Fatalf("index(%v) = %d, want %d (top %v, height %v)", y, got, i, top, h)
			}
		}
	}
	if n := len(ref.h); n > 0 {
		if got := v.index(ref.top(n, est)+100, est); got != n-1 {
			t.Fatalf("index past the end = %d, want %d", got, n-1)
		}
	}
	if got := v.index(-5, est); got != 0 {
		t.Fatalf("index(-5) = %d", got)
	}
}

// applyOp runs one operation, chosen by op and arg, on both.
func applyOp(v *varRows, ref *naiveRows, op, a, b byte) {
	n := len(ref.h)
	switch op % 6 {
	case 0, 1: // measure
		if n == 0 {
			return
		}
		i := int(a) % n
		h := float64(b) + float64(a%7)/8
		v.set(i, h)
		ref.h[i] = quantize(h)
	case 2: // insert
		at, k := 0, int(b%9)
		if n > 0 {
			at = int(a) % (n + 1)
		}
		v.insert(at, k)
		ins := make([]float64, k)
		for j := range ins {
			ins[j] = -1
		}
		ref.h = append(ref.h[:at], append(ins, ref.h[at:]...)...)
	case 3: // append
		k := int(b%5) + 1
		v.insert(n, k)
		for range k {
			ref.h = append(ref.h, -1)
		}
	case 4: // remove
		if n == 0 {
			return
		}
		at := int(a) % n
		k := min(int(b%7), n-at)
		v.remove(at, k)
		ref.h = append(ref.h[:at], ref.h[at+k:]...)
	case 5: // stale: heights stand, freshness goes
		v.stale()
		for i := 0; i < n; i++ {
			if v.fresh(i) {
				panic("fresh after stale")
			}
		}
	}
}

func TestVarRowsMatchesNaive(t *testing.T) {
	rng := rand.New(rand.NewSource(224))
	for round := 0; round < 40; round++ {
		v := newVarRows(rng.Intn(50))
		ref := &naiveRows{h: make([]float64, v.n())}
		for i := range ref.h {
			ref.h[i] = -1
		}
		for step := 0; step < 60; step++ {
			applyOp(v, ref, byte(rng.Intn(256)), byte(rng.Intn(256)), byte(rng.Intn(256)))
			est := v.est(0, 28)
			if step%3 == 0 {
				est = float64(rng.Intn(64)) / 2
			}
			checkVarRows(t, v, ref, est)
		}
	}
}

func TestVarRowsEdges(t *testing.T) {
	v := newVarRows(0)
	if v.top(0, 10) != 0 || v.index(50, 10) != 0 || v.height(0, 10) != 0 {
		t.Fatal("empty rows")
	}
	v.resize(3)
	if got := v.top(3, 10); got != 30 {
		t.Fatalf("estimated total = %v", got)
	}
	// Bad measurements are made safe: NaN and negative are 0, Inf is
	// capped, and the sums stay finite.
	v.set(0, math.NaN())
	v.set(1, -4)
	v.set(2, math.Inf(1))
	if v.height(0, 10) != 0 || v.height(1, 10) != 0 || v.height(2, 10) != maxRowHeight {
		t.Fatalf("heights %v %v %v", v.height(0, 10), v.height(1, 10), v.height(2, 10))
	}
	if v.top(3, 10) != maxRowHeight {
		t.Fatalf("total %v", v.top(3, 10))
	}
	// The estimate: wanted, else the average, else the default.
	w := newVarRows(4)
	if w.est(0, 28) != 28 || w.est(12.3, 28) != quantize(12.3) {
		t.Fatal("estimate before any measurement")
	}
	w.set(0, 10)
	w.set(1, 30)
	if w.est(0, 28) != 20 {
		t.Fatalf("average estimate %v", w.est(0, 28))
	}
	// Generations wrap without making stale rows fresh.
	w.cur = ^uint32(0)
	w.set(2, 5)
	w.stale()
	if w.fresh(2) || w.cur == 0 {
		t.Fatal("wrapped generation")
	}
}

// FuzzVarRows runs operation sequences on varRows and checks every
// query against the naive reference.
func FuzzVarRows(f *testing.F) {
	f.Add([]byte{2, 0, 8, 0, 1, 30, 1, 2, 40, 4, 0, 3, 3, 0, 4})
	f.Add([]byte{3, 0, 4, 0, 0, 255, 5, 0, 0, 2, 2, 9})
	f.Fuzz(func(t *testing.T, ops []byte) {
		if len(ops) > 600 {
			ops = ops[:600]
		}
		v := newVarRows(0)
		ref := &naiveRows{}
		for k := 0; k+2 < len(ops); k += 3 {
			applyOp(v, ref, ops[k], ops[k+1], ops[k+2])
			if len(ref.h) > 300 {
				return
			}
		}
		checkVarRows(t, v, ref, v.est(0, 28))
		checkVarRows(t, v, ref, 0)
	})
}
