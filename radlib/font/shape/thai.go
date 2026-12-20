package shape

// Thai and Lao shaper, after HarfBuzz's hb-ot-shaper-thai.cc: SARA AM
// decomposition, plus PUA-based fallback positioning for fonts without Thai
// GSUB.

var shaperThai = &shaper{
	name:           "thai",
	preprocessText: preprocessTextThai,
	normPref:       normAuto,
	zeroWidthMarks: zeroMarksByGDEFLate,
}

const (
	thaiNC = iota
	thaiAC
	thaiRC
	thaiDC
	thaiNotConsonant
)

func thaiConsonantType(u uint32) int {
	switch {
	case u == 0x0E1B || u == 0x0E1D || u == 0x0E1F:
		return thaiAC
	case u == 0x0E0D || u == 0x0E10:
		return thaiRC
	case u == 0x0E0E || u == 0x0E0F:
		return thaiDC
	case u >= 0x0E01 && u <= 0x0E2E:
		return thaiNC
	}
	return thaiNotConsonant
}

const (
	thaiAV = iota
	thaiBV
	thaiT
	thaiNotMark
)

func thaiMarkType(u uint32) int {
	switch {
	case u == 0x0E31 || u >= 0x0E34 && u <= 0x0E37 || u == 0x0E47 || u >= 0x0E4D && u <= 0x0E4E:
		return thaiAV
	case u >= 0x0E38 && u <= 0x0E3A:
		return thaiBV
	case u >= 0x0E48 && u <= 0x0E4C:
		return thaiT
	}
	return thaiNotMark
}

const (
	thaiNOP = iota
	thaiSD  // shift mark down
	thaiSL  // shift mark left
	thaiSDL // shift mark down-left
	thaiRD  // remove descender from base
)

type thaiPUA struct{ u, win, mac uint16 }

var thaiPUAMappings = [...][]thaiPUA{
	thaiSD: {
		{0x0E48, 0xF70A, 0xF88B}, {0x0E49, 0xF70B, 0xF88E}, {0x0E4A, 0xF70C, 0xF891},
		{0x0E4B, 0xF70D, 0xF894}, {0x0E4C, 0xF70E, 0xF897}, {0x0E38, 0xF718, 0xF89B},
		{0x0E39, 0xF719, 0xF89C}, {0x0E3A, 0xF71A, 0xF89D},
	},
	thaiSDL: {
		{0x0E48, 0xF705, 0xF88C}, {0x0E49, 0xF706, 0xF88F}, {0x0E4A, 0xF707, 0xF892},
		{0x0E4B, 0xF708, 0xF895}, {0x0E4C, 0xF709, 0xF898},
	},
	thaiSL: {
		{0x0E48, 0xF713, 0xF88A}, {0x0E49, 0xF714, 0xF88D}, {0x0E4A, 0xF715, 0xF890},
		{0x0E4B, 0xF716, 0xF893}, {0x0E4C, 0xF717, 0xF896}, {0x0E31, 0xF710, 0xF884},
		{0x0E34, 0xF701, 0xF885}, {0x0E35, 0xF702, 0xF886}, {0x0E36, 0xF703, 0xF887},
		{0x0E37, 0xF704, 0xF888}, {0x0E47, 0xF712, 0xF889}, {0x0E4D, 0xF711, 0xF899},
	},
	thaiRD: {
		{0x0E0D, 0xF70F, 0xF89A}, {0x0E10, 0xF700, 0xF89E},
	},
}

func thaiPUAShape(u uint32, action int, f *Font) uint32 {
	if action == thaiNOP {
		return u
	}
	for _, m := range thaiPUAMappings[action] {
		if uint32(m.u) == u {
			if f.hasGlyph(rune(m.win)) {
				return uint32(m.win)
			}
			if f.hasGlyph(rune(m.mac)) {
				return uint32(m.mac)
			}
			break
		}
	}
	return u
}

