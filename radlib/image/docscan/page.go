package docscan

import (
	"image"
	"math"
	"sort"
)

// FindPage looks for a sheet of paper in g: the largest region brighter
// than its surroundings, fitted with a quadrilateral whose sides each
// run along a sharp dark-to-bright edge for most of their length (an
// outline that fails this is not returned). It returns the
// corners clockwise from top-left, in g's coordinates (so a SubImage
// gives positions in its parent), and false when no sheet edge is
// visible (a scan, or a photo cropped to the paper), when g is nil or
// malformed, or when g has more than DefaultMaxPixels pixels.
func FindPage(g *image.Gray) ([4]Point, bool) {
	if g == nil || !grayValid(g) || g.Rect.Empty() || tooLarge(g.Rect, DefaultMaxPixels) {
		return [4]Point{}, false
	}
	q, ok := findPage(toGray(g))
	if !ok {
		return q, false
	}
	for i := range q {
		q[i].X += float64(g.Rect.Min.X)
		q[i].Y += float64(g.Rect.Min.Y)
	}
	return q, true
}

// findPage is FindPage for a packed image with origin (0, 0), as ToGray
// returns.
//
// The bright region comes from an Otsu threshold on a downscaled copy.
// That threshold can be wrong for the photo: a near-white object
// touching the sheet merges with it, and a shadow across the sheet can
// leave the shadowed part below it (issue #77). So every outline is
// checked against the full-size image (checkSides), and other
// thresholds are tried when it fails or when the photo just outside a
// side is nearly as bright as the paper: lower ones take in shadowed
// paper, higher ones leave out objects nearly as bright as the paper.
// The largest outline that passes wins; when none passes, there is no
// page rather than a wrong one.
func findPage(g *image.Gray) ([4]Point, bool) {
	var none [4]Point
	w, h := g.Rect.Dx(), g.Rect.Dy()
	f := max(1, (max(w, h)+799)/800)
	s := downscale(g, f)
	sw, sh := s.Rect.Dx(), s.Rect.Dy()
	if sw < 16 || sh < 16 {
		return none, false
	}
	var hist [256]int
	for _, v := range s.Pix {
		hist[v]++
	}
	t := otsu(hist[:], 0, 255)

	var best, last [4]Point
	bestA := 0.0
	// try refines and checks the outline at threshold u, keeps it if it
	// is the largest that passes so far, and reports whether the photo
	// outside it is bright enough to hide shadowed paper.
	try := func(u int) (brightOut bool) {
		q, ok := pageAt(s, f, u)
		// Outlines no larger than the best, or the same as the last one
		// tried, are skipped before the full-size refinement.
		if !ok || polyArea(q[:]) <= bestA || maxCornerDist(q, last) < float64(f) {
			return false
		}
		last = q
		if f > 1 {
			q = refineEdges(g, q, float64(2*f))
		}
		ok, out := checkSides(g, q)
		if a := polyArea(q[:]); ok && a > bestA {
			best, bestA = q, a
		}
		return out > brightOutside
	}
	if !try(t) && bestA > 0 {
		return best, true
	}
	// Thresholds below t, nearest first, down to Otsu's threshold within
	// the darker class; then, only if nothing passed (a higher threshold
	// gives a smaller region), thresholds above t up to Otsu's threshold
	// within the brighter class.
	for u, lo := t-thresholdStep, otsu(hist[:], 0, t); u >= lo; u -= thresholdStep {
		try(u)
	}
	if bestA == 0 && t < 255 {
		for u, hi := t+thresholdStep, otsu(hist[:], t+1, 255); u <= hi; u += thresholdStep {
			try(u)
		}
	}
	return best, bestA > 0
}

// maxCornerDist is the largest distance between matching corners.
func maxCornerDist(a, b [4]Point) float64 {
	e := 0.0
	for i := range a {
		e = math.Max(e, dist(a[i], b[i]))
	}
	return e
}

