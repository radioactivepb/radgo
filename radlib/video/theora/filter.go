package theora

// The loop filter (7.10).

// responseOf returns what the filter changes the samples at an edge by, for
// each step there from -127 to 128.
func responseOf(limit int) (t [256]int8) {
	for i := range t {
		r := i - 127
		size := max(r, -r)
		if size >= limit {
			size = max(0, 2*limit-size)
		}
		if r < 0 {
			size = -size
		}
		t[i] = int8(size)
	}
	return
}

// filter smooths the edges of the coded blocks of a row, in the order of the
// specification, which matters.
func (c *planeWork) filter(row int) {
	if c.limit == 0 {
		return
	}
	o, l := c.out, c.layout
	from := l.place(0, row)
	refs := c.packet.refs
	top := (o.height - 8*(row+1)) * o.stride
	for x := range l.columns {
		b := from + x
		if refs[b] == refNone {
			continue
		}
		at := top + 8*x
		if x > 0 {
			c.filterLeft(at)
		}
		if row > 0 {
			c.filterTop(at + 8*o.stride)
		}
		if x+1 < l.columns && refs[b+1] == refNone {
			c.filterLeft(at + 8)
		}
		if row+1 < l.rows && refs[b+l.step] == refNone {
			c.filterTop(at)
		}
	}
}

func clamp(v int) uint8 {
	return uint8(max(0, min(v, 255)))
}

// filterLeft filters the edge at the left of the block at a place.
func (c *planeWork) filterLeft(at int) {
	stride := c.out.stride
	for y := range 8 {
		p := c.out.pix[at-2+y*stride:][:4]
		r := (int(p[0]) - 3*int(p[1]) + 3*int(p[2]) - int(p[3]) + 4) >> 3
		v := int(c.response[uint8(r+127)])
		p[1], p[2] = clamp(int(p[1])+v), clamp(int(p[2])-v)
	}
}

// filterTop filters the edge at the top of the block at a place.
func (c *planeWork) filterTop(at int) {
	stride := c.out.stride
	pix := c.out.pix
	// From the lower block to the one above it.
	p0, p1, p2, p3 := pix[at+stride:][:8], pix[at:][:8], pix[at-stride:][:8], pix[at-2*stride:][:8]
	for x := range 8 {
		r := (int(p0[x]) - 3*int(p1[x]) + 3*int(p2[x]) - int(p3[x]) + 4) >> 3
		v := int(c.response[uint8(r+127)])
		p1[x], p2[x] = clamp(int(p1[x])+v), clamp(int(p2[x])-v)
	}
}
