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
)

// An affix is one PFX or SFX rule line.
type affix struct {
	flag   flag
	prefix bool
	xprod  bool
	strip  string
	appnd  string
	cont   []flag // continuation flags, sorted
	conds  []condElem
}

// A condElem is one element of an affix condition: a character, ".", or
// a bracket group.
type condElem struct {
	any   bool
	neg   bool
	group bool
	chars []rune
}

func (a *affix) setCondition(c string, utf8 bool) {
	if c == "." {
		return
	}
	cs := &charset{utf8: utf8}
	r := cs.chars(c)
	for i := 0; i < len(r); i++ {
		switch r[i] {
		case '[':
			e := condElem{group: true}
			i++
			if i < len(r) && r[i] == '^' {
				e.neg = true
				i++
			}
			for i < len(r) && r[i] != ']' {
				e.chars = append(e.chars, r[i])
				i++
			}
			a.conds = append(a.conds, e)
		case '.':
			a.conds = append(a.conds, condElem{any: true})
		default:
			a.conds = append(a.conds, condElem{chars: []rune{r[i]}})
		}
	}
}

func (e *condElem) match(c rune) bool {
	if e.any {
		return true
	}
	in := false
	for _, x := range e.chars {
		if x == c {
			in = true
			break
		}
	}
	return in != e.neg
}

// testPrefixCond checks the condition against the start of s.
func (d *Dictionary) testPrefixCond(a *affix, s string) bool {
	i := 0
	for k := range a.conds {
		e := &a.conds[k]
		if i >= len(s) {
			// Hunspell lets a trailing negated group match nothing,
			// unless a group came before it.
			return e.group && e.neg && k == len(a.conds)-1 && (k == 0 || !a.conds[k-1].group)
		}
		c, n := d.charAt(s, i)
		if !e.match(c) {
			return false
		}
		i += n
		if e.group && i >= len(s) && k < len(a.conds)-1 {
			return false
		}
	}
	return true
}

// testSuffixCond checks the condition against the end of s.
func (d *Dictionary) testSuffixCond(a *affix, s string) bool {
	i := len(s)
	for k := len(a.conds) - 1; k >= 0; k-- {
		if i <= 0 {
			return false
		}
		c, n := d.charBefore(s, i)
		if !a.conds[k].match(c) {
			return false
		}
		i -= n
	}
	return true
}

func (d *Dictionary) charAt(s string, i int) (rune, int) {
	if !d.utf8 {
		return rune(s[i]), 1
	}
	r, n := decodeRune(s[i:])
	return r, n
}

func (d *Dictionary) charBefore(s string, i int) (rune, int) {
	if !d.utf8 {
		return rune(s[i-1]), 1
	}
	j := i - 1
	for j > 0 && isCont(s[j]) {
		j--
	}
	r, _ := decodeRune(s[j:i])
	return r, i - j
}

// addAffix files a parsed affix in the lookup tables (build_pfxtree,
// build_sfxtree). The lists are in file order while the .aff file is
// read; finishAffixes turns them round when it is done. Putting each
// rule at the front as it came, with a copy of the list, made Open
// quadratic in the rules of one flag (#526).
func (d *Dictionary) addAffix(a *affix) {
	if a.prefix {
		d.pfxByFlag[a.flag] = append(d.pfxByFlag[a.flag], a)
		if a.appnd == "" {
			d.pfxEmpty = append(d.pfxEmpty, a)
			return
		}
		d.pfxByKey[a.appnd] = append(d.pfxByKey[a.appnd], a)
		d.pfxMaxKey = max(d.pfxMaxKey, len(a.appnd))
		return
	}
	d.sfxByFlag[a.flag] = append(d.sfxByFlag[a.flag], a)
	if a.appnd == "" {
		d.sfxEmpty = append(d.sfxEmpty, a)
		return
	}
	d.sfxByKey[a.appnd] = append(d.sfxByKey[a.appnd], a)
	d.sfxMaxKey = max(d.sfxMaxKey, len(a.appnd))
}

// finishAffixes puts every affix list latest first, the order Hunspell's
// lists have and the lookups expect. Call it once, after the last
// addAffix.
func (d *Dictionary) finishAffixes() {
	slices.Reverse(d.pfxEmpty)
	slices.Reverse(d.sfxEmpty)
	for _, m := range []map[string][]*affix{d.pfxByKey, d.sfxByKey} {
		for _, l := range m {
			slices.Reverse(l)
		}
	}
	for _, m := range []map[flag][]*affix{d.pfxByFlag, d.sfxByFlag} {
		for _, l := range m {
			slices.Reverse(l)
		}
	}
}

