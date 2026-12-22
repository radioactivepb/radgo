package shape

import "sort"

// Apple's extended glyph metamorphosis table (morx), after HarfBuzz's
// hb-aat-layout-morx-table.hh, hb-aat-layout-common.hh and hb-aat-map.cc.
//
// It is used for fonts that have a morx table and no GSUB, such as Apple
// Color Emoji, whose skin tones, flags, keycaps and families are morx
// ligatures. A font with both keeps using GSUB (HarfBuzz prefers morx
// for horizontal text), so its shaping stays as it was.

const (
	deletedGlyph = 0xFFFF // left where a ligature took a component

	aatClassEndOfText   = 0
	aatClassOutOfBounds = 1
	aatClassDeleted     = 2

	aatDontAdvance = 0x4000

	// maxAATStay is how often in a row a state machine may look at the
	// same place in the text without advancing (DontAdvance). One that
	// stays longer is stuck, and is moved on.
	maxAATStay = 1024

	// maxAATContext is how many components a ligature, or glyphs a
	// rearrangement, may span.
	maxAATContext = 64
)

// morxTable is a parsed morx table: its chains, with the features that
// turn their subtables on and off.
type morxTable struct {
	chains []morxChain
	feat   data
}

type morxChain struct {
	defaultFlags uint32
	features     data // 12 bytes each
	subtables    []morxSubtable
}

type morxSubtable struct {
	coverage uint32
	flags    uint32
	body     data
}

// parseMorx returns nil for a table without chains. What a chain or a
// subtable claims beyond the table's end is dropped.
func parseMorx(m, feat data) *morxTable {
	if len(m) < 8 || m.u16(0) < 2 {
		return nil
	}
	t := &morxTable{feat: feat}
	off := 8
	for i := uint32(0); i < m.u32(4) && len(m)-off >= 16; i++ {
		length := m.u32(off + 4)
		if length < 16 || uint64(length) > uint64(len(m)-off) {
			break
		}
		cd := m[off : off+int(length)]
		off += int(length)
		c := morxChain{defaultFlags: cd.u32(0)}
		nf := uint64(cd.u32(8))
		if nf*12 > uint64(len(cd)-16) {
			break
		}
		p := 16 + int(nf)*12
		c.features = cd[16:p]
		for j := uint32(0); j < cd.u32(12) && len(cd)-p >= 12; j++ {
			sl := cd.u32(p)
			if sl < 12 || uint64(sl) > uint64(len(cd)-p) {
				break
			}
			c.subtables = append(c.subtables, morxSubtable{
				coverage: cd.u32(p + 4), flags: cd.u32(p + 8), body: cd[p+12 : p+int(sl)],
			})
			p += int(sl)
		}
		t.chains = append(t.chains, c)
	}
	if len(t.chains) == 0 {
		return nil
	}
	return t
}

// aatSetting is a feature type and one of its settings (selectors).
type aatSetting struct{ typ, setting uint16 }

// aatFeature gives the settings that turn an OpenType feature on and off
// in an AAT font.
type aatFeature struct{ typ, on, off uint16 }

