// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import (
	"slices"
	"strings"
	"unicode/utf8"
)

// Spell info bits (Hunspell's SPELL_*).
const (
	spellCompound  = 1 << 0
	spellForbidden = 1 << 1
	spellInitCap   = 1 << 4
	spellOrigCap   = 1 << 5
	spellWarn      = 1 << 6
	spellCompound2 = 1 << 7
	spellBestSug   = 1 << 8
)

const (
	maxWordLen     = 100
	maxWordUTF8Len = maxWordLen * 3
	maxBreakDepth  = 10
	maxSharps      = 5
	// checkBudget bounds the work of one Check, in affix and lookup
	// steps, standing in for Hunspell's 250 ms time limit.
	checkBudget = 1 << 22
)

func decodeRune(s string) (rune, int) { return utf8.DecodeRuneInString(s) }

func (d *Dictionary) wordTooLong(w string) bool {
	if d.utf8 {
		return len(w) >= maxWordUTF8Len
	}
	return len(w) >= maxWordLen
}

// cleanWord is HunspellImpl::cleanword2: drop IGNORE characters, leading
// blanks and trailing periods, and classify the capitalization.
func (d *Dictionary) cleanWord(src string) (w string, captype, abbv int) {
	s := d.removeIgnored(src)
	s = strings.TrimLeft(s, " ")
	for len(s) > 0 && s[len(s)-1] == '.' {
		s = s[:len(s)-1]
		abbv++
	}
	if s == "" {
		return "", noCap, abbv
	}
	return s, d.cs.captype(s), abbv
}

// spell is HunspellImpl::spell. info may be nil.
func (d *Dictionary) spell(c *ctx, word string, info *int) bool {
	if slices.Contains(c.stack, word) || len(c.stack) >= maxBreakDepth || c.budget < 0 {
		return false
	}
	c.stack = append(c.stack, word)
	r := d.spellInternal(c, word, info)
	c.stack = c.stack[:len(c.stack)-1]
	return r
}

func isDigitSep(c rune) (digit, sep bool) {
	if (c >= '0' && c <= '9') || (c >= 0x660 && c <= 0x669) || (c >= 0x6F0 && c <= 0x6F9) {
		return true, false
	}
	return false, c == ',' || c == '.' || c == '-'
}

