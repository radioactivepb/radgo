package shape

import "sync/atomic"

// Indic shaper, after HarfBuzz's hb-ot-shaper-indic.cc: syllables from the
// Ragel machine, initial reordering, the basic features one at a time,
// final reordering, then the presentation features.
//
// glyphInfo.aux holds the Indic category, aux2 the position.

func catFlag(c uint8) uint32 {
	if c < 32 {
		return 1 << c
	}
	return 0
}

func isOneOf(gi *glyphInfo, flags uint32) bool {
	if gi.ligated() {
		return false
	}
	return catFlag(gi.aux)&flags != 0
}

const (
	indicConsonantFlags = 1<<icC | 1<<icCS | 1<<icRa | 1<<icCM | 1<<icV | 1<<icPLACEHOLDER | 1<<icDOTTEDCIRCLE
	indicJoinerFlags    = 1<<icZWJ | 1<<icZWNJ
)

func indicIsConsonant(gi *glyphInfo) bool { return isOneOf(gi, indicConsonantFlags) }
func indicIsJoiner(gi *glyphInfo) bool    { return isOneOf(gi, indicJoinerFlags) }
func indicIsHalant(gi *glyphInfo) bool    { return isOneOf(gi, 1<<icH) }

type wouldSubstituteFeature struct {
	lookups     []lookupMap
	zeroContext bool
}

func newWouldSubstitute(m *otMap, tag string, zeroContext bool) wouldSubstituteFeature {
	return wouldSubstituteFeature{m.stageLookups(0, m.featureStage(0, tagOf(tag))), zeroContext}
}

func (w *wouldSubstituteFeature) would(f *Font, b *buffer, gs ...uint32) bool {
	if !b.successful {
		return false
	}
	if b.maxOps < len(w.lookups) {
		b.successful = false
		return false
	}
	b.maxOps -= len(w.lookups)
	for _, l := range w.lookups {
		if f.wouldSubstitute(b, l.index, gs, w.zeroContext) {
			return true
		}
	}
	return false
}

const (
	rephModeImplicit = iota // Ra,H
	rephModeExplicit        // Ra,H,ZWJ
	rephModeLogRepha        // encoded repha, needs reordering
)

const (
	blwfModePreAndPost = iota
	blwfModePostOnly
)

type indicConfig struct {
	script     string
	hasOldSpec bool
	virama     rune
	rephPos    uint8
	rephMode   int
	blwfMode   int
}

var indicConfigs = [...]indicConfig{
	{"", false, 0, posBeforePost, rephModeImplicit, blwfModePreAndPost},
	{"Deva", true, 0x094D, posBeforePost, rephModeImplicit, blwfModePreAndPost},
	{"Beng", true, 0x09CD, posAfterSub, rephModeImplicit, blwfModePreAndPost},
	{"Guru", true, 0x0A4D, posBeforeSub, rephModeImplicit, blwfModePreAndPost},
	{"Gujr", true, 0x0ACD, posBeforePost, rephModeImplicit, blwfModePreAndPost},
	{"Orya", true, 0x0B4D, posAfterMain, rephModeImplicit, blwfModePreAndPost},
	{"Taml", true, 0x0BCD, posAfterPost, rephModeImplicit, blwfModePreAndPost},
	{"Telu", true, 0x0C4D, posAfterPost, rephModeExplicit, blwfModePostOnly},
	{"Knda", true, 0x0CCD, posAfterPost, rephModeImplicit, blwfModePostOnly},
	{"Mlym", true, 0x0D4D, posAfterMain, rephModeLogRepha, blwfModePreAndPost},
}

type indicFeature struct {
	tag   string
	flags int
}