var aatFeatures = map[string]aatFeature{
	"afrc": {11, 1, 0},
	"c2pc": {38, 2, 0},
	"c2sc": {38, 1, 0},
	"calt": {36, 0, 1},
	"case": {33, 0, 1},
	"clig": {1, 18, 19},
	"cpsp": {33, 2, 3},
	"cswh": {36, 4, 5},
	"dlig": {1, 4, 5},
	"expt": {20, 10, 16},
	"frac": {11, 2, 0},
	"fwid": {22, 1, 7},
	"halt": {22, 6, 7},
	"hist": {40, 0, 1},
	"hkna": {34, 0, 1},
	"hlig": {1, 20, 21},
	"hngl": {23, 1, 0},
	"hojo": {20, 12, 16},
	"hwid": {22, 2, 7},
	"ital": {32, 2, 3},
	"jp04": {20, 11, 16},
	"jp78": {20, 2, 16},
	"jp83": {20, 3, 16},
	"jp90": {20, 4, 16},
	"liga": {1, 2, 3},
	"lnum": {21, 1, 2},
	"mgrk": {15, 10, 11},
	"nlck": {20, 13, 16},
	"onum": {21, 0, 2},
	"ordn": {10, 3, 0},
	"palt": {22, 5, 7},
	"pcap": {37, 2, 0},
	"pkna": {22, 0, 7},
	"pnum": {6, 1, 4},
	"pwid": {22, 0, 7},
	"qwid": {22, 4, 7},
	"rlig": {1, 0, 1},
	"ruby": {28, 2, 3},
	"sinf": {10, 4, 0},
	"smcp": {37, 1, 0},
	"smpl": {20, 1, 16},
	"ss01": {35, 2, 3},
	"ss02": {35, 4, 5},
	"ss03": {35, 6, 7},
	"ss04": {35, 8, 9},
	"ss05": {35, 10, 11},
	"ss06": {35, 12, 13},
	"ss07": {35, 14, 15},
	"ss08": {35, 16, 17},
	"ss09": {35, 18, 19},
	"ss10": {35, 20, 21},
	"ss11": {35, 22, 23},
	"ss12": {35, 24, 25},
	"ss13": {35, 26, 27},
	"ss14": {35, 28, 29},
	"ss15": {35, 30, 31},
	"ss16": {35, 32, 33},
	"ss17": {35, 34, 35},
	"ss18": {35, 36, 37},
	"ss19": {35, 38, 39},
	"ss20": {35, 40, 41},
	"subs": {10, 2, 0},
	"sups": {10, 1, 0},
	"swsh": {36, 2, 3},
	"titl": {19, 4, 0},
	"tnam": {20, 14, 16},
	"tnum": {6, 0, 4},
	"trad": {20, 0, 16},
	"twid": {22, 3, 7},
	"unic": {3, 14, 15},
	"valt": {22, 5, 7},
	"vert": {4, 0, 1},
	"vhal": {22, 6, 7},
	"vkna": {34, 2, 3},
	"vpal": {22, 5, 7},
	"vrt2": {4, 0, 1},
	"vrtr": {4, 2, 3},
	"zero": {14, 4, 5},
}

const (
	aatLetterCase       = 3
	aatSmallCaps        = 3
	aatCharAlternatives = 17
	aatLowerCase        = 37
	aatLowerCaseSmall   = 1
)

// featInfo looks a feature type up in the feat table: whether the font
// has it, and whether its settings exclude each other.
func (t *morxTable) featInfo(typ uint16) (has, exclusive bool) {
	n := min(int(t.feat.u16(4)), max(len(t.feat)-12, 0)/12)
	i := sort.Search(n, func(i int) bool { return t.feat.u16(12+12*i) >= typ })
	if i == n || t.feat.u16(12+12*i) != typ {
		return false, false
	}
	p := 12 + 12*i
	return t.feat.u16(p+2) != 0, t.feat.u16(p+8)&0x8000 != 0
}

// compileFlags works out which subtables of each chain run: the chain's
// defaults, changed by the features the caller set for the whole text.
func (t *morxTable) compileFlags(user []Feature) []uint32 {
	// The last setting for a type wins; types whose settings do not
	// exclude each other pair them, on and off, as 2n and 2n+1.
	type slot struct {
		typ  uint16
		pair uint16
	}
	last := map[slot]uint16{}
	for _, f := range user {
		if !f.global() {
			continue
		}
		var s aatSetting
		if f.Tag == "aalt" {
			s = aatSetting{aatCharAlternatives, uint16(min(featureValue(f), 0xFFFF))}
		} else {
			m, ok := aatFeatures[f.Tag]
			if !ok {
				continue
			}
			s = aatSetting{m.typ, m.on}
			if featureValue(f) == 0 {
				s.setting = m.off
			}
		}
		has, exclusive := t.featInfo(s.typ)
		if !has && s == (aatSetting{aatLowerCase, aatLowerCaseSmall}) {
			has, exclusive = t.featInfo(aatLetterCase) // the older small caps
		}
		if !has {
			continue
		}
		k := slot{typ: s.typ}
		if !exclusive {
			k.pair = s.setting | 1
		}
		last[k] = s.setting
	}
	asked := map[aatSetting]bool{}
	for k, v := range last {
		asked[aatSetting{k.typ, v}] = true
	}
	flags := make([]uint32, len(t.chains))
	for i, c := range t.chains {
		flags[i] = c.defaultFlags
		if len(asked) == 0 {
			continue
		}
		for p := 0; p < len(c.features); p += 12 {
			s := aatSetting{c.features.u16(p), c.features.u16(p + 2)}
			if asked[s] || s == (aatSetting{aatLetterCase, aatSmallCaps}) && asked[aatSetting{aatLowerCase, aatLowerCaseSmall}] {
				flags[i] = flags[i]&c.features.u32(p+8) | c.features.u32(p+4)
			}
		}
	}
	return flags
}

