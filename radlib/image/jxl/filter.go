package jxl

// sharpen takes back what an encoder did to hide the borders of blocks: a small
// blur.
func (fr *frame) sharpen() {
	for c := range fr.pic.color {
		p := &fr.pic.color[c]
		side, corner := fr.f.filter.gabWeights[c][0], fr.f.filter.gabWeights[c][1]
		center := 1 / (1 + 4*(side+corner))
		side *= center
		corner *= center
		out := newPlane(p.w, p.h)
		bands(p.h, func(y0, y1 int) {
			for y := y0; y < y1; y++ {
				a, b, e, to := p.row(max(y-1, 0)), p.row(y), p.row(min(y+1, p.h-1)), out.row(y)
				n := len(b)
				a, e, to = a[:n], e[:n], to[:n]
				for x := 1; x < n-1; x++ {
					to[x] = b[x]*center + (b[x-1]+b[x+1]+a[x]+e[x])*side + (a[x-1]+a[x+1]+e[x-1]+e[x+1])*corner
				}
				for _, x := range [2]int{0, n - 1} {
					l, r := max(x-1, 0), min(x+1, n-1)
					to[x] = b[x]*center + (b[l]+b[r]+a[x]+e[x])*side + (a[l]+a[r]+e[l]+e[r])*corner
				}
			}
		})
		*p = out
	}
}

const (
	sigmaUnit = -1.1715728752538099024
	sigmaMin  = -3.90524291751269967465540850526868 // below it nothing is smoothed

	tileW, tileH = 128, 32
	tilePad      = 4
)

// offset is where a pixel to mix in is; there is also one on the other side.
type offset struct{ dy, dx int }

// smooth is the edge-preserving filter.
func (fr *frame) smooth() {
	l := &fr.f.filter
	if l.epf >= 3 {
		fr.smoothWith([]offset{{0, 1}, {0, 2}, {1, -1}, {1, 0}, {1, 1}, {2, 0}}, true, l.pass0Scale)
	}
	fr.smoothWith([]offset{{0, 1}, {1, 0}}, true, 1)
	if l.epf >= 2 {
		fr.smoothWith([]offset{{0, 1}, {1, 0}}, false, l.pass2Scale)
	}
}

// smoother is the work for a part of the picture.
type smoother struct {
	in     [3][tileH + 2*tilePad][tileW + 2*tilePad]float32
	diff   [tileH + 2*tilePad][tileW + 2*tilePad]float32
	sum    [tileH + 2*tilePad][tileW + 2*tilePad]float32
	out    [3][tileH][tileW]float32
	weight [tileH][tileW]float32
	sigma  [tileH][tileW]float32
}

// smoothWith mixes each pixel with those around that are like it. With cross,
// the four pixels around are compared as well.
func (fr *frame) smoothWith(offsets []offset, cross bool, scale float32) {
	f, color := fr.f, &fr.pic.color
	w, h := color[0].w, color[0].h
	var out [3]plane
	for c := range out {
		out[c] = newPlane(w, h)
	}
	tilesX := divCeil(w, tileW)
	// One for each row of tiles.
	parallel(divCeil(h, tileH), func(ty int) {
		s := new(smoother)
		y0 := ty * tileH
		n := min(tileH, h-y0)
		for tx := range tilesX {
			x0 := tx * tileW
			m := min(tileW, w-x0)
			s.load(color, x0, y0, m, n)
			fr.sigmas(s, x0, y0, m, n, scale)
			s.run(m, n, offsets, cross, &f.filter.channelScale)
			for c := range out {
				for y := range n {
					copy(out[c].row(y0 + y)[x0:], s.out[c][y][:m])
				}
			}
		}
	})
	*color = out
}

func (s *smoother) load(color *[3]plane, x0, y0, w, h int) {
	for c := range color {
		p := &color[c]
		for y := -3; y < h+3; y++ {
			row, to := p.row(mirror(y0+y, p.h)), &s.in[c][y+tilePad]
			first, last := max(0, x0-3), min(p.w, x0+w+3)
			copy(to[first-x0+tilePad:], row[first:last])
			for x := x0 - 3; x < first; x++ {
				to[x-x0+tilePad] = row[mirror(x, p.w)]
			}
			for x := last; x < x0+w+3; x++ {
				to[x-x0+tilePad] = row[mirror(x, p.w)]
			}
		}
	}
}