func (d *Dictionary) spellInternal(c *ctx, word string, infop *int) bool {
	var info int
	if infop == nil {
		infop = &info
	} else {
		*infop = 0
	}
	if d.wordTooLong(word) {
		return false
	}
	w := word
	if d.iconv != nil {
		if conv, ok := d.iconv.conv(word); ok {
			if d.wordTooLong(conv) {
				return false
			}
			w = conv
		}
	}
	scw, captype, abbv := d.cleanWord(w)
	if scw == "" {
		return true
	}
	// Numbers with separators (but no doubled ones) are fine.
	const (
		nBegin = iota
		nNum
		nSep
	)
	nstate := nBegin
	chars := d.cs.chars(scw)
	i := 0
	for ; i < len(chars); i++ {
		digit, sep := isDigitSep(chars[i])
		if digit {
			nstate = nNum
		} else if sep {
			if nstate == nSep || i == 0 {
				break
			}
			nstate = nSep
		} else {
			break
		}
	}
	if i == len(chars) && nstate == nNum {
		return true
	}

	var rv *entry
	switch captype {
	case huhCap, huhInitCap, noCap:
		if captype != noCap {
			*infop |= spellOrigCap
		}
		rv = d.checkword(c, scw, infop)
		if abbv > 0 && rv == nil {
			rv = d.checkword(c, scw+".", infop)
		}
		if rv == nil && captype == huhInitCap {
			rv = d.checkword(c, d.cs.initSmall(scw), infop)
			if rv != nil && d.isKeepcase(rv) {
				rv = nil
			}
		}
	case allCap, initCap:
		if captype == allCap {
			*infop |= spellOrigCap
			rv = d.checkword(c, scw, infop)
			if rv != nil {
				break
			}
			if abbv > 0 {
				if rv = d.checkword(c, scw+".", infop); rv != nil {
					break
				}
			}
			// Prefixes separated by an apostrophe (SANT'ELIA -> Sant'Elia).
			if apos := strings.IndexByte(scw, '\''); apos >= 0 {
				scw = d.cs.allSmall(scw)
				if apos = strings.IndexByte(scw, '\''); apos >= 0 && apos < len(scw)-1 {
					part1, part2 := scw[:apos+1], scw[apos+1:]
					scw = part1 + d.cs.initCap(part2)
					if rv = d.checkword(c, scw, infop); rv != nil {
						break
					}
					scw = d.cs.initCap(scw)
					if rv = d.checkword(c, scw, infop); rv != nil {
						break
					}
				}
			}
			if d.checksharps && strings.Contains(scw, "SS") {
				scw = d.cs.allSmall(scw)
				u8buffer := scw
				rv = d.spellSharps(c, u8buffer, 0, 0, 0, infop)
				if rv == nil {
					scw = d.cs.initCap(scw)
					rv = d.spellSharps(c, scw, 0, 0, 0, infop)
				}
				if abbv > 0 && rv == nil {
					rv = d.spellSharps(c, u8buffer+".", 0, 0, 0, infop)
					if rv == nil {
						rv = d.spellSharps(c, scw+".", 0, 0, 0, infop)
					}
				}
				if rv != nil {
					break
				}
			}
		}
		// INITCAP, and ALLCAP falling through.
		idot := d.utf8 && strings.HasPrefix(scw, "\xc4\xb0")
		*infop |= spellOrigCap
		// Hunspell keeps the word twice, as UTF-8 and as UTF-16; the dotted
		// I fix below edits only the UTF-8 copy (and garbles it, as the
		// capital is two bytes), while later steps start from the UTF-16
		// copy.
		unic := scw
		if captype == allCap {
			scw = d.cs.initCap(d.cs.allSmall(scw))
			unic = scw
			if idot {
				scw = "\xc4\xb0" + scw[1:]
			}
		}
		if captype == initCap {
			*infop |= spellInitCap
		}
		rv = d.checkword(c, scw, infop)
		if captype == initCap {
			*infop &^= spellInitCap
		}
		if *infop&spellForbidden != 0 {
			rv = nil
			break
		}
		if rv != nil && d.isKeepcase(rv) && captype == allCap {
			rv = nil
		}
		if rv != nil || (idot && d.langNum != langAZ && d.langNum != langTR && d.langNum != langCRH) {
			break
		}
		scw = d.cs.allSmall(unic)
		u8buffer := scw
		scw = d.cs.initCap(scw)
		rv = d.checkword(c, u8buffer, infop)
		if abbv > 0 && rv == nil {
			u8buffer += "."
			rv = d.checkword(c, u8buffer, infop)
			if rv == nil {
				u8buffer = scw + "."
				if captype == initCap {
					*infop |= spellInitCap
				}
				rv = d.checkword(c, u8buffer, infop)
				if captype == initCap {
					*infop &^= spellInitCap
				}
				if rv != nil && d.isKeepcase(rv) && captype == allCap {
					rv = nil
				}
				break
			}
		}
		if rv != nil && d.isKeepcase(rv) &&
			(captype == allCap || !(d.checksharps && strings.Contains(u8buffer, d.sharpS()))) {
			rv = nil
		}
	}

	if rv != nil {
		if d.warn != 0 && hasFlag(rv.flags, d.warn) {
			*infop |= spellWarn
			return !d.forbidwarn
		}
		return true
	}

	// Recursive breaking at BREAK points.
	if len(d.breaktable) > 0 && *infop&spellForbidden == 0 {
		wl := len(scw)
		nbr := 0
		for _, j := range d.breaktable {
			if j != "" {
				nbr += strings.Count(scw, j)
			}
		}
		if nbr >= maxBreakDepth {
			return false
		}
		for _, j := range d.breaktable {
			plen := len(j)
			if plen == 1 || plen > wl {
				continue
			}
			if j[0] == '^' && strings.HasPrefix(scw, j[1:]) && d.spell(c, scw[plen-1:], nil) {
				*infop |= spellCompound
				return true
			}
			if j[plen-1] == '$' && strings.HasSuffix(scw, j[:plen-1]) {
				if d.spell(c, scw[:wl-plen+1], nil) {
					*infop |= spellCompound
					return true
				}
			}
		}
		for pass := 0; pass < 2; pass++ {
			for _, j := range d.breaktable {
				plen := len(j)
				found := strings.Index(scw, j)
				if found > 0 && found < wl-plen {
					if pass == 0 {
						// Try the second occurrence, to find dictionary
						// words containing the break pattern.
						if f2 := strings.Index(scw[found+1:], j); f2 >= 0 && found+1+f2 < wl-plen {
							found = found + 1 + f2
						}
					}
					if !d.spell(c, scw[found+plen:], nil) {
						continue
					}
					if d.spell(c, scw[:found], nil) {
						*infop |= spellCompound
						return true
					}
					if d.langNum == langHU && j == "-" {
						if d.spell(c, scw[:found+1], nil) {
							*infop |= spellCompound
							return true
						}
					}
				}
			}
		}
	}
	return false
}