const (
	thaiT0 = iota
	thaiT1
	thaiT2
	thaiT3
)

var thaiAboveStart = [...]int{thaiT0, thaiT1, thaiT0, thaiT0, thaiT3}

type thaiEdge struct{ action, next int }

var thaiAboveMachine = [4][3]thaiEdge{
	{{thaiNOP, thaiT3}, {thaiNOP, thaiT0}, {thaiSD, thaiT3}},
	{{thaiSL, thaiT2}, {thaiNOP, thaiT1}, {thaiSDL, thaiT2}},
	{{thaiNOP, thaiT3}, {thaiNOP, thaiT2}, {thaiSL, thaiT3}},
	{{thaiNOP, thaiT3}, {thaiNOP, thaiT3}, {thaiNOP, thaiT3}},
}

const (
	thaiB0 = iota // no descender
	thaiB1        // removable descender
	thaiB2        // strict descender
)

var thaiBelowStart = [...]int{thaiB0, thaiB0, thaiB1, thaiB2, thaiB2}

var thaiBelowMachine = [3][3]thaiEdge{
	{{thaiNOP, thaiB0}, {thaiNOP, thaiB2}, {thaiNOP, thaiB0}},
	{{thaiNOP, thaiB1}, {thaiRD, thaiB2}, {thaiNOP, thaiB1}},
	{{thaiNOP, thaiB2}, {thaiSD, thaiB2}, {thaiNOP, thaiB2}},
}

func thaiPUAShaping(b *buffer, f *Font) {
	above := thaiAboveStart[thaiNotConsonant]
	below := thaiBelowStart[thaiNotConsonant]
	base := 0
	info := b.info
	for i := range info {
		mt := thaiMarkType(info[i].cp)
		if mt == thaiNotMark {
			ct := thaiConsonantType(info[i].cp)
			above, below, base = thaiAboveStart[ct], thaiBelowStart[ct], i
			continue
		}
		ae := thaiAboveMachine[above][mt]
		be := thaiBelowMachine[below][mt]
		above, below = ae.next, be.next
		action := ae.action
		if action == thaiNOP {
			action = be.action
		}
		if action == thaiRD {
			info[base].cp = thaiPUAShape(info[base].cp, action, f)
		} else {
			info[i].cp = thaiPUAShape(info[i].cp, action, f)
		}
	}
}

func thaiIsAboveBaseMark(u uint32) bool {
	u &^= 0x80
	return u >= 0x0E34 && u <= 0x0E37 || u >= 0x0E47 && u <= 0x0E4E || u == 0x0E31 || u == 0x0E3B
}

// preprocessTextThai decomposes SARA AM into NIKHAHIT and SARA AA and moves
// the NIKHAHIT back over any above-base marks, as Uniscribe does. The same
// code serves Lao, whose letters are Thai's plus 0x80.
func preprocessTextThai(p *plan, b *buffer, f *Font) {
	b.clearOutput()
	for b.idx = 0; b.idx < len(b.info); {
		u := b.cur().cp
		if u&^0x80 != 0x0E33 {
			b.nextGlyph()
			continue
		}
		b.outputGlyph(u - 0x0E33 + 0x0E4D)
		b.setContinuation(b.prev())
		b.replaceGlyph(u - 1)
		if !b.successful {
			break
		}
		end := len(b.out)
		b.out[end-2].setGenCat(gcNonSpacingMark)
		start := end - 2
		for start > 0 && thaiIsAboveBaseMark(b.out[start-1].cp) {
			start--
		}
		if start+2 < end {
			b.mergeOutClusters(start, end)
			t := b.out[end-2]
			copy(b.out[start+1:end-1], b.out[start:end-2])
			b.out[start] = t
		}
		if start > 0 {
			b.mergeOutGraphemeClusters(start-1, end)
		}
	}
	b.sync()
	if p.props.script == "Thai" && !p.m.foundScript[0] {
		thaiPUAShaping(b, f)
	}
}
