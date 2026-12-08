package outlinetext

import (
	"math"
	"sort"

	"git.radon.win/radon/radlib-go/cad/drawing"
)

// bitmap is a small binary raster. Pixel (i, j) covers
// [x0+i*px, x0+(i+1)*px) × [y0+j*px, y0+(j+1)*px), sampled at its centre.
type bitmap struct {
	w, h   int
	x0, y0 float64
	px     float64
	bits   []bool
}

func newBitmap(x0, y0, x1, y1, px float64) *bitmap {
	w := int(math.Ceil((x1-x0)/px)) + 1
	h := int(math.Ceil((y1-y0)/px)) + 1
	if w > 512 {
		w = 512
	}
	if h > 512 {
		h = 512
	}
	return &bitmap{w: w, h: h, x0: x0, y0: y0, px: px, bits: make([]bool, w*h)}
}

// fill rasterises closed polygons (each a ring of points). With evenOdd false
// the nonzero winding rule is used. Pixels are OR'ed into the bitmap.
func (b *bitmap) fill(rings [][]drawing.Point, evenOdd bool) {
	type edge struct {
		x0, y0, x1, y1 float64
		dir            int
	}
	var edges []edge
	for _, r := range rings {
		n := len(r)
		for i := 0; i < n; i++ {
			p, q := r[i], r[(i+1)%n]
			if p.Y == q.Y {
				continue
			}
			d := 1
			if p.Y > q.Y {
				p, q = q, p
				d = -1
			}
			edges = append(edges, edge{p.X, p.Y, q.X, q.Y, d})
		}
	}
	if len(edges) == 0 {
		return
	}
	type cross struct {
		x   float64
		dir int
	}
	var xs []cross
	for j := 0; j < b.h; j++ {
		y := b.y0 + (float64(j)+0.5)*b.px
		xs = xs[:0]
		for _, e := range edges {
			if y < e.y0 || y >= e.y1 {
				continue
			}
			t := (y - e.y0) / (e.y1 - e.y0)
			xs = append(xs, cross{e.x0 + t*(e.x1-e.x0), e.dir})
		}
		if len(xs) < 2 {
			continue
		}
		sort.Slice(xs, func(a, c int) bool { return xs[a].x < xs[c].x })
		wind := 0
		for k := 0; k < len(xs)-1; k++ {
			if evenOdd {
				wind ^= 1
			} else {
				wind += xs[k].dir
			}
			if wind == 0 {
				continue
			}
			// pixels whose centres lie in [xs[k].x, xs[k+1].x)
			i0 := int(math.Ceil((xs[k].x-b.x0)/b.px - 0.5))
			i1 := int(math.Ceil((xs[k+1].x-b.x0)/b.px - 0.5))
			if i0 < 0 {
				i0 = 0
			}
			if i1 > b.w {
				i1 = b.w
			}
			row := b.bits[j*b.w:]
			for i := i0; i < i1; i++ {
				row[i] = true
			}
		}
	}
}

func (b *bitmap) count() int {
	n := 0
	for _, v := range b.bits {
		if v {
			n++
		}
	}
	return n
}

// iou compares two bitmaps of the same geometry.
func iou(a, b *bitmap) float64 {
	in, un := 0, 0
	for i, v := range a.bits {
		w := b.bits[i]
		if v && w {
			in++
		}
		if v || w {
			un++
		}
	}
	if un == 0 {
		return 0
	}
	return float64(in) / float64(un)
}

// dilate returns the bitmap grown by one pixel (3×3).
func (b *bitmap) dilate() *bitmap {
	d := *b
	d.bits = make([]bool, len(b.bits))
	for j := 0; j < b.h; j++ {
		for i := 0; i < b.w; i++ {
			if !b.bits[j*b.w+i] {
				continue
			}
			for dj := -1; dj <= 1; dj++ {
				for di := -1; di <= 1; di++ {
					x, y := i+di, j+dj
					if x >= 0 && y >= 0 && x < b.w && y < b.h {
						d.bits[y*b.w+x] = true
					}
				}
			}
		}
	}
	return &d
}

// tolerantScore is a symmetric shape similarity that forgives one pixel of
// misalignment: the share of each shape's pixels lying within one pixel of
// the other shape, combined with plain overlap.
func tolerantScore(a, b *bitmap) float64 {
	da, db := a.dilate(), b.dilate()
	na, nb, ma, mb := 0, 0, 0, 0
	for i, v := range a.bits {
		if v {
			na++
			if db.bits[i] {
				ma++
			}
		}
		if b.bits[i] {
			nb++
			if da.bits[i] {
				mb++
			}
		}
	}
	if na == 0 || nb == 0 {
		return 0
	}
	ra, rb := float64(ma)/float64(na), float64(mb)/float64(nb)
	return 0.5*(ra*rb) + 0.5*iou(a, b)
}