// apply runs the subtables that flags turns on.
func (t *morxTable) apply(flags []uint32, f *Font, b *buffer) {
	for i, c := range t.chains {
		for _, st := range c.subtables {
			if flags[i]&st.flags == 0 {
				continue
			}
			const (
				vertical      = 0x80000000
				backwards     = 0x40000000
				allDirections = 0x20000000
				logical       = 0x10000000
			)
			if st.coverage&allDirections == 0 && b.dir.IsVertical() != (st.coverage&vertical != 0) {
				continue
			}
			b.maxOps -= len(b.info) / 16
			if b.maxOps < 0 {
				b.successful = false
			}
			if !b.successful || len(b.info) == 0 {
				return
			}
			// The buffer is in visual order here for a backward direction.
			reverse := st.coverage&backwards != 0
			if st.coverage&logical == 0 {
				reverse = reverse != b.dir.IsBackward()
			}
			if reverse {
				b.reverse()
			}
			a := &aatApply{font: f, b: b, body: st.body}
			switch st.coverage & 0xFF {
			case 0:
				a.rearrange()
			case 1:
				a.contextual()
			case 2:
				a.ligature()
			case 4:
				a.noncontextual()
			case 5:
				a.insertion()
			}
			if reverse {
				b.reverse()
			}
		}
	}
}

// removeDeleted drops the components that ligatures took.
func removeDeleted(b *buffer) {
	b.deleteGlyphsInplace(func(gi *glyphInfo) bool { return gi.cp == deletedGlyph })
}

// aatLookup finds g's 16-bit value in an AAT lookup table.
func aatLookup(l data, g uint32, numGlyphs int) (uint32, bool) {
	// find returns the first unit of a sorted array whose first word (the
	// last glyph of a segment, or the glyph) is not below g.
	find := func(minSize int) (data, bool) {
		size, n := int(l.u16(2)), int(l.u16(4))
		if size < minSize || len(l) < 12 {
			return nil, false
		}
		units := l[12:]
		n = min(n, len(units)/size)
		if n > 0 && units.u16((n-1)*size) == 0xFFFF && (minSize == 4 || units.u16((n-1)*size+2) == 0xFFFF) {
			n-- // the end marker
		}
		i := sort.Search(n, func(i int) bool { return uint32(units.u16(i*size)) >= g })
		if i == n {
			return nil, false
		}
		return units[i*size:], true
	}
	word := func(off int) (uint32, bool) {
		return uint32(l.u16(off)), off >= 0 && off <= len(l)-2
	}
	switch l.u16(0) {
	case 0:
		if int64(g) < int64(numGlyphs) {
			return word(2 + 2*int(g))
		}
	case 2:
		if u, ok := find(6); ok && g >= uint32(u.u16(2)) {
			return uint32(u.u16(4)), true
		}
	case 4:
		if u, ok := find(6); ok && g >= uint32(u.u16(2)) && u.u16(4) != 0 {
			return word(int(u.u16(4)) + 2*int(g-uint32(u.u16(2))))
		}
	case 6:
		if u, ok := find(4); ok && g == uint32(u.u16(0)) {
			return uint32(u.u16(2)), true
		}
	case 8:
		if first := uint32(l.u16(2)); g >= first && g-first < uint32(l.u16(4)) {
			return word(6 + 2*int(g-first))
		}
	case 10:
		if first := uint32(l.u16(4)); g >= first && g-first < uint32(l.u16(6)) {
			i := int(g - first)
			switch l.u16(2) {
			case 1:
				return uint32(l.u8(8 + i)), 8+i < len(l)
			case 2:
				return word(8 + 2*i)
			case 4:
				v := l.u32(8 + 4*i)
				return v, 8+4*i <= len(l)-4 && v <= 0xFFFF
			}
		}
	}
	return 0, false
}

// aatApply runs one subtable over the buffer.
type aatApply struct {
	font *Font
	b    *buffer
	body data
}

// setGlyph gives gi the glyph g and its glyph class.
func (a *aatApply) setGlyph(gi *glyphInfo, g uint32) {
	gi.cp = g
	if a.font.gdef.hasClasses {
		gi.gprops = a.font.gdef.glyphProps(g)
	}
}

// replace replaces the current glyph in the output.
func (a *aatApply) replace(g uint32) {
	a.setGlyph(a.b.cur(), g)
	a.b.nextGlyph()
}

