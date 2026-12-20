package qr

import (
	"image"
	"math"
	"sort"
)

// Decode finds a QR code in an image and decodes it. It handles codes
// at any rotation, with moderate perspective, blur and uneven lighting,
// light-on-dark (inverted) codes and mirror images. The image should
// show the code with its quiet zone and at least two pixels per module.
// When it holds several codes, one of them is returned.
func Decode(img image.Image) (*Result, error) {
	lum := luminance(img)
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w < 21 || h < 21 {
		return nil, ErrNotFound
	}
	err := ErrNotFound
	for _, bin := range []func([]uint8, int, int) *bitmap{hybridBinarize, globalBinarize} {
		bm := bin(lum, w, h)
		for _, inv := range []bool{false, true} {
			if inv {
				bm.invert()
			}
			r, e := detectAndDecode(bm)
			if e == nil {
				for i := range r.Corners {
					r.Corners[i] = r.Corners[i].Add(b.Min)
				}
				return r, nil
			}
			if e == ErrFormat {
				err = e
			}
		}
	}
	return nil, err
}

// luminance converts an image to 8-bit grey levels.
func luminance(img image.Image) []uint8 {
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	out := make([]uint8, w*h)
	switch m := img.(type) {
	case *image.Gray:
		for y := 0; y < h; y++ {
			copy(out[y*w:(y+1)*w], m.Pix[y*m.Stride:])
		}
		return out
	case *image.YCbCr:
		for y := 0; y < h; y++ {
			copy(out[y*w:(y+1)*w], m.Y[y*m.YStride:])
		}
		return out
	case *image.RGBA:
		for y := 0; y < h; y++ {
			row := m.Pix[y*m.Stride:]
			for x := 0; x < w; x++ {
				r, g, bl, a := int(row[4*x]), int(row[4*x+1]), int(row[4*x+2]), int(row[4*x+3])
				// Premultiplied: composite onto white.
				out[y*w+x] = uint8((r*299 + g*587 + bl*114 + (255-a)*1000) / 1000)
			}
		}
		return out
	case *image.NRGBA:
		for y := 0; y < h; y++ {
			row := m.Pix[y*m.Stride:]
			for x := 0; x < w; x++ {
				r, g, bl, a := int(row[4*x]), int(row[4*x+1]), int(row[4*x+2]), int(row[4*x+3])
				l := (r*299 + g*587 + bl*114) / 1000
				out[y*w+x] = uint8((l*a + 255*(255-a)) / 255)
			}
		}
		return out
	}
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			r, g, bl, a := img.At(b.Min.X+x, b.Min.Y+y).RGBA()
			l := (r*299 + g*587 + bl*114) / 1000 // premultiplied, 16-bit
			out[y*w+x] = uint8((l + (0xFFFF - a)) >> 8)
		}
	}
	return out
}

// bitmap is a binarized image: true is dark.
type bitmap struct {
	w, h int
	px   []bool
}

func (b *bitmap) get(x, y int) bool {
	if x < 0 || y < 0 || x >= b.w || y >= b.h {
		return false
	}
	return b.px[y*b.w+x]
}

func (b *bitmap) invert() {
	for i := range b.px {
		b.px[i] = !b.px[i]
	}
}

