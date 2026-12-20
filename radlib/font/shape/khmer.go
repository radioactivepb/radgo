package shape

// Khmer shaper, after HarfBuzz's hb-ot-shaper-khmer.cc. glyphInfo.aux
// holds the Khmer category.

var khmerFeatures = [...]indicFeature{
	{"pref", fManualJoiners | fPerSyllable},
	{"blwf", fManualJoiners | fPerSyllable},
	{"abvf", fManualJoiners | fPerSyllable},
	{"pstf", fManualJoiners | fPerSyllable},
	{"cfar", fManualJoiners | fPerSyllable},
	{"pres", fGlobalManualJoiners},
	{"abvs", fGlobalManualJoiners},
	{"blws", fGlobalManualJoiners},
	{"psts", fGlobalManualJoiners},
}

const (
	khmerPREF = iota
	khmerBLWF
	khmerABVF
	khmerPSTF
	khmerCFAR

	khmerBasicFeatures = 5
	khmerNumFeatures   = len(khmerFeatures)
)

var shaperKhmer = &shaper{
	name:            "khmer",
	collectFeatures: collectFeaturesKhmer,
	overrideFeatures: func(pl *planner) {
		pl.mb.enable("clig")
		pl.mb.disable("liga")
	},
	dataCreate:       dataCreateKhmer,
	decompose:        decomposeKhmer,
	compose:          composeIndic,
	setupMasks:       setupMasksKhmer,
	normPref:         normComposedDiacriticsNoShortCircuit,
	zeroWidthMarks:   zeroMarksNone,
	fallbackPosition: false,
}

func collectFeaturesKhmer(pl *planner) {
	mb := &pl.mb
	mb.addGSUBPause(setupSyllablesKhmer)
	mb.addGSUBPause(reorderKhmer)
	mb.enableFeature(tagOf("locl"), fPerSyllable, 1)
	mb.enableFeature(tagOf("ccmp"), fPerSyllable, 1)
	i := 0
	for ; i < khmerBasicFeatures; i++ {
		mb.addFeature(tagOf(khmerFeatures[i].tag), khmerFeatures[i].flags, 1)
	}
	mb.addGSUBPause(clearSyllables)
	for ; i < khmerNumFeatures; i++ {
		mb.addFeature(tagOf(khmerFeatures[i].tag), khmerFeatures[i].flags, 1)
	}
}

type khmerPlan struct{ masks [khmerNumFeatures]uint32 }

func dataCreateKhmer(p *plan) any {
	kp := &khmerPlan{}
	for i, f := range khmerFeatures {
		if f.flags&fGlobal == 0 {
			kp.masks[i] = p.m.get1Mask(tagOf(f.tag))
		}
	}
	return kp
}

func setupMasksKhmer(_ *plan, b *buffer, _ *Font) {
	for i := range b.info {
		b.info[i].aux = uint8(indicCategories(rune(b.info[i].cp)))
	}
}

func setupSyllablesKhmer(_ *plan, _ *Font, b *buffer) bool {
	info := b.info
	if khmerMachine.run(info, nil, len(info), func(i int) uint8 { return info[i].aux }) {
		b.scratch |= scratchHasBrokenSyllable
	}
	forEachSyllable(b, func(start, end int) { recordCut(b, start, end) })
	return false
}

func reorderConsonantSyllableKhmer(kp *khmerPlan, b *buffer, start, end int) {
	info := b.info
	mask := kp.masks[khmerBLWF] | kp.masks[khmerABVF] | kp.masks[khmerPSTF]
	for i := start + 1; i < end; i++ {
		info[i].mask |= mask
	}
	numCoengs := 0
	for i := start + 1; i < end; i++ {
		if info[i].aux == kcH && numCoengs < 2 && i+1 < end {
			numCoengs++
			if info[i+1].aux == kcRa {
				// Coeng,Ro goes to the front, with pref.
				info[i].mask |= kp.masks[khmerPREF]
				info[i+1].mask |= kp.masks[khmerPREF]
				b.mergeClusters(start, i+2)
				t0, t1 := info[i], info[i+1]
				copy(info[start+2:i+2], info[start:i])
				info[start], info[start+1] = t0, t1
				if kp.masks[khmerCFAR] != 0 {
					for j := i + 2; j < end; j++ {
						info[j].mask |= kp.masks[khmerCFAR]
					}
				}
				numCoengs = 2
			}
		} else if info[i].aux == kcVPre {
			b.mergeClusters(start, i+1)
			t := info[i]
			copy(info[start+1:i+1], info[start:i])
			info[start] = t
		}
	}
}

func reorderKhmer(p *plan, f *Font, b *buffer) bool {
	ret := insertDottedCircles(f, b, b.scratch&scratchHasBrokenSyllable != 0, khmerBrokenCluster, kcDOTTEDCIRCLE, -1, -1, -1, -1)
	kp := p.data.(*khmerPlan)
	forEachSyllable(b, func(start, end int) {
		switch b.info[start].syllable & 0x0F {
		case khmerBrokenCluster, khmerConsonantSyllable:
			reorderConsonantSyllableKhmer(kp, b, start, end)
		}
	})
	return ret
}

func decomposeKhmer(_ *normCtx, ab rune) (rune, rune, bool) {
	switch ab {
	case 0x17BE, 0x17BF, 0x17C0, 0x17C4, 0x17C5: // split vowels
		return 0x17C1, ab, true
	}
	return decompose(ab)
}
