// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import "strings"

// setCMinMax is AffixMgr::setcminmax: the shortest first and last parts
// of a compound, in bytes.
func (d *Dictionary) setCMinMax(word string, n int) (cmin, cmax int) {
	if d.utf8 {
		for i := 0; i < d.cpdmin && cmin < n; i++ {
			for cmin++; cmin < n && isCont(word[cmin]); cmin++ {
			}
		}
		cmax = n
		for i := 0; i < d.cpdmin-1 && cmax > 0; i++ {
			for cmax--; cmax > 0 && isCont(word[cmax]); cmax-- {
			}
		}
		return cmin, cmax
	}
	return d.cpdmin, n - d.cpdmin + 1
}

func (d *Dictionary) getSyllable(word string) int {
	if d.cpdmaxsyllable == 0 {
		return 0
	}
	n := 0
	for _, c := range d.cs.chars(word) {
		for _, v := range d.cpdvowels {
			if v == c {
				n++
				break
			}
		}
	}
	return n
}

// isSubset is AffixMgr::isSubset: s1 is a prefix of s2, with "." in s1
// matching any byte.
func isSubset(s1, s2 string) bool {
	i := 0
	for i < len(s1) && i < len(s2) && (s1[i] == s2[i] || s1[i] == '.') {
		i++
	}
	return i == len(s1)
}

func joinSideHasFlag(e *entry, cond flag, p, s *affix) bool {
	return hasFlag(e.flags, cond) || (p != nil && hasFlag(p.cont, cond)) || (s != nil && hasFlag(s.cont, cond))
}

// cpdpatCheck is AffixMgr::cpdpat_check (CHECKCOMPOUNDPATTERN).
func (d *Dictionary) cpdpatCheck(word string, pos int, r1, r2 *entry, p1, s1, p2, s2 *affix) bool {
	for _, e := range d.checkcpd {
		if !isSubset(e.pattern2, word[pos:]) {
			continue
		}
		if e.cond != 0 && !joinSideHasFlag(r1, e.cond, p1, s1) {
			continue
		}
		if r2 != nil && e.cond2 != 0 && !joinSideHasFlag(r2, e.cond2, p2, s2) {
			continue
		}
		if e.pattern == "" ||
			(e.pattern[0] == '0' && len(r1.word) <= pos && word[pos-len(r1.word):pos] == r1.word) ||
			(e.pattern[0] != '0' && len(e.pattern) <= pos && word[pos-len(e.pattern):pos] == e.pattern) {
			return true
		}
	}
	return false
}

// cpdcaseCheck is AffixMgr::cpdcase_check (CHECKCOMPOUNDCASE).
func (d *Dictionary) cpdcaseCheck(word string, pos int) bool {
	if d.utf8 {
		p := pos - 1
		for p > 0 && isCont(word[p]) {
			p--
		}
		r := []rune(word[p:])
		var a, b rune
		if len(r) > 1 {
			a = r[1]
		}
		if len(r) > 0 {
			b = r[0]
		}
		up := func(c rune) bool { return d.cs.toUpper(c) == c && d.cs.toLower(c) != c }
		return (up(a) || up(b)) && a != '-' && b != '-'
	}
	a, b := word[pos-1], word[pos]
	return (d.cs.isUpper[a] || d.cs.isUpper[b]) && a != '-' && b != '-'
}

// candidateCheck is AffixMgr::candidate_check.
func (d *Dictionary) candidateCheck(c *ctx, word string) bool {
	if len(d.lookup(word)) > 0 {
		return true
	}
	return d.affixCheck(c, word, 0, inCpdNot, 0, nil, nil) != nil
}

// cpdrepCheck is AffixMgr::cpdrep_check (CHECKCOMPOUNDREP): is the
// compound a dictionary word with a REP typo?
func (d *Dictionary) cpdrepCheck(c *ctx, word string, wl int) bool {
	if wl < 2 || len(d.rep) == 0 {
		return false
	}
	word = word[:min(wl, len(word))]
	for _, e := range d.rep {
		if e.out[0] == "" {
			continue
		}
		for r := 0; ; r++ {
			k := strings.Index(word[r:], e.pattern)
			if k < 0 {
				break
			}
			r += k
			if !c.spend(1) {
				return false
			}
			if d.candidateCheck(c, word[:r]+e.out[0]+word[r+len(e.pattern):]) {
				return true
			}
		}
	}
	return false
}

