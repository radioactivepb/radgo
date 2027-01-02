package theora

import "encoding/binary"

// reader takes the tokens of a plane's blocks out of the lists of readTokens.
type reader struct {
	tokens []uint32
	at     [64]int    // the next token for each coefficient
	ends   [64]uint32 // blocks that the last one there still ends
}

func (r *reader) next(zz int) uint32 {
	if r.ends[zz] > 0 {
		r.ends[zz]--
		return endToken
	}
	t := r.tokens[r.at[zz]]
	r.at[zz]++
	if t&endToken != 0 {
		r.ends[zz] = t>>8 - 1
		return endToken
	}
	return t
}

// plane makes the samples of a plane.
func (w *work) plane(i int) {
	if w.out.job.Failed() {
		return // the packet wasn't read
	}
	p := w.packet
	c := &planeWork{work: w, index: i, layout: &p.layout.planes[i], packet: &p.planes[i], out: &w.out.pic.planes[i]}
	for ref, f := range w.refs {
		if f != nil {
			c.refs[ref] = &f.pic.planes[i]
		}
	}
	if i > 0 {
		subX, subY := c.out.width < w.out.pic.planes[0].width, c.out.height < w.out.pic.planes[0].height
		if subX {
			c.shiftX = 1
		}
		if subY {
			c.shiftY = 1
		}
	}
	c.reader.tokens = p.tokens
	copy(c.reader.at[:], c.packet.starts[:])
	// The DC coefficients come first, as predicting them goes by rows.
	for j, b := range c.packet.coded {
		t := c.reader.next(0)
		c.packet.first[j] = t
		dc := int16(0)
		if t&0xff == 1 {
			dc = int16(int32(t) >> 8)
		}
		c.packet.dc[b] = dc
	}
	c.limit = int(p.setup.limits[p.quality[0]])
	if c.limit > 0 {
		c.response = responseOf(c.limit)
	}
	coded, lastDC := 0, [4]int{}
	rows := c.layout.rows
	for y := 0; y < rows; y += 4 {
		end := min(y+4, rows)
		// What the blocks of these rows may refer to: vectors go up to 15.5
		// samples.
		for _, ref := range w.refs {
			if ref != nil {
				ref.job.Wait(&ref.rows[i], min(8*end+16, c.out.height))
			}
		}
		for row := y; row < end; row++ {
			c.predictDC(row, &lastDC)
			c.copyStill(row)
		}
		for ; coded < len(c.packet.coded); coded++ {
			b := int(c.packet.coded[coded])
			row := b/c.layout.step - 1
			if row >= end {
				break
			}
			c.block(b, b%c.layout.step-1, row, c.packet.first[coded])
		}
		// A row can be filtered when the one above it is there, and filtering
		// that changes the last of its samples again.
		for row := max(0, y-1); row < end && (row < end-1 || end == rows); row++ {
			c.filter(row)
		}
		if end == rows {
			w.out.job.Done(&w.out.rows[i], c.out.height)
		} else {
			w.out.job.Done(&w.out.rows[i], 8*(end-1)-2)
		}
	}
}

// planeWork is what a goroutine needs to make the samples of a plane.
type planeWork struct {
	*work
	index          int
	layout         *planeLayout
	packet         *planePacket
	out            *plane
	refs           [4]*plane
	shiftX, shiftY int // what vectors are finer here than in luma
	reader         reader
	limit          int
	response       [256]int8

	coefs, samples [64]int32
	edge           [2][64]byte
}

// predictDC adds to the DC coefficients of a row what they are predicted to be
// (7.8).
func (c *planeWork) predictDC(row int, last *[4]int) {
	p, step := c.packet, c.layout.step
	from := c.layout.place(0, row)
	refs, dc := p.refs, p.dc
	for b := from; b < from+c.layout.columns; b++ {
		ref := refs[b]
		if ref == refNone {
			continue
		}
		have := 0
		var l, dl, d, dr int
		if refs[b-1] == ref {
			have, l = 1, int(dc[b-1])
		}
		if refs[b-step-1] == ref {
			have, dl = have|2, int(dc[b-step-1])
		}
		if refs[b-step] == ref {
			have, d = have|4, int(dc[b-step])
		}
		if refs[b-step+1] == ref {
			have, dr = have|8, int(dc[b-step+1])
		}
		var v int
		switch have {
		case 0:
			v = last[ref]
		case 1, 3:
			v = l
		case 2:
			v = dl
		case 4, 6, 12:
			v = d
		case 5:
			v = (l + d) / 2
		case 8:
			v = dr
		case 9, 11, 13:
			v = (75*l + 53*dr) / 128
		case 10:
			v = (dl + dr) / 2
		case 14:
			v = (3*dl + 10*d + 3*dr) / 16
		default: // 7 and 15
			v = (29*l - 26*dl + 29*d) / 32
			switch {
			case far(v, d):
				v = d
			case far(v, l):
				v = l
			case far(v, dl):
				v = dl
			}
		}
		dc[b] += int16(v)
		last[ref] = int(dc[b])
	}
}

