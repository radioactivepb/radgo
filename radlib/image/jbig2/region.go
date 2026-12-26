package jbig2

// The generic region and the generic refinement region, 6.2 and 6.3.

// template says which pixels make up the context of a pixel: those from
// right to right-n+1 on the two lines above, those to its left, and the
// adaptive ones, which stand where the coder put them. The figures 3 to 6.
type template struct {
	n2, right2, shift2 int
	n1, right1, shift1 int
	n0                 int
	at                 [][2]int // where the adaptive pixels are by default
	atBit              []int    // their bits in the context
	same               int      // the context of the bit for a line like the one above
}

var templates = [4]template{
	{5, 2, 11, 7, 3, 4, 4, [][2]int{{3, -1}, {-3, -1}, {2, -2}, {-2, -2}}, []int{4, 10, 11, 15}, 0x9B25},
	{4, 2, 9, 6, 3, 3, 3, [][2]int{{3, -1}}, []int{3}, 0x0795},
	{3, 1, 7, 5, 2, 2, 2, [][2]int{{2, -1}}, []int{2}, 0x00E5},
	{0, 0, 10, 6, 2, 4, 4, [][2]int{{2, -1}}, []int{4}, 0x0195},
}

// genericContexts is enough contexts for any template.
func genericContexts() []context { return make([]context, 1<<16) }

// readAT reads the places of n adaptive pixels.
func readAT(r *bitReader, n int) (at [][2]int) {
	for range n {
		x, y := int(int8(r.bits(8))), int(int8(r.bits(8)))
		if y > 0 || y == 0 && x >= 0 {
			fail("an adaptive pixel lies ahead")
		}
		at = append(at, [2]int{x, y})
	}
	return at
}

// generic decodes a generic region with the arithmetic decoder. skip, if not
// nil, tells pixels that are white and not coded. The rows after the end of data
// that is cut short stay white.
func (d *decoder) generic(a *arithDecoder, cx []context, w, h, tmpl int, at [][2]int, typical bool, skip *bitmap) *bitmap {
	b := d.newBitmap(w, h)
	d.spend(8 * area(w, h))
	t := &templates[tmpl]
	// Adaptive pixels that are not where they are by default.
	type moved struct{ x, y, bit int }
	var others []moved
	mask := 0
	for i, p := range at {
		if p != t.at[i] {
			others = append(others, moved{p[0], p[1], t.atBit[i]})
			mask |= 1 << t.atBit[i]
		}
	}
	// The lines above, with white pixels to the right of them.
	up1, up2 := make([]uint8, w+4), make([]uint8, w+4)
	mask2, mask1, mask0 := 1<<t.n2-1, 1<<t.n1-1, 1<<t.n0-1
	same := uint8(0)
	good := 0 // rows that were there
	for y := range h {
		if a.sure() {
			good = y
		} else if a.ended() {
			break
		}
		row := b.row(y)
		if y > 0 {
			up1, up2 = up2, up1
			copy(up1, b.row(y-1))
		}
		if typical {
			if same ^= a.bit(&cx[t.same]); same == 1 {
				copy(row, up1)
				continue
			}
		}
		c2, c1, c0 := 0, 0, 0
		if t.n2 > 0 {
			for x := range min(t.right2, w) {
				c2 = c2<<1 | int(up2[x])
			}
			c2 <<= max(0, t.right2-w)
		}
		for x := range min(t.right1, w) {
			c1 = c1<<1 | int(up1[x])
		}
		c1 <<= max(0, t.right1-w)
		for x := range row {
			c2 = (c2<<1 | int(up2[x+t.right2])) & mask2
			c1 = (c1<<1 | int(up1[x+t.right1])) & mask1
			if skip != nil && skip.pix[y*w+x] == 1 {
				c0 = c0 << 1 & mask0
				continue
			}
			c := c2<<t.shift2 | c1<<t.shift1 | c0
			if mask != 0 {
				c &^= mask
				for _, o := range others {
					c |= int(b.at(x+o.x, y+o.y)) << o.bit
				}
			}
			v := a.bit(&cx[c])
			row[x] = v
			c0 = (c0<<1 | int(v)) & mask0
		}
	}
	if a.ended() {
		clear(b.pix[good*w:])
	}
	return b
}

var refineAT = [][2]int{{-1, -1}, {-1, -1}}

// refineContexts is enough contexts for both templates.
func refineContexts() []context { return make([]context, 1<<13) }

// refine decodes a generic refinement region: a bitmap that is much like ref
// moved by dx, dy. The rows after the end of data that is cut short are those of
// ref.
func (d *decoder) refine(a *arithDecoder, cx []context, w, h, tmpl int, ref *bitmap, dx, dy int, at [][2]int, typical bool) *bitmap {
	b := d.newBitmap(w, h)
	d.spend(24 * area(w, h))
	same := uint8(0)
	ltp := 1 << 8 // of the pixels only the middle one of ref is black
	if tmpl == 1 {
		ltp = 1 << 7
	}
	good := 0 // rows that were there
	for y := range h {
		if a.sure() {
			good = y
		} else if a.ended() {
			break
		}
		if typical {
			same ^= a.bit(&cx[ltp])
		}
		row := b.row(y)
		for x := range row {
			rx, ry := x-dx, y-dy
			if same == 1 {
				v := ref.at(rx, ry)
				if v == ref.at(rx-1, ry-1) && v == ref.at(rx, ry-1) && v == ref.at(rx+1, ry-1) &&
					v == ref.at(rx-1, ry) && v == ref.at(rx+1, ry) &&
					v == ref.at(rx-1, ry+1) && v == ref.at(rx, ry+1) && v == ref.at(rx+1, ry+1) {
					row[x] = v
					continue
				}
			}
			c := int(b.at(x-1, y)) | int(b.at(x+1, y-1))<<1 | int(b.at(x, y-1))<<2
			if tmpl == 0 {
				c |= int(b.at(x+at[0][0], y+at[0][1]))<<3 |
					int(ref.at(rx+1, ry+1))<<4 | int(ref.at(rx, ry+1))<<5 | int(ref.at(rx-1, ry+1))<<6 |
					int(ref.at(rx+1, ry))<<7 | int(ref.at(rx, ry))<<8 | int(ref.at(rx-1, ry))<<9 |
					int(ref.at(rx+1, ry-1))<<10 | int(ref.at(rx, ry-1))<<11 | int(ref.at(rx+at[1][0], ry+at[1][1]))<<12
			} else {
				c |= int(b.at(x-1, y-1))<<3 |
					int(ref.at(rx+1, ry+1))<<4 | int(ref.at(rx, ry+1))<<5 |
					int(ref.at(rx+1, ry))<<6 | int(ref.at(rx, ry))<<7 | int(ref.at(rx-1, ry))<<8 |
					int(ref.at(rx, ry-1))<<9
			}
			row[x] = a.bit(&cx[c])
		}
	}
	if a.ended() {
		for y := good; y < h; y++ {
			for x := range b.row(y) {
				b.pix[y*w+x] = ref.at(x-dx, y-dy)
			}
		}
	}
	return b
}

// readRefineAT reads the two adaptive pixels of refinement template 0. The
// second lies in the other picture, so it may be anywhere.
func readRefineAT(r *bitReader) [][2]int {
	at := readAT(r, 1)
	return append(at, [2]int{int(int8(r.bits(8))), int(int8(r.bits(8)))})
}
