package docscan

import (
	"image"
	"math"
	"sort"
)

// flatten divides g by a smooth estimate of the paper's brightness, so
// shadows and lighting gradients become white and ink keeps its
// contrast.
func flatten(g *image.Gray) *image.Gray {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	B := max(8, min(w, h)/48)
	gw, gh := (w+B-1)/B, (h+B-1)/B
	grid := make([]float64, gw*gh)
	var hist [256]int
	for by := 0; by < gh; by++ {
		for bx := 0; bx < gw; bx++ {
			hist = [256]int{}
			n := 0
			for y := by * B; y < min(h, (by+1)*B); y++ {
				row := g.Pix[y*g.Stride:]
				for x := bx * B; x < min(w, (bx+1)*B); x++ {
					hist[row[x]]++
					n++
				}
			}
			// 90th percentile: paper, even where a little ink is present.
			k, acc := 255, 0
			for ; k > 0; k-- {
				acc += hist[k]
				if acc*10 >= n {
					break
				}
			}
			grid[by*gw+bx] = float64(k)
		}
	}
	// Replace blocks much darker than their neighbourhood (solid fills,
	// thick dark areas) with the neighbourhood median.
	fixed := make([]float64, len(grid))
	var nb []float64
	for by := 0; by < gh; by++ {
		for bx := 0; bx < gw; bx++ {
			nb = nb[:0]
			for y := max(0, by-2); y <= min(gh-1, by+2); y++ {
				for x := max(0, bx-2); x <= min(gw-1, bx+2); x++ {
					nb = append(nb, grid[y*gw+x])
				}
			}
			sort.Float64s(nb)
			med := nb[len(nb)/2]
			v := grid[by*gw+bx]
			if v < 0.75*med {
				v = med
			}
			fixed[by*gw+bx] = v
		}
	}
	// 3x3 mean smoothing.
	sm := make([]float64, len(grid))
	for by := 0; by < gh; by++ {
		for bx := 0; bx < gw; bx++ {
			s, n := 0.0, 0.0
			for y := max(0, by-1); y <= min(gh-1, by+1); y++ {
				for x := max(0, bx-1); x <= min(gw-1, bx+1); x++ {
					s += fixed[y*gw+x]
					n++
				}
			}
			sm[by*gw+bx] = math.Max(s/n, 16)
		}
	}
	out := image.NewGray(image.Rect(0, 0, w, h))
	parallelRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			gy := (float64(y)+0.5)/float64(B) - 0.5
			iy := int(math.Floor(gy))
			fy := gy - float64(iy)
			iy0, iy1 := min(max(iy, 0), gh-1), min(max(iy+1, 0), gh-1)
			row := g.Pix[y*g.Stride:]
			for x := 0; x < w; x++ {
				gx := (float64(x)+0.5)/float64(B) - 0.5
				ix := int(math.Floor(gx))
				fx := gx - float64(ix)
				ix0, ix1 := min(max(ix, 0), gw-1), min(max(ix+1, 0), gw-1)
				bg := (grid0(sm, gw, ix0, iy0)*(1-fx)+grid0(sm, gw, ix1, iy0)*fx)*(1-fy) +
					(grid0(sm, gw, ix0, iy1)*(1-fx)+grid0(sm, gw, ix1, iy1)*fx)*fy
				v := float64(row[x]) * 255 / bg
				if v > 255 {
					v = 255
				}
				out.Pix[y*w+x] = uint8(v + 0.5)
			}
		}
	})
	return out
}

func grid0(g []float64, gw, x, y int) float64 { return g[y*gw+x] }