// pageAt fits a quadrilateral to the largest region of the downscaled
// image s (a copy reduced by the factor f) brighter than t, and returns
// it in full-size pixels, ordered clockwise from top-left.
func pageAt(s *image.Gray, f, t int) ([4]Point, bool) {
	var none [4]Point
	sw, sh := s.Rect.Dx(), s.Rect.Dy()
	mask := make([]bool, sw*sh)
	for i, v := range s.Pix {
		mask[i] = int(v) > t
	}
	// Close the ink inside the paper (dark lines would split it), then
	// open to cut thin bright bridges to the background.
	r := max(1, min(sw, sh)/150)
	mask = dilate(mask, sw, sh, r)
	mask = erode(mask, sw, sh, r)
	mask = erode(mask, sw, sh, 2*r)
	mask = dilate(mask, sw, sh, 2*r)

	lab, sizes := label(mask, sw, sh)
	var best int32
	bestN := 0
	for id, n := range sizes {
		if n > bestN {
			best, bestN = int32(id), n
		}
	}
	if best == 0 || float64(bestN) < 0.15*float64(sw*sh) {
		return none, false
	}
	// Boundary points of the region.
	var pts []Point
	touch := 0
	for y := 0; y < sh; y++ {
		for x := 0; x < sw; x++ {
			if lab[y*sw+x] != best {
				continue
			}
			edge := x == 0 || y == 0 || x == sw-1 || y == sh-1
			if edge {
				touch++
			}
			if edge || lab[y*sw+x-1] != best || lab[y*sw+x+1] != best || lab[(y-1)*sw+x] != best || lab[(y+1)*sw+x] != best {
				pts = append(pts, Point{float64(x) + 0.5, float64(y) + 0.5})
			}
		}
	}
	// A region hugging the frame on most of its perimeter is the whole
	// image, not a sheet lying on something.
	if float64(touch) > 0.5*float64(2*(sw+sh)) {
		return none, false
	}
	hull := convexHull(pts)
	if len(hull) < 4 {
		return none, false
	}
	q, ok := maxQuad(hull)
	if !ok {
		return none, false
	}
	// The quad should cover most of the hull; otherwise it is not a sheet.
	if polyArea(q[:]) < 0.85*polyArea(hull) {
		return none, false
	}
	q = refineQuad(q, pts)
	q = orderQuad(q)
	for i := range q {
		q[i].X *= float64(f)
		q[i].Y *= float64(f)
	}
	return q, true
}

