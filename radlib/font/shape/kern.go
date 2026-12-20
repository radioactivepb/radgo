package shape

// The legacy kern table (Microsoft version 0 and Apple version 1), applied
// when GPOS has no kerning, after HarfBuzz's hb-ot-kern-table.hh and
// hb-kern.hh. Formats 0 and 2 are supported; the format 1 state machine
// and format 3 are skipped.

type kernSubtable struct {
	st         data // whole subtable, header included
	headerLen  int
	format     uint8
	horizontal bool
	cross      bool
	variation  bool
}

func kernSubtables(k data) []kernSubtable {
	var out []kernSubtable
	switch {
	case len(k) >= 4 && k.u16(0) == 0:
		off := 4
		n := int(k.u16(2))
		for i := 0; i < n && off+6 <= len(k); i++ {
			length := int(k.u16(off + 2))
			end := off + length
			if i == n-1 || end > len(k) {
				end = len(k) // HarfBuzz ignores the last length: some fonts overflow 16 bits
			}
			if length < 6 && i != n-1 {
				break
			}
			cov := k.u8(off + 5)
			out = append(out, kernSubtable{st: k[off:end], headerLen: 6, format: k.u8(off + 4),
				horizontal: cov&1 != 0, cross: cov&4 != 0})
			off = end
		}
	case len(k) >= 8 && k.u32(0) == 0x00010000:
		off := 8
		n := int64(k.u32(4)) // int64: 2^31 tables is not negative on 32-bit
		for i := 0; int64(i) < n && off+8 <= len(k); i++ {
			length := int(k.u32(off))
			if length < 8 || length > len(k)-off {
				break
			}
			cov := k.u8(off + 4)
			out = append(out, kernSubtable{st: k[off : off+length], headerLen: 8, format: k.u8(off + 5),
				horizontal: cov&0x80 == 0, cross: cov&0x40 != 0, variation: cov&0x20 != 0})
			off += length
		}
	}
	return out
}

// kernInfo reports whether the font has a kern table, whether it uses
// the state machine format, and whether it has cross-stream kerning.
func kernInfo(k data) (has, machine, cross bool) {
	for _, st := range kernSubtables(k) {
		has = true
		machine = machine || st.format == 1
		cross = cross || st.cross
	}
	return
}

func (s *kernSubtable) kerning(left, right uint32) int32 {
	body := s.st[s.headerLen:]
	switch s.format {
	case 0:
		key := left<<16 | right
		n := int(body.u16(0))
		lo, hi := 0, n
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			v := body.u32(8 + 6*m)
			switch {
			case key < v:
				hi = m
			case key > v:
				lo = m + 1
			default:
				return int32(body.i16(8 + 6*m + 4))
			}
		}
	case 2:
		lc := kernClass(s.st.from(int(body.u16(2))), left)
		rc := kernClass(s.st.from(int(body.u16(4))), right)
		arr := int(body.u16(6))
		off := lc + rc
		idx := 0
		if off >= arr {
			idx = (off - arr) / 2
		}
		return int32(s.st.i16(arr + 2*idx))
	}
	return 0
}

func kernClass(ct data, g uint32) int {
	first := uint32(ct.u16(0))
	n := uint32(ct.u16(2))
	if g-first < n {
		return int(ct.u16(4 + 2*int(g-first)))
	}
	return 0
}

// applyKern applies the kern table (hb_ot_layout_kern).
func applyKern(p *plan, f *Font, b *buffer) {
	horizontal := b.dir.IsHorizontal()
	reversed := false
	for _, st := range kernSubtables(f.kern) {
		if p.applyGPOS && (st.format == 1 || st.cross) {
			continue
		}
		if st.variation || st.horizontal != horizontal || st.cross {
			continue
		}
		if st.format != 0 && st.format != 2 {
			continue
		}
		if st.format == 2 && !p.requestedKerning {
			continue
		}
		if b.dir.IsBackward() != reversed {
			b.reverse()
			reversed = !reversed
		}
		kernMachine(f, b, p.kernMask, st.kerning)
	}
	if reversed {
		b.reverse()
	}
}

// kernMachine is HarfBuzz's hb_kern_machine_t for in-stream kerning.
func kernMachine(f *Font, b *buffer, kernMask uint32, get func(a, c uint32) int32) {
	c := newApplyCtx(1, f, b)
	c.setLookupMask(kernMask)
	c.setLookupProps(lookupIgnoreMarks)
	horizontal := b.dir.IsHorizontal()
	info, pos := b.info, b.pos
	n := len(info)
	for idx := 0; idx < n; {
		if info[idx].mask&kernMask == 0 {
			idx++
			continue
		}
		i, j := idx, idx+1
		if j == n || info[j].mask&kernMask == 0 || info[j].isMark() || info[j].isDefaultIgnorable() {
			s := c.newSkippy(false)
			s.reset(i)
			if !s.next(0) {
				idx = s.unsafeTo
				continue
			}
			j = s.idx
		}
		if k := get(info[i].cp, info[j].cp); k != 0 {
			k1 := k >> 1
			k2 := k - k1
			if horizontal {
				pos[i].xAdv = satAdd(pos[i].xAdv, k1)
				pos[j].xAdv = satAdd(pos[j].xAdv, k2)
				pos[j].xOff = satAdd(pos[j].xOff, k2)
			} else {
				pos[i].yAdv = satSub(pos[i].yAdv, k1)
				pos[j].yAdv = satSub(pos[j].yAdv, k2)
				pos[j].yOff = satSub(pos[j].yOff, k2)
			}
		}
		idx = j
	}
}