var indicFeatures = [...]indicFeature{
	// Basic features, applied one at a time after initial reordering.
	{"nukt", fGlobalManualJoiners | fPerSyllable},
	{"akhn", fGlobalManualJoiners | fPerSyllable},
	{"rphf", fManualJoiners | fPerSyllable},
	{"rkrf", fGlobalManualJoiners | fPerSyllable},
	{"pref", fManualJoiners | fPerSyllable},
	{"blwf", fManualJoiners | fPerSyllable},
	{"abvf", fManualJoiners | fPerSyllable},
	{"half", fManualJoiners | fPerSyllable},
	{"pstf", fManualJoiners | fPerSyllable},
	{"vatu", fGlobalManualJoiners | fPerSyllable},
	{"cjct", fGlobalManualJoiners | fPerSyllable},
	// Other features, applied all at once after final reordering.
	{"init", fManualJoiners | fPerSyllable},
	{"pres", fGlobalManualJoiners | fPerSyllable},
	{"abvs", fGlobalManualJoiners | fPerSyllable},
	{"blws", fGlobalManualJoiners | fPerSyllable},
	{"psts", fGlobalManualJoiners | fPerSyllable},
	{"haln", fGlobalManualJoiners | fPerSyllable},
}

const (
	indicRPHF = 2
	indicPREF = 4
	indicBLWF = 5
	indicABVF = 6
	indicHALF = 7
	indicPSTF = 8
	indicINIT = 11

	indicBasicFeatures = indicINIT
	indicNumFeatures   = len(indicFeatures)
)

var shaperIndic = &shaper{
	name:             "indic",
	collectFeatures:  collectFeaturesIndic,
	overrideFeatures: overrideFeaturesIndic,
	dataCreate:       dataCreateIndic,
	preprocessText:   preprocessVowelConstraints,
	decompose:        decomposeIndic,
	compose:          composeIndic,
	setupMasks:       setupMasksIndic,
	normPref:         normComposedDiacriticsNoShortCircuit,
	zeroWidthMarks:   zeroMarksNone,
	fallbackPosition: false,
}

func collectFeaturesIndic(pl *planner) {
	mb := &pl.mb
	mb.addGSUBPause(setupSyllablesIndic)
	mb.enableFeature(tagOf("locl"), fPerSyllable, 1)
	mb.enableFeature(tagOf("ccmp"), fPerSyllable, 1)
	mb.addGSUBPause(initialReorderingIndic)
	i := 0
	for ; i < indicBasicFeatures; i++ {
		mb.addFeature(tagOf(indicFeatures[i].tag), indicFeatures[i].flags, 1)
		mb.addGSUBPause(nil)
	}
	mb.addGSUBPause(finalReorderingIndic)
	for ; i < indicNumFeatures; i++ {
		mb.addFeature(tagOf(indicFeatures[i].tag), indicFeatures[i].flags, 1)
	}
}

func overrideFeaturesIndic(pl *planner) {
	pl.mb.addFeature(tagOf("half"), fNone, 0) // ZWNJ must clear half alone
	pl.mb.disable("liga")
	pl.mb.addGSUBPause(clearSyllables)
}

type indicPlan struct {
	config      *indicConfig
	isOldSpec   bool
	viramaGlyph atomic.Int64 // -1: not loaded yet

	rphf, pref, blwf, pstf, vatu wouldSubstituteFeature

	masks [indicNumFeatures]uint32
}

func (ip *indicPlan) loadViramaGlyph(f *Font) (uint32, bool) {
	g := ip.viramaGlyph.Load()
	if g == -1 {
		g = 0
		if ip.config.virama != 0 {
			if v, ok := f.nominalGlyph(ip.config.virama); ok {
				g = int64(v)
			}
		}
		ip.viramaGlyph.Store(g)
	}
	return uint32(g), g != 0
}

