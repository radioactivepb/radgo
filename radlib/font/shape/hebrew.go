package shape

// Hebrew shaper, after HarfBuzz's hb-ot-shaper-hebrew.cc.

var shaperHebrew = &shaper{
	name:             "hebrew",
	compose:          composeHebrew,
	reorderMarks:     reorderMarksHebrew,
	gposTag:          tagOf("hebr"),
	normPref:         normAuto,
	zeroWidthMarks:   zeroMarksByGDEFLate,
	fallbackPosition: true,
}

// hebrewDageshForms are the presentation forms with dagesh for
// U+05D0..U+05EA; zero means none is encoded.
var hebrewDageshForms = [...]rune{
	0xFB30, 0xFB31, 0xFB32, 0xFB33, 0xFB34, 0xFB35, 0xFB36, 0,
	0xFB38, 0xFB39, 0xFB3A, 0xFB3B, 0xFB3C, 0, 0xFB3E, 0,
	0xFB40, 0xFB41, 0, 0xFB43, 0xFB44, 0, 0xFB46, 0xFB47,
	0xFB48, 0xFB49, 0xFB4A,
}

// composeHebrew composes the presentation forms that Unicode excludes from
// composition, for old fonts without GPOS mark positioning.
func composeHebrew(c *normCtx, a, b rune) (rune, bool) {
	if ab, ok := compose(a, b); ok {
		return ab, true
	}
	if c.plan == nil || c.plan.hasGPOSMark {
		return 0, false
	}
	switch b {
	case 0x05B4: // hiriq
		if a == 0x05D9 {
			return 0xFB1D, true
		}
	case 0x05B7: // patah
		switch a {
		case 0x05F2:
			return 0xFB1F, true
		case 0x05D0:
			return 0xFB2E, true
		}
	case 0x05B8: // qamats
		if a == 0x05D0 {
			return 0xFB2F, true
		}
	case 0x05B9: // holam
		if a == 0x05D5 {
			return 0xFB4B, true
		}
	case 0x05BC: // dagesh
		switch {
		case a >= 0x05D0 && a <= 0x05EA:
			ab := hebrewDageshForms[a-0x05D0]
			return ab, ab != 0
		case a == 0xFB2A:
			return 0xFB2C, true
		case a == 0xFB2B:
			return 0xFB2D, true
		}
	case 0x05BF: // rafe
		switch a {
		case 0x05D1:
			return 0xFB4C, true
		case 0x05DB:
			return 0xFB4D, true
		case 0x05E4:
			return 0xFB4E, true
		}
	case 0x05C1: // shin dot
		switch a {
		case 0x05E9:
			return 0xFB2A, true
		case 0xFB49:
			return 0xFB2C, true
		}
	case 0x05C2: // sin dot
		switch a {
		case 0x05E9:
			return 0xFB2B, true
		case 0xFB49:
			return 0xFB2D, true
		}
	}
	return 0, false
}

// reorderMarksHebrew puts meteg or a below mark before sheva or hiriq when
// they follow patah or qamats.
func reorderMarksHebrew(_ *plan, b *buffer, start, end int) {
	info := b.info
	for i := start + 2; i < end; i++ {
		c0 := info[i-2].modifiedCCC()
		c1 := info[i-1].modifiedCCC()
		c2 := info[i].modifiedCCC()
		if (c0 == 20 || c0 == 21) && // patah, qamats
			(c1 == 22 || c1 == 23) && // sheva, hiriq
			(c2 == 25 || c2 == cccBelow) { // meteg, below
			b.mergeClusters(i-1, i+1)
			info[i-1], info[i] = info[i], info[i-1]
			break
		}
	}
}
