package shape

// Dotted circles between vowel sequences that look like another vowel,
// after HarfBuzz's hb-ot-shaper-vowel-constraints.cc (tables in
// syllabic_tables.go). Default ignorables between the characters are
// transparent.

type vowelConstraint struct {
	second []rune // any of these after the first character matches
	third  rune   // if set: second[0] then third must follow
}

func vowelConstraintGlyph(b *buffer, i int) rune {
	pos := b.idx
	for j := 0; j < i && pos < len(b.info); j++ {
		pos++
		for pos < len(b.info) && b.info[pos].isDefaultIgnorable() {
			pos++
		}
	}
	if pos < len(b.info) {
		return rune(b.info[pos].cp)
	}
	return 0
}

func nextVowelConstraintGlyph(b *buffer) {
	if !b.successful {
		return
	}
	b.nextGlyph()
	for b.successful && b.idx < len(b.info) && b.info[b.idx].isDefaultIgnorable() {
		b.nextGlyph()
	}
}

func preprocessVowelConstraints(_ *plan, b *buffer, _ *Font) {
	if b.noDotted {
		return
	}
	cs := vowelConstraints[b.script]
	if cs == nil {
		return
	}
	b.clearOutput()
	count := len(b.info)
	for b.idx = 0; b.idx+1 < count && b.successful; {
		matched := false
		if c, ok := cs[vowelConstraintGlyph(b, 0)]; ok {
			g1 := vowelConstraintGlyph(b, 1)
			if c.third != 0 {
				if g1 == c.second[0] && b.idx+2 < count && vowelConstraintGlyph(b, 2) == c.third {
					nextVowelConstraintGlyph(b)
					matched = true
				}
			} else {
				for _, s := range c.second {
					if s == g1 {
						matched = true
						break
					}
				}
			}
		}
		nextVowelConstraintGlyph(b)
		if matched {
			b.outputGlyph(0x25CC)
			if !b.successful {
				break
			}
			b.setUnicodeProps(b.prev())
			b.prev().uprops &^= upropsContinuation
			nextVowelConstraintGlyph(b)
		}
	}
	b.sync()
}