// hybridBinarize thresholds each 8x8 block at the average of the 5x5
// blocks around it, so uneven lighting does not matter (ZXing's
// HybridBinarizer). Small images use the global threshold.
func hybridBinarize(lum []uint8, w, h int) *bitmap {
	const bs = 8
	if w < 5*bs || h < 5*bs {
		return globalBinarize(lum, w, h)
	}
	sw, sh := (w+bs-1)/bs, (h+bs-1)/bs
	black := make([]int, sw*sh)
	for by := 0; by < sh; by++ {
		y0 := min(by*bs, h-bs)
		for bx := 0; bx < sw; bx++ {
			x0 := min(bx*bs, w-bs)
			sum, lo, hi := 0, 255, 0
			for y := y0; y < y0+bs; y++ {
				for _, p := range lum[y*w+x0 : y*w+x0+bs] {
					sum += int(p)
					lo = min(lo, int(p))
					hi = max(hi, int(p))
				}
			}
			avg := sum / (bs * bs)
			if hi-lo <= 24 {
				// Flat block: assume light, unless the neighbours say it
				// is inside a dark area.
				avg = lo / 2
				if by > 0 && bx > 0 {
					n := (black[(by-1)*sw+bx] + 2*black[by*sw+bx-1] + black[(by-1)*sw+bx-1]) / 4
					if lo < n {
						avg = n
					}
				}
			}
			black[by*sw+bx] = avg
		}
	}
	bm := &bitmap{w: w, h: h, px: make([]bool, w*h)}
	for by := 0; by < sh; by++ {
		y0 := min(by*bs, h-bs)
		cy := min(max(by, 2), sh-3)
		for bx := 0; bx < sw; bx++ {
			x0 := min(bx*bs, w-bs)
			cx := min(max(bx, 2), sw-3)
			sum := 0
			for dy := -2; dy <= 2; dy++ {
				for dx := -2; dx <= 2; dx++ {
					sum += black[(cy+dy)*sw+cx+dx]
				}
			}
			t := sum / 25
			for y := y0; y < y0+bs; y++ {
				for x := x0; x < x0+bs; x++ {
					bm.px[y*w+x] = int(lum[y*w+x]) <= t
				}
			}
		}
	}
	return bm
}

// globalBinarize thresholds the whole image at Otsu's threshold.
func globalBinarize(lum []uint8, w, h int) *bitmap {
	var hist [256]int
	for _, p := range lum {
		hist[p]++
	}
	total := len(lum)
	sumAll := 0
	for i, c := range hist {
		sumAll += i * c
	}
	best, t := -1.0, 127
	wb, sumB := 0, 0
	for i := 0; i < 256; i++ {
		wb += hist[i]
		if wb == 0 {
			continue
		}
		wf := total - wb
		if wf == 0 {
			break
		}
		sumB += i * hist[i]
		mb := float64(sumB) / float64(wb)
		mf := float64(sumAll-sumB) / float64(wf)
		v := float64(wb) * float64(wf) * (mb - mf) * (mb - mf)
		if v > best {
			best, t = v, i
		}
	}
	bm := &bitmap{w: w, h: h, px: make([]bool, w*h)}
	for i, p := range lum {
		bm.px[i] = int(p) <= t
	}
	return bm
}

// finder is a candidate finder pattern centre.
type finder struct {
	x, y, size float64 // centre and estimated module size
	count      int     // number of scans that found it
}

func dist(ax, ay, bx, by float64) float64 { return math.Hypot(ax-bx, ay-by) }

type finderScan struct {
	bm    *bitmap
	cands []*finder
}

func crossOK(sc [5]int) bool {
	total := 0
	for _, c := range sc {
		if c == 0 {
			return false
		}
		total += c
	}
	if total < 7 {
		return false
	}
	m := float64(total) / 7
	v := m / 2
	return math.Abs(m-float64(sc[0])) < v && math.Abs(m-float64(sc[1])) < v &&
		math.Abs(3*m-float64(sc[2])) < 3*v && math.Abs(m-float64(sc[3])) < v && math.Abs(m-float64(sc[4])) < v
}

func centerFromEnd(sc [5]int, end int) float64 {
	return float64(end-sc[4]-sc[3]) - float64(sc[2])/2
}

// findFinders scans rows for 1:1:3:1:1 runs and confirms them across.
func findFinders(bm *bitmap) []*finder {
	fs := &finderScan{bm: bm}
	skip := max(3*bm.h/(4*97), 3)
	for y := skip - 1; y < bm.h; y += skip {
		var sc [5]int
		state := 0
		for x := 0; x < bm.w; x++ {
			if bm.get(x, y) {
				if state&1 == 1 {
					state++
				}
				sc[state]++
				continue
			}
			if state&1 == 1 {
				sc[state]++
				continue
			}
			if state != 4 {
				state++
				sc[state]++
				continue
			}
			if crossOK(sc) && fs.handle(sc, y, x) {
				sc = [5]int{}
				state = 0
				continue
			}
			sc = [5]int{sc[2], sc[3], sc[4], 1, 0}
			state = 3
		}
		if crossOK(sc) {
			fs.handle(sc, y, bm.w)
		}
	}
	return fs.cands
}

