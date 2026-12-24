package docscan

import "math"

// field is a smooth function on the sheet, bilinear between the
// nodes of a grid over it, nt×nc of them gt×gc pixels apart.
type field struct {
	nt, nc int // nodes
	gt, gc float64
	v      []float64 // v[c*nt+t]
}

// at returns the node before (t, c) and the shares of the four around it:
// node, node+1, node+nt, node+nt+1.
func (f *field) at(t, c float64) (node int, k [4]float64) {
	u, v := t/f.gt, c/f.gc
	i := min(max(int(u), 0), f.nt-2)
	j := min(max(int(v), 0), f.nc-2)
	u = math.Min(math.Max(u-float64(i), 0), 1)
	v = math.Min(math.Max(v-float64(j), 0), 1)
	return j*f.nt + i, [4]float64{(1 - u) * (1 - v), u * (1 - v), (1 - u) * v, u * v}
}

// baseline is the line c = a + b(t-m) nearest the points with weights w.
type baseline struct{ a, b, m, tt, w float64 }

func throughPoints(t, c, w []float64) baseline {
	var l baseline
	for i := range t {
		l.w += w[i]
		l.m += w[i] * t[i]
		l.a += w[i] * c[i]
	}
	if !(l.w > 0) {
		return baseline{}
	}
	l.m /= l.w
	l.a /= l.w
	tc := 0.0
	for i := range t {
		d := t[i] - l.m
		l.tt += w[i] * (d * d)
		tc += w[i] * (d * (c[i] - l.a))
	}
	if l.tt > 0 {
		l.b = tc / l.tt
	}
	return l
}

// bending adds what bending the field costs.
func (f *field) bending(A *skyline, cost float64) {
	row := func(at []int, k []float64) {
		for p := range at {
			for r := range at {
				if at[r] <= at[p] {
					A.add(at[p], at[r], cost*(k[p]*k[r]))
				}
			}
		}
	}
	second := []float64{1, -2, 1}
	twist := []float64{1, -1, -1, 1}
	for j := range f.nc {
		for i := range f.nt {
			n := j*f.nt + i
			if i > 0 && i < f.nt-1 {
				row([]int{n - 1, n, n + 1}, second)
			}
			if j > 0 && j < f.nc-1 {
				row([]int{n - f.nt, n, n + f.nt}, second)
			}
			if i < f.nt-1 && j < f.nc-1 {
				row([]int{n, n + 1, n + f.nt, n + f.nt + 1}, twist)
			}
		}
	}
}

// skyline is a symmetric positive matrix: row i holds columns from its
// first nonzero one to i.
type skyline struct {
	row [][]float64 // row[i][j], j <= i
	lo  []int       // first column used
}

func newSkyline(n int) *skyline {
	s := &skyline{row: make([][]float64, n), lo: make([]int, n)}
	all := make([]float64, n*(n+1)/2)
	for i := range n {
		s.row[i], all = all[:i+1], all[i+1:]
		s.lo[i] = i
	}
	return s
}

func (s *skyline) clear() {
	for i := range s.row {
		clear(s.row[i])
		s.lo[i] = i
	}
}

func (s *skyline) add(i, j int, v float64) {
	s.row[i][j] += v
	s.lo[i] = min(s.lo[i], j)
}

// solve overwrites b with the solution of s·x = b (Cholesky) and s with
// its factor. It reports false for a matrix that is not positive.
func (s *skyline) solve(b []float64) bool {
	for i, ri := range s.row {
		for j := s.lo[i]; j < i; j++ {
			rj := s.row[j]
			v := ri[j]
			for k := max(s.lo[i], s.lo[j]); k < j; k++ {
				v -= ri[k] * rj[k]
			}
			ri[j] = v / rj[j]
		}
		v := ri[i]
		for k := s.lo[i]; k < i; k++ {
			v -= ri[k] * ri[k]
		}
		if !(v > 0) || !finite(v) {
			return false
		}
		ri[i] = math.Sqrt(v)
	}
	for i, ri := range s.row {
		v := b[i]
		for k := s.lo[i]; k < i; k++ {
			v -= ri[k] * b[k]
		}
		b[i] = v / ri[i]
	}
	for i := len(b) - 1; i >= 0; i-- {
		b[i] /= s.row[i][i]
		for k := s.lo[i]; k < i; k++ {
			b[k] -= s.row[i][k] * b[i]
		}
	}
	return true
}
