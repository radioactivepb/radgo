package shape

// Fallback positioning, after HarfBuzz's hb-ot-shape-fallback.cc.

// Unicode combining classes used for fallback mark placement.
const (
	cccAttachedBelowLeft  = 200
	cccAttachedBelow      = 202
	cccAttachedAbove      = 214
	cccAttachedAboveRight = 216
	cccBelowLeft          = 218
	cccBelow              = 220
	cccBelowRight         = 222
	cccLeft               = 224
	cccRight              = 226
	cccAboveLeft          = 228
	cccAbove              = 230
	cccAboveRight         = 232
	cccDoubleBelow        = 233
	cccDoubleAbove        = 234
)

func recategorizeCCC(u rune, klass uint8) uint8 {
	if klass >= 200 {
		return klass
	}
	if u&^0xFF == 0x0E00 {
		if klass == 0 {
			switch u {
			case 0x0E31, 0x0E34, 0x0E35, 0x0E36, 0x0E37, 0x0E47, 0x0E4C, 0x0E4D, 0x0E4E:
				klass = cccAboveRight
			case 0x0EB1, 0x0EB4, 0x0EB5, 0x0EB6, 0x0EB7, 0x0EBB, 0x0ECC, 0x0ECD:
				klass = cccAbove
			case 0x0EBC:
				klass = cccBelow
			}
		} else if u == 0x0E3A {
			klass = cccBelowRight
		}
	}
	switch klass {
	case 22, 15, 16, 17, 23, 18, 19, 20, 21, 24, 25: // Hebrew points below, meteg
		return cccBelow
	case 13: // rafe
		return cccAttachedAbove
	case 10: // shin dot
		return cccAboveRight
	case 11, 14: // sin dot, holam
		return cccAboveLeft
	case 26: // point varika
		return cccAbove
	case 12: // dagesh
	case 28, 29, 31, 32, 27, 34, 35, 36: // Arabic and Syriac above
		return cccAbove
	case 30, 33: // kasratan, kasra
		return cccBelow
	case 3: // Thai sara u / uu
		return cccBelowRight
	case 107: // Thai mai
		return cccAboveRight
	case 118: // Lao u / uu
		return cccBelow
	case 122: // Lao mai
		return cccAbove
	case 129: // Tibetan aa
		return cccBelow
	case 132: // Tibetan i
		return cccAbove
	case 131: // Tibetan u
		return cccBelow
	}
	return klass
}

func recategorizeMarks(b *buffer) {
	for i := range b.info {
		gi := &b.info[i]
		if gi.genCat() == gcNonSpacingMark {
			gi.setModifiedCCC(recategorizeCCC(rune(gi.cp), gi.modifiedCCC()))
		}
	}
}

func zeroMarkAdvances(b *buffer, start, end int, adjust bool) {
	for i := start; i < end; i++ {
		if b.info[i].genCat() != gcNonSpacingMark {
			continue
		}
		p := &b.pos[i]
		if adjust {
			p.xOff = satSub(p.xOff, p.xAdv)
			p.yOff = satSub(p.yOff, p.yAdv)
		}
		p.xAdv, p.yAdv = 0, 0
	}
}

func positionMark(f *Font, b *buffer, base *extents, i int, ccc uint8) {
	mark, ok := f.extents(b.info[i].cp)
	if !ok {
		return
	}
	yGap := f.upem / 16
	p := &b.pos[i]
	p.xOff, p.yOff = 0, 0

	switch ccc {
	case cccDoubleBelow, cccDoubleAbove:
		if b.dir == LTR {
			p.xOff = clamp32(int64(base.xBearing) + int64(base.width) - int64(mark.width/2) - int64(mark.xBearing))
			break
		} else if b.dir == RTL {
			p.xOff = clamp32(int64(base.xBearing) - int64(mark.width/2) - int64(mark.xBearing))
			break
		}
		fallthrough
	default:
		p.xOff = clamp32(int64(base.xBearing) + (int64(base.width)-int64(mark.width))/2 - int64(mark.xBearing))
	case cccAttachedBelowLeft, cccBelowLeft, cccAboveLeft:
		p.xOff = satSub(base.xBearing, mark.xBearing)
	case cccAttachedAboveRight, cccBelowRight, cccAboveRight:
		p.xOff = clamp32(int64(base.xBearing) + int64(base.width) - int64(mark.width) - int64(mark.xBearing))
	}

	switch ccc {
	case cccDoubleBelow, cccBelowLeft, cccBelow, cccBelowRight, cccAttachedBelowLeft, cccAttachedBelow:
		if ccc != cccAttachedBelowLeft && ccc != cccAttachedBelow {
			base.height = satSub(base.height, yGap)
		}
		p.yOff = clamp32(int64(base.yBearing) + int64(base.height) - int64(mark.yBearing))
		if (yGap > 0) == (p.yOff > 0) {
			base.height = satSub(base.height, p.yOff)
			p.yOff = 0
		}
		base.height = satAdd(base.height, mark.height)
	case cccDoubleAbove, cccAboveLeft, cccAbove, cccAboveRight, cccAttachedAbove, cccAttachedAboveRight:
		if ccc != cccAttachedAbove && ccc != cccAttachedAboveRight {
			base.yBearing = satAdd(base.yBearing, yGap)
			base.height = satSub(base.height, yGap)
		}
		p.yOff = clamp32(int64(base.yBearing) - int64(mark.yBearing) - int64(mark.height))
		if (yGap > 0) != (p.yOff > 0) {
			corr := -(p.yOff / 2)
			base.yBearing = satAdd(base.yBearing, corr)
			base.height = satSub(base.height, corr)
			p.yOff = satAdd(p.yOff, corr)
		}
		base.yBearing = satSub(base.yBearing, mark.height)
		base.height = satAdd(base.height, mark.height)
	}
}

