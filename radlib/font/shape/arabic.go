package shape

import "sync/atomic"

import "sync"

// The Arabic shaper (Arabic, Syriac, and the joining scripts that the USE
// shaper hands over), after HarfBuzz's hb-ot-shaper-arabic.cc.

// Joining types, as numbered in joiningTable.
const (
	jtU = iota
	jtL
	jtR
	jtD
	jgAlaph
	jgDalathRish
	jtT
	jtX
)

// Arabic shaping actions, kept in glyphInfo.aux2.
const (
	actISOL = iota
	actFINA
	actFIN2
	actFIN3
	actMEDI
	actMED2
	actINIT
	actNONE
	actSTCHFixed
	actSTCHRepeating
)

var arabicFeatures = [...]string{"isol", "fina", "fin2", "fin3", "medi", "med2", "init"}

type arabicEntry struct {
	prev, curr uint8
	next       uint8
}

var arabicStateTable = [7][6]arabicEntry{
	// jt_U, jt_L, jt_R, jt_D, jg_ALAPH, jg_DALATH_RISH
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actNONE, actISOL, 1}, {actNONE, actISOL, 2}, {actNONE, actISOL, 1}, {actNONE, actISOL, 6}},
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actNONE, actISOL, 1}, {actNONE, actISOL, 2}, {actNONE, actFIN2, 5}, {actNONE, actISOL, 6}},
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actINIT, actFINA, 1}, {actINIT, actFINA, 3}, {actINIT, actFINA, 4}, {actINIT, actFINA, 6}},
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actMEDI, actFINA, 1}, {actMEDI, actFINA, 3}, {actMEDI, actFINA, 4}, {actMEDI, actFINA, 6}},
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actMED2, actISOL, 1}, {actMED2, actISOL, 2}, {actMED2, actFIN2, 5}, {actMED2, actISOL, 6}},
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actISOL, actISOL, 1}, {actISOL, actISOL, 2}, {actISOL, actFIN2, 5}, {actISOL, actISOL, 6}},
	{{actNONE, actNONE, 0}, {actNONE, actISOL, 2}, {actNONE, actISOL, 1}, {actNONE, actISOL, 2}, {actNONE, actFIN3, 5}, {actNONE, actISOL, 6}},
}

func joiningType(u rune, gc uint8) int {
	if u >= 0 && u <= 0x10FFFF {
		if jt := int(joiningTable.Lookup(u)); jt != jtX {
			return jt
		}
	}
	if flag(gc)&(flag(gcNonSpacingMark)|flag(gcEnclosingMark)|flag(gcFormat)) != 0 {
		return jtT
	}
	return jtU
}

func isSyriacFeature(tag string) bool { return tag[3] == '2' || tag[3] == '3' }

type arabicPlan struct {
	masks    [actNONE + 1]uint32
	hasStch  bool
	fallback struct {
		once sync.Once
		fb   *arabicFallback
	}
}

var shaperArabic = &shaper{
	name:              "arabic",
	collectFeatures:   collectFeaturesArabic,
	dataCreate:        dataCreateArabic,
	postprocessGlyphs: applyStch,
	setupMasks:        setupMasksArabic,
	reorderMarks:      reorderMarksArabic,
	normPref:          normAuto,
	zeroWidthMarks:    zeroMarksByGDEFLate,
	fallbackPosition:  true,
}