// sigmas fills in how much a difference counts, for each pixel.
func (fr *frame) sigmas(s *smoother, x0, y0, w, h int, scale float32) {
	f := fr.f
	inner := scale * 1.65
	outer := inner * f.filter.borderMul
	same := float32(sigmaUnit) / f.filter.sigmaModular
	for y := range h {
		line := s.sigma[y][:w]
		edge := (y0+y)&7 == 0 || (y0+y)&7 == 7
		for x := 0; x < len(line); x += 8 {
			v := same
			if fr.sigma != nil {
				v = fr.sigma[(y0+y)>>3*f.blocksX+(x0+x)>>3]
			}
			part := line[x:min(x+8, len(line))]
			if v < sigmaMin {
				for i := range part {
					part[i] = -1e30 // only equal pixels count
				}
				continue
			}
			mid := v * inner
			if edge {
				mid = v * outer
			}
			for i := range part {
				part[i] = mid
			}
			part[0] = v * outer
			if len(part) == 8 {
				part[7] = v * outer
			}
		}
	}
}

func (s *smoother) run(w, h int, offsets []offset, cross bool, scale *[3]float32) {
	for y := range h {
		weight := s.weight[y][:w]
		for x := range weight {
			weight[x] = 1
		}
		for c := range s.out {
			copy(s.out[c][y][:w], s.in[c][y+tilePad][tilePad:])
		}
	}
	for _, o := range offsets {
		// How unlike each pixel is to the one at the offset. For the pixel on the
		// other side it is what that one has.
		border := 0
		if cross {
			border = 1
		}
		first, n := tilePad+min(0, -o.dx), w+max(o.dx, -o.dx)
		for y := tilePad - o.dy - border; y < tilePad+h+border; y++ {
			x := first - border
			n := n + 2*border
			to := s.diff[y][x:][:n]
			for c := range s.in {
				a, b := s.in[c][y][x:][:n], s.in[c][y+o.dy][x+o.dx:][:n]
				k := scale[c]
				if c == 0 {
					for i := range to {
						to[i] = abs(a[i]-b[i]) * k
					}
				} else {
					for i := range to {
						to[i] += abs(a[i]-b[i]) * k
					}
				}
			}
		}
		sums := &s.diff
		if cross {
			sums = &s.sum
			for y := tilePad - o.dy; y < tilePad+h; y++ {
				to := s.sum[y][first:][:n]
				up, down := s.diff[y-1][first:][:n], s.diff[y+1][first:][:n]
				mid := s.diff[y][first-1:][:n+2]
				for i := range to {
					to[i] = mid[i] + mid[i+1] + mid[i+2] + up[i] + down[i]
				}
			}
		}
		for _, sign := range [2]int{1, -1} {
			dy, dx := o.dy*sign, o.dx*sign
			sy, sx := 0, 0
			if sign < 0 {
				sy, sx = dy, dx
			}
			for y := range h {
				like := sums[y+tilePad+sy][tilePad+sx:][:w]
				sigma, weight := s.sigma[y][:w], s.weight[y][:w]
				a, b, e := s.in[0][y+tilePad+dy][tilePad+dx:][:w], s.in[1][y+tilePad+dy][tilePad+dx:][:w], s.in[2][y+tilePad+dy][tilePad+dx:][:w]
				p, q, r := s.out[0][y][:w], s.out[1][y][:w], s.out[2][y][:w]
				for x, v := range like {
					m := 1 + v*sigma[x]
					if m <= 0 {
						continue
					}
					weight[x] += m
					p[x] += m * a[x]
					q[x] += m * b[x]
					r[x] += m * e[x]
				}
			}
		}
	}
	for y := range h {
		weight := s.weight[y][:w]
		p, q, r := s.out[0][y][:w], s.out[1][y][:w], s.out[2][y][:w]
		for x, v := range weight {
			v = 1 / v
			p[x] *= v
			q[x] *= v
			r[x] *= v
		}
	}
}
