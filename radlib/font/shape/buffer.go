package shape

import "git.radon.win/radon/radgo/radlib/font/internal/ignorable"

// Unicode property bits kept per glyph (HarfBuzz's unicode_props).
const (
	upropsGenCat       = 0x001F
	upropsIgnorable    = 0x0020
	upropsHidden       = 0x0040
	upropsContinuation = 0x0080
	upropsCfZWJ        = 0x0100
	upropsCfZWNJ       = 0x0200
	upropsCfVS         = 0x0400
)

// Buffer scratch flags.
const (
	scratchHasNonASCII = 1 << iota
	scratchHasDefaultIgnorables
	scratchHasSpaceFallback
	scratchHasGPOSAttachment
	scratchHasCGJ
	scratchHasContinuations
	scratchHasFractionSlash
	scratchHasVSFallback
	scratchHasBrokenSyllable
	scratchShaper0
	scratchShaper1
)

const isLigBase = 0x10

type glyphInfo struct {
	cp        uint32 // code point, then glyph ID once mapped
	mask      uint32
	cluster   int
	uprops    uint16
	gprops    uint16
	lprops    uint8
	syllable  uint8
	aux       uint8 // shaper scratch (Indic/Khmer/Myanmar/USE category)
	aux2      uint8 // shaper scratch (Arabic action; Indic/Myanmar position)
	normGlyph uint32
}

type glyphPos struct {
	xAdv, yAdv, xOff, yOff int32
	chain                  int16
	attachType             uint8
}

const (
	attachTypeMark    = 1
	attachTypeCursive = 2
)

// Cluster levels, as in HarfBuzz.
const (
	ClusterMonotoneGraphemes  = 0
	ClusterMonotoneCharacters = 1
	ClusterCharacters         = 2
	ClusterGraphemes          = 3
)

type buffer struct {
	info, out  []glyphInfo
	pos        []glyphPos
	haveOutput bool
	idx        int

	dir          Direction
	script       string
	clusterLevel int
	bot, eot     bool
	preserveDI   bool // keep default ignorables visible
	removeDI     bool // delete default ignorables
	noDotted     bool
	context      [2][]rune
	invisible    uint32
	notFound     uint32
	notFoundVS   int64 // -1: none

	scratch     uint32
	serial      uint32
	maxOps      int
	maxLen      int
	overLen     int // the length that went past maxLen; 0 when none did
	successful  bool
	randomState uint32

	// posBufs[d] holds matched positions for contextual lookups nested d
	// deep; see applyCtx.posBuf.
	posBufs  [][]int
	posDepth int
}

func (b *buffer) cur() *glyphInfo  { return &b.info[b.idx] }
func (b *buffer) prev() *glyphInfo { return &b.out[len(b.out)-1] }

func (b *buffer) clusterLevelMonotone() bool {
	return b.clusterLevel == ClusterMonotoneGraphemes || b.clusterLevel == ClusterMonotoneCharacters
}

func (b *buffer) clusterLevelGraphemes() bool {
	return b.clusterLevel == ClusterMonotoneGraphemes || b.clusterLevel == ClusterGraphemes
}

func (b *buffer) nextSerial() uint32 {
	b.serial++
	return b.serial
}

func (b *buffer) clearOutput() {
	b.haveOutput = true
	b.out = b.out[:0]
}

func (b *buffer) clearPositions() {
	b.haveOutput = false
	if cap(b.pos) >= len(b.info) {
		b.pos = b.pos[:len(b.info)]
		clear(b.pos)
	} else {
		b.pos = make([]glyphPos, len(b.info))
	}
}

// sync makes the output the new input.
func (b *buffer) sync() {
	if !b.haveOutput {
		return
	}
	b.haveOutput = false
	if b.successful {
		// The rest of the input counts against the limit too: else
		// each lookup that stays just below it adds as much again.
		b.out = append(b.out, b.info[b.idx:]...)
		b.checkLen()
	}
	if b.successful {
		b.info, b.out = b.out, b.info[:0]
	}
	b.idx = 0
}

func (b *buffer) backtrackLen() int {
	if b.haveOutput {
		return len(b.out)
	}
	return b.idx
}

