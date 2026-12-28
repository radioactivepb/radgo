package vp9

// Motion vector prediction (6.5).

func (m mv) neg() mv { return mv{-m.row, -m.col} }

func useMvHp(m mv) bool { return abs(int(m.row))>>3 < 8 && abs(int(m.col))>>3 < 8 }

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// addMv is add_mv_ref_list. It reports whether the list is full.
func (t *tileReader) addMv(m mv) bool {
	switch {
	case t.refCount == 0:
		t.refList[0] = m
		t.refCount = 1
	case m != t.refList[0]:
		t.refList[1] = m
		t.refCount = 2
		return true
	}
	return false
}

// findMvRefs is find_mv_refs. It leaves the candidates in refList and the
// context of inter_mode in foundContext.
func (t *tileReader) findMvRefs(ref int8, block int) {
	t.refCount = 0
	t.refList = [2]mv{}
	t.searchMvRefs(ref, block)
	for i := range t.refList {
		t.refList[i] = t.clampMv(t.refList[i], mvBorder)
	}
}

const (
	mvBorder     = 128           // MV_BORDER
	bestMvBorder = (160 - 4) * 8 // (BORDERINPIXELS - INTERP_EXTEND) << 3
)

func (t *tileReader) searchMvRefs(ref int8, block int) {
	var around [8]*modeInfo // those that are there
	n := 0
	counter := 0
	full := false
	for i, off := range &mvRefBlocks[t.size] {
		r, c := t.miRow+int(off[0]), t.miCol+int(off[1])
		if r < 0 || r >= t.miRows || c < t.miColStart || c >= t.miColEnd {
			continue
		}
		at := r*t.miCols + c
		m := &t.mis[at]
		if i >= 2 {
			if full {
				break
			}
			around[n] = m
			n++
			if m.ref[0] == ref {
				full = t.addMv(m.mv[0])
			} else if m.ref[1] == ref {
				full = t.addMv(m.mv[1])
			}
			continue
		}
		around[n] = m
		n++
		counter += int(mode2Counter[m.mode])
		for j := range 2 {
			if m.ref[j] != ref || full {
				continue
			}
			v := m.mv[j]
			if block >= 0 && m.size < block8x8 {
				// get_sub_block_mv: the block next to this one.
				if off[1] == 0 {
					if block&1 == 0 {
						v = t.sub8x8[at][j][1]
					}
				} else if block < 2 {
					v = t.sub8x8[at][j][0]
				}
			}
			full = t.addMv(v)
			break
		}
	}
	t.foundContext = int(counterToContext[counter])
	if full {
		return
	}
	var prev *modeInfo
	if t.prevModes != nil {
		prev = &t.prevModes[t.miRow*t.miCols+t.miCol]
		if prev.ref[0] == ref {
			full = t.addMv(prev.mv[0])
		} else if prev.ref[1] == ref {
			full = t.addMv(prev.mv[1])
		}
		if full {
			return
		}
	}
	for _, m := range around[:n] {
		if t.addOtherRef(&m.ref, &m.mv, ref) {
			return
		}
	}
	if prev != nil {
		t.addOtherRef(&prev.ref, &prev.mv, ref)
	}
}

// addOtherRef is if_diff_ref_frame_add_mv.
func (t *tileReader) addOtherRef(refs *[2]int8, mvs *[2]mv, ref int8) bool {
	if refs[0] > intraFrame && refs[0] != ref && t.addMv(t.scaleMv(mvs[0], refs[0], ref)) {
		return true
	}
	return refs[1] > intraFrame && refs[1] != ref && mvs[0] != mvs[1] && t.addMv(t.scaleMv(mvs[1], refs[1], ref))
}

func (t *tileReader) scaleMv(m mv, from, to int8) mv {
	if t.signBias(from) != t.signBias(to) {
		return m.neg()
	}
	return m
}

func (t *tileReader) clampMv(m mv, border int) mv {
	top := -(t.miRow * 64) - border
	bottom := (t.miRows-t.height8-t.miRow)*64 + border
	left := -(t.miCol * 64) - border
	right := (t.miCols-t.width8-t.miCol)*64 + border
	return mv{int16(min(max(int(m.row), top), bottom)), int16(min(max(int(m.col), left), right))}
}

// findBestRefMvs is find_best_ref_mvs.
func (t *tileReader) findBestRefMvs(list int) {
	for i, m := range t.refList {
		if !t.hdr.AllowHighPrecisionMV || !useMvHp(m) {
			m.row = evenMv(m.row)
			m.col = evenMv(m.col)
		}
		t.refList[i] = t.clampMv(m, bestMvBorder)
	}
	t.nearest[list], t.near[list], t.best[list] = t.refList[0], t.refList[1], t.refList[0]
}

// evenMv makes an odd component even, towards zero.
func evenMv(v int16) int16 {
	if v&1 != 0 {
		if v > 0 {
			return v - 1
		}
		return v + 1
	}
	return v
}

// appendSub8x8Mvs is append_sub8x8_mvs.
func (t *tileReader) appendSub8x8Mvs(block, list int) {
	t.findMvRefs(t.blk.ref[list], block)
	own := &t.subMvs[list]
	var found [2]mv
	n := 0
	switch block {
	case 0:
		t.nearest[list], t.near[list] = t.refList[0], t.refList[1]
		return
	case 1, 2:
		found[0], n = own[0], 1
	default:
		found[0], n = own[2], 1
		for i := 1; i >= 0 && n < 2; i-- {
			if own[i] != found[0] {
				found[1], n = own[i], 2
			}
		}
	}
	for i := 0; i < 2 && n < 2; i++ {
		if t.refList[i] != found[0] {
			found[1], n = t.refList[i], 2
		}
	}
	t.nearest[list], t.near[list] = found[0], found[1]
}