func collectFeaturesArabic(pl *planner) {
	mb := &pl.mb
	mb.enable("stch")
	mb.addGSUBPause(recordStch)
	mb.enableFeature(tagOf("ccmp"), fManualZWJ, 1)
	mb.enableFeature(tagOf("locl"), fManualZWJ, 1)
	mb.addGSUBPause(nil)
	useFallback := pl.props.script == "Arab"
	for _, f := range arabicFeatures {
		hasFallback := pl.props.script == "Arab" && !isSyriacFeature(f)
		if useFallback && hasFallback && mb.hasFeature(tagOf(f)) {
			useFallback = false
		}
		fl := fManualZWJ
		if hasFallback {
			fl |= fHasFallback
		}
		mb.addFeature(tagOf(f), fl, 1)
		mb.addGSUBPause(nil)
	}
	mb.addGSUBPause(nil)
	mb.enableFeature(tagOf("rlig"), fManualZWJ|fHasFallback, 1)
	if pl.props.script == "Arab" {
		if useFallback {
			mb.addGSUBPause(arabicFallbackShape)
		} else {
			mb.addGSUBPause(nil)
		}
	}
	mb.enableFeature(tagOf("calt"), fManualZWJ, 1)
	if !mb.hasFeature(tagOf("rclt")) {
		mb.addGSUBPause(nil)
	}
	mb.enableFeature(tagOf("liga"), fManualZWJ, 1)
	mb.enableFeature(tagOf("clig"), fManualZWJ, 1)
	mb.enableFeature(tagOf("mset"), fManualZWJ, 1)
}

func dataCreateArabic(p *plan) any {
	ap := &arabicPlan{hasStch: p.m.get1Mask(tagOf("stch")) != 0}
	for i, f := range arabicFeatures {
		ap.masks[i] = p.m.get1Mask(tagOf(f)) &^ p.userGlobalMask
	}
	return ap
}

func arabicJoining(b *buffer) {
	info := b.info
	prev, state := -1, 0
	for _, u := range b.context[0] {
		t := joiningType(u, genCat(u))
		if t == jtT {
			continue
		}
		state = int(arabicStateTable[state][t].next)
		break
	}
	for i := range info {
		t := joiningType(rune(info[i].cp), info[i].genCat())
		if t == jtT {
			info[i].aux2 = actNONE
			continue
		}
		e := &arabicStateTable[state][t]
		if e.prev != actNONE && prev >= 0 {
			info[prev].aux2 = e.prev
		}
		info[i].aux2 = e.curr
		prev = i
		state = int(e.next)
	}
	for _, u := range b.context[1] {
		t := joiningType(u, genCat(u))
		if t == jtT {
			continue
		}
		e := &arabicStateTable[state][t]
		if e.prev != actNONE && prev >= 0 {
			info[prev].aux2 = e.prev
		}
		break
	}
}

func setupMasksArabicPlan(ap *arabicPlan, b *buffer, script string) {
	arabicJoining(b)
	if script == "Mong" {
		for i := 1; i < len(b.info); i++ {
			if u := b.info[i].cp; (u >= 0x180B && u <= 0x180D) || u == 0x180F {
				b.info[i].aux2 = b.info[i-1].aux2
			}
		}
	}
	for i := range b.info {
		b.info[i].mask |= ap.masks[b.info[i].aux2]
	}
}

func setupMasksArabic(p *plan, b *buffer, _ *Font) {
	setupMasksArabicPlan(p.data.(*arabicPlan), b, p.props.script)
}

func recordStch(p *plan, _ *Font, b *buffer) bool {
	ap := p.data.(*arabicPlan)
	if !ap.hasStch {
		return false
	}
	for i := range b.info {
		if b.info[i].multiplied() {
			if b.info[i].ligComp()%2 != 0 {
				b.info[i].aux2 = actSTCHRepeating
			} else {
				b.info[i].aux2 = actSTCHFixed
			}
			b.scratch |= scratchShaper0
		}
	}
	return false
}

func isArabicWordGC(gc uint8) bool {
	return flag(gc)&(flag(gcUnassigned)|flag(gcPrivateUse)|flag(gcModifierLetter)|flag(gcOtherLetter)|
		flag(gcSpacingMark)|flag(gcEnclosingMark)|flag(gcNonSpacingMark)|flag(gcDecimalNumber)|
		flag(gcLetterNumber)|flag(gcOtherNumber)|flag(gcCurrencySymbol)|flag(gcModifierSymbol)|
		flag(gcMathSymbol)|flag(gcOtherSymbol)) != 0
}

