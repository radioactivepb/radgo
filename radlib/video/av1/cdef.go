package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// The constrained directional enhancement filter, CDEF (7.15).

const (
	cdefStride = 64 + 2*codec.CdefPad + codec.ReadMargin - 4
	cdefRows   = 64 + 2*codec.CdefPad
)

// cdefScratch holds the samples around a 64x64 block as they were before this
// filter, which works in place.
type cdefScratch struct {
	pix    [cdefStride*cdefRows + codec.ReadMargin]uint16
	left   [3][64][codec.CdefPad]uint16 // the last samples of the block before
	dir    [64]uint8                    // by 8x8 block
	params codec.CdefParams
}

// cdefBand filters a band in place. lines are its rows, and those around it,
// from before.
func (t *frameState) cdefBand(pic *picture, lines *savedLines, n int, s *filterScratch) {
	rows := min(t.miRows, 16*n+14)
	keep := false
	for c := 0; c < t.miCols; c += 16 {
		// The 8x8 blocks to filter.
		var list [64]uint8
		count := 0
		for r := max(0, 16*n-2); r < rows; r += 2 {
			idx := int(t.cdefIdx[(r>>4)*t.cdefStride+c>>4])
			if idx == -1 {
				continue
			}
			skips := t.skips[r*t.miCols:][:2*t.miCols]
			for x := c; x < min(c+16, t.miCols); x += 2 {
				if !(skips[x] && skips[x+1] && skips[t.miCols+x] && skips[t.miCols+x+1]) {
					list[count] = uint8((r/2-8*n+1)*8 + (x-c)/2)
					count++
				}
			}
		}
		if count > 0 {
			for plane := range t.numPlanes {
				t.cdefPlane(&pic.planes[plane], lines, plane, n, c, list[:count], keep, s)
			}
		}
		keep = count > 0
	}
}

// cdefPlane filters the 8x8 luma blocks in list, or what belongs to them in
// another plane, of the 64 columns from c on. keep says that the ones to the
// left were filtered.
func (t *frameState) cdefPlane(pb *planeBuf, lines *savedLines, plane, n, c int, list []uint8, keep bool, s *filterScratch) {
	const pad = codec.CdefPad
	subX, subY := t.planeSub(plane)
	h := t.fh
	k := &s.cdef
	start := (n*64 - 8) >> subY // of the band, which has h1 rows
	maxX, maxY := t.miCols*miSize>>subX, t.miRows*miSize>>subY
	h1 := 64 >> subY
	x0 := c * miSize >> subX
	w := min(64>>subX, maxX-x0)
	from, to := max(0, x0-pad), min(maxX, x0+w+pad)
	for i := -pad; i < h1+pad; i++ {
		d := k.pix[(i+pad)*cdefStride:][:w+2*pad]
		y := start + i
		if y < 0 || y >= maxY {
			for j := range d {
				d[j] = codec.CdefOutside
			}
			continue
		}
		var row []uint16
		switch {
		case i < 0:
			row = lines.row(plane, n-1, i+pad)
		case i >= h1:
			row = lines.row(plane, n, 2+i-h1)
		default:
			row = pb.pix[y*pb.stride:]
		}
		copy(d[from-x0+pad:], row[from:to])
		if x0 == 0 {
			d[0], d[1] = codec.CdefOutside, codec.CdefOutside
		} else if keep && uint(i) < uint(h1) {
			copy(d, k.left[plane][i][:])
		}
		if x0+w == maxX {
			d[w+pad], d[w+pad+1] = codec.CdefOutside, codec.CdefOutside
		}
		if uint(i) < uint(h1) {
			copy(k.left[plane][i][:], d[w:])
		}
	}

	shift := uint(t.bitDepth - 8)
	p := &k.params
	last := [3]int32{-1, -1, -1} // what p is for
	for _, at := range list {
		r8, c8 := int(at>>3), int(at&7)
		idx := int(t.cdefIdx[((8*n-1+r8)>>3)*t.cdefStride+c>>4])
		pos := (r8*8>>subY+pad)*cdefStride + c8*8>>subX + pad
		var pri, sec, dir int
		damping := h.cdefDamping + int(shift)
		if plane == 0 {
			pri, sec = h.cdefYPri[idx]<<shift, h.cdefYSec[idx]<<shift
			if pri != 0 || t.numPlanes > 1 && h.cdefUVPri[idx] != 0 {
				var variance int
				dir, variance = codec.CdefDirection(k.pix[pos:], cdefStride, shift)
				k.dir[at] = uint8(dir)
				if variance != 0 {
					strength := 0
					if variance>>6 != 0 {
						strength = min(floorLog2(variance>>6), 12)
					}
					pri = (pri*(4+strength) + 8) >> 4
				} else {
					pri = 0
				}
				if h.cdefYPri[idx] == 0 {
					dir = 0
				}
			}
		} else {
			pri, sec = h.cdefUVPri[idx]<<shift, h.cdefUVSec[idx]<<shift
			damping--
			if pri != 0 {
				dir = int(cdefUvDir[t.subX][t.subY][k.dir[at]])
			}
		}
		if pri|sec == 0 {
			continue
		}
		if now := [3]int32{int32(pri), int32(sec), int32(dir)}; now != last {
			last = now
			odd := pri >> shift & 1
			p.Pri, p.Sec = int16(pri), int16(sec)
			p.PriShift = int16(max(0, damping-floorLog2(pri)))
			p.SecShift = int16(max(0, damping-floorLog2(sec)))
			p.PriTap0, p.PriTap1 = int16(cdefPriTaps[odd][0]), int16(cdefPriTaps[odd][1])
			for i, d := range [3]int{dir, (dir + 2) & 7, (dir - 2) & 7} {
				for k := range 2 {
					p.Off[2*i+k] = cdefDirections[d][k][0]*cdefStride + cdefDirections[d][k][1]
				}
			}
		}
		codec.Cdef(pb.pix[(start+r8*8>>subY)*pb.stride+x0+c8*8>>subX:], pb.stride, k.pix[:], pos, cdefStride, 8>>subX, 8>>subY, p)
	}
}