// ctx holds the state Hunspell keeps in AffixMgr members during a check
// (pfx, sfx, sfxappnd, sfxflag, sfxextra) and the work budget.
type ctx struct {
	pfx, sfx    *affix
	sfxappnd    string
	hasSfxappnd bool
	sfxflag     flag
	sfxextra    int
	budget      int
	sugLimit    int // suggestion "time" runs out when budget drops below
	// Local limit of the MAP, TRY-replace and TRY-insert generators
	// (Hunspell's timer and TIMELIMIT_MS).
	local      bool
	localLimit int
	localStop  bool
	stack      []string // words being checked (BREAK recursion)
	// Work left for phonetic codes (PHONE) in this Suggest; set from
	// phoneBudget at first use.
	phoneInit bool
	phoneWork int
}

func (c *ctx) spend(n int) bool {
	c.budget -= n
	return c.budget >= 0
}

// pfxCandidates calls f for each prefix whose appendix starts word, in
// Hunspell's order, until f returns true.
func (d *Dictionary) pfxCandidates(word string, f func(*affix) bool) bool {
	for _, a := range d.pfxEmpty {
		if f(a) {
			return true
		}
	}
	for l := 1; l <= d.pfxMaxKey && l <= len(word); l++ {
		for _, a := range d.pfxByKey[word[:l]] {
			if f(a) {
				return true
			}
		}
	}
	return false
}

// sfxCandidates is pfxCandidates for suffixes; empty appendices are
// visited separately by the callers.
func (d *Dictionary) sfxCandidates(word string, f func(*affix) bool) bool {
	for l := 1; l <= d.sfxMaxKey && l <= len(word); l++ {
		for _, a := range d.sfxByKey[word[len(word)-l:]] {
			if f(a) {
				return true
			}
		}
	}
	return false
}

// pfxAppliesTo is PfxEntry::applies_to.
func (d *Dictionary) pfxAppliesTo(a *affix, e *entry, needflag flag) bool {
	if !hasFlag(e.flags, a.flag) {
		return false
	}
	if hasFlag(a.cont, d.needaffix) || hasFlag(a.cont, d.circumfix) {
		return false
	}
	if needflag != 0 && !hasFlag(e.flags, needflag) && !hasFlag(a.cont, needflag) {
		return false
	}
	return true
}

// pfxCheckword is PfxEntry::checkword.
func (d *Dictionary) pfxCheckword(c *ctx, a *affix, word string, inCompound int, needflag flag) *entry {
	if len(word) < len(a.appnd) {
		return nil
	}
	tmpl := len(word) - len(a.appnd)
	if tmpl > 0 || (tmpl == 0 && d.fullstrip) {
		tmp := a.strip + word[len(a.appnd):]
		if d.testPrefixCond(a, tmp) {
			for _, e := range d.lookup(tmp) {
				if d.pfxAppliesTo(a, e, needflag) {
					return e
				}
			}
			if a.xprod {
				if e := d.suffixCheck(c, tmp, true, a, 0, needflag, inCompound, 0); e != nil {
					return e
				}
			}
		}
	}
	return nil
}

// prefixCheck is AffixMgr::prefix_check.
func (d *Dictionary) prefixCheck(c *ctx, word string, inCompound int, needflag, avoidflag flag) *entry {
	c.pfx = nil
	c.hasSfxappnd = false
	c.sfxextra = 0
	var rv *entry
	d.pfxCandidates(word, func(a *affix) bool {
		if !c.spend(1) {
			return true
		}
		if (inCompound != inCpdNot || !hasFlag(a.cont, d.onlyincompound)) &&
			(inCompound != inCpdEnd || hasFlag(a.cont, d.compoundpermitflag)) {
			rv = d.pfxCheckword(c, a, word, inCompound, needflag)
			if rv != nil && avoidflag != 0 && hasFlag(rv.flags, avoidflag) {
				rv = nil
			}
			if rv != nil {
				c.pfx = a
				return true
			}
		}
		return false
	})
	return rv
}

// pfxCheckTwosfx is PfxEntry::check_twosfx.
func (d *Dictionary) pfxCheckTwosfx(c *ctx, a *affix, word string, inCompound int, needflag flag) *entry {
	if len(word) < len(a.appnd) {
		return nil
	}
	tmpl := len(word) - len(a.appnd)
	if (tmpl > 0 || (tmpl == 0 && d.fullstrip)) && tmpl+len(a.strip) >= len(a.conds) {
		tmp := a.strip + word[len(a.appnd):]
		if d.testPrefixCond(a, tmp) && a.xprod && inCompound != inCpdBegin {
			return d.suffixCheckTwosfx(c, tmp, true, a, needflag)
		}
	}
	return nil
}

