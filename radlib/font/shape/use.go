package shape

// Universal Shaping Engine, after HarfBuzz's hb-ot-shaper-use.cc.
// glyphInfo.aux holds the USE category; aux2 the Arabic joining action for
// scripts that join.

var shaperUSE = &shaper{
	name:             "use",
	collectFeatures:  collectFeaturesUSE,
	dataCreate:       dataCreateUSE,
	preprocessText:   preprocessVowelConstraints,
	compose:          composeIndic,
	setupMasks:       setupMasksUSE,
	normPref:         normComposedDiacriticsNoShortCircuit,
	zeroWidthMarks:   zeroMarksByGDEFEarly,
	fallbackPosition: false,
}

var useTopographicalFeatures = [...]string{"isol", "init", "medi", "fina"}

const (
	joiningFormIsol = iota
	joiningFormInit
	joiningFormMedi
	joiningFormFina
	joiningFormNone
)

func collectFeaturesUSE(pl *planner) {
	mb := &pl.mb
	mb.addGSUBPause(setupSyllablesUSE)
	// Default glyph pre-processing group.
	mb.enableFeature(tagOf("locl"), fPerSyllable, 1)
	mb.enableFeature(tagOf("ccmp"), fPerSyllable, 1)
	mb.enableFeature(tagOf("nukt"), fPerSyllable, 1)
	mb.enableFeature(tagOf("akhn"), fManualZWJ|fPerSyllable, 1)
	// Reordering group.
	mb.addGSUBPause(clearSubstitutionFlags)
	mb.addFeature(tagOf("rphf"), fManualZWJ|fPerSyllable, 1)
	mb.addGSUBPause(recordRphfUSE)
	mb.addGSUBPause(clearSubstitutionFlags)
	mb.enableFeature(tagOf("pref"), fManualZWJ|fPerSyllable, 1)
	mb.addGSUBPause(recordPrefUSE)
	// Orthographic unit shaping group.
	for _, t := range []string{"rkrf", "abvf", "blwf", "half", "pstf", "vatu", "cjct"} {
		mb.enableFeature(tagOf(t), fManualZWJ|fPerSyllable, 1)
	}
	mb.addGSUBPause(reorderUSE)
	mb.addGSUBPause(clearSyllables)
	// Topographical features.
	for _, t := range useTopographicalFeatures {
		mb.add(t)
	}
	mb.addGSUBPause(nil)
	// Standard typographic presentation.
	for _, t := range []string{"abvs", "blws", "haln", "pres", "psts"} {
		mb.enableFeature(tagOf(t), fManualZWJ, 1)
	}
}

type usePlan struct {
	rphfMask uint32
	arabic   *arabicPlan
}

func hasArabicJoining(script string) bool {
	switch script {
	case "Adlm", "Arab", "Chrs", "Rohg", "Mand", "Mani", "Mong", "Nkoo", "Ougr", "Phag", "Phlp", "Sogd", "Syrc":
		return true
	}
	return false
}

func dataCreateUSE(p *plan) any {
	up := &usePlan{rphfMask: p.m.get1Mask(tagOf("rphf"))}
	if hasArabicJoining(p.props.script) {
		up.arabic = dataCreateArabic(p).(*arabicPlan)
	}
	return up
}

func setupMasksUSE(p *plan, b *buffer, _ *Font) {
	up := p.data.(*usePlan)
	if up.arabic != nil {
		setupMasksArabicPlan(up.arabic, b, p.props.script)
	}
	for i := range b.info {
		b.info[i].aux = useCategory(rune(b.info[i].cp))
	}
}

func setupRphfMask(up *usePlan, b *buffer) {
	mask := up.rphfMask
	if mask == 0 {
		return
	}
	info := b.info
	forEachSyllable(b, func(start, end int) {
		limit := min(3, end-start)
		if info[start].aux == ucR {
			limit = 1
		}
		for i := start; i < start+limit; i++ {
			info[i].mask |= mask
		}
	})
}

func setupTopographicalMasks(p *plan, b *buffer) {
	up := p.data.(*usePlan)
	if up.arabic != nil {
		return
	}
	var masks [4]uint32
	all := uint32(0)
	for i, t := range useTopographicalFeatures {
		mask, shift, global := p.m.getMask(tagOf(t))
		if mask != 0 && !global {
			masks[i] = 1 << shift
		}
		all |= masks[i]
	}
	if all == 0 {
		return
	}
	other := ^all
	lastStart := 0
	lastForm := joiningFormNone
	info := b.info
	forEachSyllable(b, func(start, end int) {
		typ := info[start].syllable & 0x0F
		// Generic bases take marks but don't join their neighbours.
		base := start
		if info[base].aux == ucR || info[base].aux == ucCS {
			base++
		}
		if base < end && info[base].aux == ucGB {
			typ = useNonCluster
		}
		switch typ {
		case useHieroglyphCluster, useNonCluster, useSymbolCluster:
			lastForm = joiningFormNone
		case useViramaTerminatedCluster, useSakotTerminatedCluster, useStandardCluster,
			useNumberJoinerTerminatedCluster, useNumeralCluster, useBrokenCluster:
			join := lastForm == joiningFormFina || lastForm == joiningFormIsol
			if join {
				if lastForm == joiningFormFina {
					lastForm = joiningFormMedi
				} else {
					lastForm = joiningFormInit
				}
				for i := lastStart; i < start; i++ {
					info[i].mask = info[i].mask&other | masks[lastForm]
				}
			}
			lastForm = joiningFormIsol
			if join {
				lastForm = joiningFormFina
			}
			for i := start; i < end; i++ {
				info[i].mask = info[i].mask&other | masks[lastForm]
			}
		}
		lastStart = start
		// A ZWNJ can be kept inside the preceding syllable.
		for i := start; i < end; i++ {
			if info[i].aux == ucZWNJ {
				lastForm = joiningFormNone
				break
			}
		}
	})
}