func dataCreateIndic(p *plan) any {
	ip := &indicPlan{config: &indicConfigs[0]}
	for i := 1; i < len(indicConfigs); i++ {
		if p.props.script == indicConfigs[i].script {
			ip.config = &indicConfigs[i]
			break
		}
	}
	ip.isOldSpec = ip.config.hasOldSpec && p.m.chosenScript[0]&0xFF != '2'
	ip.viramaGlyph.Store(-1)
	// Zero-context matching for new-spec and single-spec scripts, not for
	// old-spec or Malayalam, as Uniscribe does.
	zeroContext := !ip.isOldSpec && p.props.script != "Mlym"
	ip.rphf = newWouldSubstitute(&p.m, "rphf", zeroContext)
	ip.pref = newWouldSubstitute(&p.m, "pref", zeroContext)
	ip.blwf = newWouldSubstitute(&p.m, "blwf", zeroContext)
	ip.pstf = newWouldSubstitute(&p.m, "pstf", zeroContext)
	ip.vatu = newWouldSubstitute(&p.m, "vatu", zeroContext)
	for i, f := range indicFeatures {
		if f.flags&fGlobal == 0 {
			ip.masks[i] = p.m.get1Mask(tagOf(f.tag))
		}
	}
	return ip
}

func consonantPositionFromFace(ip *indicPlan, f *Font, b *buffer, consonant, virama uint32) uint8 {
	// Match both Virama,Consonant (new spec) and Consonant,Virama (old
	// spec, which some fonts copied into new-spec tables).
	if ip.blwf.would(f, b, virama, consonant) || ip.blwf.would(f, b, consonant, virama) ||
		ip.vatu.would(f, b, virama, consonant) || ip.vatu.would(f, b, consonant, virama) {
		return posBelowC
	}
	if ip.pstf.would(f, b, virama, consonant) || ip.pstf.would(f, b, consonant, virama) {
		return posPostC
	}
	if ip.pref.would(f, b, virama, consonant) || ip.pref.would(f, b, consonant, virama) {
		return posPostC
	}
	return posBaseC
}

func setupMasksIndic(_ *plan, b *buffer, _ *Font) {
	for i := range b.info {
		v := indicCategories(rune(b.info[i].cp))
		b.info[i].aux = uint8(v)
		b.info[i].aux2 = uint8(v >> 8)
	}
}

func setupSyllablesIndic(_ *plan, _ *Font, b *buffer) bool {
	info := b.info
	if indicMachine.run(info, nil, len(info), func(i int) uint8 { return info[i].aux }) {
		b.scratch |= scratchHasBrokenSyllable
	}
	forEachSyllable(b, func(start, end int) { recordCut(b, start, end) })
	return false
}

func updateConsonantPositionsIndic(p *plan, f *Font, b *buffer) {
	ip := p.data.(*indicPlan)
	virama, ok := ip.loadViramaGlyph(f)
	if !ok {
		return
	}
	for i := range b.info {
		if b.info[i].aux2 == posBaseC {
			b.info[i].aux2 = consonantPositionFromFace(ip, f, b, b.info[i].cp, virama)
		}
	}
}

