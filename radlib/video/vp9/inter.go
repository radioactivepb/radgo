package vp9

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// predictInter is the inter prediction process (8.5.2) for a whole block.
func (b *builder) predictInter(r *blockRec, mvs *[2][4]mv) {
	size := int(r.size)
	w8, h8 := int(num8x8BlocksWide[size]), int(num8x8BlocksHigh[size])
	for plane := range 3 {
		sx, sy := b.planeSub(plane)
		x, y := int(r.miCol)*8>>sx, int(r.miRow)*8>>sy
		if size >= block8x8 {
			// What lies outside the frame is not needed.
			w := min(int(w8), b.miCols-int(r.miCol)) * 8 >> sx
			h := min(int(h8), b.miRows-int(r.miRow)) * 8 >> sy
			b.predictPart(r, plane, x, y, w, h, &r.mv)
			continue
		}
		block := 0
		for j := 0; j < 8>>sy; j += 4 {
			for i := 0; i < 8>>sx; i += 4 {
				var m [2]mv
				for list := range m {
					v := &mvs[list]
					switch {
					case sx == 0 && sy == 0:
						m[list] = v[block]
					case sx == 0:
						m[list] = averageMv(v[block], v[block+2])
					case sy == 0:
						m[list] = averageMv(v[block], v[block+1])
					default:
						m[list] = averageMv(v[:]...)
					}
				}
				b.predictPart(r, plane, x+i, y+j, 4, 4, &m)
				block++
			}
		}
	}
}

// averageMv returns the average of two or four vectors, rounded to the
// nearest.
func averageMv(v ...mv) mv {
	row, col := 0, 0
	for _, m := range v {
		row += int(m.row)
		col += int(m.col)
	}
	n := len(v)
	div := func(x int) int16 {
		if x < 0 {
			return int16((x - n/2) / n)
		}
		return int16((x + n/2) / n)
	}
	return mv{div(row), div(col)}
}

// predictPart predicts w x h samples at x, y of a plane with one vector for
// each reference.
func (b *builder) predictPart(r *blockRec, plane, x, y, w, h int, m *[2]mv) {
	p := &b.pic.planes[plane]
	dst := p.pix[y*p.stride+x:]
	b.predictFrom(dst, p.stride, r, 0, plane, x, y, w, h, m[0])
	if r.ref[1] > intraFrame {
		b.predictFrom(b.second[:], 64, r, 1, plane, x, y, w, h, m[1])
		codec.Average(dst, p.stride, dst, p.stride, b.second[:], 64, w, h, 0, 1, int32(1)<<b.bitDepth-1)
	}
}

// interpExtend is INTERP_EXTEND.
const interpExtend = 4

func (b *builder) predictFrom(dst []uint16, ds int, r *blockRec, list, plane, x, y, w, h int, m mv) {
	ref := &b.refs[r.ref[list]-1]
	p := &ref.pic.planes[plane]
	sx, sy := b.planeSub(plane)

	// The motion vector clamping process (8.5.2.2).
	w8, h8 := int(num8x8BlocksWide[r.size]), int(num8x8BlocksHigh[r.size])
	miRow, miCol := int(r.miRow), int(r.miCol)
	spelX := (interpExtend + w8*8>>sx) << 4
	spelY := (interpExtend + h8*8>>sy) << 4
	my := max(-(miRow*128)>>sy-spelY, min((b.miRows-h8-miRow)*128>>sy+spelY-16, 2*int(m.row)>>sy))
	mx := max(-(miCol*128)>>sx-spelX, min((b.miCols-w8-miCol)*128>>sx+spelX-16, 2*int(m.col)>>sx))

	filter := &subpelFilters[r.filter&3]
	hi := int32(1)<<b.bitDepth - 1
	if ref.xStep != 16 || ref.yStep != 16 {
		b.predictScaled(dst, ds, p, ref, filter, x, y, w, h, x<<sx, y<<sy, mx, my, sy)
		return
	}
	x, y = x+mx>>4, y+my>>4
	ref.waitRow(y+h+3, sy)
	fx, fy := mx&15, my&15
	src, ss := p.pix, p.stride
	at := (y-3)*ss + x - 3
	if x < 3 || y < 3 || x+w+4 > p.w || y+h+4 > p.h {
		b.copyClamped(p, x-3, y-3, w+7, h+7)
		src, ss, at = b.around[:], aroundStride, 0
	}
	switch {
	case fx == 0 && fy == 0:
		src = src[at+3*ss+3:]
		for i := range h {
			copy(dst[i*ds:][:w], src[i*ss:])
		}
	case fy == 0:
		codec.FilterH(dst, ds, src[at+3*ss:], ss, w, h, &filter[fx], 64, 7, 0, hi)
	case fx == 0:
		codec.FilterV(dst, ds, src[at+3:], ss, w, h, &filter[fy], 64, 7, 0, hi)
	default:
		codec.FilterH(b.rows[:], 64, src[at:], ss, w, h+7, &filter[fx], 64, 7, 0, hi)
		codec.FilterV(dst, ds, b.rows[:], 64, w, h, &filter[fy], 64, 7, 0, hi)
	}
}

const aroundStride = 80

// copyClamped copies w x h samples of a plane to b.around. Outside the plane
// its samples at the edge go on.
func (b *builder) copyClamped(p *plane, x, y, w, h int) {
	left := min(w, max(0, -x))
	right := min(w, max(0, x+w-p.w))
	for i := range h {
		row := p.pix[max(0, min(p.h-1, y+i))*p.stride:][:p.w]
		d := b.around[i*aroundStride:][:w]
		fill(d[:left], row[0])
		if left < w-right {
			copy(d[left:w-right], row[x+left:])
		}
		fill(d[w-right:], row[p.w-1])
	}
}

// predictScaled predicts from a reference frame of another size (8.5.2.3 and
// 8.5.2.4).
func (b *builder) predictScaled(dst []uint16, ds int, p *plane, ref *reference, filter *[16][8]int16, x, y, w, h, lumaX, lumaY, mx, my, subY int) {
	scale := func(v, by int) int { return int(int64(v) * int64(by) >> refScaleShift) }
	x0 := scale(x, ref.xScale)<<4 + scale(mx, ref.xScale) + scale(16*lumaX, ref.xScale)&15
	y0 := scale(y, ref.yScale)<<4 + scale(my, ref.yScale) + scale(16*lumaY, ref.yScale)&15
	hi := int32(1)<<b.bitDepth - 1
	rows := ((h-1)*ref.yStep+15)>>4 + 8
	if cap(b.tall) < rows*64 {
		b.tall = make([]uint16, (5*64+16)*64)
	}
	tall := b.tall[:rows*64]
	ref.waitRow(y0>>4+rows-4, subY)
	for i := range rows {
		row := p.pix[max(0, min(p.h-1, y0>>4+i-3))*p.stride:][:p.w]
		d := tall[i*64:][:w]
		for j := range d {
			at := x0 + j*ref.xStep
			f := &filter[at&15]
			sum := int32(64)
			for k, c := range f {
				sum += int32(c) * int32(row[max(0, min(p.w-1, at>>4+k-3))])
			}
			d[j] = uint16(max(0, min(hi, sum>>7)))
		}
	}
	for i := range h {
		at := y0&15 + i*ref.yStep
		f := &filter[at&15]
		src := tall[at>>4*64:]
		d := dst[i*ds:][:w]
		for j := range d {
			sum := int32(64)
			for k, c := range f {
				sum += int32(c) * int32(src[k*64+j])
			}
			d[j] = uint16(max(0, min(hi, sum>>7)))
		}
	}
}