func isStch(a uint8) bool { return a == actSTCHFixed || a == actSTCHRepeating }

// applyStch stretches glyphs marked by the 'stch' feature to fill the
// rest of their word.
func applyStch(_ *plan, b *buffer, f *Font) {
	if b.scratch&scratchShaper0 == 0 {
		return
	}
	rtl := b.dir == RTL
	if !rtl {
		b.reverse()
	}
	const stchMaxGlyphs = 256
	n := len(b.info)
	adv := make([]int32, n)
	for i := range adv {
		adv[i] = f.hAdvance(b.info[i].cp)
	}
	var outInfo []glyphInfo
	var outPos []glyphPos
	var outAdv []int32
	// Walk backward, building the reversed output, as HarfBuzz does.
	for i := n; i > 0; i-- {
		if !isStch(b.info[i-1].aux2) {
			outInfo = append(outInfo, b.info[i-1])
			outPos = append(outPos, b.pos[i-1])
			outAdv = append(outAdv, adv[i-1])
			continue
		}
		var wTotal, wFixed, wRepeating int32
		nFixed, nRepeating := 0, 0
		end := i
		for i > 0 && isStch(b.info[i-1].aux2) {
			i--
			w := adv[i]
			if b.info[i].aux2 == actSTCHFixed {
				wFixed = satAdd(wFixed, w)
				nFixed++
			} else {
				wRepeating = satAdd(wRepeating, w)
				nRepeating++
			}
		}
		start := i
		context := i
		for context > 0 && !isStch(b.info[context-1].aux2) &&
			(b.info[context-1].isDefaultIgnorable() || isArabicWordGC(b.info[context-1].genCat())) {
			context--
			wTotal = satAdd(wTotal, b.pos[context].xAdv)
		}
		i++

		nCopies := int64(0)
		wRemainingS := int64(wTotal) - int64(wFixed)
		wRepeatingS := int64(wRepeating)
		wRemaining := satSub(wTotal, wFixed)
		if wRemainingS > wRepeatingS && wRepeatingS > 0 {
			nCopies = wRemainingS/wRepeatingS - 1
		}
		var overlap int32
		shortfall := wRemainingS - wRepeatingS*(nCopies+1)
		if shortfall <= 0 {
			wRemaining = clamp32(-shortfall)
		}
		if shortfall > 0 && nRepeating > 0 {
			nCopies++
			excess := (nCopies+1)*wRepeatingS - wRemainingS
			if excess > 0 {
				overlap = clamp32(excess / (nCopies * int64(nRepeating)))
				wRemaining = 0
			}
		}
		maxCopies := int64(0)
		if nRepeating > 0 {
			if base := nFixed + nRepeating; base < stchMaxGlyphs {
				maxCopies = int64((stchMaxGlyphs - base) / nRepeating)
			}
		}
		nCopies = min(nCopies, maxCopies)

		xOff := wRemaining / 2
		if !rtl {
			xOff = -xOff
		}
		for k := end; k > start; k-- {
			w := adv[k-1]
			repeat := int64(1)
			if b.info[k-1].aux2 == actSTCHRepeating {
				repeat += nCopies
			}
			b.pos[k-1].xAdv = 0
			for r := int64(0); r < repeat; r++ {
				if rtl {
					xOff = satSub(xOff, w)
					if r > 0 {
						xOff = satAdd(xOff, overlap)
					}
				}
				b.pos[k-1].xOff = xOff
				outInfo = append(outInfo, b.info[k-1])
				outPos = append(outPos, b.pos[k-1])
				outAdv = append(outAdv, w)
				if !rtl {
					xOff = satAdd(xOff, w)
					if r > 0 {
						xOff = satSub(xOff, overlap)
					}
				}
			}
		}
	}
	for l, r := 0, len(outInfo)-1; l < r; l, r = l+1, r-1 {
		outInfo[l], outInfo[r] = outInfo[r], outInfo[l]
		outPos[l], outPos[r] = outPos[r], outPos[l]
	}
	b.info, b.pos = outInfo, outPos
	if !rtl {
		b.reverse()
	}
}