// checkSides reports whether each side of q, a sheet outline in g, runs
// along a sharp dark-to-bright step (outside to inside) for most of its
// length, as the edge of a sheet does. A side that cuts across paper or
// an object merged with the sheet, or that follows the soft edge of a
// shadow, fails. Samples whose probes leave the image are skipped, so a
// side lying on the image's edge passes as before. It also returns the
// largest, over the sides, of the median ratio of the level just outside
// the side to the level just inside.
func checkSides(g *image.Gray, q [4]Point) (bool, float64) {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	at := func(x, y float64) float64 {
		return float64(bilinear(g, w, h, x-0.5, y-0.5))
	}
	inImage := func(x, y float64) bool {
		return x >= 0 && y >= 0 && x <= float64(w) && y <= float64(h)
	}
	cx, cy := 0.0, 0.0
	for _, p := range q {
		cx += p.X / 4
		cy += p.Y / 4
	}
	// Probe up to reach pixels off the fitted side (corners may be off
	// by a little), and measure the step between the means of 2 to 6
	// pixels either side, so a gradual shadow edge gives a small step.
	reach := math.Max(3, float64(max(w, h))/800)
	const samples = 40
	pass, maxRatio := true, 0.0
	ratios := make([]float64, 0, samples)
	for i := 0; i < 4; i++ {
		a, b := q[i], q[(i+1)%4]
		L := dist(a, b)
		if !(L > 0) {
			return false, 0
		}
		ux, uy := (b.X-a.X)/L, (b.Y-a.Y)/L
		nx, ny := -uy, ux // normal, pointing inward
		mx, my := (a.X+b.X)/2, (a.Y+b.Y)/2
		if (cx-mx)*nx+(cy-my)*ny < 0 {
			nx, ny = -nx, -ny
		}
		good, n := 0, 0
		ratios = ratios[:0]
		for k := 0; k < samples; k++ {
			t := L * (0.1 + 0.8*float64(k)/(samples-1))
			px, py := a.X+ux*t, a.Y+uy*t
			far := reach + 6
			if !inImage(px-nx*far, py-ny*far) || !inImage(px+nx*far, py+ny*far) {
				continue
			}
			n++
			bestStep, bestIn, bestOut := math.Inf(-1), 0.0, 0.0
			for d := -reach; d <= reach; d++ {
				in, out := 0.0, 0.0
				for e := 2.0; e <= 6; e++ {
					in += at(px+nx*(d+e), py+ny*(d+e))
					out += at(px+nx*(d-e), py+ny*(d-e))
				}
				in, out = in/5, out/5
				if in-out > bestStep {
					bestStep, bestIn, bestOut = in-out, in, out
				}
			}
			if bestStep >= math.Max(sideMinStep, sideMinRatio*bestIn) {
				good++
			}
			if bestIn > 0 {
				ratios = append(ratios, bestOut/bestIn)
			}
		}
		if n > 0 && float64(good) < sideMinGood*float64(n) {
			pass = false
		}
		if len(ratios) > 0 {
			sort.Float64s(ratios)
			maxRatio = math.Max(maxRatio, ratios[len(ratios)/2])
		}
	}
	return pass, maxRatio
}

const (
	// thresholdStep is the spacing of the thresholds findPage tries.
	thresholdStep = 8
	// brightOutside is the outside-to-inside level ratio above which a
	// side might be a shadow's edge with more paper beyond it.
	brightOutside = 0.5

	// checkSides: the step across a sheet edge must be at least
	// sideMinStep levels and sideMinRatio of the paper's level, on at
	// least sideMinGood of a side's samples.
	sideMinStep  = 15
	sideMinRatio = 0.08
	sideMinGood  = 0.75
)

func otsu(hist []int, lo, hi int) int {
	total, sum := 0, 0.0
	for i := lo; i <= hi; i++ {
		total += hist[i]
		sum += float64(i * hist[i])
	}
	if total == 0 {
		return (lo + hi) / 2
	}
	wB, sumB, best, bestT := 0, 0.0, -1.0, (lo+hi)/2
	for t := lo; t < hi; t++ {
		wB += hist[t]
		if wB == 0 {
			continue
		}
		wF := total - wB
		if wF == 0 {
			break
		}
		sumB += float64(t * hist[t])
		mB, mF := sumB/float64(wB), (sum-sumB)/float64(wF)
		v := float64(wB) * float64(wF) * (mB - mF) * (mB - mF)
		if v > best {
			best, bestT = v, t
		}
	}
	return bestT
}

// erode and dilate use a square of radius r (separable).
func erode(m []bool, w, h, r int) []bool  { return morph(m, w, h, r, false) }
func dilate(m []bool, w, h, r int) []bool { return morph(m, w, h, r, true) }

