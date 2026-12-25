package jbig2

// patternDict decodes a pattern dictionary segment, 6.7 and 7.4.4.
func (d *decoder) patternDict(s *segment) {
	r := &bitReader{b: s.data}
	flags := int(r.bits(8))
	w, h, most := int(r.bits(8)), int(r.bits(8)), r.size()
	if w == 0 || h == 0 || most >= maxSymbols {
		fail("a pattern dictionary is wrong")
	}
	var all *bitmap
	if flags&1 != 0 {
		all = d.allMMR(r, (most+1)*w, h)
	} else {
		tmpl := flags >> 1 & 3
		at := append([][2]int{{-w, 0}}, templates[0].at[1:]...)[:len(templates[tmpl].at)]
		all = d.generic(d.arith(r.rest()), genericContexts(), (most+1)*w, h, tmpl, at, false, nil)
	}
	for i := range most + 1 {
		s.patterns = append(s.patterns, d.cut(all, i*w, w))
	}
	d.drop(all)
}

// halftone decodes a halftone region, 6.6 and 7.4.5.
func (d *decoder) halftone(s *segment, r *bitReader, w, h int) *bitmap {
	flags := int(r.bits(8))
	gw, gh := r.size(), r.size()
	gx, gy := int(int32(r.bits(32))), int(int32(r.bits(32)))
	rx, ry := int(r.bits(16)), int(r.bits(16))
	var patterns []*bitmap
	for _, k := range s.refs {
		if q := d.segments[k]; q != nil && q.patterns != nil {
			patterns = q.patterns
		}
	}
	if len(patterns) == 0 {
		fail("a halftone has no patterns")
	}
	if gw > maxSide || gh > maxSide || int64(gw)*int64(gh) > d.maxPixels {
		tooLarge("a halftone has too many cells")
	}
	d.spend(area(gw, gh))
	b := d.newBitmap(w, h)
	if flags>>7 != 0 {
		b.fill()
	}
	op, tmpl := flags>>4&7, flags>>1&3
	pw, ph := patterns[0].w, patterns[0].h
	place := func(m, n int) (x, y int) {
		far := func(v int64) int { return int(max(-2*maxSide, min(v>>8, 2*maxSide))) }
		return far(int64(gx) + int64(m)*int64(ry) + int64(n)*int64(rx)), far(int64(gy) + int64(m)*int64(rx) - int64(n)*int64(ry))
	}
	var skip *bitmap
	if flags&8 != 0 {
		skip = d.newBitmap(gw, gh)
		for m := range gh {
			for n := range gw {
				if x, y := place(m, n); x+pw <= 0 || x >= w || y+ph <= 0 || y >= h {
					skip.pix[m*gw+n] = 1
				}
			}
		}
	}
	// The gray values, a plane for each bit, the highest first and each
	// changed by the one before, annex C.
	cells := 4 * int64(gw) * int64(gh)
	d.hold(cells)
	values := make([]uint32, gw*gh)
	var a *arithDecoder
	var cx []context
	at := append([][2]int{{3, -1}}, templates[0].at[1:]...)[:len(templates[tmpl].at)]
	if tmpl > 1 {
		at[0][0] = 2
	}
	if flags&1 == 0 {
		a, cx = d.arith(r.rest()), genericContexts()
	}
	for range codeLen(len(patterns)) {
		var plane *bitmap
		if a == nil {
			plane = d.allMMR(r, gw, gh)
		} else {
			plane = d.generic(a, cx, gw, gh, tmpl, at, false, skip)
		}
		for i, v := range plane.pix {
			values[i] = values[i]<<1 | (values[i]&1 ^ uint32(v))
		}
		d.drop(plane)
	}
	for m := range gh {
		for n := range gw {
			x, y := place(m, n)
			d.lay(b, patterns[min(int(values[m*gw+n]), len(patterns)-1)], x, y, op)
		}
	}
	d.drop(skip)
	d.room += cells
	return b
}