// aatEntry is a state table entry: the next state, flags and two words of
// data (one for ligatures).
type aatEntry struct{ state, flags, d1, d2 uint16 }

// drive runs the subtable's state machine. entrySize is the size of an
// entry. The buffer must have its output open for transitions that change
// its length.
func (a *aatApply) drive(entrySize int, transition func(e aatEntry)) {
	b := a.b
	nClasses := a.body.u32(0)
	classes, states, entries := a.body.off32(4), a.body.off32(8), a.body.off32(12)
	if nClasses < 4 || nClasses > 0xFFFF || classes == nil || states == nil || entries == nil {
		return
	}
	numGlyphs := a.font.numGlyphs()
	state, stayed := 0, 0
	b.idx = 0
	for b.successful {
		class := uint32(aatClassEndOfText)
		if b.idx < len(b.info) {
			g := b.cur().cp
			if g == deletedGlyph {
				class = aatClassDeleted
			} else if v, ok := aatLookup(classes, g, numGlyphs); ok && v < nClasses {
				class = v
			} else {
				class = aatClassOutOfBounds
			}
		}
		// 65535 states of 65535 classes pass 32 bits.
		so := 2 * (int64(state)*int64(nClasses) + int64(class))
		if so > int64(len(states)-2) {
			return
		}
		eo := int(states.u16(int(so))) * entrySize
		if eo > len(entries)-entrySize {
			return
		}
		e := aatEntry{state: entries.u16(eo), flags: entries.u16(eo + 2)}
		if entrySize > 4 {
			e.d1 = entries.u16(eo + 4)
		}
		if entrySize > 6 {
			e.d2 = entries.u16(eo + 6)
		}
		transition(e)
		state = int(e.state)
		if b.idx >= len(b.info) || !b.successful {
			break
		}
		if e.flags&aatDontAdvance != 0 {
			b.maxOps--
			if stayed++; stayed < maxAATStay && b.maxOps > 0 {
				continue
			}
		}
		stayed = 0
		b.nextGlyph()
	}
}

// rearrangements gives, for each verb, how many glyphs move from the left
// end (high digit) and the right end (low digit); 3 is two, swapped.
var rearrangements = [16]uint8{
	0x00, 0x10, 0x01, 0x11, 0x20, 0x30, 0x02, 0x03,
	0x12, 0x13, 0x21, 0x31, 0x22, 0x32, 0x23, 0x33,
}

func (a *aatApply) rearrange() {
	const markFirst, markLast, verb = 0x8000, 0x2000, 0x000F
	b := a.b
	start, end := 0, 0
	a.drive(4, func(e aatEntry) {
		if e.flags&markFirst != 0 {
			start = b.idx
		}
		if e.flags&markLast != 0 {
			end = min(b.idx+1, len(b.info))
		}
		m := rearrangements[e.flags&verb]
		l, r := int(min(m>>4, 2)), int(min(m&15, 2))
		if m == 0 || end-start < l+r || end-start > maxAATContext {
			return
		}
		b.mergeClusters(start, min(b.idx+1, len(b.info)))
		b.mergeClusters(start, end)
		info := b.info
		var left, right [2]glyphInfo
		copy(left[:l], info[start:])
		copy(right[:r], info[end-r:end])
		copy(info[start+r:], info[start+l:end-r])
		copy(info[start:], right[:r])
		copy(info[end-l:], left[:l])
		if m>>4 == 3 {
			info[end-1], info[end-2] = info[end-2], info[end-1]
		}
		if m&15 == 3 {
			info[start], info[start+1] = info[start+1], info[start]
		}
	})
	b.idx = 0
}

func (a *aatApply) contextual() {
	const setMark = 0x8000
	b := a.b
	lookups := a.body.off32(16)
	numGlyphs := a.font.numGlyphs()
	mark, marked := 0, false
	substitute := func(i int, table uint16) {
		if table == 0xFFFF {
			return
		}
		if g, ok := aatLookup(lookups.off32(4*int(table)), b.info[i].cp, numGlyphs); ok {
			a.setGlyph(&b.info[i], g)
		}
	}
	a.drive(8, func(e aatEntry) {
		// CoreText substitutes nothing at the end of the text unless a
		// mark was set.
		if b.idx == len(b.info) && !marked {
			return
		}
		if mark < len(b.info) {
			substitute(mark, e.d1)
		}
		substitute(min(b.idx, len(b.info)-1), e.d2)
		if e.flags&setMark != 0 {
			mark, marked = b.idx, true
		}
	})
	b.idx = 0
}