var modifierCombiningMarks = [...]rune{
	0x0654, 0x0655, 0x0658, 0x06DC, 0x06E3, 0x06E7, 0x06E8, 0x08CA, 0x08CB,
	0x08CD, 0x08CE, 0x08CF, 0x08D3, 0x08F3, 0x10EF4, 0x10EF6, 0x10EF9,
}

func isMCM(gi *glyphInfo) bool {
	for _, u := range modifierCombiningMarks {
		if rune(gi.cp) == u {
			return true
		}
	}
	return false
}

func reorderMarksArabic(_ *plan, b *buffer, start, end int) {
	info := b.info
	i := start
	for cc := uint8(220); cc <= 230; cc += 10 {
		for i < end && info[i].modifiedCCC() < cc {
			i++
		}
		if i == end {
			break
		}
		if info[i].modifiedCCC() > cc {
			continue
		}
		j := i
		for j < end && info[j].modifiedCCC() == cc && isMCM(&info[j]) {
			j++
		}
		if i == j {
			continue
		}
		b.mergeClusters(start, j)
		tmp := append([]glyphInfo(nil), info[i:j]...)
		copy(info[start+j-i:], info[start:i])
		copy(info[start:], tmp)
		newStart := start + j - i
		newCC := uint8(25) // HarfBuzz's CCC22
		if cc != 220 {
			newCC = 26 // CCC26
		}
		for start < newStart {
			info[start].setModifiedCCC(newCC)
			start++
		}
		i = j
	}
}

// Fallback shaping for fonts without Arabic GSUB features: synthesize
// lookups from the Arabic presentation forms the font maps.

type arabicLig struct {
	comps []uint16
	lig   uint16
}

type arabicLigSet struct {
	first uint16
	ligs  []arabicLig
}

var arabicFallbackFeatures = [...]string{"init", "medi", "fina", "isol", "rlig", "rlig", "rlig"}

type arabicFallback struct {
	masks []uint32
	lt    *layoutTable
}

func arabicFallbackShape(p *plan, f *Font, b *buffer) bool {
	ap := p.data.(*arabicPlan)
	ap.fallback.once.Do(func() { ap.fallback.fb = newArabicFallback(p, f) })
	fb := ap.fallback.fb
	if fb == nil {
		return false
	}
	c := newApplyCtx(0, f, b)
	c.lt = fb.lt
	for i := range fb.lt.synth {
		c.lookupIndex = i
		c.setLookupMask(fb.masks[i])
		c.applyString(&fb.lt.synth[i])
	}
	return true
}

func newArabicFallback(p *plan, f *Font) *arabicFallback {
	fb := &arabicFallback{lt: &layoutTable{}}
	for i, tag := range arabicFallbackFeatures {
		mask := p.m.get1Mask(tagOf(tag))
		if mask == 0 {
			continue
		}
		var l *lookup
		switch {
		case i < 4:
			l = synthSingle(f, i)
		case i == 4:
			l = synthLigature(f, arabicLigatures3, lookupIgnoreMarks)
		case i == 5:
			l = synthLigature(f, arabicLigatures, lookupIgnoreMarks)
		default:
			l = synthLigature(f, arabicMarkLigatures, 0)
		}
		if l != nil {
			var budget atomic.Int64
			budget.Store(1 << 20)
			l.setDigests(false, &budget)
			fb.masks = append(fb.masks, mask)
			fb.lt.synth = append(fb.lt.synth, *l)
		}
	}
	if len(fb.masks) == 0 {
		return nil
	}
	return fb
}

func put16(b []byte, v ...int) []byte {
	for _, x := range v {
		b = append(b, byte(x>>8), byte(x))
	}
	return b
}