func (d *Dictionary) sharpS() string {
	if d.utf8 {
		return "\xc3\x9f"
	}
	return "\xdf"
}

func (d *Dictionary) isKeepcase(e *entry) bool {
	return d.keepcase != 0 && hasFlag(e.flags, d.keepcase)
}

// spellSharps tries the ss -> ß permutations (CHECKSHARPS).
func (d *Dictionary) spellSharps(c *ctx, base string, pos, n, repnum int, info *int) *entry {
	if p := strings.Index(base[pos:], "ss"); p >= 0 && n < maxSharps {
		p += pos
		b := base[:p] + "\xc3\x9f" + base[p+2:]
		if h := d.spellSharps(c, b, p+2, n+1, repnum+1, info); h != nil {
			return h
		}
		return d.spellSharps(c, base, p+2, n+1, repnum, info)
	} else if repnum > 0 {
		if d.utf8 {
			return d.checkword(c, base, info)
		}
		return d.checkword(c, strings.ReplaceAll(base, "\xc3\x9f", "\xdf"), info)
	}
	return nil
}

// checkword is HunspellImpl::checkword.
func (d *Dictionary) checkword(c *ctx, w string, info *int) *entry {
	if c.budget < 0 {
		return nil
	}
	word := d.removeIgnored(w)
	if word == "" {
		return nil
	}
	if d.complexprefixes {
		word = d.cs.reverse(word)
	}
	var he *entry
	list := d.lookup(word)
	if len(list) > 0 {
		if hasFlag(list[0].flags, d.forbiddenword) {
			if info != nil {
				*info |= spellForbidden
			}
			if d.langNum == langHU && d.compoundflag != 0 && hasFlag(list[0].flags, d.compoundflag) && info != nil {
				*info |= spellCompound
			}
			return nil
		}
		for _, e := range list {
			if (d.needaffix != 0 && hasFlag(e.flags, d.needaffix)) ||
				(d.onlyincompound != 0 && hasFlag(e.flags, d.onlyincompound)) ||
				(info != nil && *info&spellInitCap != 0 && hasFlag(e.flags, onlyUpcaseFlag)) {
				continue
			}
			he = e
			break
		}
	}
	if he != nil {
		return he
	}
	var avoid flag
	if info != nil && *info&spellInitCap != 0 {
		avoid = onlyUpcaseFlag
	}
	he = d.affixCheck(c, word, 0, inCpdNot, avoid, nil, nil)
	if he != nil && ((d.onlyincompound != 0 && hasFlag(he.flags, d.onlyincompound)) ||
		(info != nil && *info&spellInitCap != 0 && hasFlag(he.flags, onlyUpcaseFlag))) {
		he = nil
	}
	if he != nil {
		if hasFlag(he.flags, d.forbiddenword) {
			if info != nil {
				*info |= spellForbidden
			}
			return nil
		}
		return he
	}
	if !d.hasCompound() {
		return nil
	}
	rwords := make([]*entry, 100)
	setinfo := spellCompound2
	if info != nil {
		setinfo |= *info
	}
	he = d.compoundCheck(c, word, 0, 0, 100, 0, nil, rwords, false, false, &setinfo)
	if info != nil {
		*info = setinfo &^ spellCompound2
	}
	if he == nil && info != nil && *info&spellCompound2 == 0 {
		*info &^= spellCompound2
		he = d.compoundCheck(c, word, 0, 0, 100, 0, nil, rwords, false, false, info)
		// Accept a compound of 3 or more words only if no simpler
		// suggestion exists (it is not a typo of a dictionary word),
		// or it is a number accepted by the rules (999%).
		if he != nil && !(word[0] >= '0' && word[0] <= '9') {
			var slst []string
			if d.suggestSimple(c, &slst, word) {
				he = nil
			}
		}
	}
	if he == nil && d.langNum == langHU && strings.HasSuffix(word, "-") {
		he = d.compoundCheck(c, word[:len(word)-1], -5, 0, 100, 0, nil, rwords, true, false, info)
	}
	if he != nil && info != nil {
		*info |= spellCompound
	}
	return he
}

func (d *Dictionary) hasCompound() bool {
	return d.compoundflag != 0 || d.compoundbegin != 0 || len(d.defcpd) > 0
}
