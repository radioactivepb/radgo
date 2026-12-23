package diff

// This file holds the Myers search (E. W. Myers, "An O(ND) Difference
// Algorithm and Its Variations", 1986, sections 3 and 4b) over interned
// element ids, with an explicit stack instead of recursion, a per-split
// round limit (Options.MaxCost) and a work budget for the whole call
// (Options.MaxWork).

// myers holds the state of one comparison.
type myers struct {
	a, b    []int
	ca, cb  []bool // changed marks: ca[i] means a[i] is deleted, cb[j] inserted
	fv, bv  []int  // furthest x per diagonal, forward and backward, offset by off
	off     int
	maxCost int
	work    int64
	minimal bool
}

// region is a part of the problem still to compare: a[a0:a1], b[b0:b1].
type region struct{ a0, a1, b0, b1 int }

// compare returns the edit script from a to b, given the work budget left
// after interning.
func compare(a, b []int, o Options, work int64) Script {
	m := &myers{
		a: a, b: b,
		ca:      make([]bool, len(a)),
		cb:      make([]bool, len(b)),
		maxCost: o.MaxCost,
		work:    work,
		minimal: true,
	}
	m.run()
	slide(a, m.ca, m.cb)
	slide(b, m.cb, m.ca)
	return Script{Edits: build(m.ca, m.cb), Minimal: m.minimal}
}

func (m *myers) run() {
	stack := []region{{0, len(m.a), 0, len(m.b)}}
	for len(stack) > 0 {
		r := stack[len(stack)-1]
		stack = stack[:len(stack)-1]

		// Common prefix and suffix are equal in every shortest script.
		for r.a0 < r.a1 && r.b0 < r.b1 && m.a[r.a0] == m.b[r.b0] {
			r.a0++
			r.b0++
			m.work--
		}
		for r.a0 < r.a1 && r.b0 < r.b1 && m.a[r.a1-1] == m.b[r.b1-1] {
			r.a1--
			r.b1--
			m.work--
		}
		switch {
		case r.a0 == r.a1:
			mark(m.cb[r.b0:r.b1])
			continue
		case r.b0 == r.b1:
			mark(m.ca[r.a0:r.a1])
			continue
		case m.work <= 0:
			m.finish(r)
			continue
		}
		left, right, ok := m.split(r)
		if !ok || left == r || right == r {
			m.finish(r)
			continue
		}
		stack = append(stack, right, left)
	}
}

// finish is the linear pass used when the budget is spent: the region,
// already stripped of its common prefix and suffix, becomes one Delete
// and one Insert.
func (m *myers) finish(r region) {
	mark(m.ca[r.a0:r.a1])
	mark(m.cb[r.b0:r.b1])
	m.minimal = false
}

func mark(c []bool) {
	for i := range c {
		c[i] = true
	}
}