func initialReorderingConsonantSyllable(p *plan, f *Font, b *buffer, start, end int) {
	ip := p.data.(*indicPlan)
	info := b.info

	// Kannada: Ra+H+ZWJ behaves like Ra+ZWJ+H.
	if b.script == "Knda" && start+3 <= end &&
		isOneOf(&info[start], 1<<icRa) && isOneOf(&info[start+1], 1<<icH) && isOneOf(&info[start+2], 1<<icZWJ) {
		b.mergeClusters(start+1, start+3)
		info[start+1], info[start+2] = info[start+2], info[start+1]
	}

	// 1. Find the base consonant.
	base := end
	hasReph := false
	{
		limit := start
		if ip.masks[indicRPHF] != 0 && start+3 <= end &&
			(ip.config.rephMode == rephModeImplicit && !indicIsJoiner(&info[start+2]) ||
				ip.config.rephMode == rephModeExplicit && info[start+2].aux == icZWJ) {
			g2 := uint32(0)
			if ip.config.rephMode == rephModeExplicit {
				g2 = info[start+2].cp
			}
			if ip.rphf.would(f, b, info[start].cp, info[start+1].cp) ||
				ip.config.rephMode == rephModeExplicit && ip.rphf.would(f, b, info[start].cp, info[start+1].cp, g2) {
				limit += 2
				for limit < end && indicIsJoiner(&info[limit]) {
					limit++
				}
				base = start
				hasReph = true
			}
		} else if ip.config.rephMode == rephModeLogRepha && info[start].aux == icRepha {
			limit++
			for limit < end && indicIsJoiner(&info[limit]) {
				limit++
			}
			base = start
			hasReph = true
		}

		i := end
		seenBelow := false
		for {
			i--
			if indicIsConsonant(&info[i]) {
				if info[i].aux2 != posBelowC && (info[i].aux2 != posPostC || seenBelow) {
					base = i
					break
				}
				if info[i].aux2 == posBelowC {
					seenBelow = true
				}
				base = i
			} else if start < i && info[i].aux == icZWJ && info[i-1].aux == icH {
				// ZWJ after a Halant stops the search: explicit half form.
				break
			}
			if i <= limit {
				break
			}
		}

		if hasReph && base == start && limit-base <= 2 {
			hasReph = false // no other consonant: Ra becomes base
		}
	}

	// Reorder characters.
	for i := start; i < base; i++ {
		info[i].aux2 = min(posPreC, info[i].aux2)
	}
	if base < end {
		info[base].aux2 = posBaseC
	}
	if hasReph {
		info[start].aux2 = posRaToBecomeReph
	}

	// Old-spec: move the first post-base Halant after the last consonant.
	if ip.isOldSpec {
		disallowDoubleHalants := b.script == "Knda"
		for i := base + 1; i < end; i++ {
			if info[i].aux == icH {
				j := end - 1
				for ; j > i; j-- {
					if indicIsConsonant(&info[j]) || disallowDoubleHalants && info[j].aux == icH {
						break
					}
				}
				if info[j].aux != icH && j > i {
					t := info[i]
					copy(info[i:j], info[i+1:j+1])
					info[j] = t
				}
				break
			}
		}
	}

	// Attach misc marks to the previous character to move with it.
	{
		lastPos := uint8(posStart)
		for i := start; i < end; i++ {
			if catFlag(info[i].aux)&(indicJoinerFlags|1<<icN|1<<icRS|1<<icCM|1<<icH) != 0 {
				info[i].aux2 = lastPos
				if info[i].aux == icH && info[i].aux2 == posPreM {
					// Uniscribe doesn't move the Halant with a left matra.
					for j := i; j > start; j-- {
						if info[j-1].aux2 != posPreM {
							info[i].aux2 = info[j-1].aux2
							break
						}
					}
				}
			} else if info[i].aux2 != posSmvd {
				if info[i].aux == icMPst && i > start && info[i-1].aux == icSM {
					info[i-1].aux2 = info[i].aux2
				}
				lastPos = info[i].aux2
			}
		}
	}
	// Post-base consonants own anything before them since the last
	// consonant or matra.
	{
		last := base
		for i := base + 1; i < end; i++ {
			if indicIsConsonant(&info[i]) {
				for j := last + 1; j < i; j++ {
					if info[j].aux2 < posSmvd {
						info[j].aux2 = info[i].aux2
					}
				}
				last = i
			} else if catFlag(info[i].aux)&(1<<icM|1<<icMPst) != 0 {
				last = i
			}
		}
	}

	{
		// syllable holds the original order while sorting.
		syllable := info[start].syllable
		for i := start; i < end; i++ {
			info[i].syllable = uint8(i - start)
		}
		stableSortByPos(info[start:end])

		// Find base again; also flip left-matra sequences.
		firstLeftMatra, lastLeftMatra := end, end
		base = end
		for i := start; i < end; i++ {
			if info[i].aux2 == posBaseC {
				base = i
				break
			} else if info[i].aux2 == posPreM {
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
				if catFlag(info[j].aux)&(1<<icM|1<<icMPst) != 0 {
					b.reverseRange(i, j+1)
					i = j + 1
				}
			}
		}

		if ip.isOldSpec || end-start > 127 {
			b.mergeClusters(base, end)
		} else {
			for i := base; i < end; i++ {
				if info[i].syllable != 255 {
					lo, hi := i, i
					j := start + int(info[i].syllable)
					for j != i {
						lo = min(lo, j)
						hi = max(hi, j)
						next := start + int(info[j].syllable)
						info[j].syllable = 255
						j = next
					}
					b.mergeClusters(max(base, lo), hi+1)
				}
			}
		}
		for i := start; i < end; i++ {
			info[i].syllable = syllable
		}
	}

	// Set up masks.
	for i := start; i < end && info[i].aux2 == posRaToBecomeReph; i++ {
		info[i].mask |= ip.masks[indicRPHF]
	}
	mask := ip.masks[indicHALF]
	if !ip.isOldSpec && ip.config.blwfMode == blwfModePreAndPost {
		mask |= ip.masks[indicBLWF]
	}
	for i := start; i < base; i++ {
		info[i].mask |= mask
	}
	mask = ip.masks[indicBLWF] | ip.masks[indicABVF] | ip.masks[indicPSTF]
	for i := base + 1; i < end; i++ {
		info[i].mask |= mask
	}

	if ip.isOldSpec && b.script == "Deva" {
		// Old-spec eyelash Ra: blwf applies to Ra,H before the base too,
		// unless a ZWJ asks for the eyelash form.
		for i := start; i+1 < base; i++ {
			if info[i].aux == icRa && info[i+1].aux == icH && (i+2 == base || info[i+2].aux != icZWJ) {
				info[i].mask |= ip.masks[indicBLWF]
				info[i+1].mask |= ip.masks[indicBLWF]
			}
		}
	}

	const prefLen = 2
	if ip.masks[indicPREF] != 0 && base+prefLen < end {
		// Mark a Halant,Ra sequence for pre-base reordering.
		for i := base + 1; i+prefLen-1 < end; i++ {
			if ip.pref.would(f, b, info[i].cp, info[i+1].cp) {
				for j := 0; j < prefLen; j++ {
					info[i].mask |= ip.masks[indicPREF]
					i++
				}
				break
			}
		}
	}

	// ZWJ/ZWNJ effects: a ZWNJ disables half.
	for i := start + 1; i < end; i++ {
		if indicIsJoiner(&info[i]) {
			nonJoiner := info[i].aux == icZWNJ
			j := i
			for {
				j--
				if nonJoiner {
					info[j].mask &^= ip.masks[indicHALF]
				}
				if j <= start || indicIsConsonant(&info[j]) {
					break
				}
			}
		}
	}
}