func (fs *finderScan) handle(sc [5]int, y, end int) bool {
	total := sc[0] + sc[1] + sc[2] + sc[3] + sc[4]
	cx := centerFromEnd(sc, end)
	cy := fs.crossCheck(int(cx), y, sc[2], total, true)
	if math.IsNaN(cy) {
		return false
	}
	cx = fs.crossCheck(int(cx), int(cy), sc[2], total, false)
	if math.IsNaN(cx) || !fs.diagonal(int(cx), int(cy)) {
		return false
	}
	size := float64(total) / 7
	for _, f := range fs.cands {
		if math.Abs(cy-f.y) <= size && math.Abs(cx-f.x) <= size {
			if d := math.Abs(size - f.size); d <= 1 || d <= f.size {
				n := float64(f.count)
				f.x = (n*f.x + cx) / (n + 1)
				f.y = (n*f.y + cy) / (n + 1)
				f.size = (n*f.size + size) / (n + 1)
				f.count++
				return true
			}
		}
	}
	if len(fs.cands) >= maxFinderCands {
		return true // a pattern, but past the cap: dropped
	}
	fs.cands = append(fs.cands, &finder{x: cx, y: cy, size: size, count: 1})
	return true
}

// maxFinderCands caps the finder pattern candidates of one scan. Each
// pattern found is compared with every candidate, so without a cap an
// image tiled with patterns costs their number squared (#413); triples
// uses at most 24 of them.
const maxFinderCands = 256

// crossCheck measures the pattern through (x, y) vertically (or
// horizontally) and returns the centre coordinate along that axis, or
// NaN when the runs do not fit.
func (fs *finderScan) crossCheck(x, y, maxCount, origTotal int, vertical bool) float64 {
	bm := fs.bm
	at := func(p int) bool {
		if vertical {
			return bm.get(x, p)
		}
		return bm.get(p, y)
	}
	start, limit := y, bm.h
	if !vertical {
		start, limit = x, bm.w
	}
	var sc [5]int
	p := start
	for p >= 0 && at(p) {
		sc[2]++
		p--
	}
	if p < 0 {
		return math.NaN()
	}
	for p >= 0 && !at(p) && sc[1] <= maxCount {
		sc[1]++
		p--
	}
	if p < 0 || sc[1] > maxCount {
		return math.NaN()
	}
	for p >= 0 && at(p) && sc[0] <= maxCount {
		sc[0]++
		p--
	}
	if sc[0] > maxCount {
		return math.NaN()
	}
	p = start + 1
	for p < limit && at(p) {
		sc[2]++
		p++
	}
	if p == limit {
		return math.NaN()
	}
	for p < limit && !at(p) && sc[3] < maxCount {
		sc[3]++
		p++
	}
	if p == limit || sc[3] >= maxCount {
		return math.NaN()
	}
	for p < limit && at(p) && sc[4] < maxCount {
		sc[4]++
		p++
	}
	if sc[4] >= maxCount {
		return math.NaN()
	}
	total := sc[0] + sc[1] + sc[2] + sc[3] + sc[4]
	if 5*abs(total-origTotal) >= 2*origTotal || !crossOK(sc) {
		return math.NaN()
	}
	return centerFromEnd(sc, p)
}

// diagonal checks the pattern along the down-right diagonal.
func (fs *finderScan) diagonal(cx, cy int) bool {
	bm := fs.bm
	var sc [5]int
	i := 0
	for cy >= i && cx >= i && bm.get(cx-i, cy-i) {
		sc[2]++
		i++
	}
	if sc[2] == 0 {
		return false
	}
	for cy >= i && cx >= i && !bm.get(cx-i, cy-i) {
		sc[1]++
		i++
	}
	if sc[1] == 0 {
		return false
	}
	for cy >= i && cx >= i && bm.get(cx-i, cy-i) {
		sc[0]++
		i++
	}
	if sc[0] == 0 {
		return false
	}
	i = 1
	for cy+i < bm.h && cx+i < bm.w && bm.get(cx+i, cy+i) {
		sc[2]++
		i++
	}
	for cy+i < bm.h && cx+i < bm.w && !bm.get(cx+i, cy+i) {
		sc[3]++
		i++
	}
	if sc[3] == 0 {
		return false
	}
	for cy+i < bm.h && cx+i < bm.w && bm.get(cx+i, cy+i) {
		sc[4]++
		i++
	}
	if sc[4] == 0 {
		return false
	}
	total := sc[0] + sc[1] + sc[2] + sc[3] + sc[4]
	if total < 7 {
		return false
	}
	m := float64(total) / 7
	v := m / 1.333
	return math.Abs(m-float64(sc[0])) < v && math.Abs(m-float64(sc[1])) < v &&
		math.Abs(3*m-float64(sc[2])) < 3*v && math.Abs(m-float64(sc[3])) < v && math.Abs(m-float64(sc[4])) < v
}

