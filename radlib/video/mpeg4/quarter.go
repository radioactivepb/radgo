package mpeg4

import "encoding/binary"

// Motion in quarters of a sample (7.6.2.2). Halves come from a filter over
// eight samples, quarters are the average of the two nearest of those and the
// samples themselves. First this is done along the rows, then along the
// columns. The filter never looks further than one sample past the block:
// beyond it takes the samples of the block in reverse order.

const (
	lanes  = 0x0001000100010001 // one in each 16 bits
	bytes2 = 0x00ff00ff00ff00ff
)

// filter8 filters the eight samples of each of its arguments, which are those
// from three before to four after a place halfway: with -1, 3, -6, 20 and the
// same in reverse, by 32. round is 16 in each lane of 16 bits, or 15 to round
// down.
func filter8(a, b, c, d, e, f, g, h, round uint64) uint64 {
	// A multiple of 32 keeps the sums positive until they are shifted.
	const offset = 128
	round += offset * 32 * lanes
	even := 20*(d&bytes2+e&bytes2) + 3*(b&bytes2+g&bytes2) + round - 6*(c&bytes2+f&bytes2) - (a&bytes2 + h&bytes2)
	a, b, c, d, e, f, g, h = a>>8, b>>8, c>>8, d>>8, e>>8, f>>8, g>>8, h>>8
	odd := 20*(d&bytes2+e&bytes2) + 3*(b&bytes2+g&bytes2) + round - 6*(c&bytes2+f&bytes2) - (a&bytes2 + h&bytes2)
	return clip4(even>>5&(0x07ff*lanes)) | clip4(odd>>5&(0x07ff*lanes))<<8
}

// clip4 takes 128 from each lane and limits the result to 0 to 255.
func clip4(v uint64) uint64 {
	// The highest bit stays set in lanes that don't go below zero.
	v += (0x8000 - 128) * lanes
	v &= (v >> 15 & lanes) * 0x7fff
	// Those above 255 have bit 8 set: they are less than 512.
	return (v | v>>8&lanes*0xff) & bytes2
}

// quarterSamples predicts w x h samples from src, which has one more row if qy
// isn't zero and one more column if qx isn't: the quarters that the vector
// ends after a sample.
func (s *state) quarterSamples(dst []byte, ds int, src []byte, ss, w, h, qx, qy int, second bool) {
	round, down := uint64(16*lanes), uint64(0)
	if s.down {
		round, down = 15*lanes, ^down
	}
	if qx != 0 {
		rows := h
		if qy != 0 {
			rows++
		}
		var line [32]byte
		for y := range rows {
			row := src[y*ss:][:w+1]
			copy(line[3:], row)
			line[0], line[1], line[2] = row[2], row[1], row[0]
			line[w+4], line[w+5], line[w+6] = row[w], row[w-1], row[w-2]
			for x := 0; x < w; x += 8 {
				p := line[x:][:15]
				v := filter8(load(p), load(p[1:]), load(p[2:]), load(p[3:]), load(p[4:]), load(p[5:]), load(p[6:]), load(p[7:]), round)
				if qx != 2 {
					v = average2(v, load(line[x+3+qx>>1:]), down)
				}
				binary.LittleEndian.PutUint64(s.half[0][16*y+x:], v)
			}
		}
		src, ss = s.half[0][:], 16
	}
	for x := 0; x < w; x += 8 {
		var r [24]uint64 // the rows, with those past both ends
		for y := range h {
			r[y+3] = load(src[y*ss+x:])
		}
		if qy != 0 {
			r[h+3] = load(src[h*ss+x:])
			r[0], r[1], r[2] = r[5], r[4], r[3]
			r[h+4], r[h+5], r[h+6] = r[h+3], r[h+2], r[h+1]
		}
		for y := range h {
			p := r[y:][:8]
			v := p[3]
			if qy != 0 {
				v = filter8(p[0], p[1], p[2], p[3], p[4], p[5], p[6], p[7], round)
				if qy != 2 {
					v = average2(v, p[3+qy>>1], down)
				}
			}
			d := dst[y*ds+x:][:8]
			if second {
				v = average2(v, load(d), 0)
			}
			binary.LittleEndian.PutUint64(d, v)
		}
	}
}