// binarize separates ink from paper. With frac > 0 it is a global
// threshold at frac of white. Otherwise each pixel is compared with the
// darkest pixel near it: it is ink when it is darker than halfway
// between the paper and that local minimum, and the minimum is clearly
// darker than paper. Halfway down each stroke's own profile keeps faint
// thin text and dark heavy lines at their true widths, which a single
// threshold cannot do on a blurred photo.
func binarize(g *image.Gray, frac float64) *image.Gray {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	out := image.NewGray(image.Rect(0, 0, w, h))
	if frac > 0 {
		t := uint8(min(255, frac*255))
		for i, v := range g.Pix {
			if v < t {
				out.Pix[i] = 0
			} else {
				out.Pix[i] = 255
			}
		}
	} else {
		var hist [256]int
		for _, v := range g.Pix {
			hist[v]++
		}
		paper, acc, total := 255, 0, w*h
		for i := 255; i >= 0; i-- {
			acc += hist[i]
			if acc*2 >= total {
				paper = i
				break
			}
		}
		// noise: spread of the paper peak (median absolute deviation)
		mad, acc := 0, 0
		for d := 0; d <= paper; d++ {
			acc += hist[paper-d]
			if paper+d <= 255 && d > 0 {
				acc += hist[paper+d]
			}
			if acc*2 >= total {
				mad = d
				break
			}
		}
		minContrast := max(30, 8*mad)
		r := max(2, min(w, h)/1000)
		lmin := minFilter(g, r)
		parallelRows(h, func(y0, y1 int) {
			for i := y0 * w; i < y1*w; i++ {
				v, m := int(g.Pix[i]), int(lmin.Pix[i])
				if paper-m >= minContrast && 2*v <= paper+m {
					out.Pix[i] = 0
				} else {
					out.Pix[i] = 255
				}
			}
		})
	}
	return out
}

// minFilter is a square min filter of radius r (separable).
func minFilter(g *image.Gray, r int) *image.Gray {
	w, h := g.Rect.Dx(), g.Rect.Dy()
	tmp := make([]uint8, w*h)
	out := image.NewGray(image.Rect(0, 0, w, h))
	parallelRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			row := g.Pix[y*g.Stride : y*g.Stride+w]
			for x := 0; x < w; x++ {
				m := uint8(255)
				for xx := max(0, x-r); xx <= min(w-1, x+r); xx++ {
					m = min(m, row[xx])
				}
				tmp[y*w+x] = m
			}
		}
	})
	parallelRows(h, func(y0, y1 int) {
		for y := y0; y < y1; y++ {
			for x := 0; x < w; x++ {
				m := uint8(255)
				for yy := max(0, y-r); yy <= min(h-1, y+r); yy++ {
					m = min(m, tmp[yy*w+x])
				}
				out.Pix[y*w+x] = m
			}
		}
	})
	return out
}

// strokeWidth estimates the typical width of ink lines. Each ink pixel
// gets the shorter of the horizontal and vertical ink runs through it
// (across a horizontal or vertical line, that is the line's width) and
// a weight of one over that length, so each cross-section of a line
// counts once; the result is the weighted median. Pixels whose runs
// touch the image's edge are skipped: a stroke cut by the edge has no
// measurable width, and the sheet's own edge, blurred in the photo,
// often leaves a thin ragged band of ink along the output's edge whose
// one- and two-pixel runs used to outvote the lines (issue #79). Runs
// of 64 pixels or more in both directions (solid fills) are skipped
// too. It returns 1 when there is no ink to measure.
func strokeWidth(ink *image.Gray) float64 {
	const maxRun = 64
	w, h := ink.Rect.Dx(), ink.Rect.Dy()
	// hr holds each ink pixel's horizontal run length, saturated at 255
	// (only runs under maxRun are used), or 0 when that run touches the
	// left or right edge: one byte per pixel (issue #91).
	hr := make([]uint8, w*h)
	for y := 0; y < h; y++ {
		row := ink.Pix[y*ink.Stride : y*ink.Stride+w]
		for x := 0; x < w; {
			if row[x] != 0 {
				x++
				continue
			}
			s := x
			for x < w && row[x] == 0 {
				x++
			}
			n := uint8(min(x-s, 255))
			if s == 0 || x == w {
				n = 0
			}
			for k := s; k < x; k++ {
				hr[y*w+k] = n
			}
		}
	}
	var hist [maxRun]float64
	total := 0.0
	for x := 0; x < w; x++ {
		for y := 0; y < h; {
			if ink.Pix[y*ink.Stride+x] != 0 {
				y++
				continue
			}
			s := y
			for y < h && ink.Pix[y*ink.Stride+x] == 0 {
				y++
			}
			if s == 0 || y == h {
				continue
			}
			for k := s; k < y; k++ {
				r := int(hr[k*w+x])
				if r == 0 {
					continue
				}
				if m := min(r, y-s); m < maxRun {
					hist[m] += 1 / float64(m)
					total += 1 / float64(m)
				}
			}
		}
	}
	if total == 0 {
		return 1
	}
	// Median, interpolated within its bin (bin m covers m-0.5 to m+0.5).
	acc := 0.0
	for m := 1; m < maxRun; m++ {
		if 2*(acc+hist[m]) >= total {
			return float64(m) - 0.5 + (total/2-acc)/hist[m]
		}
		acc += hist[m]
	}
	return maxRun - 1
}