func coverageBytes(glyphs []int) []byte {
	b := put16(nil, 1, len(glyphs))
	return put16(b, glyphs...)
}

func synthSingle(f *Font, feature int) *lookup {
	type pair struct{ g, s int }
	var ps []pair
	for u := rune(arabicShapingFirst); u <= arabicShapingLast; u++ {
		s := rune(arabicShaping[u-arabicShapingFirst][feature])
		if s == 0 {
			continue
		}
		ug, ok1 := f.nominalGlyph(u)
		sg, ok2 := f.nominalGlyph(s)
		if !ok1 || !ok2 || ug == sg || ug > 0xFFFF || sg > 0xFFFF {
			continue
		}
		ps = append(ps, pair{int(ug), int(sg)})
	}
	if len(ps) == 0 {
		return nil
	}
	sortStable(len(ps), func(i, j int) bool { return ps[i].g < ps[j].g }, func(i, j int) { ps[i], ps[j] = ps[j], ps[i] })
	gl := make([]int, len(ps))
	st := put16(nil, 2, 0, len(ps))
	for i, p := range ps {
		gl[i] = p.g
		st = put16(st, p.s)
	}
	covOff := len(st)
	st[2], st[3] = byte(covOff>>8), byte(covOff)
	st = append(st, coverageBytes(gl)...)
	return &lookup{typ: 1, props: lookupIgnoreMarks, subtables: []data{st}}
}

func synthLigature(f *Font, table []arabicLigSet, flags uint32) *lookup {
	type first struct {
		g   int
		set int
	}
	var firsts []first
	for i, s := range table {
		if g, ok := f.nominalGlyph(rune(s.first)); ok {
			firsts = append(firsts, first{int(g), i})
		}
	}
	sortStable(len(firsts), func(i, j int) bool { return firsts[i].g < firsts[j].g },
		func(i, j int) { firsts[i], firsts[j] = firsts[j], firsts[i] })
	type lig struct {
		g     int
		comps []int
	}
	var covered []int
	var sets [][]lig
	total := 0
	for _, fs := range firsts {
		var ls []lig
		for _, l := range table[fs.set].ligs {
			lg, ok := f.nominalGlyph(rune(l.lig))
			if !ok {
				continue
			}
			var comps []int
			matched := true
			for _, c := range l.comps {
				cg, ok := f.nominalGlyph(rune(c))
				if c == 0 || !ok {
					matched = false
					break
				}
				comps = append(comps, int(cg))
			}
			if !matched {
				continue
			}
			ls = append(ls, lig{int(lg), comps})
		}
		total += len(ls)
		covered = append(covered, fs.g)
		sets = append(sets, ls)
	}
	if total == 0 {
		return nil
	}
	// LigatureSubstFormat1, with first glyphs that have no ligatures kept
	// (as HarfBuzz does) but given empty sets.
	st := put16(nil, 1, 0, len(sets))
	st = append(st, make([]byte, 2*len(sets))...)
	for i, ls := range sets {
		off := len(st)
		st[6+2*i], st[7+2*i] = byte(off>>8), byte(off)
		setStart := len(st)
		st = put16(st, len(ls))
		st = append(st, make([]byte, 2*len(ls))...)
		for k, l := range ls {
			lo := len(st) - setStart
			st[setStart+2+2*k], st[setStart+3+2*k] = byte(lo>>8), byte(lo)
			st = put16(st, l.g, len(l.comps)+1)
			st = put16(st, l.comps...)
		}
	}
	covOff := len(st)
	st[2], st[3] = byte(covOff>>8), byte(covOff)
	st = append(st, coverageBytes(covered)...)
	return &lookup{typ: 4, props: flags, subtables: []data{st}}
}

// sortStable is an insertion sort, enough for these small tables.
func sortStable(n int, less func(i, j int) bool, swap func(i, j int)) {
	for i := 1; i < n; i++ {
		for j := i; j > 0 && less(j, j-1); j-- {
			swap(j, j-1)
		}
	}
}