func setupSyllablesUSE(p *plan, _ *Font, b *buffer) bool {
	info := b.info
	// The machine skips CGJs, and ZWNJs that come before a mark.
	pos := make([]int, 0, len(info)+1)
	for i := range info {
		if info[i].aux == ucCGJ {
			continue
		}
		if info[i].aux == ucZWNJ {
			keep := true
			for j := i + 1; j < len(info); j++ {
				if info[j].aux != ucCGJ {
					keep = !info[j].isUnicodeMark()
					break
				}
			}
			if !keep {
				continue
			}
		}
		pos = append(pos, i)
	}
	n := len(pos)
	pos = append(pos, len(info))
	if useMachine.run(info, pos, n, func(i int) uint8 { return info[pos[i]].aux }) {
		b.scratch |= scratchHasBrokenSyllable
	}
	forEachSyllable(b, func(start, end int) { recordCut(b, start, end) })
	up := p.data.(*usePlan)
	setupRphfMask(up, b)
	setupTopographicalMasks(p, b)
	return false
}

func clearSubstitutionFlags(_ *plan, _ *Font, b *buffer) bool {
	for i := range b.info {
		b.info[i].clearSubstituted()
	}
	return false
}

func recordRphfUSE(p *plan, _ *Font, b *buffer) bool {
	mask := p.data.(*usePlan).rphfMask
	if mask == 0 {
		return false
	}
	info := b.info
	forEachSyllable(b, func(start, end int) {
		// Mark a substituted repha as R.
		for i := start; i < end && info[i].mask&mask != 0; i++ {
			if info[i].substituted() {
				info[i].aux = ucR
				break
			}
		}
	})
	return false
}

func recordPrefUSE(_ *plan, _ *Font, b *buffer) bool {
	info := b.info
	forEachSyllable(b, func(start, end int) {
		// A substituted pref behaves like VPre.
		for i := start; i < end; i++ {
			if info[i].substituted() {
				info[i].aux = ucVPre
				break
			}
		}
	})
	return false
}

func isHalantUSE(gi *glyphInfo) bool {
	return (gi.aux == ucH || gi.aux == ucHVM || gi.aux == ucIS) && !gi.ligated()
}

const usePostBaseFlags = uint64(1)<<ucFAbv | 1<<ucFBlw | 1<<ucFPst | 1<<ucFMAbv | 1<<ucFMBlw | 1<<ucFMPst |
	1<<ucMAbv | 1<<ucMBlw | 1<<ucMPst | 1<<ucMPre | 1<<ucVAbv | 1<<ucVBlw | 1<<ucVPst | 1<<ucVPre |
	1<<ucVMAbv | 1<<ucVMBlw | 1<<ucVMPst | 1<<ucVMPre

func flag64(c uint8) uint64 {
	if c < 64 {
		return 1 << c
	}
	return 0
}

func reorderSyllableUSE(b *buffer, start, end int) {
	switch b.info[start].syllable & 0x0F {
	case useViramaTerminatedCluster, useSakotTerminatedCluster, useStandardCluster, useSymbolCluster, useBrokenCluster:
	default:
		return
	}
	info := b.info
	// Move a repha towards the end, before the first post-base glyph.
	if info[start].aux == ucR && end-start > 1 {
		for i := start + 1; i < end; i++ {
			postBase := flag64(info[i].aux)&usePostBaseFlags != 0 || isHalantUSE(&info[i])
			if postBase || i == end-1 {
				if postBase {
					i--
				}
				b.mergeClusters(start, i+1)
				t := info[start]
				copy(info[start:i], info[start+1:i+1])
				info[i] = t
				break
			}
		}
	}
	// Move pre-base vowels back, after the last halant.
	j := start
	for i := start; i < end; i++ {
		if isHalantUSE(&info[i]) {
			j = i + 1
		} else if (info[i].aux == ucVPre || info[i].aux == ucVMPre) && info[i].ligComp() == 0 && j < i {
			b.mergeClusters(j, i+1)
			t := info[i]
			copy(info[j+1:i+1], info[j:i])
			info[j] = t
		}
	}
}

func reorderUSE(_ *plan, f *Font, b *buffer) bool {
	ret := insertDottedCircles(f, b, b.scratch&scratchHasBrokenSyllable != 0, useBrokenCluster, ucB, ucR, -1, -1, -1)
	forEachSyllable(b, func(start, end int) { reorderSyllableUSE(b, start, end) })
	return ret
}
