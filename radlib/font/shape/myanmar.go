package shape

// Myanmar shaper, after HarfBuzz's hb-ot-shaper-myanmar.cc. glyphInfo.aux
// holds the Myanmar category, aux2 the position.

var shaperMyanmar = &shaper{
	name:             "myanmar",
	collectFeatures:  collectFeaturesMyanmar,
	setupMasks:       setupMasksMyanmar,
	normPref:         normComposedDiacriticsNoShortCircuit,
	zeroWidthMarks:   zeroMarksByGDEFEarly,
	fallbackPosition: false,
}

// shaperMyanmarZawgyi shapes the Zawgyi encoding (script Qaag) with no
// script-specific processing.
var shaperMyanmarZawgyi = &shaper{
	name:           "myanmar_zawgyi",
	normPref:       normNone,
	zeroWidthMarks: zeroMarksNone,
}

func collectFeaturesMyanmar(pl *planner) {
	mb := &pl.mb
	mb.addGSUBPause(setupSyllablesMyanmar)
	mb.enableFeature(tagOf("locl"), fPerSyllable, 1)
	mb.enableFeature(tagOf("ccmp"), fPerSyllable, 1)
	mb.addGSUBPause(reorderMyanmar)
	for _, t := range []string{"rphf", "pref", "blwf", "pstf"} {
		mb.enableFeature(tagOf(t), fManualZWJ|fPerSyllable, 1)
		mb.addGSUBPause(nil)
	}
	mb.addGSUBPause(clearSyllables)
	for _, t := range []string{"pres", "abvs", "blws", "psts"} {
		mb.enableFeature(tagOf(t), fManualZWJ, 1)
	}
}

const myanmarConsonantFlags = 1<<mcC | 1<<mcCS | 1<<mcRa | 1<<mcIV | 1<<mcGB | 1<<mcDOTTEDCIRCLE

func setupMasksMyanmar(_ *plan, b *buffer, _ *Font) {
	for i := range b.info {
		b.info[i].aux = uint8(indicCategories(rune(b.info[i].cp)))
	}
}

func setupSyllablesMyanmar(_ *plan, _ *Font, b *buffer) bool {
	info := b.info
	if myanmarMachine.run(info, nil, len(info), func(i int) uint8 { return info[i].aux }) {
		b.scratch |= scratchHasBrokenSyllable
	}
	forEachSyllable(b, func(start, end int) { recordCut(b, start, end) })
	return false
}

func reorderConsonantSyllableMyanmar(b *buffer, start, end int) {
	info := b.info
	base := end
	hasReph := false
	limit := start
	if start+3 <= end && info[start].aux == mcRa && info[start+1].aux == mcAs && info[start+2].aux == mcH {
		limit += 3
		base = start
		hasReph = true
	}
	if !hasReph {
		base = limit
	}
	for i := limit; i < end; i++ {
		if isOneOf(&info[i], myanmarConsonantFlags) {
			base = i
			break
		}
	}

	i := start
	if hasReph {
		for ; i < start+3; i++ {
			info[i].aux2 = posAfterMain
		}
	}
	for ; i < base; i++ {
		info[i].aux2 = posPreC
	}
	if i < end {
		info[i].aux2 = posBaseC
		i++
	}
	pos := uint8(posAfterMain)
	for ; i < end; i++ {
		c := info[i].aux
		switch {
		case c == mcMR: // pre-base reordering
			info[i].aux2 = posPreC
		case c == mcVPre: // left matra
			info[i].aux2 = posPreM
		case c == mcVS:
			info[i].aux2 = info[i-1].aux2
		case pos == posAfterMain && c == mcVBlw:
			pos = posBelowC
			info[i].aux2 = pos
		case pos == posBelowC && c == mcA:
			info[i].aux2 = posBeforeSub
		case pos == posBelowC && c == mcVBlw:
			info[i].aux2 = pos
		case pos == posBelowC && c != mcA:
			pos = posAfterSub
			info[i].aux2 = pos
		default:
			info[i].aux2 = pos
		}
	}

	b.sort(start, end, func(a, c *glyphInfo) bool { return a.aux2 < c.aux2 })

	// Flip left-matra sequences.
	firstLeftMatra, lastLeftMatra := end, end
	for i := start; i < end; i++ {
		if info[i].aux2 == posPreM {
			if firstLeftMatra == end {
				firstLeftMatra = i
			}
			lastLeftMatra = i
		}
	}
	if firstLeftMatra < lastLeftMatra {
		b.reverseRange(firstLeftMatra, lastLeftMatra+1)
		i := firstLeftMatra
		for j := i; j <= lastLeftMatra; j++ {
			if info[j].aux == mcVPre {
				b.reverseRange(i, j+1)
				i = j + 1
			}
		}
	}
}

func reorderMyanmar(_ *plan, f *Font, b *buffer) bool {
	ret := insertDottedCircles(f, b, b.scratch&scratchHasBrokenSyllable != 0, myanmarBrokenCluster, mcDOTTEDCIRCLE, -1, -1, -1, -1)
	forEachSyllable(b, func(start, end int) {
		switch b.info[start].syllable & 0x0F {
		case myanmarBrokenCluster, myanmarConsonantSyllable:
			reorderConsonantSyllableMyanmar(b, start, end)
		}
	})
	return ret
}
