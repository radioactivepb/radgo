package widget

import (
	"math"
	"math/bits"
	"slices"
	"weak"
)

// varRows keeps the heights of a variable-height List (#224): one entry
// per row, and two Fenwick trees over them (the sum of the measured
// heights, and the count of measured rows), so that a row's top, the
// row at a given height and the total are O(log n) whatever the mix of
// measured and estimated rows. A row not measured yet counts as the
// estimate, which is a parameter of every query, so a new estimate
// costs nothing. Measuring a row is O(log n); appending rows is
// O(log n) each; inserting or removing rows elsewhere rebuilds the
// trees in O(n).
//
// Heights are rounded to 1/64 px. Sums of such values (up to 2^47 px)
// are exact in a float64, so the trees never drift however many
// updates they take.
type varRows struct {
	h   []float64 // each row's height; < 0 not measured yet
	gen []uint32  // the generation each row was measured in
	cur uint32    // the current generation; a row with gen != cur is stale
	sum []float64 // Fenwick tree, 1-based, of measured heights
	cnt []int32   // Fenwick tree, 1-based, of measured rows

	measured int     // rows measured (not counting estimates)
	total    float64 // the sum of their heights, for the average

	width float64             // the width the rows were measured at
	theme weak.Pointer[Theme] // and the theme, not kept in memory for it

	// The scroll anchor: the view's top is dy below the top of row
	// anchor (dy may be negative). Heights that change keep that row
	// still on screen. pinned keeps the view at the end instead (List
	// StickToBottom).
	anchor int
	dy     float64
	pinned bool
	// reveal is 1 + a row ScrollToRow asked for before the rows could
	// be measured (no theme or size yet), or 0.
	reveal int
}

// maxRowHeight caps one row's height, so that a bad measurement (Inf)
// cannot break the sums.
const maxRowHeight = 1 << 20

// quantize rounds a height to 1/64 px, within [0, maxRowHeight]; NaN is 0.
func quantize(h float64) float64 {
	if !(h > 0) { // NaN too
		return 0
	}
	return math.Round(min(h, maxRowHeight)*64) / 64
}

func newVarRows(n int) *varRows {
	v := &varRows{cur: 1, pinned: true}
	v.resize(n)
	return v
}

func (v *varRows) n() int { return len(v.h) }

// resize sets the number of rows: new rows at the end are not measured.
func (v *varRows) resize(n int) {
	n = max(0, n)
	switch old := len(v.h); {
	case n > old:
		v.insert(old, n-old)
	case n < old:
		v.remove(n, old-n)
	}
}

// est returns the height of a row not measured yet: want when > 0, else
// the average of the measured rows, else def.
func (v *varRows) est(want, def float64) float64 {
	if want > 0 {
		return quantize(want)
	}
	if v.measured > 0 {
		return quantize(v.total / float64(v.measured))
	}
	return quantize(def)
}

// height returns row i's height, est for a row not measured yet.
func (v *varRows) height(i int, est float64) float64 {
	if i < 0 || i >= len(v.h) {
		return 0
	}
	if h := v.h[i]; h >= 0 {
		return h
	}
	return est
}

// fresh reports whether row i was measured since the last stale.
func (v *varRows) fresh(i int) bool {
	return i >= 0 && i < len(v.h) && v.h[i] >= 0 && v.gen[i] == v.cur
}

// stale marks every row as to be measured again; their heights stand
// until then.
func (v *varRows) stale() {
	v.cur++
	if v.cur == 0 { // wrapped: no row may look fresh by accident
		clear(v.gen)
		v.cur = 1
	}
}

// staleRow marks row i as to be measured again.
func (v *varRows) staleRow(i int) {
	if i >= 0 && i < len(v.gen) {
		v.gen[i] = 0
	}
}