// prefixCheckTwosfx is AffixMgr::prefix_check_twosfx.
func (d *Dictionary) prefixCheckTwosfx(c *ctx, word string, inCompound int, needflag flag) *entry {
	c.pfx = nil
	c.hasSfxappnd = false
	c.sfxextra = 0
	var rv *entry
	for _, a := range d.pfxEmpty {
		if rv = d.pfxCheckTwosfx(c, a, word, inCompound, needflag); rv != nil {
			return rv
		}
	}
	d.pfxCandidatesKeyed(word, func(a *affix) bool {
		if !c.spend(1) {
			return true
		}
		if rv = d.pfxCheckTwosfx(c, a, word, inCompound, needflag); rv != nil {
			c.pfx = a
			return true
		}
		return false
	})
	return rv
}

// pfxCandidatesKeyed visits prefixes with a non-empty appendix only.
func (d *Dictionary) pfxCandidatesKeyed(word string, f func(*affix) bool) {
	for l := 1; l <= d.pfxMaxKey && l <= len(word); l++ {
		for _, a := range d.pfxByKey[word[:l]] {
			if f(a) {
				return
			}
		}
	}
}

// circumfixOK is AffixMgr::circumfix_ok.
func (d *Dictionary) circumfixOK(pfx, sfx *affix) bool {
	if d.circumfix == 0 {
		return true
	}
	inP := pfx != nil && hasFlag(pfx.cont, d.circumfix)
	inS := hasFlag(sfx.cont, d.circumfix)
	return inP == inS
}

// suffixApplicable is AffixMgr::suffix_applicable.
func (d *Dictionary) suffixApplicable(pfx, sfx *affix, cclass flag, inCompound int) bool {
	if inCompound == inCpdBegin && !(d.compoundpermitflag != 0 && hasFlag(sfx.cont, d.compoundpermitflag)) {
		return false
	}
	if !d.circumfixOK(pfx, sfx) {
		return false
	}
	if inCompound == inCpdNot && hasFlag(sfx.cont, d.onlyincompound) {
		return false
	}
	if cclass == 0 && hasFlag(sfx.cont, d.needaffix) &&
		!(pfx != nil && !hasFlag(pfx.cont, d.needaffix)) {
		return false
	}
	return true
}

// sfxAppliesTo is SfxEntry::applies_to.
func (d *Dictionary) sfxAppliesTo(a *affix, e *entry, xprod bool, ep *affix, cclass, needflag, badflag flag) bool {
	if !hasFlag(e.flags, a.flag) && !(ep != nil && hasFlag(ep.cont, a.flag)) {
		return false
	}
	if xprod {
		var pflag flag
		if ep != nil {
			pflag = ep.flag
		}
		inDic := ep != nil && hasFlag(e.flags, pflag)
		inCont := ep != nil && hasFlag(a.cont, pflag)
		if !inDic && !inCont {
			return false
		}
	}
	if cclass != 0 && !hasFlag(a.cont, cclass) {
		return false
	}
	if badflag != 0 && hasFlag(e.flags, badflag) {
		return false
	}
	if needflag != 0 && !hasFlag(e.flags, needflag) && !hasFlag(a.cont, needflag) {
		return false
	}
	return true
}

// sfxCheckword is SfxEntry::checkword.
func (d *Dictionary) sfxCheckword(a *affix, word string, xprod bool, ep *affix, cclass, needflag, badflag flag) *entry {
	if xprod && !a.xprod {
		return nil
	}
	if len(word) < len(a.appnd) {
		return nil
	}
	tmpl := len(word) - len(a.appnd)
	if (tmpl > 0 || (tmpl == 0 && d.fullstrip)) && tmpl+len(a.strip) >= len(a.conds) {
		tmp := word[:tmpl] + a.strip
		if d.testSuffixCond(a, tmp) {
			for _, e := range d.lookup(tmp) {
				if d.sfxAppliesTo(a, e, xprod, ep, cclass, needflag, badflag) {
					return e
				}
			}
		}
	}
	return nil
}

const (
	inCpdNot = iota
	inCpdBegin
	inCpdEnd
	inCpdOther
)