func morph(m []bool, w, h, r int, grow bool) []bool {
	tmp := make([]bool, len(m))
	out := make([]bool, len(m))
	// horizontal pass with running count
	for y := 0; y < h; y++ {
		row := m[y*w : (y+1)*w]
		cnt := 0
		for x := 0; x < min(r, w); x++ {
			if row[x] {
				cnt++
			}
		}
		for x := 0; x < w; x++ {
			if x+r < w && row[x+r] {
				cnt++
			}
			if x-r-1 >= 0 && row[x-r-1] {
				cnt--
			}
			n := min(w-1, x+r) - max(0, x-r) + 1
			if grow {
				tmp[y*w+x] = cnt > 0
			} else {
				tmp[y*w+x] = cnt == n
			}
		}
	}
	for x := 0; x < w; x++ {
		cnt := 0
		for y := 0; y < min(r, h); y++ {
			if tmp[y*w+x] {
				cnt++
			}
		}
		for y := 0; y < h; y++ {
			if y+r < h && tmp[(y+r)*w+x] {
				cnt++
			}
			if y-r-1 >= 0 && tmp[(y-r-1)*w+x] {
				cnt--
			}
			n := min(h-1, y+r) - max(0, y-r) + 1
			if grow {
				out[y*w+x] = cnt > 0
			} else {
				out[y*w+x] = cnt == n
			}
		}
	}
	return out
}

// label gives 4-connected components ids from 1; sizes[id] is the count.
func label(m []bool, w, h int) ([]int32, []int) {
	lab := make([]int32, len(m))
	sizes := []int{0}
	var stack []int
	for i, v := range m {
		if !v || lab[i] != 0 {
			continue
		}
		id := int32(len(sizes))
		n := 0
		stack = append(stack[:0], i)
		lab[i] = id
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			n++
			x, y := p%w, p/w
			if x > 0 && m[p-1] && lab[p-1] == 0 {
				lab[p-1] = id
				stack = append(stack, p-1)
			}
			if x < w-1 && m[p+1] && lab[p+1] == 0 {
				lab[p+1] = id
				stack = append(stack, p+1)
			}
			if y > 0 && m[p-w] && lab[p-w] == 0 {
				lab[p-w] = id
				stack = append(stack, p-w)
			}
			if y < h-1 && m[p+w] && lab[p+w] == 0 {
				lab[p+w] = id
				stack = append(stack, p+w)
			}
		}
		sizes = append(sizes, n)
	}
	return lab, sizes
}

func cross(o, a, b Point) float64 { return (a.X-o.X)*(b.Y-o.Y) - (a.Y-o.Y)*(b.X-o.X) }

func convexHull(p []Point) []Point {
	if len(p) < 3 {
		return p
	}
	sort.Slice(p, func(i, j int) bool {
		if p[i].X != p[j].X {
			return p[i].X < p[j].X
		}
		return p[i].Y < p[j].Y
	})
	var lo, up []Point
	for _, q := range p {
		for len(lo) >= 2 && cross(lo[len(lo)-2], lo[len(lo)-1], q) <= 0 {
			lo = lo[:len(lo)-1]
		}
		lo = append(lo, q)
	}
	for i := len(p) - 1; i >= 0; i-- {
		q := p[i]
		for len(up) >= 2 && cross(up[len(up)-2], up[len(up)-1], q) <= 0 {
			up = up[:len(up)-1]
		}
		up = append(up, q)
	}
	return append(lo[:len(lo)-1], up[:len(up)-1]...)
}

func polyArea(p []Point) float64 {
	a := 0.0
	for i := range p {
		j := (i + 1) % len(p)
		a += p[i].X*p[j].Y - p[j].X*p[i].Y
	}
	return math.Abs(a) / 2
}

// maxQuad picks the four hull vertices enclosing the largest area. The
// hull is first thinned to at most 40 vertices by dropping the ones
// that change the area least.
func maxQuad(hull []Point) ([4]Point, bool) {
	h := append([]Point(nil), hull...)
	for len(h) > 40 {
		bi, ba := 0, math.Inf(1)
		for i := range h {
			a := math.Abs(cross(h[(i+len(h)-1)%len(h)], h[i], h[(i+1)%len(h)]))
			if a < ba {
				bi, ba = i, a
			}
		}
		h = append(h[:bi], h[bi+1:]...)
	}
	n := len(h)
	var best [4]Point
	bestA := 0.0
	for a := 0; a < n; a++ {
		for b := a + 1; b < n; b++ {
			for c := b + 1; c < n; c++ {
				for d := c + 1; d < n; d++ {
					q := []Point{h[a], h[b], h[c], h[d]}
					if ar := polyArea(q); ar > bestA {
						bestA = ar
						best = [4]Point{h[a], h[b], h[c], h[d]}
					}
				}
			}
		}
	}
	return best, bestA > 0
}