// split finds a point that some shortest path through r passes through
// (the middle snake), or after maxCost rounds the furthest point reached,
// and returns the two regions before and after it. ok is false when the
// work budget ran out during the search.
func (m *myers) split(r region) (left, right region, ok bool) {
	a := m.a[r.a0:r.a1]
	b := m.b[r.b0:r.b1]
	n, mm := len(a), len(b)
	if need := 2*(n+mm) + 3; len(m.fv) < need {
		m.fv = make([]int, need)
		m.bv = make([]int, need)
	}
	off := n + mm + 1
	fv, bv := m.fv, m.bv
	const none = -1
	delta := n - mm
	odd := delta&1 != 0
	dmin, dmax := -mm, n // diagonals k = x - y inside the region

	fmin, fmax := 0, 0
	bmin, bmax := delta, delta
	fv[off] = 0
	bv[off+delta] = n

	at := func(x0, y0, x1, y1 int) (region, region, bool) {
		return region{r.a0, r.a0 + x0, r.b0, r.b0 + y0},
			region{r.a0 + x1, r.a1, r.b0 + y1, r.b1}, true
	}

	for d := 1; ; d++ {
		// Forward round.
		if fmin > dmin {
			fmin--
			fv[off+fmin-1] = none
		} else {
			fmin++
		}
		if fmax < dmax {
			fmax++
			fv[off+fmax+1] = none
		} else {
			fmax--
		}
		for k := fmax; k >= fmin; k -= 2 {
			tlo, thi := fv[off+k-1], fv[off+k+1]
			x := none
			if tlo != none && tlo+1 <= n {
				x = tlo + 1 // a step right: delete a[tlo]
			}
			if thi != none && thi-k <= mm && thi > x {
				x = thi // a step down: insert b[thi-k-1]
			}
			if x == none {
				fv[off+k] = none
				continue
			}
			y := x - k
			x0, y0 := x, y
			for x < n && y < mm && a[x] == b[y] {
				x++
				y++
			}
			m.work -= int64(1 + x - x0)
			fv[off+k] = x
			if odd && k >= bmin && k <= bmax && bv[off+k] != none && x >= bv[off+k] {
				return at(x0, y0, x, y)
			}
		}
		if m.work <= 0 {
			return left, right, false
		}

		// Backward round.
		if bmin > dmin {
			bmin--
			bv[off+bmin-1] = none
		} else {
			bmin++
		}
		if bmax < dmax {
			bmax++
			bv[off+bmax+1] = none
		} else {
			bmax--
		}
		for k := bmax; k >= bmin; k -= 2 {
			tlo, thi := bv[off+k-1], bv[off+k+1]
			x := none
			if thi != none && thi-1 >= 0 {
				x = thi - 1 // a step left: delete a[thi-1]
			}
			if tlo != none && tlo-k >= 0 && (x == none || tlo < x) {
				x = tlo // a step up: insert b[tlo-k]
			}
			if x == none {
				bv[off+k] = none
				continue
			}
			y := x - k
			x1, y1 := x, y
			for x > 0 && y > 0 && a[x-1] == b[y-1] {
				x--
				y--
			}
			m.work -= int64(1 + x1 - x)
			bv[off+k] = x
			if !odd && k >= fmin && k <= fmax && fv[off+k] != none && x <= fv[off+k] {
				return at(x, y, x1, y1)
			}
		}
		if m.work <= 0 {
			return left, right, false
		}

		if d >= m.maxCost {
			// Too expensive: split at the point that got furthest,
			// forward or backward.
			m.minimal = false
			bestF, fx := -1, 0
			for k := fmin; k <= fmax; k += 2 {
				x := fv[off+k]
				if x == none {
					continue
				}
				if x-k > mm {
					x = mm + k
				}
				if s := 2*x - k; s > bestF {
					bestF, fx = s, x
				}
			}
			bestB, bx := 2*(n+mm)+1, 0
			for k := bmin; k <= bmax; k += 2 {
				x := bv[off+k]
				if x == none {
					continue
				}
				if s := 2*x - k; s < bestB {
					bestB, bx = s, x
				}
			}
			var px, py int
			if bestF >= 0 && bestF >= n+mm-bestB {
				px = fx
				py = (bestF - fx)
			} else {
				px = bx
				py = bestB - bx
			}
			return at(px, py, px, py)
		}
	}
}

// slide moves runs of changed elements in s (marks c) to where diff and
// git print them, without changing the script's length. Each run first
// slides as far up and then as far down as equal elements allow, merging
// with runs it meets; then it moves back up to the lowest place where it
// sits next to a change in the other sequence (marks other), so a
// deletion and an insertion print as one replacement. With no such place
// it stays at the bottom: an inserted or deleted block sits as late as it
// can.
func slide(s []int, c, other []bool) {
	// gap[u]: the other sequence has a change after its u-th unchanged
	// element (0 = before the first).
	gap := make([]bool, 1, len(other)/2+2)
	for _, ch := range other {
		if ch {
			gap[len(gap)-1] = true
		} else {
			gap = append(gap, false)
		}
	}
	n := len(s)
	u := 0 // unchanged elements before i
	for i := 0; i < n; {
		if !c[i] {
			i++
			u++
			continue
		}
		start, end := i, i
		for end < n && c[end] {
			end++
		}
		aligned := -1
		for {
			size := end - start
			for start > 0 && !c[start-1] && s[start-1] == s[end-1] {
				start--
				end--
				c[start], c[end] = true, false
				u--
				for start > 0 && c[start-1] {
					start--
				}
			}
			aligned = -1
			if u < len(gap) && gap[u] {
				aligned = end
			}
			for end < n && !c[end] && s[start] == s[end] {
				c[start], c[end] = false, true
				start++
				end++
				u++
				for end < n && c[end] {
					end++
				}
				if u < len(gap) && gap[u] {
					aligned = end
				}
			}
			if end-start == size {
				break
			}
		}
		for aligned >= 0 && end > aligned {
			start--
			end--
			c[start], c[end] = true, false
			u--
		}
		i = end
	}
}

// build turns change marks into edits.
func build(ca, cb []bool) []Edit {
	var edits []Edit
	i, j := 0, 0
	for i < len(ca) || j < len(cb) {
		i0, j0 := i, j
		for i < len(ca) && j < len(cb) && !ca[i] && !cb[j] {
			i++
			j++
		}
		if i > i0 {
			edits = append(edits, Edit{Equal, i0, i, j0, j})
		}
		i0 = i
		for i < len(ca) && ca[i] {
			i++
		}
		if i > i0 {
			edits = append(edits, Edit{Delete, i0, i, j, j})
		}
		j0 = j
		for j < len(cb) && cb[j] {
			j++
		}
		if j > j0 {
			edits = append(edits, Edit{Insert, i, i, j0, j})
		}
	}
	return edits
}