// triples returns candidate (bottom left, top left, top right) finder
// triples, best first.
func triples(cands []*finder) [][3]*finder {
	// Prefer centres confirmed by more than one scan.
	var pool []*finder
	for _, f := range cands {
		if f.count >= 2 {
			pool = append(pool, f)
		}
	}
	if len(pool) < 3 {
		pool = cands
	}
	if len(pool) < 3 {
		return nil
	}
	sort.Slice(pool, func(i, j int) bool { return pool[i].size < pool[j].size })
	if len(pool) > 24 {
		pool = pool[:24]
	}
	type cand struct {
		t [3]*finder
		d float64
	}
	var cs []cand
	sq := func(a, b *finder) float64 { return (a.x-b.x)*(a.x-b.x) + (a.y-b.y)*(a.y-b.y) }
	for i := 0; i < len(pool)-2; i++ {
		for j := i + 1; j < len(pool)-1; j++ {
			for k := j + 1; k < len(pool); k++ {
				if pool[k].size > pool[i].size*1.4 {
					continue
				}
				a, b, c := sq(pool[i], pool[j]), sq(pool[j], pool[k]), sq(pool[i], pool[k])
				s := []float64{a, b, c}
				sort.Float64s(s)
				// A right isosceles triangle has c = 2a = 2b.
				d := math.Abs(s[2]-2*s[1]) + math.Abs(s[2]-2*s[0])
				if s[0] < 1 {
					continue
				}
				cs = append(cs, cand{order(pool[i], pool[j], pool[k]), d / s[2]})
			}
		}
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].d < cs[j].d })
	var out [][3]*finder
	for i := 0; i < len(cs) && i < 6; i++ {
		if cs[i].d > 0.5 {
			break
		}
		out = append(out, cs[i].t)
	}
	return out
}

// order returns the patterns as bottom left, top left, top right.
func order(p0, p1, p2 *finder) [3]*finder {
	d01, d12, d02 := dist(p0.x, p0.y, p1.x, p1.y), dist(p1.x, p1.y, p2.x, p2.y), dist(p0.x, p0.y, p2.x, p2.y)
	var a, b, c *finder
	switch {
	case d12 >= d01 && d12 >= d02:
		b, a, c = p0, p1, p2
	case d02 >= d12 && d02 >= d01:
		b, a, c = p1, p0, p2
	default:
		b, a, c = p2, p0, p1
	}
	// Top right is clockwise of top left from bottom left in image
	// coordinates (y down).
	if (c.x-b.x)*(a.y-b.y)-(c.y-b.y)*(a.x-b.x) < 0 {
		a, c = c, a
	}
	return [3]*finder{a, b, c}
}

func detectAndDecode(bm *bitmap) (*Result, error) {
	cands := findFinders(bm)
	ts := triples(cands)
	if len(ts) == 0 {
		return nil, ErrNotFound
	}
	err := ErrNotFound
	for _, t := range ts {
		r, e := decodeAt(bm, t[0], t[1], t[2])
		if e == nil {
			return r, nil
		}
		if e == ErrFormat {
			err = e
		}
	}
	return nil, err
}