// refineQuad fits a line to the boundary points near each side and
// intersects neighbouring lines, which places corners more precisely
// than hull vertices (rounded corners and dog-ears pull those inward).
func refineQuad(q [4]Point, pts []Point) [4]Point {
	type line struct{ px, py, dx, dy float64 }
	var lines [4]line
	for i := 0; i < 4; i++ {
		a, b := q[i], q[(i+1)%4]
		L := dist(a, b)
		if L == 0 {
			return q
		}
		ux, uy := (b.X-a.X)/L, (b.Y-a.Y)/L
		tol := math.Max(2, 0.02*L)
		var sx, sy, sxx, syy, sxy, n float64
		for _, p := range pts {
			t := (p.X-a.X)*ux + (p.Y-a.Y)*uy
			if t < 0.15*L || t > 0.85*L {
				continue
			}
			d := math.Abs(-(p.X-a.X)*uy + (p.Y-a.Y)*ux)
			if d > tol {
				continue
			}
			sx += p.X
			sy += p.Y
			sxx += p.X * p.X
			syy += p.Y * p.Y
			sxy += p.X * p.Y
			n++
		}
		if n < 5 {
			lines[i] = line{a.X, a.Y, ux, uy}
			continue
		}
		mx, my := sx/n, sy/n
		cxx, cyy, cxy := sxx/n-mx*mx, syy/n-my*my, sxy/n-mx*my
		th := 0.5 * math.Atan2(2*cxy, cxx-cyy)
		lines[i] = line{mx, my, math.Cos(th), math.Sin(th)}
	}
	var out [4]Point
	for i := 0; i < 4; i++ {
		l1, l2 := lines[(i+3)%4], lines[i]
		den := l1.dx*l2.dy - l1.dy*l2.dx
		if math.Abs(den) < 1e-6 {
			return q
		}
		t := ((l2.px-l1.px)*l2.dy - (l2.py-l1.py)*l2.dx) / den
		out[i] = Point{l1.px + t*l1.dx, l1.py + t*l1.dy}
		if dist(out[i], q[i]) > 0.1*(dist(q[0], q[2])) {
			return q
		}
	}
	return out
}

// orderQuad orders corners clockwise (y down) starting at top-left.
func orderQuad(q [4]Point) [4]Point {
	cx, cy := 0.0, 0.0
	for _, p := range q {
		cx += p.X / 4
		cy += p.Y / 4
	}
	s := q[:]
	sort.Slice(s, func(i, j int) bool {
		return math.Atan2(s[i].Y-cy, s[i].X-cx) < math.Atan2(s[j].Y-cy, s[j].X-cx)
	})
	// Angles from -π: the order is now clockwise on screen. Start at
	// the corner with the smallest x+y.
	k := 0
	for i := range s {
		if s[i].X+s[i].Y < s[k].X+s[k].Y {
			k = i
		}
	}
	var out [4]Point
	for i := 0; i < 4; i++ {
		out[i] = s[(k+i)%4]
	}
	return out
}