// cpdwordpairCheck is AffixMgr::cpdwordpair_check: is the compound two
// dictionary words that should be written apart ("a lot")?
func (d *Dictionary) cpdwordpairCheck(c *ctx, word string, wl int) bool {
	if wl <= 2 {
		return false
	}
	w := word[:min(wl, len(word))]
	for i := 1; i < len(w); i++ {
		if d.utf8 && isCont(w[i]) {
			continue
		}
		if !c.spend(1) {
			return false
		}
		if d.candidateCheck(c, w[:i]+" "+w[i:]) {
			return true
		}
	}
	return false
}

// defcpdCheck is AffixMgr::defcpd_check (COMPOUNDRULE). Its
// backtracking over "*" and "?" terms is exponential in their number,
// so every step is charged to c's work budget, and the match fails
// when the budget is gone (#402).
func (d *Dictionary) defcpdCheck(c *ctx, words *[]*entry, wnum, maxwordnum int, rv *entry, def []*entry, all bool) bool {
	w := false
	if *words == nil {
		w = true
		*words = def
	}
	if *words == nil {
		return false
	}
	reset := func() bool {
		(*words)[wnum] = nil
		if w {
			*words = nil
		}
		return false
	}
	if wnum >= maxwordnum {
		if w {
			*words = nil
		}
		return false
	}
	(*words)[wnum] = rv
	if len(rv.flags) == 0 {
		return reset()
	}
	ok := false
	for _, r := range d.defcpd {
		for _, j := range r {
			if j != '*' && j != '?' && hasFlag(rv.flags, j) {
				ok = true
				break
			}
		}
	}
	if !ok {
		return reset()
	}
	type bt struct{ pp, wp, num int }
	ws := *words
	for _, r := range d.defcpd {
		btinfo := []bt{{}}
		nbt := 0
		pp, wp := 0, 0
		ok2 := true
		ok = true
		for {
			if !c.spend(1) {
				return reset()
			}
			for pp < len(r) && wp <= wnum {
				if !c.spend(1) {
					return reset()
				}
				if pp+1 < len(r) && (r[pp+1] == '*' || r[pp+1] == '?') {
					wend := wnum
					if r[pp+1] == '?' {
						wend = wp
					}
					ok2 = true
					pp += 2
					btinfo[nbt].pp = pp
					btinfo[nbt].wp = wp
					for wp <= wend {
						if !c.spend(1) {
							return reset()
						}
						if ws[wp] == nil || len(ws[wp].flags) == 0 || !hasFlag(ws[wp].flags, r[pp-2]) {
							ok2 = false
							break
						}
						wp++
					}
					if wp <= wnum {
						ok2 = false
					}
					btinfo[nbt].num = wp - btinfo[nbt].wp
					if btinfo[nbt].num > 0 {
						nbt++
						btinfo = append(btinfo[:nbt], bt{})
					}
					if ok2 {
						break
					}
				} else {
					ok2 = true
					if ws[wp] == nil || len(ws[wp].flags) == 0 || !hasFlag(ws[wp].flags, r[pp]) {
						ok = false
						break
					}
					pp++
					wp++
					if len(r) == pp && wp <= wnum {
						ok = false
					}
				}
			}
			if ok && ok2 {
				rr := pp
				for len(r) > rr && rr+1 < len(r) && (r[rr+1] == '*' || r[rr+1] == '?') {
					rr += 2
				}
				if len(r) <= rr {
					return true
				}
			}
			for nbt > 0 {
				ok = true
				btinfo[nbt-1].num--
				pp = btinfo[nbt-1].pp
				wp = btinfo[nbt-1].wp + btinfo[nbt-1].num
				if btinfo[nbt-1].num >= 0 {
					break
				}
				nbt--
			}
			if nbt == 0 {
				break
			}
		}
		if ok && ok2 && (!all || len(r) <= pp) {
			return true
		}
		for ok && ok2 && len(r) > pp && pp+1 < len(r) && (r[pp+1] == '*' || r[pp+1] == '?') {
			pp += 2
		}
		if ok && ok2 && len(r) <= pp {
			return true
		}
	}
	return reset()
}

func byteAt(s string, i int) byte {
	if i < len(s) {
		return s[i]
	}
	return 0
}