func decodeAt(bm *bitmap, bl, tl, tr *finder) (*Result, error) {
	ms := (moduleSizeOneWay(bm, tl, tr) + moduleSizeOneWay(bm, tl, bl)) / 2
	if ms < 1 || math.IsNaN(ms) {
		return nil, ErrNotFound
	}
	d1 := math.Round(dist(tl.x, tl.y, tr.x, tr.y) / ms)
	d2 := math.Round(dist(tl.x, tl.y, bl.x, bl.y) / ms)
	dim := int(d1+d2)/2 + 7
	var dims []int
	switch dim & 3 {
	case 0:
		dims = []int{dim + 1, dim - 3}
	case 1:
		dims = []int{dim, dim + 4, dim - 4}
	case 2:
		dims = []int{dim - 1, dim + 3}
	case 3:
		dims = []int{dim + 2, dim - 2}
	}
	err := ErrNotFound
	for _, dim := range dims {
		if dim < 21 || dim > 177 {
			continue
		}
		r, e := sampleAndDecode(bm, bl, tl, tr, ms, dim)
		if e == nil {
			return r, nil
		}
		err = e
	}
	return nil, err
}

func sampleAndDecode(bm *bitmap, bl, tl, tr *finder, ms float64, dim int) (*Result, error) {
	v := (dim - 17) / 4
	brx, bry := tr.x-tl.x+bl.x, tr.y-tl.y+bl.y
	src := float64(dim) - 3.5
	var align *finder
	if v >= 2 {
		between := float64(dim - 7)
		corr := 1 - 3/between
		ex := int(tl.x + corr*(brx-tl.x))
		ey := int(tl.y + corr*(bry-tl.y))
		for f := 4; f <= 16 && align == nil; f <<= 1 {
			align = findAlignment(bm, ms, ex, ey, float64(f))
		}
	}
	type try struct{ x, y, src float64 }
	var tries []try
	if align != nil {
		tries = append(tries, try{align.x, align.y, src - 3})
	}
	tries = append(tries, try{brx, bry, src})
	// Lens distortion and bent paper move the bottom right corner from
	// where the other three put it: try nearby positions too.
	base := tries[0]
	for _, d := range [][2]float64{{-1, 0}, {1, 0}, {0, -1}, {0, 1}, {-1, -1}, {1, 1}, {-1, 1}, {1, -1}, {-2, 0}, {2, 0}, {0, -2}, {0, 2}} {
		tries = append(tries, try{base.x + d[0]*ms, base.y + d[1]*ms, base.src})
	}
	var err error = ErrFormat
	for _, t := range tries {
		bx, by, sbr := t.x, t.y, t.src
		p := quadToQuad(
			[8]float64{3.5, 3.5, src, 3.5, sbr, sbr, 3.5, src},
			[8]float64{tl.x, tl.y, tr.x, tr.y, bx, by, bl.x, bl.y})
		black := func(x, y int) bool {
			px, py := p.apply(float64(x)+0.5, float64(y)+0.5)
			return bm.get(int(math.Floor(px)), int(math.Floor(py)))
		}
		r, e := DecodeGrid(dim, black)
		if e != nil {
			err = e
			continue
		}
		n := float64(dim)
		for i, c := range [4][2]float64{{0, 0}, {n, 0}, {n, n}, {0, n}} {
			x, y := p.apply(c[0], c[1])
			r.Corners[i] = image.Pt(int(math.Round(x)), int(math.Round(y)))
		}
		if r.Mirrored {
			r.Corners[1], r.Corners[3] = r.Corners[3], r.Corners[1]
		}
		return r, nil
	}
	return nil, err
}

func moduleSizeOneWay(bm *bitmap, a, b *finder) float64 {
	s1 := runBothWays(bm, int(a.x), int(a.y), int(b.x), int(b.y))
	s2 := runBothWays(bm, int(b.x), int(b.y), int(a.x), int(a.y))
	switch {
	case math.IsNaN(s1):
		return s2 / 7
	case math.IsNaN(s2):
		return s1 / 7
	}
	return (s1 + s2) / 14
}

// runBothWays measures the finder pattern at (fx, fy) along the line
// towards (tx, ty) and away from it: about 7 modules.
func runBothWays(bm *bitmap, fx, fy, tx, ty int) float64 {
	r := bwbRun(bm, fx, fy, tx, ty)
	scale := 1.0
	ox := fx - (tx - fx)
	if ox < 0 {
		scale = float64(fx) / float64(fx-ox)
		ox = 0
	} else if ox >= bm.w {
		scale = float64(bm.w-1-fx) / float64(ox-fx)
		ox = bm.w - 1
	}
	oy := int(float64(fy) - float64(ty-fy)*scale)
	scale = 1
	if oy < 0 {
		scale = float64(fy) / float64(fy-oy)
		oy = 0
	} else if oy >= bm.h {
		scale = float64(bm.h-1-fy) / float64(oy-fy)
		oy = bm.h - 1
	}
	ox = int(float64(fx) + float64(ox-fx)*scale)
	r += bwbRun(bm, fx, fy, ox, oy)
	return r - 1
}