func far(a, b int) bool { return a-b > 128 || b-a > 128 }

// copyStill copies the blocks of a row that aren't coded from the frame before.
func (c *planeWork) copyStill(row int) {
	from := c.layout.place(0, row)
	refs := c.packet.refs[from:][:c.layout.columns]
	o := c.out
	top := (o.height - 8*(row+1)) * o.stride
	for x := 0; x < len(refs); x++ {
		if refs[x] != refNone {
			continue
		}
		start := x
		for x < len(refs) && refs[x] == refNone {
			x++
		}
		from, n := c.refs[refLast].pix, 8*(x-start)
		for y := range 8 {
			at := top + y*o.stride + 8*start
			copy(o.pix[at:at+n], from[at:at+n])
		}
	}
}

// block makes the samples of a coded block (7.9.4). t is its first token.
func (c *planeWork) block(b, column, row int, t uint32) {
	o := c.out
	x, y := 8*column, o.height-8*(row+1)
	dst := o.pix[y*o.stride+x:]
	ref := c.packet.refs[b]
	typ := 1
	if ref == refIntra {
		typ = 0
		const gray = 0x8080_8080_8080_8080
		for i := range 8 {
			binary.LittleEndian.PutUint64(dst[i*o.stride:], gray)
		}
	} else {
		c.predict(dst, c.refs[ref], x, y, c.packet.vectors[b])
	}
	p := c.work.packet
	factors := p.factors[c.packet.levels[b]][typ][c.index]
	// count is the place of the last coefficient that the tokens have, but as
	// in VP3 it leaves out zeros that fill the rest of the block.
	zz, count := 0, 0
	for {
		count = zz
		if t&endToken != 0 {
			break
		}
		zz += int(t & 0x7f)
		if v := int32(t) >> 8; v != 0 {
			count = zz
			if zz > 1 {
				place := zigzag[zz-1]
				c.coefs[place>>3|place&7<<3] = int32(int16(v * int32(factors[zz-1])))
			}
		}
		if zz >= 64 {
			break
		}
		t = c.reader.next(zz)
	}
	dc := int32(c.packet.dc[b]) * int32(p.factors[0][typ][c.index][0])
	if count < 2 {
		addConstant(dst, o.stride, int(int16((dc+15)>>5)))
		return
	}
	c.coefs[0] = int32(int16(dc))
	used := 8
	if count <= 10 {
		used = 4
	}
	addResidual(dst, o.stride, &c.coefs, &c.samples, used)
}

// halves splits a part of a vector, in units of 1<<shift to a sample, into the
// two whole numbers around it, the one nearer to zero first.
func halves(v int8, shift int) (near, far int) {
	n := int(v)
	if n < 0 {
		return -(-n >> shift), -((-n + 1<<shift - 1) >> shift)
	}
	return n >> shift, (n + 1<<shift - 1) >> shift
}

// predict copies a block of another frame, or the mean of two (7.9.1).
func (c *planeWork) predict(dst []byte, ref *plane, x, y int, v vector) {
	stride := c.out.stride
	x1, x2 := halves(v.x, 1+c.shiftX)
	y1, y2 := halves(v.y, 1+c.shiftY)
	a, as := c.fetch(0, ref, x+x1, y-y1)
	if x1 == x2 && y1 == y2 {
		for i := range 8 {
			copy(dst[i*stride:][:8], a[i*as:][:8])
		}
		return
	}
	b, bs := c.fetch(1, ref, x+x2, y-y2)
	for i := range 8 {
		p, q := binary.LittleEndian.Uint64(a[i*as:]), binary.LittleEndian.Uint64(b[i*bs:])
		// Eight means at once, rounded down.
		binary.LittleEndian.PutUint64(dst[i*stride:], p&q+(p^q)>>1&^highs)
	}
}

// fetch returns the samples of a block of another frame, with those at its
// edges repeated outside it.
func (c *planeWork) fetch(i int, ref *plane, x, y int) ([]byte, int) {
	if x >= 0 && y >= 0 && x+8 <= ref.width && y+8 <= ref.height {
		return ref.pix[y*ref.stride+x:], ref.stride
	}
	to := &c.edge[i]
	for row := range 8 {
		from := ref.pix[max(0, min(y+row, ref.height-1))*ref.stride:][:ref.width]
		for column := range 8 {
			to[8*row+column] = from[max(0, min(x+column, ref.width-1))]
		}
	}
	return to[:], 8
}