// estimateAspect recovers the rectangle's true width/height from its
// perspective image (Zhang and He, "Whiteboard scanning and image
// enhancement", 2007), assuming square pixels and the principal point at
// the image centre. w and h are the image size and focal the camera's
// focal length in pixels, used when the corners cannot fix it: a sheet
// tilted about one axis only (the usual photo from the edge of a desk)
// has one pair of sides parallel in the image, and near that case the
// focal length solved from the corners swings wildly with a fraction of
// a pixel of corner error. Returns 0 for degenerate corners.
func estimateAspect(q [4]Point, w, h, focal float64) float64 {
	n2, n3, ok := vanishing(q, w, h)
	if !ok {
		return 0
	}
	f2, ok := solveFocal2(n2, n3, w, h)
	if ok {
		// Use the solved focal length only when it is stable: its
		// first-order change for corner moves of about a pixel (one
		// pixel per 2000 of the image's longer side) must stay small.
		d := math.Max(w, h) / 2000
		f, v := math.Sqrt(f2), 0.0
		for i := 0; i < 8 && ok; i++ {
			p := q
			if i%2 == 0 {
				p[i/2].X += d
			} else {
				p[i/2].Y += d
			}
			a, b, good := vanishing(p, w, h)
			var g2 float64
			if good {
				g2, good = solveFocal2(a, b, w, h)
			}
			if !good {
				ok = false
				break
			}
			e := (math.Sqrt(g2) - f) / f
			v += e * e
		}
		if ok && math.Sqrt(v) > maxFocalSpread {
			ok = false
		}
	}
	if !ok {
		if !(focal > 0) || !finite(focal) {
			return 0
		}
		f2 = focal * focal
	}
	a := n2[0]*n2[0] + n2[1]*n2[1] + f2*n2[2]*n2[2]
	b := n3[0]*n3[0] + n3[1]*n3[1] + f2*n3[2]*n3[2]
	if !(a > 0) || !(b > 0) {
		return 0
	}
	r := math.Sqrt(a / b)
	if !(r >= 0.1 && r <= 10) {
		return 0
	}
	return r
}

// maxFocalSpread is the largest relative change of the solved focal
// length, for about a pixel of corner error, at which estimateAspect
// still trusts it over the assumed focal length.
const maxFocalSpread = 0.1

// vanishing returns Zhang and He's n2 and n3 for the quadrilateral q
// (clockwise from top-left) in an image of size w x h: the directions
// of the top and left sides in camera coordinates, up to the unknown
// focal length.
func vanishing(q [4]Point, w, h float64) (n2, n3 [3]float64, ok bool) {
	u0, v0 := w/2, h/2
	// m1 top-left, m2 top-right, m3 bottom-left, m4 bottom-right
	m := func(p Point) [3]float64 { return [3]float64{p.X - u0, p.Y - v0, 1} }
	m1, m2, m3, m4 := m(q[0]), m(q[1]), m(q[3]), m(q[2])
	cr := func(a, b [3]float64) [3]float64 {
		return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
	}
	dot := func(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }
	d2, d3 := dot(cr(m2, m4), m3), dot(cr(m3, m4), m2)
	if d2 == 0 || d3 == 0 {
		return n2, n3, false
	}
	k2 := dot(cr(m1, m4), m3) / d2
	k3 := dot(cr(m1, m4), m2) / d3
	n2 = [3]float64{k2*m2[0] - m1[0], k2*m2[1] - m1[1], k2*m2[2] - m1[2]}
	n3 = [3]float64{k3*m3[0] - m1[0], k3*m3[1] - m1[1], k3*m3[2] - m1[2]}
	for _, v := range [6]float64{n2[0], n2[1], n2[2], n3[0], n3[1], n3[2]} {
		if !finite(v) {
			return n2, n3, false
		}
	}
	return n2, n3, true
}

// solveFocal2 returns the squared focal length that makes the sides
// with directions n2 and n3 perpendicular, and false when the view is
// too close to frontal (or to one-axis tilt) to solve it, or the result
// is implausible for an image of size w x h.
func solveFocal2(n2, n3 [3]float64, w, h float64) (float64, bool) {
	if math.Abs(n2[2]*n3[2]) < 1e-9 || math.Abs(n2[2]) < 1e-3 && math.Abs(n3[2]) < 1e-3 {
		return 0, false
	}
	f2 := -(n2[0]*n3[0] + n2[1]*n3[1]) / (n2[2] * n3[2])
	diag := math.Max(w, h)
	if !(f2 > 0.09*diag*diag && f2 < 100*diag*diag) {
		return 0, false
	}
	return f2, true
}