func (b *buffer) lookaheadLen() int { return len(b.info) - b.idx }

// outInfo is the slice that backtracking reads: the output buffer while
// one is active, else the input itself.
func (b *buffer) outInfo() []glyphInfo {
	if b.haveOutput {
		return b.out
	}
	return b.info
}

func (b *buffer) nextGlyph() {
	if b.haveOutput {
		b.out = append(b.out, b.info[b.idx])
	}
	b.idx++
}

func (b *buffer) nextGlyphs(n int) {
	if b.haveOutput {
		b.out = append(b.out, b.info[b.idx:b.idx+n]...)
	}
	b.idx += n
}

func (b *buffer) skipGlyph() { b.idx++ }

func (b *buffer) replaceGlyph(g uint32) {
	gi := b.info[b.idx]
	gi.cp = g
	b.out = append(b.out, gi)
	b.idx++
}

func (b *buffer) outputGlyph(g uint32) {
	var gi glyphInfo
	if b.idx < len(b.info) {
		gi = b.info[b.idx]
	} else if len(b.out) > 0 {
		gi = b.out[len(b.out)-1]
	}
	gi.cp = g
	b.out = append(b.out, gi)
	b.checkLen()
}

func (b *buffer) outputInfo(gi glyphInfo) {
	b.out = append(b.out, gi)
	b.checkLen()
}

func (b *buffer) copyGlyph() {
	b.out = append(b.out, b.info[b.idx])
	b.checkLen()
}

// checkLen stops shaping when substitutions grow the buffer too far.
func (b *buffer) checkLen() {
	if len(b.out) > b.maxLen {
		b.successful = false
		b.overLen = max(b.overLen, len(b.out))
	}
}

// replaceGlyphs replaces numIn input glyphs with the given output glyphs.
func (b *buffer) replaceGlyphs(numIn int, glyphs []uint32) {
	b.mergeClusters(b.idx, b.idx+numIn)
	var orig glyphInfo
	if b.idx < len(b.info) {
		orig = b.info[b.idx]
	} else {
		orig = b.out[len(b.out)-1]
	}
	for _, g := range glyphs {
		gi := orig
		gi.cp = g
		b.out = append(b.out, gi)
	}
	b.idx += numIn
	b.checkLen()
}

// moveTo moves the cursor so that i glyphs are behind it (counted in the
// output).
func (b *buffer) moveTo(i int) bool {
	if !b.haveOutput {
		b.idx = i
		return true
	}
	if !b.successful {
		return false
	}
	if n := len(b.out); n < i {
		count := i - n
		if b.idx+count > len(b.info) {
			return false
		}
		b.maxOps -= count
		if b.maxOps < 0 {
			b.successful = false
			return false
		}
		b.out = append(b.out, b.info[b.idx:b.idx+count]...)
		b.idx += count
	} else if n > i {
		count := n - i
		b.maxOps -= count
		if b.maxOps < 0 {
			b.successful = false
			return false
		}
		if b.idx < count {
			// Make room in front of the cursor.
			b.maxOps -= len(b.info) - b.idx
			if b.maxOps < 0 {
				b.successful = false
				return false
			}
			ni := make([]glyphInfo, count+len(b.info)-b.idx, count+len(b.info)-b.idx+32)
			copy(ni[count:], b.info[b.idx:])
			b.info = ni
			b.idx = count
		}
		b.idx -= count
		copy(b.info[b.idx:], b.out[i:])
		b.out = b.out[:i]
	}
	return true
}

func (b *buffer) setCluster(gi *glyphInfo, cluster int) { gi.cluster = cluster }

func (b *buffer) mergeClusters(start, end int) {
	if end-start < 2 || !b.clusterLevelMonotone() {
		return
	}
	b.mergeClustersImpl(start, end)
}

func (b *buffer) mergeGraphemeClusters(start, end int) {
	if end-start < 2 || !b.clusterLevelGraphemes() {
		return
	}
	b.mergeClustersImpl(start, end)
}