func (a *aatApply) ligature() {
	const (
		setComponent  = 0x8000
		performAction = 0x2000
		lastAction    = 0x80000000
		storeLigature = 0x40000000
	)
	b := a.b
	actions, components, ligatures := a.body.off32(16), a.body.off32(20), a.body.off32(24)
	var pos [maxAATContext]int // where the components are in the output
	n := 0
	b.clearOutput()
	a.drive(6, func(e aatEntry) {
		if e.flags&setComponent != 0 {
			// One glyph is one component, also when DontAdvance looks at
			// it twice.
			if n > 0 && pos[(n-1)%maxAATContext] == len(b.out) {
				n--
			}
			pos[n%maxAATContext] = len(b.out)
			n++
		}
		if e.flags&performAction == 0 || n == 0 || b.idx >= len(b.info) {
			return
		}
		end := len(b.out)
		cursor := n
		var lig int64
		for i := int(e.d1); ; i++ {
			if cursor == 0 {
				n = 0 // more actions than components
				break
			}
			cursor--
			if !b.moveTo(pos[cursor%maxAATContext]) || b.idx >= len(b.info) {
				return
			}
			if 4*i > len(actions)-4 {
				break
			}
			action := actions.u32(4 * i)
			offset := int64(int32(action<<2) >> 2) // 30 bits, signed
			co := 2 * (int64(b.cur().cp) + offset)
			if co < 0 || co > int64(len(components)-2) {
				break
			}
			lig += int64(components.u16(int(co)))
			if action&(storeLigature|lastAction) != 0 {
				if 2*lig > int64(len(ligatures)-2) {
					break
				}
				a.replace(uint32(ligatures.u16(int(2 * lig))))
				ligEnd := pos[(n-1)%maxAATContext] + 1
				for n-1 > cursor {
					n--
					if !b.moveTo(pos[n%maxAATContext]) || b.idx >= len(b.info) {
						return
					}
					a.replace(deletedGlyph)
				}
				if !b.moveTo(ligEnd) {
					return
				}
				b.mergeOutClusters(pos[cursor%maxAATContext], len(b.out))
			}
			if action&lastAction != 0 {
				break
			}
		}
		b.moveTo(end)
	})
	b.sync()
}

func (a *aatApply) noncontextual() {
	numGlyphs := a.font.numGlyphs()
	for i := range a.b.info {
		if g, ok := aatLookup(a.body, a.b.info[i].cp, numGlyphs); ok {
			a.setGlyph(&a.b.info[i], g)
		}
	}
}

func (a *aatApply) insertion() {
	const (
		setMark             = 0x8000
		currentInsertBefore = 0x0800
		markedInsertBefore  = 0x0400
	)
	b := a.b
	list := a.body.off32(16)
	// insert puts glyphs before or after the current one; the cursor ends
	// after both.
	insert := func(index uint16, count int, before bool) (inserted int, ok bool) {
		b.maxOps -= count
		if b.maxOps <= 0 {
			return 0, false
		}
		if 2*(int(index)+count) > len(list) {
			count = 0
		}
		glyphs := make([]uint32, count)
		for i := range glyphs {
			glyphs[i] = uint32(list.u16(2 * (int(index) + i)))
		}
		over := b.idx < len(b.info) && !before
		if over {
			b.copyGlyph()
		}
		if count > 0 {
			b.replaceGlyphs(0, glyphs)
		}
		if over {
			b.skipGlyph()
		}
		return count, true
	}
	mark := 0
	b.clearOutput()
	a.drive(8, func(e aatEntry) {
		at := len(b.out)
		if e.d2 != 0xFFFF {
			end := len(b.out)
			if !b.moveTo(mark) {
				return
			}
			n, ok := insert(e.d2, int(e.flags&0x1F), e.flags&markedInsertBefore != 0)
			if !ok || !b.moveTo(end+n) {
				return
			}
		}
		if e.flags&setMark != 0 {
			mark = at
		}
		if e.d1 != 0xFFFF {
			end := len(b.out)
			n, ok := insert(e.d1, int(e.flags&0x3E0>>5), e.flags&currentInsertBefore != 0)
			if !ok {
				return
			}
			// CoreText looks at the inserted glyphs next with DontAdvance,
			// and passes over them without it.
			if e.flags&aatDontAdvance == 0 {
				end += n
			}
			b.moveTo(end)
		}
	})
	b.sync()
}