// bwbRun walks from the centre of a finder pattern through its dark
// core, light ring and dark ring and returns the distance to the end of
// the dark ring.
func bwbRun(bm *bitmap, fx, fy, tx, ty int) float64 {
	steep := abs(ty-fy) > abs(tx-fx)
	if steep {
		fx, fy = fy, fx
		tx, ty = ty, tx
	}
	dx, dy := abs(tx-fx), abs(ty-fy)
	e := -dx / 2
	xs, ys := 1, 1
	if fx > tx {
		xs = -1
	}
	if fy > ty {
		ys = -1
	}
	state := 0
	xl := tx + xs
	for x, y := fx, fy; x != xl; x += xs {
		rx, ry := x, y
		if steep {
			rx, ry = y, x
		}
		if (state == 1) == bm.get(rx, ry) {
			if state == 2 {
				return dist(float64(x), float64(y), float64(fx), float64(fy))
			}
			state++
		}
		e += dy
		if e > 0 {
			if y == ty {
				break
			}
			y += ys
			e -= dx
		}
	}
	if state == 2 {
		return dist(float64(tx+xs), float64(ty), float64(fx), float64(fy))
	}
	return math.NaN()
}

// findAlignment looks for the bottom-right alignment pattern near
// (ex, ey) within allowance modules.
func findAlignment(bm *bitmap, ms float64, ex, ey int, allowance float64) *finder {
	a := int(allowance * ms)
	left, right := max(0, ex-a), min(bm.w-1, ex+a)
	top, bottom := max(0, ey-a), min(bm.h-1, ey+a)
	if float64(right-left) < ms*3 || float64(bottom-top) < ms*3 {
		return nil
	}
	ok := func(sc [3]int) bool {
		v := ms / 2
		for _, c := range sc {
			if math.Abs(ms-float64(c)) >= v {
				return false
			}
		}
		return true
	}
	var cands []*finder
	check := func(sc [3]int, y, end int) *finder {
		total := sc[0] + sc[1] + sc[2]
		cx := float64(end-sc[2]) - float64(sc[1])/2
		cy := alignCrossV(bm, int(cx), y, 2*sc[1], total, ok)
		if math.IsNaN(cy) {
			return nil
		}
		size := float64(total) / 3
		for _, f := range cands {
			if math.Abs(cy-f.y) <= size && math.Abs(cx-f.x) <= size {
				if d := math.Abs(size - f.size); d <= 1 || d <= f.size {
					return &finder{x: (f.x + cx) / 2, y: (f.y + cy) / 2, size: (f.size + size) / 2}
				}
			}
		}
		cands = append(cands, &finder{x: cx, y: cy, size: size})
		return nil
	}
	h := bottom - top
	mid := top + h/2
	for g := 0; g < h; g++ {
		var y int
		if g&1 == 0 {
			y = mid + (g+1)/2
		} else {
			y = mid - (g+1)/2
		}
		var sc [3]int
		x := left
		for x < right && !bm.get(x, y) {
			x++
		}
		state := 0
		for ; x < right; x++ {
			if bm.get(x, y) {
				if state == 1 {
					sc[1]++
				} else if state == 2 {
					if ok(sc) {
						if f := check(sc, y, x); f != nil {
							return f
						}
					}
					sc = [3]int{sc[2], 1, 0}
					state = 1
				} else {
					state++
					sc[state]++
				}
			} else {
				if state == 1 {
					state++
				}
				sc[state]++
			}
		}
		if ok(sc) {
			if f := check(sc, y, right); f != nil {
				return f
			}
		}
	}
	if len(cands) > 0 {
		return cands[0]
	}
	return nil
}