func (b *buffer) mergeClustersImpl(start, end int) {
	if !b.successful {
		return
	}
	info := b.info
	cluster := info[start].cluster
	for i := start + 1; i < end; i++ {
		cluster = min(cluster, info[i].cluster)
	}
	if cluster != info[end-1].cluster {
		for end < len(info) && info[end-1].cluster == info[end].cluster {
			end++
		}
	}
	if cluster != info[start].cluster {
		for b.idx < start && info[start-1].cluster == info[start].cluster {
			start--
		}
	}
	j := len(b.out)
	if b.haveOutput && b.idx == start && info[start].cluster != cluster {
		for ; j > 0 && b.out[j-1].cluster == info[start].cluster; j-- {
			b.out[j-1].cluster = cluster
		}
	}
	b.maxOps -= (end - start) + (len(b.out) - j)
	if b.maxOps < 0 {
		b.successful = false
	}
	for i := start; i < end; i++ {
		info[i].cluster = cluster
	}
}

func (b *buffer) mergeOutClusters(start, end int) {
	if end-start < 2 || !b.clusterLevelMonotone() {
		return
	}
	b.mergeOutClustersImpl(start, end)
}

func (b *buffer) mergeOutGraphemeClusters(start, end int) {
	if end-start < 2 || !b.clusterLevelGraphemes() {
		return
	}
	b.mergeOutClustersImpl(start, end)
}

func (b *buffer) mergeOutClustersImpl(start, end int) {
	if !b.successful {
		return
	}
	out := b.out
	cluster := out[start].cluster
	for i := start + 1; i < end; i++ {
		cluster = min(cluster, out[i].cluster)
	}
	if cluster != out[start].cluster {
		for start > 0 && out[start-1].cluster == out[start].cluster {
			start--
		}
	}
	if cluster != out[end-1].cluster {
		for end < len(out) && out[end-1].cluster == out[end].cluster {
			end++
		}
	}
	j := b.idx
	if end == len(out) {
		for ; j < len(b.info) && b.info[j].cluster == out[end-1].cluster; j++ {
			b.info[j].cluster = cluster
		}
	}
	b.maxOps -= (end - start) + (j - b.idx)
	if b.maxOps < 0 {
		b.successful = false
	}
	for i := start; i < end; i++ {
		out[i].cluster = cluster
	}
}

// deleteGlyph removes the current glyph, merging its cluster into a
// neighbour.
func (b *buffer) deleteGlyph() {
	cluster := b.info[b.idx].cluster
	switch {
	case (b.idx+1 < len(b.info) && cluster == b.info[b.idx+1].cluster) ||
		(len(b.out) > 0 && cluster == b.out[len(b.out)-1].cluster):
		// cluster survives
	case len(b.out) > 0:
		if cluster < b.out[len(b.out)-1].cluster && b.successful {
			old := b.out[len(b.out)-1].cluster
			i := len(b.out)
			for ; i > 0 && b.out[i-1].cluster == old; i-- {
				b.out[i-1].cluster = cluster
			}
			b.maxOps -= len(b.out) - i
			if b.maxOps < 0 {
				b.successful = false
			}
		}
	case b.idx+1 < len(b.info):
		b.mergeClusters(b.idx, b.idx+2)
	}
	b.skipGlyph()
}

// deleteGlyphsInplace removes glyphs matching filter, and their positions
// once there are any.
func (b *buffer) deleteGlyphsInplace(filter func(*glyphInfo) bool) {
	j := 0
	info := b.info
	positioned := len(b.pos) == len(info)
	for i := range info {
		if filter(&info[i]) {
			cluster := info[i].cluster
			if i+1 < len(info) && cluster == info[i+1].cluster {
				continue
			}
			if j > 0 {
				if cluster < info[j-1].cluster && b.successful {
					old := info[j-1].cluster
					k := j
					for ; k > 0 && info[k-1].cluster == old; k-- {
						info[k-1].cluster = cluster
					}
				}
				continue
			}
			if i+1 < len(info) {
				b.mergeClusters(i, i+2)
			}
			continue
		}
		if j != i {
			info[j] = info[i]
			if positioned {
				b.pos[j] = b.pos[i]
			}
		}
		j++
	}
	b.info = info[:j]
	if positioned {
		b.pos = b.pos[:j]
	}
}

