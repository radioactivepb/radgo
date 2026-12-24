package shape

import (
	"slices"
	"sort"
)

// Feature flags for the map builder (HarfBuzz's hb_ot_map_feature_flags_t).
const (
	fNone          = 0
	fGlobal        = 0x01
	fHasFallback   = 0x02
	fManualZWNJ    = 0x04
	fManualZWJ     = 0x08
	fManualJoiners = fManualZWNJ | fManualZWJ
	fGlobalSearch  = 0x10
	fRandom        = 0x20
	fPerSyllable   = 0x40

	fGlobalManualJoiners = fGlobal | fManualJoiners
	fGlobalHasFallback   = fGlobal | fHasFallback
)

const (
	mapMaxBits  = 8
	mapMaxValue = 1<<mapMaxBits - 1
	globalShift = 31
	globalMask  = 1 << globalShift
)

// maxPlanLookups bounds the lookup numbers read from the features of one
// table to make a plan, as HarfBuzz's HB_MAX_LOOKUP_VISIT_COUNT does: a
// font can give each of thousands of features the same long list.
const maxPlanLookups = 35000

type pauseFunc func(p *plan, f *Font, b *buffer) bool

type featureInfo struct {
	tag          uint32
	seq          int
	maxValue     uint32
	flags        int
	defaultValue uint32
	stage        [2]int
}

type featureMap struct {
	tag         uint32
	index       [2]int
	stage       [2]int
	shift       uint
	mask        uint32
	mask1       uint32
	autoZWNJ    bool
	autoZWJ     bool
	random      bool
	perSyllable bool
	isGlobal    bool
}

type lookupMap struct {
	index       int
	mask        uint32
	autoZWNJ    bool
	autoZWJ     bool
	randomShift uint8
	perSyllable bool
	featureTag  uint32
}

type stageMap struct {
	lastLookup int
	pause      pauseFunc
}

type otMap struct {
	globalMask        uint32
	featureMaskStarts uint32
	features          []featureMap // sorted by tag
	lookups           [2][]lookupMap
	stages            [2][]stageMap
	chosenScript      [2]uint32
	foundScript       [2]bool
}

func (m *otMap) feature(tag uint32) *featureMap {
	i := sort.Search(len(m.features), func(i int) bool { return m.features[i].tag >= tag })
	if i < len(m.features) && m.features[i].tag == tag {
		return &m.features[i]
	}
	return nil
}

func (m *otMap) getMask(tag uint32) (mask uint32, shift uint, global bool) {
	if f := m.feature(tag); f != nil {
		return f.mask, f.shift, f.isGlobal
	}
	return 0, 0, false
}

func (m *otMap) get1Mask(tag uint32) uint32 {
	if f := m.feature(tag); f != nil {
		return f.mask1
	}
	return 0
}

func (m *otMap) featureIndex(table int, tag uint32) int {
	if f := m.feature(tag); f != nil {
		return f.index[table]
	}
	return noFeatureIndex
}

type stageInfo struct {
	index int
	pause pauseFunc
}

type mapBuilder struct {
	font         *Font
	scriptIndex  [2]int
	langIndex    [2]int
	chosenScript [2]uint32
	foundScript  [2]bool
	features     []featureInfo
	stages       [2][]stageInfo
	currentStage [2]int
	// langFeatures is featuresMap of the chosen language system of each
	// table, made once.
	langFeatures [2]map[uint32]int

	// visitLimit is the most lookup numbers compile reads from each
	// table's features, visits how many it read, and cut reports that it
	// left some out.
	visitLimit int
	visits     [2]int
	cut        bool
}

func (mb *mapBuilder) table(i int) *layoutTable {
	if i == 0 {
		return mb.font.gsub
	}
	return mb.font.gpos
}

func (mb *mapBuilder) addFeature(tag uint32, flags int, value uint32) {
	if tag == 0 {
		return
	}
	fi := featureInfo{tag: tag, seq: len(mb.features) + 1, maxValue: value, flags: flags, stage: mb.currentStage}
	if flags&fGlobal != 0 {
		fi.defaultValue = value
	}
	mb.features = append(mb.features, fi)
}

func (mb *mapBuilder) enableFeature(tag uint32, flags int, value uint32) {
	mb.addFeature(tag, flags|fGlobal, value)
}

func (mb *mapBuilder) enable(tag string)          { mb.enableFeature(tagOf(tag), fNone, 1) }
func (mb *mapBuilder) add(tag string)             { mb.addFeature(tagOf(tag), fNone, 1) }
func (mb *mapBuilder) addFlags(tag string, f int) { mb.addFeature(tagOf(tag), f, 1) }