// stableSortByPos sorts glyphs by position, keeping equal ones in order.
func stableSortByPos(s []glyphInfo) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j-1].aux2 > s[j].aux2; j-- {
			s[j-1], s[j] = s[j], s[j-1]
		}
	}
}

func initialReorderingIndic(p *plan, f *Font, b *buffer) bool {
	ret := false
	updateConsonantPositionsIndic(p, f, b)
	if insertDottedCircles(f, b, b.scratch&scratchHasBrokenSyllable != 0, indicBrokenCluster, icDOTTEDCIRCLE,
		icRepha, posEnd, icRa, icH) {
		ret = true
	}
	forEachSyllable(b, func(start, end int) {
		recordCut(b, start, end)
		switch b.info[start].syllable & 0x0F {
		case indicVowelSyllable, indicConsonantSyllable, indicBrokenCluster, indicStandaloneCluster:
			initialReorderingConsonantSyllable(p, f, b, start, end)
		}
	})
	return ret
}

func finalReorderingSyllableIndic(p *plan, b *buffer, start, end int) {
	ip := p.data.(*indicPlan)
	info := b.info

	// Recover the Halant category of a virama that ligated and multiplied.
	if vg := ip.viramaGlyph.Load(); vg > 0 {
		for i := start; i < end; i++ {
			if int64(info[i].cp) == vg && info[i].ligated() && info[i].multiplied() {
				info[i].aux = icH
				info[i].clearLigatedMultiplied()
			}
		}
	}

	tryPref := ip.masks[indicPREF] != 0

	// Find base again.
	base := start
	for ; base < end; base++ {
		if info[base].aux2 >= posBaseC {
			if tryPref && base+1 < end {
				for i := base + 1; i < end; i++ {
					if info[i].mask&ip.masks[indicPREF] != 0 {
						if !(info[i].substituted() && ligatedAndDidntMultiply(&info[i])) {
							// A pref candidate that didn't form: base is here.
							base = i
							for base < end && indicIsHalant(&info[base]) {
								base++
							}
							if base < end {
								info[base].aux2 = posBaseC
							}
							tryPref = false
						}
						break
					}
				}
				if base == end {
					break
				}
			}
			// Malayalam: skip over unformed below (not post) forms.
			if b.script == "Mlym" {
				for i := base + 1; i < end; i++ {
					for i < end && indicIsJoiner(&info[i]) {
						i++
					}
					if i == end || !indicIsHalant(&info[i]) {
						break
					}
					i++
					for i < end && indicIsJoiner(&info[i]) {
						i++
					}
					if i < end && indicIsConsonant(&info[i]) && info[i].aux2 == posBelowC {
						base = i
						info[base].aux2 = posBaseC
					}
				}
			}
			if start < base && info[base].aux2 > posBaseC {
				base--
			}
			break
		}
	}
	if base == end && start < base && isOneOf(&info[base-1], 1<<icZWJ) {
		base--
	}
	if base < end {
		for start < base && isOneOf(&info[base], 1<<icN|1<<icH) {
			base--
		}
	}

	// Reorder pre-base matras closer to the base: after the last
	// standalone halant (not one followed by ZWJ).
	if start+1 < end && start < base {
		newPos := base - 1
		if base == end {
			newPos = base - 2
		}
		if b.script != "Mlym" && b.script != "Taml" {
		search:
			for newPos > start && !isOneOf(&info[newPos], 1<<icM|1<<icMPst|1<<icH) {
				newPos--
			}
			if indicIsHalant(&info[newPos]) && info[newPos].aux2 != posPreM {
				if newPos+1 < end && info[newPos+1].aux == icZWJ && newPos > start {
					newPos--
					goto search
				}
			} else {
				newPos = start
			}
		}
		if start < newPos && info[newPos].aux2 != posPreM {
			for i := newPos; i > start; i-- {
				if info[i-1].aux2 == posPreM {
					oldPos := i - 1
					if oldPos < base && base <= newPos {
						base--
					}
					tmp := info[oldPos]
					copy(info[oldPos:newPos], info[oldPos+1:newPos+1])
					info[newPos] = tmp
					b.mergeClusters(newPos, min(end, base+1))
					newPos--
				}
			}
		} else {
			for i := start; i < base; i++ {
				if info[i].aux2 == posPreM {
					b.mergeClusters(i, min(end, base+1))
					break
				}
			}
		}
	}

	// Reorder reph: only if Ra,H(,ZWJ) ligated, or a logical repha did not.
	if start+1 < end && info[start].aux2 == posRaToBecomeReph &&
		(info[start].aux == icRepha) != ligatedAndDidntMultiply(&info[start]) {
		newRephPos := indicRephTarget(ip, info, start, end, base)
		b.mergeClusters(start, newRephPos+1)
		reph := info[start]
		copy(info[start:newRephPos], info[start+1:newRephPos+1])
		info[newRephPos] = reph
		if start < base && base <= newRephPos {
			base--
		}
	}

	// Reorder a pre-base-reordering consonant that formed.
	if tryPref && base+1 < end {
		for i := base + 1; i < end; i++ {
			if info[i].mask&ip.masks[indicPREF] != 0 {
				if ligatedAndDidntMultiply(&info[i]) {
					newPos := base
					if b.script != "Mlym" && b.script != "Taml" {
						for newPos > start && !isOneOf(&info[newPos-1], 1<<icM|1<<icMPst|1<<icH) {
							newPos--
						}
					}
					if newPos > start && indicIsHalant(&info[newPos-1]) {
						if newPos < end && indicIsJoiner(&info[newPos]) {
							newPos++
						}
					}
					oldPos := i
					b.mergeClusters(newPos, oldPos+1)
					tmp := info[oldPos]
					copy(info[newPos+1:oldPos+1], info[newPos:oldPos])
					info[newPos] = tmp
					if newPos <= base && base < oldPos {
						base++
					}
				}
				break
			}
		}
	}

	// Apply init to a left matra at the start of a word.
	if info[start].aux2 == posPreM {
		prev := uint8(gcSpaceSeparator)
		if start > 0 {
			prev = info[start-1].genCat()
		} else if len(b.context[0]) > 0 {
			prev = genCat(b.context[0][0])
		}
		if flag(prev)&(flag(gcFormat)|flag(gcUnassigned)|flag(gcPrivateUse)|flag(gcSurrogate)|
			flag(gcLowercaseLetter)|flag(gcModifierLetter)|flag(gcOtherLetter)|flag(gcTitlecaseLetter)|
			flag(gcUppercaseLetter)|flag(gcSpacingMark)|flag(gcEnclosingMark)|flag(gcNonSpacingMark)) == 0 {
			info[start].mask |= ip.masks[indicINIT]
		}
	}
}