// sort is a stable insertion sort that merges the clusters of moved
// glyphs.
func (b *buffer) sort(start, end int, less func(a, c *glyphInfo) bool) {
	for i := start + 1; i < end; i++ {
		j := i
		for j > start && less(&b.info[i], &b.info[j-1]) {
			j--
		}
		if i == j {
			continue
		}
		b.mergeClusters(j, i+1)
		t := b.info[i]
		copy(b.info[j+1:i+1], b.info[j:i])
		b.info[j] = t
	}
}

func (b *buffer) reverseRange(start, end int) {
	for i, j := start, end-1; i < j; i, j = i+1, j-1 {
		b.info[i], b.info[j] = b.info[j], b.info[i]
	}
	if len(b.pos) >= end {
		for i, j := start, end-1; i < j; i, j = i+1, j-1 {
			b.pos[i], b.pos[j] = b.pos[j], b.pos[i]
		}
	}
}

func (b *buffer) reverse() { b.reverseRange(0, len(b.info)) }

// reverseGroups reverses the order of groups while keeping each group's
// internal order.
func (b *buffer) reverseGroups(group func(a, c *glyphInfo) bool, merge bool) {
	n := len(b.info)
	if n == 0 {
		return
	}
	start := 0
	for i := 1; i < n; i++ {
		if !group(&b.info[i-1], &b.info[i]) {
			if merge {
				b.mergeClusters(start, i)
			}
			b.reverseRange(start, i)
			start = i
		}
	}
	if merge {
		b.mergeClusters(start, n)
	}
	b.reverseRange(start, n)
	b.reverse()
}

// setMasks sets value under mask for glyphs whose cluster lies in
// [cstart, cend).
func (b *buffer) setMasks(value, mask uint32, cstart, cend int) {
	if mask == 0 {
		return
	}
	value &= mask
	for i := range b.info {
		if cstart <= b.info[i].cluster && b.info[i].cluster < cend {
			b.info[i].mask = b.info[i].mask&^mask | value
		}
	}
}

// groupEnd returns the end of the group starting at start.
func (b *buffer) groupEnd(start int, group func(a, c *glyphInfo) bool) int {
	end := start + 1
	for end < len(b.info) && group(&b.info[start], &b.info[end]) {
		end++
	}
	return end
}

func sameCluster(a, c *glyphInfo) bool { return a.cluster == c.cluster }

func (b *buffer) clusterEnd(start int) int { return b.groupEnd(start, sameCluster) }

// Glyph info helpers (HarfBuzz's _hb_glyph_info_* functions).

func (g *glyphInfo) genCat() uint8         { return uint8(g.uprops & upropsGenCat) }
func (g *glyphInfo) setGenCat(gc uint8)    { g.uprops = uint16(gc) | g.uprops&(0xFF&^upropsGenCat) }
func (g *glyphInfo) isUnicodeMark() bool   { return isMarkGC(g.genCat()) }
func (g *glyphInfo) isUnicodeSpace() bool  { return g.genCat() == gcSpaceSeparator }
func (g *glyphInfo) isUnicodeFormat() bool { return g.genCat() == gcFormat }
func (g *glyphInfo) isZWNJ() bool          { return g.isUnicodeFormat() && g.uprops&upropsCfZWNJ != 0 }
func (g *glyphInfo) isZWJ() bool           { return g.isUnicodeFormat() && g.uprops&upropsCfZWJ != 0 }
func (g *glyphInfo) isJoiner() bool {
	return g.isUnicodeFormat() && g.uprops&(upropsCfZWNJ|upropsCfZWJ) != 0
}
func (g *glyphInfo) isHidden() bool       { return g.uprops&upropsHidden != 0 }
func (g *glyphInfo) unhide()              { g.uprops &^= upropsHidden }
func (g *glyphInfo) isContinuation() bool { return g.uprops&upropsContinuation != 0 }
func (g *glyphInfo) setContinuation()     { g.uprops |= upropsContinuation }
func (g *glyphInfo) substituted() bool    { return g.gprops&glyphPropsSubstituted != 0 }
func (g *glyphInfo) ligated() bool        { return g.gprops&glyphPropsLigated != 0 }
func (g *glyphInfo) multiplied() bool     { return g.gprops&glyphPropsMultiplied != 0 }
func (g *glyphInfo) isBaseGlyph() bool    { return g.gprops&glyphPropsBase != 0 }
func (g *glyphInfo) isLigature() bool     { return g.gprops&glyphPropsLigature != 0 }
func (g *glyphInfo) isMark() bool         { return g.gprops&glyphPropsMark != 0 }
func (g *glyphInfo) clearSubstituted()    { g.gprops &^= glyphPropsSubstituted }
func (g *glyphInfo) clearLigatedMultiplied() {
	g.gprops &^= glyphPropsLigated | glyphPropsMultiplied
}

