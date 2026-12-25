package jbig2

// symbolDict decodes a symbol dictionary segment, 6.5 and 7.4.2.
func (d *decoder) symbolDict(s *segment) {
	r := &bitReader{b: s.data}
	flags := int(r.bits(16))
	huff, agg := flags&1 != 0, flags&2 != 0
	tmpl, rtmpl := flags>>10&3, flags>>12&1
	var at, rat [][2]int
	if !huff {
		at = readAT(r, len(templates[tmpl].at))
	}
	if agg && rtmpl == 0 {
		rat = readRefineAT(r)
	}
	numExported, numNew := r.size(), r.size()
	symbols := d.symbolsOf(s)
	numIn := len(symbols)
	if numNew > maxSymbols || numIn > maxSymbols {
		tooLarge("too many symbols")
	}
	if numExported > numIn+numNew {
		fail("too many symbols are exported")
	}

	var tabDH, tabDW, tabSize, tabAgg *huffTable
	if huff {
		tables := d.tablesOf(s)
		tabDH = tables.pick(flags>>2&3, 4, 5)
		tabDW = tables.pick(flags>>4&3, 2, 3)
		tabSize = tables.pick((flags>>6&1)*3, 1)
		tabAgg = tables.pick((flags>>7&1)*3, 1)
	}
	var a *arithDecoder
	var cx []context
	var dh, dw, ai, ex intContext
	n := codeLen(numIn + numNew)
	var tcx *textContexts
	if huff {
		n = max(n, 1)
		if agg {
			tcx = newTextContexts(0)
		}
	} else {
		a, cx = newArith(r.rest()), genericContexts()
		if agg {
			tcx = newTextContexts(n)
		}
		if flags&(1<<8) != 0 { // goes on with those of the last dictionary
			if from := d.lastDict(s); from != nil && from.generic != nil {
				cx = append(cx[:0], from.generic...)
				if agg && from.refine != nil {
					tcx.refine = append(tcx.refine[:0], from.refine...)
				}
			}
		}
	}
	integer := func(cx *intContext, h *huffTable) (int, bool) {
		t := textRegion{a: a}
		if huff {
			t.huff = r
		}
		return t.integer(cx, h)
	}

	height := 0
	for len(symbols) < numIn+numNew {
		d.spend(64)
		v, ok := integer(&dh, tabDH)
		if height += v; !ok || height < 0 || height > maxSide {
			fail("a symbol has no height")
		}
		width, total, start := 0, 0, len(symbols)
		var widths []int
		for {
			d.spend(64)
			v, ok := integer(&dw, tabDW)
			if !ok {
				break
			}
			if len(symbols)+len(widths) >= numIn+numNew {
				fail("too many symbols")
			}
			if width += v; width < 0 || width > maxSide || total > maxSide {
				fail("a symbol has no width")
			}
			total += width
			switch {
			case agg:
				symbols = append(symbols, d.aggregate(symbols, a, r, huff, tabAgg, &ai, tcx, n, width, height, rtmpl, rat))
			case huff:
				widths = append(widths, width)
			default:
				symbols = append(symbols, d.generic(a, cx, width, height, tmpl, at, false, nil))
			}
		}
		if len(widths) == 0 {
			for _, b := range symbols[start:] {
				d.keep(b)
			}
			continue
		}
		// The symbols of this height, side by side.
		size, _ := tabSize.integer(r)
		var row *bitmap
		if size == 0 {
			r.align()
			row = d.newBitmap(total, height)
			for y := range height {
				for x := range total {
					row.pix[y*total+x] = uint8(r.bits(1))
				}
				r.align()
			}
		} else {
			row = d.mmr(&bitReader{b: r.take(int(size))}, total, height)
		}
		x := 0
		for _, w := range widths {
			symbols = append(symbols, d.cut(row, x, w))
			d.keep(symbols[len(symbols)-1])
			x += w
		}
	}

	// Which of them are exported, in runs of no and yes.
	out, export, i := make([]*bitmap, 0, numExported), false, 0
	for zeros := 0; i < len(symbols); export = !export {
		v, ok := integer(&ex, standard(1))
		if !ok || v < 0 || v > len(symbols)-i {
			fail("the list of symbols is damaged")
		}
		if zeros++; v > 0 {
			zeros = 0
		} else if zeros > 4 {
			fail("the list of symbols is damaged")
		}
		if export {
			out = append(out, symbols[i:i+v]...)
		}
		i += v
	}
	d.hold(8 * int64(cap(out)))
	s.symbols = out
	if flags&(1<<9) != 0 {
		s.generic = cx
		d.hold(int64(len(cx)))
		if tcx != nil {
			s.refine = tcx.refine
			d.hold(int64(len(tcx.refine)))
		}
	}
}

// aggregate decodes a symbol that is made of others, 6.5.8.2.
func (d *decoder) aggregate(symbols []*bitmap, a *arithDecoder, r *bitReader, huff bool, tab *huffTable, cx *intContext, tcx *textContexts, n, w, h, tmpl int, at [][2]int) *bitmap {
	t := &textRegion{refine: true, w: w, h: h, symbols: symbols, codeLen: n, corner: 1, template: tmpl, at: at, a: a, cx: tcx}
	if huff {
		t.huff = r
		t.tab = textTables{fs: standard(6), ds: standard(8), dt: standard(11), rdw: standard(15), rdh: standard(15),
			rdx: standard(15), rdy: standard(15), rsize: standard(1)}
	}
	if t.instances = t.must(cx, tab); t.instances != 1 {
		return d.text(t)
	}
	// One symbol, refined.
	id := 0
	if huff {
		id = int(r.bits(n))
	} else {
		id = a.id(tcx.id, n)
	}
	if id >= len(symbols) {
		fail("no such symbol")
	}
	dx, dy := t.must(&tcx.rdx, t.tab.rdx), t.must(&tcx.rdy, t.tab.rdy)
	if huff {
		a = newArith(r.take(t.must(nil, t.tab.rsize)))
	}
	return d.refine(a, tcx.refine, w, h, tmpl, symbols[id], dx, dy, at, false)
}