// focalPixels converts a 35 mm-equivalent focal length (in mm, measured
// on the 43.27 mm diagonal of a 36 x 24 mm frame) to pixels for an
// uncropped w x h image.
func focalPixels(f35, w, h float64) float64 {
	return f35 * math.Hypot(w, h) / math.Hypot(36, 24)
}

// refineEdges moves each side of q onto the strongest dark-to-bright
// step (outside to inside) within reach pixels in the full-size image,
// then recomputes the corners.
func refineEdges(g *image.Gray, q [4]Point, reach float64) [4]Point {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	at := func(x, y float64) float64 {
		return float64(bilinear(g, w, h, x-0.5, y-0.5))
	}
	cx, cy := 0.0, 0.0
	for _, p := range q {
		cx += p.X / 4
		cy += p.Y / 4
	}
	var pts []Point
	var sides [4][]Point
	for i := 0; i < 4; i++ {
		a, b := q[i], q[(i+1)%4]
		L := dist(a, b)
		ux, uy := (b.X-a.X)/L, (b.Y-a.Y)/L
		nx, ny := -uy, ux // normal; make it point inward
		mx, my := (a.X+b.X)/2, (a.Y+b.Y)/2
		if (cx-mx)*nx+(cy-my)*ny < 0 {
			nx, ny = -nx, -ny
		}
		pts = pts[:0]
		for k := 0; k < 60; k++ {
			t := L * (0.15 + 0.7*float64(k)/59)
			px, py := a.X+ux*t, a.Y+uy*t
			best, bestD := -1.0, 0.0
			for d := -reach; d <= reach; d += 0.5 {
				// smoothed step: mean of 3 samples in, minus 3 out
				in, out := 0.0, 0.0
				for e := 1.0; e <= 3; e++ {
					in += at(px+nx*(d+e), py+ny*(d+e))
					out += at(px+nx*(d-e), py+ny*(d-e))
				}
				in, out = in/3, out/3
				s := in - out
				if s > best {
					best, bestD = s, d
				}
			}
			if best > 30 {
				pts = append(pts, Point{px + nx*bestD, py + ny*bestD})
			}
		}
		sides[i] = append([]Point(nil), pts...)
	}
	type line struct{ px, py, dx, dy float64 }
	var lines [4]line
	for i, sp := range sides {
		if len(sp) < 10 {
			return q
		}
		var sx, sy, sxx, syy, sxy float64
		n := float64(len(sp))
		for _, p := range sp {
			sx += p.X
			sy += p.Y
			sxx += p.X * p.X
			syy += p.Y * p.Y
			sxy += p.X * p.Y
		}
		mx, my := sx/n, sy/n
		cxx, cyy, cxy := sxx/n-mx*mx, syy/n-my*my, sxy/n-mx*my
		th := 0.5 * math.Atan2(2*cxy, cxx-cyy)
		lines[i] = line{mx, my, math.Cos(th), math.Sin(th)}
	}
	var out [4]Point
	for i := 0; i < 4; i++ {
		l1, l2 := lines[(i+3)%4], lines[i]
		den := l1.dx*l2.dy - l1.dy*l2.dx
		if math.Abs(den) < 1e-6 {
			return q
		}
		t := ((l2.px-l1.px)*l2.dy - (l2.py-l1.py)*l2.dx) / den
		out[i] = Point{l1.px + t*l1.dx, l1.py + t*l1.dy}
		if dist(out[i], q[i]) > 4*reach {
			return q
		}
	}
	return out
}
