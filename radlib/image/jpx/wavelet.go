package jpx

// The inverse wavelet transforms, T.800 annex F.

// number is what a transform works on: whole numbers for the reversible one.
type number interface{ int32 | float32 }

// plane is a tile-component, or as much of it as is decoded. Before a level
// is joined, its four sub-bands lie in the corners of the place it takes: the
// low one at the top left.
type plane[T number] struct {
	x0, y0, w, h int
	v            []T
}

const (
	pad = 4 // places on both sides of a line that the filters look at

	// join takes so many lines or columns at a time, and works on at most
	// this part of the columns at once, whose copies take memory.
	joinSome = 16
	joinPart = 4
)

// join puts the four sub-bands of a level together, F.3.2: lines first, then
// columns, some at a time. The level lies at x0, y0 and is w x h large; its
// low band is lw x lh.
func join[T number](d *decoder, p *plane[T], x0, y0, w, h, lw, lh int, lift func(v []T, n, first int)) {
	if w == 0 || h == 0 {
		return
	}
	const some = joinSome
	d.each((h+some-1)/some, func(c int) {
		row := make([]T, w+2*pad)
		for y := c * some; y < min(h, (c+1)*some); y++ {
			line := p.v[y*p.w:][:w]
			spread(row[pad:pad+w], line[:lw], line[lw:], x0&1)
			lift(row, w, x0&1)
			copy(line, row[pad:])
		}
	})
	workers, n := max(1, w/(some*joinPart)), h+2*pad
	free := make(chan []T, workers) // the copies are used again
	d.eachOf((w+some-1)/some, workers, func(c int) {
		from, to := c*some, min(w, (c+1)*some)
		var col []T
		select {
		case col = <-free:
		default:
			col = make([]T, n*min(w, some))
		}
		defer func() { free <- col }()
		// Even places come from the low band.
		for y := range h {
			at := 2*y + y0&1
			if y >= lh {
				at = 2*(y-lh) + 1 - y0&1
			}
			for x, v := range p.v[y*p.w+from : y*p.w+to] {
				col[x*n+pad+at] = v
			}
		}
		for x := range to - from {
			lift(col[x*n:(x+1)*n], h, y0&1)
		}
		for y := range h {
			line := p.v[y*p.w+from : y*p.w+to]
			for x := range line {
				line[x] = col[x*n+pad+y]
			}
		}
	})
}

// spread puts a line together from its low and its high band. first tells
// whether its first place is an odd one, which comes from the high band.
func spread[T number](out, low, high []T, first int) {
	for i, v := range low {
		out[2*i+first] = v
	}
	for i, v := range high {
		out[2*i+1-first] = v
	}
}

// mirror fills the places before and after the n values that start at v[pad],
// F.3.7.
func mirror[T number](v []T, n int) {
	period := 2 * (n - 1)
	for i := 1; i <= pad; i++ {
		a, b := i%period, (n-1+i)%period
		if a >= n {
			a = period - a
		}
		if b >= n {
			b = period - b
		}
		v[pad-i], v[pad+n-1+i] = v[pad+a], v[pad+b]
	}
}

// lift53 undoes the reversible 5-3 filter, F.3.8.1, on the n values from
// v[pad] on. first tells whether the first of them is at an odd place.
func lift53(v []int32, n, first int) {
	if n == 1 {
		if first == 1 {
			v[pad] >>= 1
		}
		return
	}
	mirror(v, n)
	for i := pad - first; i <= pad+n; i += 2 { // even places
		v[i] -= (v[i-1] + v[i+1] + 2) >> 2
	}
	for i := pad + 1 - first; i < pad+n; i += 2 {
		v[i] += (v[i-1] + v[i+1]) >> 1
	}
}

// The factors of the irreversible 9-7 filter, table F.4.
const (
	alpha = -1.586134342059924
	beta  = -0.052980118572961
	gamma = 0.882911075530934
	delta = 0.443506852043971
	kappa = 1.230174104914001
)

// lift97 undoes the irreversible 9-7 filter, F.3.8.2, as lift53 does.
func lift97(v []float32, n, first int) {
	if n == 1 {
		if first == 1 {
			v[pad] /= 2
		}
		return
	}
	mirror(v, n)
	v = v[:n+2*pad]
	for i := range v {
		if i&1 == first { // even places
			v[i] *= kappa
		} else {
			v[i] *= 1 / kappa
		}
	}
	// Each step has one place less on both sides to look at.
	for i := 1 + 1&(1+first); i < len(v)-1; i += 2 {
		v[i] -= delta * (v[i-1] + v[i+1])
	}
	for i := 2 + 1&(1+first); i < len(v)-2; i += 2 {
		v[i] -= gamma * (v[i-1] + v[i+1])
	}
	for i := 3 + 1&(1+first); i < len(v)-3; i += 2 {
		v[i] -= beta * (v[i-1] + v[i+1])
	}
	for i := 4 + 1&(1+first); i < len(v)-4; i += 2 {
		v[i] -= alpha * (v[i-1] + v[i+1])
	}
}