func positionAroundBase(p *plan, f *Font, b *buffer, base, end int, adjust bool) {
	var horizDir Direction
	baseExt, ok := f.extents(b.info[base].cp)
	if !ok {
		zeroMarkAdvances(b, base+1, end, adjust)
		return
	}
	baseExt.yBearing = satAdd(baseExt.yBearing, b.pos[base].yOff)
	baseExt.xBearing = b.pos[base].xOff
	baseExt.width = f.hAdvance(b.info[base].cp)

	ligID := b.info[base].ligID()
	numComps := int64(b.info[base].ligNumComps())

	var xOff, yOff int32
	if b.dir.IsForward() {
		xOff = satSub(0, b.pos[base].xAdv)
		yOff = satSub(0, b.pos[base].yAdv)
	}
	compExt := baseExt
	lastComp := int64(-1)
	lastCCC := uint8(255)
	clusterExt := baseExt
	for i := base + 1; i < end; i++ {
		gi := &b.info[i]
		if gi.modifiedCCC() != 0 {
			if numComps > 1 {
				thisID := gi.ligID()
				thisComp := int64(gi.ligComp()) - 1
				if ligID == 0 || ligID != thisID || thisComp >= numComps {
					thisComp = numComps - 1
				}
				if lastComp != thisComp {
					lastComp = thisComp
					lastCCC = 255
					compExt = baseExt
					if horizDir == 0 {
						if p.props.dir.IsHorizontal() {
							horizDir = p.props.dir
						} else {
							horizDir = horizontalDirection(p.props.script)
						}
					}
					if horizDir == LTR {
						compExt.xBearing = clamp32(int64(compExt.xBearing) + thisComp*int64(compExt.width)/numComps)
					} else {
						compExt.xBearing = clamp32(int64(compExt.xBearing) + (numComps-1-thisComp)*int64(compExt.width)/numComps)
					}
					compExt.width = int32(int64(compExt.width) / numComps)
				}
			}
			ccc := gi.modifiedCCC()
			if lastCCC != ccc {
				lastCCC = ccc
				clusterExt = compExt
			}
			positionMark(f, b, &clusterExt, i, ccc)
			pp := &b.pos[i]
			pp.xAdv, pp.yAdv = 0, 0
			pp.xOff = satAdd(pp.xOff, xOff)
			pp.yOff = satAdd(pp.yOff, yOff)
		} else if b.dir.IsForward() {
			xOff = satSub(xOff, b.pos[i].xAdv)
			yOff = satSub(yOff, b.pos[i].yAdv)
		} else {
			xOff = satAdd(xOff, b.pos[i].xAdv)
			yOff = satAdd(yOff, b.pos[i].yAdv)
		}
	}
}

func positionCluster(p *plan, f *Font, b *buffer, start, end int, adjust bool) {
	if end-start < 2 {
		return
	}
	info := b.info
	for i := start; i < end; i++ {
		if info[i].isUnicodeMark() {
			continue
		}
		j := i + 1
		for ; j < end; j++ {
			if info[j].isHidden() || info[j].isDefaultIgnorable() {
				continue
			}
			if !info[j].isUnicodeMark() {
				break
			}
		}
		positionAroundBase(p, f, b, i, j, adjust)
		i = j - 1
	}
}

func fallbackMarkPosition(p *plan, f *Font, b *buffer, adjust bool) {
	start := 0
	info := b.info
	for i := 1; i < len(info); i++ {
		if !info[i].isUnicodeMark() && !info[i].isHidden() && !info[i].isDefaultIgnorable() {
			positionCluster(p, f, b, start, i, adjust)
			start = i
		}
	}
	positionCluster(p, f, b, start, len(info), adjust)
}

// fallbackSpaces sets the advances of spaces that were mapped to the
// ASCII space glyph.
func fallbackSpaces(f *Font, b *buffer) {
	horizontal := b.dir.IsHorizontal()
	for i := range b.info {
		gi := &b.info[i]
		if !gi.isUnicodeSpace() || gi.ligated() {
			continue
		}
		p := &b.pos[i]
		if b.invisible != 0 && gi.cp == b.invisible {
			if horizontal {
				p.xAdv = f.upem / 4
			} else {
				p.yAdv = -f.upem / 4
			}
		}
		adv := func(g uint32) {
			if horizontal {
				p.xAdv = f.hAdvance(g)
			} else {
				p.yAdv = f.vAdvance(g)
			}
		}
		switch st := gi.spaceFallbackType(); st {
		case spaceEM, spaceEM2, spaceEM3, spaceEM4, spaceEM5, spaceEM6, spaceEM16:
			n := int64(st)
			if horizontal {
				p.xAdv = int32((int64(f.upem) + n/2) / n)
			} else {
				p.yAdv = -int32((int64(f.upem) + n/2) / n)
			}
		case space4EM18:
			if horizontal {
				p.xAdv = int32(int64(f.upem) * 4 / 18)
			} else {
				p.yAdv = -int32(int64(f.upem) * 4 / 18)
			}
		case spaceFigure:
			for u := '0'; u <= '9'; u++ {
				if g, ok := f.nominalGlyph(u); ok {
					adv(g)
					break
				}
			}
		case spacePunctuation:
			if g, ok := f.nominalGlyph('.'); ok {
				adv(g)
			} else if g, ok := f.nominalGlyph(','); ok {
				adv(g)
			}
		case spaceNarrow:
			if horizontal {
				p.xAdv /= 2
			} else {
				p.yAdv /= 2
			}
		}
	}
}
