package shape

// Hangul shaper, after HarfBuzz's hb-ot-shaper-hangul.cc: compose whole
// syllables when the font can, otherwise decompose and apply the jamo
// features, and move tone marks before their syllable.

var shaperHangul = &shaper{
	name:             "hangul",
	collectFeatures:  collectFeaturesHangul,
	overrideFeatures: func(pl *planner) { pl.mb.add("calt") },
	dataCreate:       dataCreateHangul,
	preprocessText:   preprocessTextHangul,
	setupMasks:       setupMasksHangul,
	normPref:         normNone,
	zeroWidthMarks:   zeroMarksNone,
	fallbackPosition: true,
}

const (
	hangulNone = iota
	hangulLJMO
	hangulVJMO
	hangulTJMO
)

var hangulFeatures = [...]string{hangulLJMO: "ljmo", hangulVJMO: "vjmo", hangulTJMO: "tjmo"}

func collectFeaturesHangul(pl *planner) {
	for _, f := range hangulFeatures[hangulLJMO:] {
		pl.mb.add(f)
	}
}

type hangulPlan struct {
	masks [4]uint32
	calt  uint32
}

func dataCreateHangul(p *plan) any {
	hp := &hangulPlan{calt: p.m.get1Mask(tagOf("calt"))}
	for i := hangulLJMO; i <= hangulTJMO; i++ {
		hp.masks[i] = p.m.get1Mask(tagOf(hangulFeatures[i]))
	}
	return hp
}

func hangulCombiningL(u uint32) bool { return u >= hangulLBase && u < hangulLBase+hangulLCount }
func hangulCombiningV(u uint32) bool { return u >= hangulVBase && u < hangulVBase+hangulVCount }
func hangulCombiningT(u uint32) bool { return u > hangulTBase && u < hangulTBase+hangulTCount }
func hangulCombinedS(u uint32) bool  { return u >= hangulSBase && u < hangulSBase+hangulSCount }
func hangulIsL(u uint32) bool        { return u >= 0x1100 && u <= 0x115F || u >= 0xA960 && u <= 0xA97C }
func hangulIsV(u uint32) bool        { return u >= 0x1160 && u <= 0x11A7 || u >= 0xD7B0 && u <= 0xD7C6 }
func hangulIsT(u uint32) bool        { return u >= 0x11A8 && u <= 0x11FF || u >= 0xD7CB && u <= 0xD7FB }
func hangulIsTone(u uint32) bool     { return u == 0x302E || u == 0x302F }

func zeroWidthChar(f *Font, u uint32) bool {
	g, ok := f.nominalGlyph(rune(u))
	return ok && f.hAdvance(g) == 0
}

func preprocessTextHangul(_ *plan, b *buffer, f *Font) {
	b.clearOutput()
	start, end := 0, 0 // most recent syllable; valid only if start < end
	count := len(b.info)
	for b.idx = 0; b.idx < count && b.successful; {
		u := b.cur().cp
		if hangulIsTone(u) {
			if start < end && end == len(b.out) {
				// Tone mark after a valid syllable: move it in front unless
				// it is zero width.
				b.nextGlyph()
				if !zeroWidthChar(f, u) {
					b.mergeOutClusters(start, end+1)
					tone := b.out[end]
					copy(b.out[start+1:end+1], b.out[start:end])
					b.out[start] = tone
				}
			} else if !b.noDotted && f.hasGlyph(0x25CC) {
				chars := []uint32{u, 0x25CC}
				if zeroWidthChar(f, u) {
					chars = []uint32{0x25CC, u}
				}
				b.replaceGlyphs(1, chars)
				dc := len(b.out) - 1
				if chars[0] == 0x25CC {
					dc--
				}
				b.setUnicodeProps(&b.out[dc])
			} else {
				b.nextGlyph()
			}
			start, end = len(b.out), len(b.out)
			continue
		}

		start = len(b.out)
		if hangulIsL(u) && b.idx+1 < count {
			l, v := u, b.info[b.idx+1].cp
			if hangulIsV(v) {
				var t, tindex uint32
				if b.idx+2 < count {
					t = b.info[b.idx+2].cp
					if hangulIsT(t) {
						tindex = t - hangulTBase
					} else {
						t = 0
					}
				}
				if hangulCombiningL(l) && hangulCombiningV(v) && (t == 0 || hangulCombiningT(t)) {
					s := hangulSBase + (l-hangulLBase)*hangulNCount + (v-hangulVBase)*hangulTCount + tindex
					if f.hasGlyph(rune(s)) {
						n := 2
						if t != 0 {
							n = 3
						}
						b.replaceGlyphs(n, []uint32{s})
						end = start + 1
						continue
					}
				}
				b.cur().aux = hangulLJMO
				b.nextGlyph()
				b.cur().aux = hangulVJMO
				b.nextGlyph()
				if t != 0 {
					b.cur().aux = hangulTJMO
					b.nextGlyph()
					end = start + 3
				} else {
					end = start + 2
				}
				if !b.successful {
					break
				}
				b.mergeOutGraphemeClusters(start, end)
				continue
			}
		} else if hangulCombinedS(u) {
			s := u
			hasGlyph := f.hasGlyph(rune(s))
			lindex := (s - hangulSBase) / hangulNCount
			nindex := (s - hangulSBase) % hangulNCount
			vindex := nindex / hangulTCount
			tindex := nindex % hangulTCount
			if tindex == 0 && b.idx+1 < count && hangulCombiningT(b.info[b.idx+1].cp) {
				newS := s + b.info[b.idx+1].cp - hangulTBase
				if f.hasGlyph(rune(newS)) {
					b.replaceGlyphs(2, []uint32{newS})
					end = start + 1
					continue
				}
			}
			if !hasGlyph || tindex == 0 && b.idx+1 < count && hangulIsT(b.info[b.idx+1].cp) {
				dec := []uint32{hangulLBase + lindex, hangulVBase + vindex, hangulTBase + tindex}
				if f.hasGlyph(rune(dec[0])) && f.hasGlyph(rune(dec[1])) && (tindex == 0 || f.hasGlyph(rune(dec[2]))) {
					sLen := 2
					if tindex != 0 {
						sLen = 3
					}
					b.replaceGlyphs(1, dec[:sLen])
					if hasGlyph && tindex == 0 {
						b.nextGlyph()
						sLen++
					}
					if !b.successful {
						break
					}
					end = start + sLen
					i := start
					b.out[i].aux = hangulLJMO
					i++
					b.out[i].aux = hangulVJMO
					i++
					if i < end {
						b.out[i].aux = hangulTJMO
					}
					b.mergeOutGraphemeClusters(start, end)
					continue
				}
			}
			if hasGlyph {
				end = start + 1
			}
		} else if u == 0x25CC {
			end = start + 1
		}
		b.nextGlyph()
	}
	b.sync()
}

func setupMasksHangul(p *plan, b *buffer, _ *Font) {
	hp := p.data.(*hangulPlan)
	for i := range b.info {
		gi := &b.info[i]
		gi.mask |= hp.masks[gi.aux&3]
		if u := gi.cp; hangulIsL(u) || hangulIsV(u) || hangulIsT(u) {
			gi.mask &^= hp.calt
		}
		gi.aux = 0
	}
}