// suffixCheck is AffixMgr::suffix_check.
func (d *Dictionary) suffixCheck(c *ctx, word string, xprod bool, ppfx *affix, cclass, needflag flag, inCompound int, avoidflag flag) *entry {
	var badflag flag
	if inCompound == inCpdNot {
		badflag = d.onlyincompound
	}
	for _, se := range d.sfxEmpty {
		if cclass == 0 || len(se.cont) > 0 {
			if !c.spend(1) {
				return nil
			}
			if d.suffixApplicable(ppfx, se, cclass, inCompound) {
				rv := d.sfxCheckword(se, word, xprod, ppfx, cclass, needflag, badflag)
				if rv != nil && avoidflag != 0 && hasFlag(rv.flags, avoidflag) {
					rv = nil
				}
				if rv != nil {
					c.sfx = se
					return rv
				}
			}
		}
	}
	if len(word) == 0 {
		return nil
	}
	var rv *entry
	d.sfxCandidates(word, func(sp *affix) bool {
		if !c.spend(1) {
			return true
		}
		if !d.suffixApplicable(ppfx, sp, cclass, inCompound) {
			return false
		}
		if inCompound != inCpdEnd || ppfx != nil || !hasFlag(sp.cont, d.onlyincompound) {
			rv = d.sfxCheckword(sp, word, xprod, ppfx, cclass, needflag, badflag)
			if rv != nil && avoidflag != 0 && hasFlag(rv.flags, avoidflag) {
				rv = nil
			}
			if rv != nil {
				c.sfx = sp
				c.sfxflag = sp.flag
				if len(sp.cont) == 0 {
					c.sfxappnd, c.hasSfxappnd = sp.appnd, true
				} else if d.langNum == langHU && len(sp.appnd) > 0 {
					// Hunspell tests the reversed appendix: its last
					// letter is 'i' and the one before is not 'y' or 't'.
					k := reverseBytes(sp.appnd)
					if k[0] == 'i' && (len(k) < 2 || (k[1] != 'y' && k[1] != 't')) {
						c.sfxextra = 1
					}
				}
				return true
			}
		}
		return false
	})
	return rv
}

// sfxCheckTwosfx is SfxEntry::check_twosfx.
func (d *Dictionary) sfxCheckTwosfx(c *ctx, a *affix, word string, xprod bool, ppfx *affix, needflag flag) *entry {
	if xprod && !a.xprod {
		return nil
	}
	if len(word) < len(a.appnd) {
		return nil
	}
	tmpl := len(word) - len(a.appnd)
	if (tmpl > 0 || (tmpl == 0 && d.fullstrip)) && tmpl+len(a.strip) >= len(a.conds) {
		tmp := word[:tmpl] + a.strip
		if d.testSuffixCond(a, tmp) {
			if ppfx != nil {
				if hasFlag(a.cont, ppfx.flag) {
					return d.suffixCheck(c, tmp, false, nil, a.flag, needflag, inCpdNot, 0)
				}
				return d.suffixCheck(c, tmp, xprod, ppfx, a.flag, needflag, inCpdNot, 0)
			}
			return d.suffixCheck(c, tmp, false, nil, a.flag, needflag, inCpdNot, 0)
		}
	}
	return nil
}

// suffixCheckTwosfx is AffixMgr::suffix_check_twosfx.
func (d *Dictionary) suffixCheckTwosfx(c *ctx, word string, xprod bool, ppfx *affix, needflag flag) *entry {
	for _, se := range d.sfxEmpty {
		if d.contclasses[se.flag] {
			if rv := d.sfxCheckTwosfx(c, se, word, xprod, ppfx, needflag); rv != nil {
				return rv
			}
		}
	}
	if len(word) == 0 {
		return nil
	}
	var rv *entry
	d.sfxCandidates(word, func(sp *affix) bool {
		if !c.spend(1) {
			return true
		}
		if d.contclasses[sp.flag] {
			if rv = d.sfxCheckTwosfx(c, sp, word, xprod, ppfx, needflag); rv != nil {
				c.sfxflag = sp.flag
				if len(sp.cont) == 0 {
					c.sfxappnd, c.hasSfxappnd = sp.appnd, true
				}
				return true
			}
		}
		return false
	})
	return rv
}

// affixCheck is AffixMgr::affix_check. foundPfx and foundSfx, if not
// nil, receive the affixes of the form found.
func (d *Dictionary) affixCheck(c *ctx, word string, needflag flag, inCompound int, avoidflag flag, foundPfx, foundSfx **affix) *entry {
	report := func(rv *entry) {
		if rv == nil {
			return
		}
		if foundPfx != nil {
			*foundPfx = c.pfx
		}
		if foundSfx != nil {
			*foundSfx = c.sfx
		}
	}
	rv := d.prefixCheck(c, word, inCompound, needflag, avoidflag)
	if rv != nil {
		report(rv)
		return rv
	}
	rv = d.suffixCheck(c, word, false, nil, 0, needflag, inCompound, avoidflag)
	if d.havecontclass {
		if rv != nil {
			report(rv)
		}
		c.sfx = nil
		c.pfx = nil
		if rv != nil {
			return rv
		}
		rv = d.suffixCheckTwosfx(c, word, false, nil, needflag)
		if rv != nil {
			report(rv)
			return rv
		}
		rv = d.prefixCheckTwosfx(c, word, inCpdNot, needflag)
	}
	report(rv)
	return rv
}

func hasPrefixAt(s string, i int, p string) bool {
	return i <= len(s) && strings.HasPrefix(s[i:], p)
}