func (mb *mapBuilder) addPause(table int, fn pauseFunc) {
	mb.stages[table] = append(mb.stages[table], stageInfo{mb.currentStage[table], fn})
	mb.currentStage[table]++
}

func (mb *mapBuilder) addGSUBPause(fn pauseFunc) { mb.addPause(0, fn) }
func (mb *mapBuilder) addGPOSPause(fn pauseFunc) { mb.addPause(1, fn) }

// tableFeatures maps the features that the chosen language system of
// table t lists to their indices.
func (mb *mapBuilder) tableFeatures(t int) map[uint32]int {
	if tb := mb.table(t); tb != nil && mb.langFeatures[t] == nil {
		mb.langFeatures[t] = tb.featuresMap(mb.scriptIndex[t], mb.langIndex[t])
	}
	return mb.langFeatures[t]
}

func (mb *mapBuilder) hasFeature(tag uint32) bool {
	for t := 0; t < 2; t++ {
		if _, ok := mb.tableFeatures(t)[tag]; ok {
			return true
		}
	}
	return false
}

func bitStorage(v uint32) uint {
	n := uint(0)
	for v != 0 {
		n++
		v >>= 1
	}
	return n
}

func (mb *mapBuilder) compile(m *otMap) {
	m.globalMask = globalMask
	m.featureMaskStarts = globalMask
	var reqIndex [2]int
	var reqTag [2]uint32
	var reqStage [2]int
	for t := 0; t < 2; t++ {
		m.chosenScript[t] = mb.chosenScript[t]
		m.foundScript[t] = mb.foundScript[t]
		reqIndex[t] = mb.table(t).requiredFeature(mb.scriptIndex[t], mb.langIndex[t])
		if reqIndex[t] != noFeatureIndex {
			reqTag[t] = mb.table(t).featureTag(reqIndex[t])
		}
	}

	// Sort features and merge duplicates.
	fs := mb.features
	sort.SliceStable(fs, func(i, j int) bool {
		if fs[i].tag != fs[j].tag {
			return fs[i].tag < fs[j].tag
		}
		return fs[i].seq < fs[j].seq
	})
	if len(fs) > 0 {
		j := 0
		for i := 1; i < len(fs); i++ {
			if fs[i].tag != fs[j].tag {
				j++
				fs[j] = fs[i]
				continue
			}
			if fs[i].flags&fGlobal != 0 {
				fs[j].flags |= fGlobal
				fs[j].maxValue = fs[i].maxValue
				fs[j].defaultValue = fs[i].defaultValue
			} else {
				fs[j].flags &^= fGlobal
				fs[j].maxValue = max(fs[j].maxValue, fs[i].maxValue)
			}
			fs[j].flags |= fs[i].flags & fHasFallback
			fs[j].stage[0] = min(fs[j].stage[0], fs[i].stage[0])
			fs[j].stage[1] = min(fs[j].stage[1], fs[i].stage[1])
		}
		fs = fs[:j+1]
	}

	featureIndices := [2]map[uint32]int{mb.tableFeatures(0), mb.tableFeatures(1)}

	nextBit := uint(4) // after HarfBuzz's three glyph flag bits
	for i := range fs {
		info := &fs[i]
		for t := 0; t < 2; t++ {
			if reqTag[t] == info.tag {
				reqStage[t] = info.stage[t]
			}
		}
		var bitsNeeded uint
		if info.flags&fGlobal != 0 && info.maxValue == 1 {
			bitsNeeded = 0
		} else {
			bitsNeeded = min(mapMaxBits, bitStorage(info.maxValue))
		}
		if info.maxValue == 0 || nextBit+bitsNeeded > globalShift {
			continue
		}
		found := false
		var index [2]int
		for t := 0; t < 2; t++ {
			if fi, ok := featureIndices[t][info.tag]; ok {
				index[t] = fi
				found = true
			} else {
				index[t] = noFeatureIndex
			}
		}
		if !found && info.flags&fGlobalSearch != 0 {
			for t := 0; t < 2; t++ {
				if tb := mb.table(t); tb != nil {
					fi, ok := tb.findFeature(info.tag)
					index[t] = fi
					found = found || ok
				}
			}
		}
		if !found && info.flags&fHasFallback == 0 {
			continue
		}
		fm := featureMap{
			tag: info.tag, index: index, stage: info.stage,
			autoZWNJ: info.flags&fManualZWNJ == 0, autoZWJ: info.flags&fManualZWJ == 0,
			random: info.flags&fRandom != 0, perSyllable: info.flags&fPerSyllable != 0,
			isGlobal: info.flags&fGlobal != 0,
		}
		if info.flags&fGlobal != 0 && info.maxValue == 1 {
			fm.shift = globalShift
			fm.mask = globalMask
		} else {
			fm.shift = nextBit
			m.featureMaskStarts |= 1 << nextBit
			fm.mask = 1<<(nextBit+bitsNeeded) - 1<<nextBit
			nextBit += bitsNeeded
			m.globalMask |= info.defaultValue << fm.shift & fm.mask
		}
		fm.mask1 = 1 << fm.shift & fm.mask
		m.features = append(m.features, fm)
	}
	sort.SliceStable(m.features, func(i, j int) bool { return m.features[i].tag < m.features[j].tag })

	mb.addGSUBPause(nil)
	mb.addGPOSPause(nil)

	for t := 0; t < 2; t++ {
		tb := mb.table(t)
		if tb == nil {
			// Keep the stage structure so pause functions still run.
			for _, s := range mb.stages[t] {
				m.stages[t] = append(m.stages[t], stageMap{0, s.pause})
			}
			continue
		}
		lookups := m.lookups[t][:0]
		stageIndex := 0
		last := 0
		// at[i] is 1 + where lookup i last went into lookups. Past last,
		// it is in this stage already: features that share a lookup are
		// merged as they come, so that repeats never pile up.
		at := make([]int32, tb.numLookups())
		addLookups := func(fi int, mask uint32, zwnj, zwj, random, perSyl bool, tag uint32) {
			var rshift uint8 = 0xFF
			if random {
				rshift = uint8(ctz(mask))
			}
			list := tb.featureLookups(fi)
			for j := 0; j < len(list); j += 2 {
				if mb.visits[t] >= mb.visitLimit {
					mb.cut = true
					break
				}
				mb.visits[t]++
				li := int(list.u16(j))
				if li >= len(at) {
					continue
				}
				if k := int(at[li]) - 1; k >= last {
					l := &lookups[k]
					l.mask |= mask
					l.randomShift = min(l.randomShift, rshift)
					l.autoZWNJ = l.autoZWNJ && zwnj
					l.autoZWJ = l.autoZWJ && zwj
					continue
				}
				lookups = append(lookups, lookupMap{li, mask, zwnj, zwj, rshift, perSyl, tag})
				at[li] = int32(len(lookups))
			}
		}
		for stage := 0; stage < mb.currentStage[t]; stage++ {
			if reqIndex[t] != noFeatureIndex && reqStage[t] == stage {
				addLookups(reqIndex[t], globalMask, true, true, false, false, 0)
			}
			for _, f := range m.features {
				if f.stage[t] == stage {
					addLookups(f.index[t], f.mask, f.autoZWNJ, f.autoZWJ, f.random, f.perSyllable, f.tag)
				}
			}
			slices.SortFunc(lookups[last:], func(a, b lookupMap) int { return a.index - b.index })
			last = len(lookups)
			if stageIndex < len(mb.stages[t]) && mb.stages[t][stageIndex].index == stage {
				m.stages[t] = append(m.stages[t], stageMap{last, mb.stages[t][stageIndex].pause})
				stageIndex++
			}
		}
		// The plan is cached: it keeps no more than it holds.
		m.lookups[t] = append(make([]lookupMap, 0, len(lookups)), lookups...)
	}
}

func ctz(v uint32) uint {
	if v == 0 {
		return 32
	}
	n := uint(0)
	for v&1 == 0 {
		v >>= 1
		n++
	}
	return n
}

func (mb *mapBuilder) disable(tag string) { mb.addFeature(tagOf(tag), fGlobal, 0) }

// featureStage returns the stage of a compiled feature in table, or -1.
func (m *otMap) featureStage(table int, tag uint32) int {
	if f := m.feature(tag); f != nil {
		return f.stage[table]
	}
	return -1
}

// stageLookups returns the lookups applied in stage of table.
func (m *otMap) stageLookups(table, stage int) []lookupMap {
	if stage < 0 || stage > len(m.stages[table]) {
		return nil
	}
	start := 0
	if stage > 0 {
		start = m.stages[table][stage-1].lastLookup
	}
	end := len(m.lookups[table])
	if stage < len(m.stages[table]) {
		end = m.stages[table][stage].lastLookup
	}
	return m.lookups[table][start:end]
}