// compoundCheck is AffixMgr::compound_check.
func (d *Dictionary) compoundCheck(c *ctx, word string, wordnum, numsyllable, maxwordnum, wnum int,
	words, rwords []*entry, huMovRule, isSug bool, info *int) *entry {
	if wnum+1 >= maxwordnum {
		return nil
	}
	n := len(word)
	cmin, cmax := d.setCMinMax(word, n)
	cmaxtriple := cmax
	if d.simplifiedtriple {
		if d.utf8 {
			cmaxtriple = d.cs.nextChar(word, cmax)
		} else {
			cmaxtriple = cmax + 1
		}
	}
	st := word
	oldwords := words
	var (
		striple, checkedstriple    bool
		soldi, oldcmin, oldcmax    int
		oldlen                     int
		scpd                       int
		oldnumsyllable, oldwordnum int
	)
	has := func(e *entry, f flag) bool { return hasFlag(e.flags, f) }
	badEntry := func(e *entry) bool {
		return has(e, d.forbiddenword) || has(e, onlyUpcaseFlag) || (isSug && d.nosuggest != 0 && has(e, d.nosuggest))
	}
	affHas := func(a *affix, f flag) bool { return a != nil && hasFlag(a.cont, f) }
	cpd := func(k int) *patEntry { return &d.checkcpd[k-1] }

	for i := cmin; i < cmaxtriple; i++ {
		if d.utf8 {
			for i < len(st) && isCont(st[i]) {
				i++
			}
			if i >= cmaxtriple {
				return nil
			}
		}
		if i >= cmax && !(i > 2 && i <= len(word) && word[i-1] == word[i-2]) {
			break
		}
		words = oldwords
		onlycpdrule := 0
		if words != nil {
			onlycpdrule = 1
		}
		for moreRule := true; moreRule; moreRule = func() bool {
			if len(d.defcpd) > 0 && oldwordnum == 0 {
				v := onlycpdrule
				onlycpdrule++
				return v < 1
			}
			return false
		}() {
			oldnumsyllable = numsyllable
			oldwordnum = wordnum
			checkedPrefix := false
		scpdLoop:
			for moreScpd := true; moreScpd; moreScpd = onlycpdrule == 0 && d.simplifiedcpd && scpd <= len(d.checkcpd) {
				if !c.spend(1) {
					return nil
				}
				if scpd > 0 {
					for ; scpd <= len(d.checkcpd) && (cpd(scpd).pattern3 == "" || i > len(word) || !hasPrefixAt(word, i, cpd(scpd).pattern3)); scpd++ {
					}
					if scpd > len(d.checkcpd) {
						break scpdLoop
					}
					p := cpd(scpd)
					st = st[:i] + p.pattern
					soldi = i
					i += len(p.pattern)
					st = st[:i] + p.pattern2
					st = st[:i+len(p.pattern2)] + word[soldi+len(p.pattern3):]
					oldlen = n
					n += len(p.pattern) + len(p.pattern2) - len(p.pattern3)
					oldcmin, oldcmax = cmin, cmax
					cmin, cmax = d.setCMinMax(st, n)
					cmax = n - d.cpdmin + 1
				}
				if i >= len(st) {
					return nil
				}
				c.sfx, c.pfx = nil, nil
				affixed := true
				list := d.lookup(st[:i])
				k := 0
				var rv *entry
				if len(list) > 0 {
					rv = list[0]
				}
				next := func() *entry {
					k++
					if k < len(list) {
						return list[k]
					}
					return nil
				}
				if rv != nil && d.compoundforbidflag != 0 && has(rv, d.compoundforbidflag) && !huMovRule {
					wouldContinue := onlycpdrule == 0 && d.simplifiedcpd
					if scpd == 0 && wouldContinue {
						break scpdLoop
					}
					if scpd > 0 && wouldContinue {
						i, n, cmin, cmax = soldi, oldlen, oldcmin, oldcmax
						scpd++
					}
					continue
				}
				for rv != nil && !huMovRule &&
					((d.needaffix != 0 && has(rv, d.needaffix)) ||
						!((d.compoundflag != 0 && words == nil && onlycpdrule == 0 && has(rv, d.compoundflag)) ||
							(d.compoundbegin != 0 && wordnum == 0 && onlycpdrule == 0 && has(rv, d.compoundbegin)) ||
							(d.compoundmiddle != 0 && wordnum != 0 && words == nil && onlycpdrule == 0 && has(rv, d.compoundmiddle)) ||
							(len(d.defcpd) > 0 && onlycpdrule != 0 &&
								((words == nil && wordnum == 0 && d.defcpdCheck(c, &words, wnum, maxwordnum, rv, rwords, false)) ||
									(words != nil && d.defcpdCheck(c, &words, wnum, maxwordnum, rv, rwords, false))))) ||
						(scpd != 0 && cpd(scpd).cond != 0 && !has(rv, cpd(scpd).cond))) {
					rv = next()
				}
				if rv != nil {
					affixed = false
				}
				if rv == nil {
					if onlycpdrule != 0 {
						break scpdLoop
					}
					inc := inCpdBegin
					if huMovRule {
						inc = inCpdOther
					}
					if d.compoundflag != 0 {
						rv = d.prefixCheck(c, st[:i], inc, d.compoundflag, 0)
						if rv == nil {
							rv = d.suffixCheck(c, st[:i], false, nil, 0, d.compoundflag, inc, 0)
							if rv == nil && d.compoundmoresuffixes {
								rv = d.suffixCheckTwosfx(c, st[:i], false, nil, d.compoundflag)
							}
							if rv != nil && !huMovRule && c.sfx != nil && len(c.sfx.cont) > 0 &&
								((d.compoundforbidflag != 0 && affHas(c.sfx, d.compoundforbidflag)) ||
									(d.compoundend != 0 && affHas(c.sfx, d.compoundend))) {
								rv = nil
								c.sfx = nil
							}
						}
					}
					ok := rv != nil
					try := func(f flag) bool {
						rv = d.suffixCheck(c, st[:i], false, nil, 0, f, inc, 0)
						if rv == nil && d.compoundmoresuffixes {
							rv = d.suffixCheckTwosfx(c, st[:i], false, nil, f)
						}
						if rv == nil {
							rv = d.prefixCheck(c, st[:i], inc, f, 0)
						}
						return rv != nil
					}
					if !ok && wordnum == 0 && d.compoundbegin != 0 {
						ok = try(d.compoundbegin)
					}
					if !ok && wordnum > 0 && d.compoundmiddle != 0 {
						ok = try(d.compoundmiddle)
					}
					if ok {
						checkedPrefix = true
					}
				} else if has(rv, d.forbiddenword) || has(rv, d.needaffix) || has(rv, onlyUpcaseFlag) ||
					(isSug && d.nosuggest != 0 && has(rv, d.nosuggest)) {
					break scpdLoop
				}
				if rv != nil && !huMovRule && (affHas(c.pfx, d.compoundforbidflag) || affHas(c.sfx, d.compoundforbidflag)) {
					rv = nil
				}
				if rv != nil && !checkedPrefix && d.compoundend != 0 && !huMovRule &&
					(affHas(c.pfx, d.compoundend) || affHas(c.sfx, d.compoundend)) {
					rv = nil
				}
				if rv != nil && !checkedPrefix && wordnum == 0 && d.compoundmiddle != 0 && !huMovRule &&
					(affHas(c.pfx, d.compoundmiddle) || affHas(c.sfx, d.compoundmiddle)) {
					rv = nil
				}
				if rv != nil && badEntry(rv) {
					return nil
				}
				if rv != nil && d.compoundroot != 0 && has(rv, d.compoundroot) {
					wordnum++
				}
				firstOK := rv != nil &&
					(checkedPrefix || (words != nil && words[wnum] != nil) ||
						(d.compoundflag != 0 && has(rv, d.compoundflag)) ||
						(oldwordnum == 0 && d.compoundbegin != 0 && has(rv, d.compoundbegin)) ||
						(oldwordnum > 0 && d.compoundmiddle != 0 && has(rv, d.compoundmiddle)) ||
						(d.langNum == langHU && huMovRule && (has(rv, 'F') || has(rv, 'G') || has(rv, 'H')))) &&
					(scpd == 0 || cpd(scpd).cond == 0 || joinSideHasFlag(rv, cpd(scpd).cond, c.pfx, c.sfx)) &&
					!((d.checkcompoundtriple && scpd == 0 && words == nil && i < len(word) &&
						word[i-1] == word[i] &&
						((i > 1 && word[i-1] == word[i-2]) || word[i-1] == byteAt(word, i+1))) ||
						(d.checkcompoundcase && scpd == 0 && words == nil && i < len(word) && d.cpdcaseCheck(word, i)))
				if !firstOK && rv == nil && d.langNum == langHU && huMovRule {
					rv = d.affixCheck(c, st[:i], 0, inCpdNot, 0, nil, nil)
					firstOK = rv != nil && c.sfx != nil && (affHas(c.sfx, 'x') || affHas(c.sfx, '%'))
				}
				if firstOK {
					if d.langNum == langHU {
						numsyllable += d.getSyllable(st[:i])
						if c.pfx != nil && d.getSyllable(c.pfx.appnd) > 1 {
							wordnum++
						}
					}
					rvFirst := rv
					rvFirstPfx, rvFirstSfx := c.pfx, c.sfx
					for moreTriple := true; moreTriple; moreTriple = striple && !checkedstriple {
						if d.simplifiedtriple {
							if striple {
								checkedstriple = true
								i--
							} else if i > 2 && i <= len(word) && word[i-1] == word[i-2] {
								striple = true
								if i >= cmax {
									checkedstriple = true
									i--
								}
							}
						}
						list = d.lookup(st[i:])
						k = 0
						rv = nil
						if len(list) > 0 {
							rv = list[0]
						}
						for rv != nil &&
							((d.needaffix != 0 && has(rv, d.needaffix)) ||
								!((d.compoundflag != 0 && words == nil && has(rv, d.compoundflag)) ||
									(d.compoundend != 0 && words == nil && has(rv, d.compoundend)) ||
									(len(d.defcpd) > 0 && words != nil && d.defcpdCheck(c, &words, wnum+1, maxwordnum, rv, nil, true))) ||
								(scpd != 0 && cpd(scpd).cond2 != 0 && !has(rv, cpd(scpd).cond2))) {
							rv = next()
						}
						if rv != nil && d.forceucase != 0 && has(rv, d.forceucase) && !(info != nil && *info&spellOrigCap != 0) {
							rv = nil
						}
						if rv != nil && words != nil && words[wnum+1] != nil {
							return rvFirst
						}
						oldnumsyllable2, oldwordnum2 := numsyllable, wordnum
						if rv != nil && d.langNum == langHU && has(rv, 'I') && !has(rv, 'J') {
							numsyllable--
						}
						if rv != nil && d.compoundroot != 0 && has(rv, d.compoundroot) {
							wordnum++
						}
						if rv != nil && badEntry(rv) {
							return nil
						}
						if rv != nil &&
							((d.compoundflag != 0 && has(rv, d.compoundflag)) || (d.compoundend != 0 && has(rv, d.compoundend))) &&
							((d.cpdwordmax == -1 || wordnum+1 < d.cpdwordmax) ||
								(d.cpdmaxsyllable != 0 && numsyllable+d.getSyllable(rv.word) <= d.cpdmaxsyllable)) &&
							(len(d.checkcpd) == 0 || scpd != 0 ||
								(i < len(word) && !d.cpdpatCheck(word, i, rvFirst, rv, rvFirstPfx, rvFirstSfx, nil, nil))) &&
							(!d.checkcompounddup || rv != rvFirst) &&
							(scpd == 0 || cpd(scpd).cond2 == 0 || has(rv, cpd(scpd).cond2)) {
							if (d.checkcompoundrep && d.cpdrepCheck(c, word, n)) || d.cpdwordpairCheck(c, word, n) {
								return nil
							}
							return rvFirst
						}
						numsyllable, wordnum = oldnumsyllable2, oldwordnum2
						c.sfx = nil
						c.sfxflag = 0
						var p2, s2 *affix
						rv = nil
						if d.compoundflag != 0 && onlycpdrule == 0 && i < len(word) {
							rv = d.affixCheck(c, word[i:], d.compoundflag, inCpdEnd, 0, &p2, &s2)
						}
						if rv == nil && d.compoundend != 0 && onlycpdrule == 0 {
							c.sfx, c.pfx = nil, nil
							if i < len(word) {
								rv = d.affixCheck(c, word[i:], d.compoundend, inCpdEnd, 0, &p2, &s2)
							}
						}
						if rv == nil && len(d.defcpd) > 0 && words != nil {
							if i < len(word) {
								rv = d.affixCheck(c, word[i:], 0, inCpdEnd, 0, nil, nil)
							}
							if rv != nil && d.defcpdCheck(c, &words, wnum+1, maxwordnum, rv, nil, true) {
								return rvFirst
							}
							rv = nil
						}
						if rv != nil && !(scpd == 0 || cpd(scpd).cond2 == 0 || joinSideHasFlag(rv, cpd(scpd).cond2, p2, s2)) {
							rv = nil
						}
						if rv != nil && len(d.checkcpd) > 0 && scpd == 0 &&
							d.cpdpatCheck(word, i, rvFirst, rv, rvFirstPfx, rvFirstSfx, p2, s2) {
							rv = nil
						}
						if rv != nil && (affHas(c.pfx, d.compoundforbidflag) || affHas(c.sfx, d.compoundforbidflag)) {
							rv = nil
						}
						if rv != nil && d.forceucase != 0 && has(rv, d.forceucase) && !(info != nil && *info&spellOrigCap != 0) {
							rv = nil
						}
						if rv != nil && badEntry(rv) {
							return nil
						}
						if d.langNum == langHU {
							if i < len(word) {
								numsyllable += d.getSyllable(word[i:])
							}
							if c.hasSfxappnd {
								numsyllable -= d.getSyllable(c.sfxappnd) + c.sfxextra
							} else {
								numsyllable -= c.sfxextra
							}
							if c.pfx != nil && d.getSyllable(c.pfx.appnd) > 1 {
								wordnum++
							}
							if d.cpdsyllablenum != "" {
								switch c.sfxflag {
								case 'c':
									numsyllable += 2
								case 'J':
									numsyllable++
								case 'I':
									if rv != nil && has(rv, 'J') {
										numsyllable++
									}
								}
							}
						}
						if rv != nil && d.compoundroot != 0 && has(rv, d.compoundroot) {
							wordnum++
						}
						if rv != nil &&
							((d.cpdwordmax == -1 || wordnum+1 < d.cpdwordmax) ||
								(d.cpdmaxsyllable != 0 && numsyllable <= d.cpdmaxsyllable)) &&
							(!d.checkcompounddup || rv != rvFirst) {
							if (d.checkcompoundrep && d.cpdrepCheck(c, word, n)) || d.cpdwordpairCheck(c, word, n) {
								return nil
							}
							return rvFirst
						}
						numsyllable, wordnum = oldnumsyllable2, oldwordnum2
						if (info == nil || *info&spellCompound2 == 0) && wordnum+2 < maxwordnum && wnum+1 < maxwordnum {
							rv = d.compoundCheck(c, st[i:], wordnum+1, numsyllable, maxwordnum, wnum+1, words, rwords, false, isSug, info)
							if rv != nil && len(d.checkcpd) > 0 && i < len(word) &&
								((scpd == 0 && d.cpdpatCheck(word, i, rvFirst, rv, rvFirstPfx, rvFirstSfx, nil, nil)) ||
									(scpd != 0 && !d.cpdpatCheck(word, i, rvFirst, rv, rvFirstPfx, rvFirstSfx, nil, nil))) {
								rv = nil
							}
						} else {
							rv = nil
						}
						if rv != nil {
							if d.cpdwordpairCheck(c, word, n) {
								return nil
							}
							if d.checkcompoundrep || d.forbiddenword != 0 {
								if d.checkcompoundrep && d.cpdrepCheck(c, word, n) {
									return nil
								}
								bl := len(rv.word)
								if i < len(word) && i+bl <= len(st) && hasPrefixAt(word, i, rv.word) {
									sub := st[:i+bl]
									if (d.checkcompoundrep && d.cpdrepCheck(c, sub, len(sub))) || d.cpdwordpairCheck(c, sub, len(sub)) {
										continue
									}
									if d.forbiddenword != 0 {
										var rv2 *entry
										if l := d.lookup(word); len(l) > 0 {
											rv2 = l[0]
										}
										if rv2 == nil && n <= len(word) {
											rv2 = d.affixCheck(c, word[:n], 0, inCpdNot, 0, nil, nil)
										}
										if rv2 != nil && has(rv2, d.forbiddenword) && strings.HasPrefix(rv2.word, sub) {
											return nil
										}
									}
								}
							}
							return rvFirst
						}
					}
					if checkedstriple {
						i++
						checkedstriple = false
						striple = false
					}
				}
				_ = affixed
				if soldi != 0 {
					i, n, cmin, cmax = soldi, oldlen, oldcmin, oldcmax
				}
				scpd++
			}
			scpd = 0
			wordnum = oldwordnum
			numsyllable = oldnumsyllable
			if soldi != 0 {
				i = soldi
				st = word
				soldi = 0
				n, cmin, cmax = oldlen, oldcmin, oldcmax
			}
		}
	}
	return nil
}
