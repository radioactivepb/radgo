package shape

// Helpers shared by the syllabic shapers (Indic, Khmer, Myanmar, USE),
// after HarfBuzz's hb-ot-shaper-syllabic.cc.

// Visual positions in a syllable, left to right (ot_position_t). Kept in
// glyphInfo.aux2.
const (
	posStart = iota
	posRaToBecomeReph
	posPreM
	posPreC
	posBaseC
	posAfterMain
	posAboveC
	posBeforeSub
	posBelowC
	posAfterSub
	posBeforePost
	posPostC
	posAfterPost
	posSmvd
	posEnd
)

const maxSyllableLength = 64

// nextSyllable returns the end of the syllable piece starting at start,
// cutting pieces at maxSyllableLength glyphs.
func nextSyllable(b *buffer, start int) int {
	count := start + min(len(b.info)-start, maxSyllableLength)
	syl := b.info[start].syllable
	for start++; start < count && b.info[start].syllable == syl; start++ {
	}
	return start
}

// forEachSyllable calls fn for each syllable piece.
func forEachSyllable(b *buffer, fn func(start, end int)) {
	for start := 0; start < len(b.info); {
		end := nextSyllable(b, start)
		fn(start, end)
		start = end
	}
}

// recordCut records where forEachSyllable cut an overlong syllable, so
// that later walks, after substitutions, see the same pieces.
func recordCut(b *buffer, start, end int) {
	if end-start < maxSyllableLength {
		return
	}
	info := b.info
	count := len(info)
	syl := info[start].syllable
	if end == count || info[end].syllable != syl {
		return
	}
	sylEnd := end
	for sylEnd < count && info[sylEnd].syllable == syl {
		sylEnd++
	}
	b.mergeClusters(start, sylEnd)
	prevSerial := uint8(0)
	if start > 0 {
		prevSerial = info[start-1].syllable >> 4
	}
	lastSerial := syl >> 4
	var serials [2]uint8
	serial := uint8(1)
	for j := range serials {
		for serial == prevSerial || serial == lastSerial {
			serial++
		}
		serials[j] = serial
		serial++
	}
	for j := 0; sylEnd-start > maxSyllableLength; start, j = end, j^1 {
		end = start + maxSyllableLength
		v := serials[j]<<4 | syl&0x0F
		for i := start; i < end; i++ {
			info[i].syllable = v
		}
	}
}

// insertDottedCircles puts a dotted circle at the start of each broken
// syllable (after a repha, or a Ra+Halant written reph), giving it the
// shaper's category and position. Categories of -1 are unused.
func insertDottedCircles(f *Font, b *buffer, broken bool, brokenType uint8, dcCategory uint8,
	rephaCategory, dcPosition, raCategory, halantCategory int) bool {
	if b.noDotted || !broken {
		return false
	}
	g, ok := f.nominalGlyph(0x25CC)
	if !ok {
		return false
	}
	var dc glyphInfo
	dc.cp = g
	dc.aux = dcCategory
	if dcPosition != -1 {
		dc.aux2 = uint8(dcPosition)
	}
	b.clearOutput()
	b.idx = 0
	lastSyllable := uint8(0)
	for b.idx < len(b.info) && b.successful {
		syl := b.cur().syllable
		if lastSyllable != syl && syl&0x0F == brokenType {
			lastSyllable = syl
			gi := dc
			gi.cluster = b.cur().cluster
			gi.mask = b.cur().mask
			gi.syllable = syl
			if rephaCategory != -1 {
				for b.idx < len(b.info) && b.successful && lastSyllable == b.cur().syllable &&
					int(b.cur().aux) == rephaCategory {
					b.nextGlyph()
				}
			}
			if raCategory != -1 && b.idx+1 < len(b.info) && b.successful &&
				int(b.cur().aux) == raCategory && lastSyllable == b.info[b.idx+1].syllable &&
				int(b.info[b.idx+1].aux) == halantCategory {
				b.nextGlyph()
				b.nextGlyph()
			}
			b.outputInfo(gi)
		} else {
			b.nextGlyph()
		}
	}
	b.sync()
	return true
}

// clearSyllables is the pause after which syllables are no longer needed.
func clearSyllables(*plan, *Font, *buffer) bool { return false }