func (g *glyphInfo) isDefaultIgnorable() bool {
	return g.uprops&upropsIgnorable != 0 && !g.substituted()
}

func (g *glyphInfo) modifiedCCC() uint8 {
	if g.isUnicodeMark() {
		return uint8(g.uprops >> 8)
	}
	return 0
}

func (g *glyphInfo) setModifiedCCC(c uint8) {
	if g.isUnicodeMark() {
		g.uprops = uint16(c)<<8 | g.uprops&0xFF
	}
}

func (g *glyphInfo) spaceFallbackType() uint8 {
	if g.isUnicodeSpace() {
		return uint8(g.uprops >> 8)
	}
	return notSpace
}

func (g *glyphInfo) isVariationSelector() bool {
	return g.genCat() == gcFormat && g.uprops&upropsCfVS != 0
}

func (g *glyphInfo) setVariationSelector(customize bool) {
	if customize {
		g.setGenCat(gcFormat)
		g.uprops |= upropsCfVS
	} else {
		g.setGenCat(gcNonSpacingMark)
	}
}

func (g *glyphInfo) ligID() uint8 { return g.lprops >> 5 }

func (g *glyphInfo) ligComp() uint8 {
	if g.lprops&isLigBase != 0 {
		return 0
	}
	return g.lprops & 0x0F
}

func (g *glyphInfo) ligNumComps() uint8 {
	if g.gprops&glyphPropsLigature != 0 && g.lprops&isLigBase != 0 {
		return g.lprops & 0x0F
	}
	return 1
}

func (g *glyphInfo) ligNumCompsInLigation() uint8 {
	if g.multiplied() && g.ligComp() != 0 {
		return 0
	}
	return g.ligNumComps()
}

func (g *glyphInfo) setLigPropsForLigature(id, n uint8) { g.lprops = id<<5 | isLigBase | n&0x0F }
func (g *glyphInfo) setLigPropsForMark(id, comp uint8)  { g.lprops = id<<5 | comp&0x0F }
func (g *glyphInfo) setLigPropsForComponent(comp uint8) { g.setLigPropsForMark(0, comp) }

func (b *buffer) setContinuation(g *glyphInfo) {
	b.scratch |= scratchHasContinuations
	g.uprops |= upropsContinuation
}

func (b *buffer) allocateLigID() uint8 {
	for {
		if id := uint8(b.nextSerial() & 7); id != 0 {
			return id
		}
	}
}

// setUnicodeProps fills in a glyph's Unicode properties from its code
// point.
func (b *buffer) setUnicodeProps(g *glyphInfo) {
	u := rune(g.cp)
	gc := genCat(u)
	props := uint16(gc)
	if u >= 0x80 {
		b.scratch |= scratchHasNonASCII
		if ignorable.Default(u) {
			b.scratch |= scratchHasDefaultIgnorables
			props |= upropsIgnorable
			switch {
			case u == 0x200C:
				props |= upropsCfZWNJ
			case u == 0x200D:
				props |= upropsCfZWJ
			case (u >= 0x180B && u <= 0x180D) || u == 0x180F:
				props |= upropsHidden
			case u >= 0xE0020 && u <= 0xE007F:
				props |= upropsHidden
			case u == 0x034F:
				b.scratch |= scratchHasCGJ
				props |= upropsHidden
			}
		}
		if isMarkGC(gc) {
			b.scratch |= scratchHasContinuations
			props |= upropsContinuation
			props |= uint16(modifiedCCC(u)) << 8
		}
	}
	g.uprops = props
}