// indicRephTarget finds where the reph goes (steps 1 to 6 of the spec).
func indicRephTarget(ip *indicPlan, info []glyphInfo, start, end, base int) int {
	rephPos := ip.config.rephPos
	afterHalant := func() (int, bool) {
		p := start + 1
		for p < base && !indicIsHalant(&info[p]) {
			p++
		}
		if p < base && indicIsHalant(&info[p]) {
			if p+1 < base && indicIsJoiner(&info[p+1]) {
				p++
			}
			return p, true
		}
		return 0, false
	}
	if rephPos != posAfterPost {
		// 2. After the first explicit halant between reph and main.
		if p, ok := afterHalant(); ok {
			return p
		}
		// 3. After main.
		if rephPos == posAfterMain {
			p := base
			for p+1 < end && info[p+1].aux2 <= posAfterMain {
				p++
			}
			if p < end {
				return p
			}
		}
		// 4. Before post-base consonants.
		if rephPos == posAfterSub {
			p := base
			for p+1 < end && catFlag(info[p+1].aux2)&(1<<posPostC|1<<posAfterPost|1<<posSmvd) == 0 {
				p++
			}
			if p < end {
				return p
			}
		}
	}
	// 5. As step 2.
	if p, ok := afterHalant(); ok {
		return p
	}
	// 6. End of the syllable, before trailing SMVD; before a final Halant
	// that follows a matra.
	p := end - 1
	for p > start && info[p].aux2 == posSmvd {
		p--
	}
	if indicIsHalant(&info[p]) {
		for i := base + 1; i < p; i++ {
			if catFlag(info[i].aux)&(1<<icM|1<<icMPst) != 0 {
				p--
			}
		}
	}
	return p
}

func ligatedAndDidntMultiply(gi *glyphInfo) bool { return gi.ligated() && !gi.multiplied() }

func finalReorderingIndic(p *plan, _ *Font, b *buffer) bool {
	if len(b.info) == 0 {
		return false
	}
	forEachSyllable(b, func(start, end int) { finalReorderingSyllableIndic(p, b, start, end) })
	return false
}

func decomposeIndic(c *normCtx, ab rune) (rune, rune, bool) {
	switch ab {
	case 0x0931, // DEVANAGARI LETTER RRA
		0x09DC, 0x09DD, // BENGALI LETTER RRA, RHA
		0x0B94: // TAMIL LETTER AU
		return 0, 0, false
	}
	return decompose(ab)
}

func composeIndic(c *normCtx, a, b rune) (rune, bool) {
	if isMarkGC(genCat(a)) {
		return 0, false // don't recompose split matras
	}
	if a == 0x09AF && b == 0x09BC {
		return 0x09DF, true
	}
	return compose(a, b)
}