func alignCrossV(bm *bitmap, x, y, maxCount, origTotal int, ok func([3]int) bool) float64 {
	var sc [3]int
	p := y
	for p >= 0 && bm.get(x, p) && sc[1] <= maxCount {
		sc[1]++
		p--
	}
	if p < 0 || sc[1] > maxCount {
		return math.NaN()
	}
	for p >= 0 && !bm.get(x, p) && sc[0] <= maxCount {
		sc[0]++
		p--
	}
	if sc[0] > maxCount {
		return math.NaN()
	}
	p = y + 1
	for p < bm.h && bm.get(x, p) && sc[1] <= maxCount {
		sc[1]++
		p++
	}
	if p == bm.h || sc[1] > maxCount {
		return math.NaN()
	}
	for p < bm.h && !bm.get(x, p) && sc[2] <= maxCount {
		sc[2]++
		p++
	}
	if sc[2] > maxCount {
		return math.NaN()
	}
	total := sc[0] + sc[1] + sc[2]
	if 5*abs(total-origTotal) >= 2*origTotal || !ok(sc) {
		return math.NaN()
	}
	return float64(p-sc[2]) - float64(sc[1])/2
}

// perspective is a projective transform.
type perspective struct{ a11, a12, a13, a21, a22, a23, a31, a32, a33 float64 }

func (p perspective) apply(x, y float64) (float64, float64) {
	d := p.a13*x + p.a23*y + p.a33
	return (p.a11*x + p.a21*y + p.a31) / d, (p.a12*x + p.a22*y + p.a32) / d
}

// pt builds a transform with ZXing's argument order.
func pt(a11, a21, a31, a12, a22, a32, a13, a23, a33 float64) perspective {
	return perspective{a11: a11, a12: a12, a13: a13, a21: a21, a22: a22, a23: a23, a31: a31, a32: a32, a33: a33}
}

func squareToQuad(q [8]float64) perspective {
	x0, y0, x1, y1, x2, y2, x3, y3 := q[0], q[1], q[2], q[3], q[4], q[5], q[6], q[7]
	dx3 := x0 - x1 + x2 - x3
	dy3 := y0 - y1 + y2 - y3
	if dx3 == 0 && dy3 == 0 {
		return pt(x1-x0, x2-x1, x0, y1-y0, y2-y1, y0, 0, 0, 1)
	}
	dx1, dx2 := x1-x2, x3-x2
	dy1, dy2 := y1-y2, y3-y2
	den := dx1*dy2 - dx2*dy1
	a13 := (dx3*dy2 - dx2*dy3) / den
	a23 := (dx1*dy3 - dx3*dy1) / den
	return pt(x1-x0+a13*x1, x3-x0+a23*x3, x0, y1-y0+a13*y1, y3-y0+a23*y3, y0, a13, a23, 1)
}

func (p perspective) adjoint() perspective {
	return pt(
		p.a22*p.a33-p.a23*p.a32, p.a23*p.a31-p.a21*p.a33, p.a21*p.a32-p.a22*p.a31,
		p.a13*p.a32-p.a12*p.a33, p.a11*p.a33-p.a13*p.a31, p.a12*p.a31-p.a11*p.a32,
		p.a12*p.a23-p.a13*p.a22, p.a13*p.a21-p.a11*p.a23, p.a11*p.a22-p.a12*p.a21)
}

func (p perspective) times(o perspective) perspective {
	return pt(
		p.a11*o.a11+p.a21*o.a12+p.a31*o.a13, p.a11*o.a21+p.a21*o.a22+p.a31*o.a23, p.a11*o.a31+p.a21*o.a32+p.a31*o.a33,
		p.a12*o.a11+p.a22*o.a12+p.a32*o.a13, p.a12*o.a21+p.a22*o.a22+p.a32*o.a23, p.a12*o.a31+p.a22*o.a32+p.a32*o.a33,
		p.a13*o.a11+p.a23*o.a12+p.a33*o.a13, p.a13*o.a21+p.a23*o.a22+p.a33*o.a23, p.a13*o.a31+p.a23*o.a32+p.a33*o.a33)
}

// quadToQuad maps the quadrilateral from onto to.
func quadToQuad(from, to [8]float64) perspective {
	return squareToQuad(to).times(squareToQuad(from).adjoint())
}