// top returns the sum of the heights of rows [0, i): row i's top, or
// for i == n() the total height.
func (v *varRows) top(i int, est float64) float64 {
	i = min(max(i, 0), len(v.h))
	var s float64
	var c int
	for k := i; k > 0; k &= k - 1 {
		s += v.sum[k]
		c += int(v.cnt[k])
	}
	return s + float64(i-c)*est
}

// index returns the row that holds y: the last row whose top is at or
// above y, from 0 to n()-1 (0 when there are no rows).
func (v *varRows) index(y, est float64) int {
	n := len(v.h)
	if n == 0 || y < 0 {
		return 0
	}
	pos, acc := 0, 0.0
	for step := 1 << (bits.Len(uint(n)) - 1); step > 0; step >>= 1 {
		if next := pos + step; next <= n {
			s := acc + v.sum[next] + float64(step-int(v.cnt[next]))*est
			if s <= y {
				pos, acc = next, s
			}
		}
	}
	// pos rows end at or above y: row pos holds it.
	return min(pos, n-1)
}

// set records row i's measured height and reports whether it differs
// from what the row had (an estimate always differs).
func (v *varRows) set(i int, h float64) bool {
	if i < 0 || i >= len(v.h) {
		return false
	}
	h = quantize(h)
	old := v.h[i]
	v.gen[i] = v.cur
	if old == h {
		return false
	}
	v.h[i] = h
	dh, dc := h, int32(1)
	if old >= 0 {
		dh, dc = h-old, 0
		v.total -= old
	} else {
		v.measured++
	}
	v.total += h
	for k := i + 1; k <= len(v.h); k += k & -k {
		v.sum[k] += dh
		v.cnt[k] += dc
	}
	return true
}

// insert adds k rows, not measured, before row at.
func (v *varRows) insert(at, k int) {
	if k <= 0 {
		return
	}
	n := len(v.h)
	at = min(max(at, 0), n)
	if at == n {
		// Append: each new node sums the range below it, from the
		// prefix sums, so the trees are kept in O(log n) a row.
		for j := 0; j < k; j++ {
			v.h = append(v.h, -1)
			v.gen = append(v.gen, 0)
			i := len(v.h) // 1-based node of the new row
			lo := i - i&-i
			var s float64
			var c int32
			for q := i - 1; q > lo; q &= q - 1 {
				s += v.sum[q]
				c += v.cnt[q]
			}
			if len(v.sum) == 0 {
				v.sum, v.cnt = append(v.sum, 0), append(v.cnt, 0) // node 0 is unused
			}
			v.sum = append(v.sum, s)
			v.cnt = append(v.cnt, c)
		}
		return
	}
	v.h = slices.Insert(v.h, at, make([]float64, k)...)
	v.gen = slices.Insert(v.gen, at, make([]uint32, k)...)
	for j := at; j < at+k; j++ {
		v.h[j], v.gen[j] = -1, 0
	}
	v.rebuild()
}

// remove drops rows [at, at+k).
func (v *varRows) remove(at, k int) {
	n := len(v.h)
	at = min(max(at, 0), n)
	k = min(k, n-at)
	if k <= 0 {
		return
	}
	v.h = slices.Delete(v.h, at, at+k)
	v.gen = slices.Delete(v.gen, at, at+k)
	v.rebuild()
}

// rebuild makes the trees and the totals again from h, in O(n).
func (v *varRows) rebuild() {
	n := len(v.h)
	if cap(v.sum) < n+1 || cap(v.cnt) < n+1 {
		v.sum, v.cnt = make([]float64, n+1), make([]int32, n+1)
	} else {
		v.sum, v.cnt = v.sum[:n+1], v.cnt[:n+1]
		clear(v.sum)
		clear(v.cnt)
	}
	v.measured, v.total = 0, 0
	for i, h := range v.h {
		k := i + 1
		if h >= 0 {
			v.sum[k] += h
			v.cnt[k]++
			v.measured++
			v.total += h
		}
		if p := k + k&-k; p <= n {
			v.sum[p] += v.sum[k]
			v.cnt[p] += v.cnt[k]
		}
	}
}
