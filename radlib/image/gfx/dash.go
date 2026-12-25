package gfx

import "math"

// maxDashes bounds how many dashes one stroke may produce, so a tiny
// pattern on a huge path cannot exhaust memory; past it the stroke is
// drawn solid.
const maxDashes = 1 << 18

// dashPattern returns the canvas-normalized pattern (an odd count is
// repeated) and its length, or nil when the stroke is solid: an empty
// pattern, a negative or non-finite entry, or all zeros.
func dashPattern(d []float64) ([]float64, float64) {
	if len(d) == 0 {
		return nil, 0
	}
	sum := 0.0
	for _, v := range d {
		if !(v >= 0) || math.IsInf(v, 0) {
			return nil, 0
		}
		sum += v
	}
	if !(sum > 0) || math.IsInf(sum, 0) {
		return nil, 0
	}
	if len(d)%2 == 1 {
		d = append(append([]float64(nil), d...), d...)
		sum *= 2
	}
	return d, sum
}

// dashLines cuts polylines into the "on" parts of the pattern, starting
// the pattern afresh, shifted by offset, at each subpath (as the HTML
// canvas does). Each dash becomes an open polyline, so caps apply to
// every dash. On a closed subpath the last dash and the first are one when
// they meet.
func dashLines(lines []polyline, dash []float64, offset float64) []polyline {
	pat, total := dashPattern(dash)
	if pat == nil {
		return lines
	}
	length := 0.0
	for _, pl := range lines {
		pts := pl.pts
		for i := 1; i < len(pts); i++ {
			length += pts[i].Sub(pts[i-1]).Len()
		}
		if pl.closed && len(pts) > 2 {
			length += pts[0].Sub(pts[len(pts)-1]).Len()
		}
	}
	if math.IsInf(length, 0) || math.IsNaN(length) || length/total*float64(len(pat)) > maxDashes {
		return lines
	}
	if math.IsNaN(offset) || math.IsInf(offset, 0) {
		offset = 0
	}
	start := math.Mod(offset, total)
	if start < 0 {
		start += total
	}
	var out []polyline
	for _, pl := range lines {
		pts := pl.pts
		closed := pl.closed && len(pts) > 2
		if closed {
			pts = append(pts[:len(pts):len(pts)], pts[0])
		}
		if len(pts) < 2 {
			continue // a lone point has no length to dash
		}
		// Find where in the pattern the subpath begins.
		idx, left := 0, start
		// A dash ending exactly here is over; a zero-length one here
		// still draws.
		for left > pat[idx] || (left == pat[idx] && pat[idx] > 0) {
			left -= pat[idx]
			idx = (idx + 1) % len(pat)
		}
		remain := pat[idx] - left // of the current dash or gap
		on := idx%2 == 0
		first, startsOn := len(out), on
		var cur []Point
		if on {
			cur = []Point{pts[0]}
		}
		for i := 1; i < len(pts); i++ {
			a, b := pts[i-1], pts[i]
			seg := b.Sub(a).Len()
			pos := 0.0
			for seg-pos > remain {
				pos += remain
				p := a.Lerp(b, pos/seg)
				if on {
					cur = append(cur, p)
					out = append(out, polyline{pts: dedupe(cur)})
					cur = nil
				} else {
					cur = []Point{p}
				}
				idx = (idx + 1) % len(pat)
				on = !on
				remain = pat[idx]
			}
			remain -= seg - pos
			if on {
				cur = append(cur, b)
			}
		}
		if !on || len(cur) == 0 {
			continue
		}
		switch {
		case !closed || !startsOn:
			out = append(out, polyline{pts: dedupe(cur)})
		case len(out) == first:
			// One dash all the way around.
			out = append(out, pl)
		default:
			// The last dash runs into the first one: they are one, with a
			// join where the subpath starts.
			out[first].pts = dedupe(append(cur, out[first].pts...))
		}
	}
	return out
}

// dedupe drops repeated points; a dash of length zero keeps one point,
// so it draws only its caps.
func dedupe(pts []Point) []Point {
	out := pts[:1]
	for _, p := range pts[1:] {
		if p != out[len(out)-1] {
			out = append(out, p)
		}
	}
	return out
}