// despeckle whitens 8-connected ink components of at most n pixels.
func despeckle(ink *image.Gray, n int) {
	w, h := ink.Rect.Dx(), ink.Rect.Dy()
	seen := make([]bool, w*h)
	var comp, stack []int
	for i, v := range ink.Pix {
		if v != 0 || seen[i] {
			continue
		}
		comp = comp[:0]
		stack = append(stack[:0], i)
		seen[i] = true
		big := false
		for len(stack) > 0 {
			p := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if !big {
				comp = append(comp, p)
				if len(comp) > n {
					big = true
				}
			}
			x, y := p%w, p/w
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					xx, yy := x+dx, y+dy
					if xx < 0 || yy < 0 || xx >= w || yy >= h {
						continue
					}
					q := yy*w + xx
					if !seen[q] && ink.Pix[q] == 0 {
						seen[q] = true
						stack = append(stack, q)
					}
				}
			}
		}
		if !big {
			for _, p := range comp {
				ink.Pix[p] = 255
			}
		}
	}
}

// measureSkew finds the angle (radians, image coordinates) that makes
// the ink's rows most uneven: the angle of the drawing's horizontal
// lines and text baselines.
func measureSkew(ink *image.Gray, maxAngle float64) float64 {
	w, h := ink.Rect.Dx(), ink.Rect.Dy()
	var xs, ys []float64
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if ink.Pix[y*w+x] == 0 {
				xs = append(xs, float64(x))
				ys = append(ys, float64(y))
			}
		}
	}
	if len(xs) < 100 {
		return 0
	}
	cx, cy := float64(w)/2, float64(h)/2
	nb := h + w
	bins := make([]float64, 2*nb)
	score := func(a float64) float64 {
		for i := range bins {
			bins[i] = 0
		}
		s, c := math.Sin(a), math.Cos(a)
		for i := range xs {
			// row of the point after rotating by -a about the centre
			r := -(xs[i]-cx)*s + (ys[i]-cy)*c
			k := int(r + float64(nb))
			if k >= 0 && k < len(bins) {
				bins[k]++
			}
		}
		v := 0.0
		for _, b := range bins {
			v += b * b
		}
		return v
	}
	best, bestS := 0.0, score(0)
	step := 0.1 * math.Pi / 180
	for a := -maxAngle; a <= maxAngle; a += step {
		if s := score(a); s > bestS {
			best, bestS = a, s
		}
	}
	lo := best - step
	for a := lo; a <= best+step; a += step / 10 {
		if s := score(a); s > bestS {
			best, bestS = a, s
		}
	}
	// Ignore tiny angles: resampling for them costs sharpness.
	if math.Abs(best) < 0.02*math.Pi/180 {
		return 0
	}
	return best
}
