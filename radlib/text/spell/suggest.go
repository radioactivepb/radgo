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

const (
	maxSuggestions  = 15 // MAXSUGGESTION
	maxCharDistance = 4
)

// Work budgets, in affix and lookup steps: sugCallBudget stands in for
// Hunspell's 100 ms limit per SuggestMgr::suggest call, suggestBudget for
// its 250 ms limit on a whole Suggest, localBudget for the 50 ms limit of
// some generators. They are variables so that tests can lift them.
var (
	sugCallBudget = 1 << 22
	suggestBudget = 1 << 24
	localBudget   = sugCallBudget / 2
)

// startLocal starts the local limit of a generator; stopLocal ends it.
func (c *ctx) startLocal() {
	c.local, c.localLimit, c.localStop = true, c.budget-localBudget, false
}

func (c *ctx) stopLocal() { c.local, c.localStop = false, false }

// setupSuggest is the SuggestMgr constructor.
func (d *Dictionary) setupSuggest() {
	key := d.key
	if key == "" {
		key = "qwertyuiop|asdfghjkl|zxcvbnm"
	}
	d.keyChars = d.cs.chars(key)
	d.tryChars = d.cs.chars(d.try)
	d.langWithDash = strings.ContainsAny(d.try, "-a")
	d.sugNgram = 4
	if d.maxngramsugs >= 0 {
		d.sugNgram = d.maxngramsugs
	}
	d.sugCpd = 3
	if d.maxcpdsugs >= 0 {
		d.sugCpd = d.maxcpdsugs
	}
}

// sugCallWork is the work budget of one sugSuggest call for a word of n
// bytes. The generators try a number of candidates proportional to the
// length times the alphabet, and each check costs more for a long word,
// so the budget shrinks with the square of the length once a word is
// past 16 bytes (never below 1/256 of the full budget). This keeps
// Suggest on long non-words fast; ordinary words get the full budget.
func sugCallWork(n int) int {
	if n <= 16 {
		return sugCallBudget
	}
	w := sugCallBudget * 256 / (n * n)
	return max(w, sugCallBudget/256)
}

func (c *ctx) sugTimeUp() bool { return c.budget < c.sugLimit }

func hasNonBMP(s string) bool {
	for _, r := range s {
		if r > 0xFFFF {
			return true
		}
	}
	return false
}

// suggestSimple reports whether word has a simple (one edit, REP, MAP or
// word pair) suggestion; it filters compounds of three or more words.
func (d *Dictionary) suggestSimple(c *ctx, slst *[]string, word string) bool {
	return d.sugSuggest(c, slst, word, nil, true)
}

// sugSuggest is SuggestMgr::suggest.
func (d *Dictionary) sugSuggest(c *ctx, slst *[]string, w string, onlyCompound *bool, testSimple bool) bool {
	nocompoundtwowords := false
	nsugorig := len(*slst)
	oldSug := 0
	good := false
	word := w
	if d.complexprefixes {
		word = d.cs.reverse(w)
	}
	c.sugLimit = c.budget - sugCallWork(len(word))
	if d.utf8 && hasNonBMP(word) {
		return false
	}
	chars := d.cs.chars(word)
	info := 0
	for cpd := 0; cpd < 3 && !nocompoundtwowords; cpd++ {
		if cpd > 0 {
			oldSug = len(*slst)
		}
		room := func() bool {
			return len(*slst) < maxSuggestions && (cpd == 0 || len(*slst) < oldSug+d.sugCpd)
		}
		if len(*slst) < maxSuggestions {
			i := len(*slst)
			d.testsug(c, slst, d.cs.allCap(word), cpd, &info)
			if len(*slst) > i {
				good = true
			}
		}
		if room() {
			i := len(*slst)
			d.replchars(c, slst, word, cpd, &info)
			if len(*slst) > i {
				good = true
				if info&spellBestSug != 0 {
					return true
				}
			}
		}
		if c.sugTimeUp() {
			return good
		}
		if testSimple && len(*slst) > 0 {
			return true
		}
		if room() {
			d.mapchars(c, slst, word, cpd, &info)
		}
		if c.sugTimeUp() {
			return good
		}
		if testSimple && len(*slst) > 0 {
			return true
		}
		if cpd == 0 && len(*slst) > nsugorig {
			nocompoundtwowords = true
		}
		for _, f := range []func(*ctx, *[]string, []rune, int, *int){
			d.swapchar, d.longswapchar, d.badcharkey, d.extrachar,
			d.forgotchar, d.movechar, d.badchar, d.doubletwochars,
		} {
			if room() {
				f(c, slst, chars, cpd, &info)
			}
			if c.sugTimeUp() {
				return good
			}
			if testSimple && len(*slst) > 0 {
				return true
			}
		}
		if cpd == 0 || (!d.nosplitsugs && len(*slst) < oldSug+d.sugCpd) {
			good = d.twowords(c, slst, word, cpd, good, &info)
			if info&spellBestSug != 0 {
				return true
			}
		}
		if c.sugTimeUp() {
			return good
		}
		if testSimple {
			return len(*slst) > 0
		}
		if cpd == 1 && (len(*slst) > oldSug || info&spellCompound != 0) {
			nocompoundtwowords = true
		}
	}
	if !nocompoundtwowords && len(*slst) > 0 && onlyCompound != nil {
		*onlyCompound = true
	}
	return good
}

// testsug adds candidate if it is a good word.
func (d *Dictionary) testsug(c *ctx, wlst *[]string, candidate string, cpd int, info *int) {
	if len(*wlst) == maxSuggestions || slices.Contains(*wlst, candidate) {
		return
	}
	if r := d.sugCheckword(c, candidate, cpd); r != 0 {
		if cpd == 0 && r >= 2 {
			*info |= spellCompound
		}
		*wlst = append(*wlst, candidate)
	}
}

// sugCheckword is SuggestMgr::checkword: 0 for a bad word, 1 for a good
// one, 2 or 3 for compounds.
func (d *Dictionary) sugCheckword(c *ctx, word string, cpd int) int {
	// Long candidates cost more to check (affix and compound splitting
	// grow with the length), so charge them more of the work budget; this
	// keeps Suggest on long non-words fast. Words up to 11 bytes cost 1.
	cost := 1 + len(word)*len(word)/128
	if cpd > 0 {
		cost += len(word) * len(word) / 32 // compound splitting is quadratic
	}
	if c.sugTimeUp() || !c.spend(cost) {
		return 0
	}
	if c.local && c.budget < c.localLimit {
		c.localStop = true
		return 0
	}
	if cpd >= 1 {
		if d.hasCompound() {
			rwords := make([]*entry, 100)
			info := 0
			if cpd == 1 {
				info = spellCompound2
			}
			rv := d.compoundCheck(c, word, 0, 0, 100, 0, nil, rwords, false, true, &info)
			if rv != nil {
				l := d.lookup(word)
				if len(l) == 0 || !(hasFlag(l[0].flags, d.forbiddenword) || hasFlag(l[0].flags, d.nosuggest)) {
					return 3
				}
			}
		}
		return 0
	}
	var rv *entry
	nosuffix := 0
	if list := d.lookup(word); len(list) > 0 {
		f := list[0].flags
		if hasFlag(f, d.forbiddenword) || hasFlag(f, d.nosuggest) || hasFlag(f, d.substandard) {
			return 0
		}
		for _, e := range list {
			if !(hasFlag(e.flags, d.needaffix) || hasFlag(e.flags, onlyUpcaseFlag) || hasFlag(e.flags, d.onlyincompound)) {
				rv = e
				break
			}
		}
	} else {
		rv = d.prefixCheck(c, word, inCpdNot, 0, 0)
	}
	if rv != nil {
		nosuffix = 1
	} else {
		rv = d.suffixCheck(c, word, false, nil, 0, 0, inCpdNot, 0)
	}
	if rv == nil && d.havecontclass {
		rv = d.suffixCheckTwosfx(c, word, false, nil, 0)
		if rv == nil {
			rv = d.prefixCheckTwosfx(c, word, inCpdNot, 0)
		}
	}
	if rv == nil {
		return 0
	}
	if hasFlag(rv.flags, d.forbiddenword) || hasFlag(rv.flags, onlyUpcaseFlag) ||
		hasFlag(rv.flags, d.nosuggest) || hasFlag(rv.flags, d.onlyincompound) {
		return 0
	}
	if d.compoundflag != 0 && hasFlag(rv.flags, d.compoundflag) {
		return 2 + nosuffix
	}
	return 1
}

// checkForbidden is SuggestMgr::check_forbidden.
func (d *Dictionary) checkForbidden(c *ctx, word string) bool {
	var rv *entry
	if l := d.lookup(word); len(l) > 0 {
		rv = l[0]
		if hasFlag(rv.flags, d.needaffix) || hasFlag(rv.flags, d.onlyincompound) {
			rv = nil
		}
	}
	if d.prefixCheck(c, word, inCpdBegin, 0, 0) == nil {
		rv = d.suffixCheck(c, word, false, nil, 0, 0, inCpdNot, 0)
	}
	return rv != nil && hasFlag(rv.flags, d.forbiddenword)
}

// replchars tries the REP table.
func (d *Dictionary) replchars(c *ctx, wlst *[]string, word string, cpd int, info *int) {
	if len(word) < 2 {
		return
	}
	for _, e := range d.rep {
		for r := 0; ; r++ {
			k := strings.Index(word[r:], e.pattern)
			if k < 0 || e.pattern == "" {
				break
			}
			r += k
			if c.sugTimeUp() {
				return
			}
			typ := 0
			if r == 0 {
				typ = 1
			}
			if r+len(e.pattern) == len(word) {
				typ += 2
			}
			for typ != 0 && e.out[typ] == "" {
				if typ == 2 && r != 0 {
					typ = 0
				} else {
					typ--
				}
			}
			out := e.out[typ]
			if out == "" {
				continue
			}
			candidate := word[:r] + out + word[r+len(e.pattern):]
			oldns := len(*wlst)
			d.testsug(c, wlst, candidate, cpd, info)
			if oldns < len(*wlst) {
				*info |= spellBestSug
			}
			// REP suggestions with spaces: check the parts.
			prev := 0
			for {
				sp := strings.IndexByte(candidate[prev:], ' ')
				if sp < 0 {
					break
				}
				sp += prev
				if d.sugCheckword(c, candidate[prev:sp], 0) != 0 {
					oldns = len(*wlst)
					d.testsug(c, wlst, candidate[sp+1:], cpd, info)
					if oldns < len(*wlst) {
						(*wlst)[len(*wlst)-1] = candidate
					}
				}
				prev = sp + 1
			}
		}
	}
}

// mapchars tries the MAP table (related characters).
func (d *Dictionary) mapchars(c *ctx, wlst *[]string, word string, cpd int, info *int) {
	if len(word) < 2 || len(d.maptable) == 0 {
		return
	}
	stop := false
	c.startLocal()
	nodes := mapNodeBudget
	d.mapRelated(c, word, make([]byte, 0, len(word)+8), 0, wlst, cpd, &nodes, &stop)
	c.stopLocal()
}

// mapNodeBudget bounds the search nodes visited by one mapchars call: the
// number of candidates grows exponentially with the MAP characters in a
// long word, and Hunspell stops it with its 50 ms limit.
const mapNodeBudget = 1 << 14

// mapRelated extends cand (a shared buffer, restored on return) with every
// MAP-equivalent spelling of word[wn:] and tests the complete ones.
func (d *Dictionary) mapRelated(c *ctx, word string, cand []byte, wn int, wlst *[]string, cpd int, nodes *int, stop *bool) {
	if len(word) == wn {
		s := string(cand)
		if s == word {
			return
		}
		if !slices.Contains(*wlst, s) && d.sugCheckword(c, s, cpd) != 0 && len(*wlst) < maxSuggestions {
			*wlst = append(*wlst, s)
		}
		if c.localStop {
			*stop = true
		}
		return
	}
	if *nodes--; *nodes < 0 {
		*stop = true
		return
	}
	base := len(cand)
	inMap := false
	for _, m := range d.maptable {
		for _, k := range m {
			if k == "" || !strings.HasPrefix(word[wn:], k) {
				continue
			}
			inMap = true
			for _, l := range m {
				d.mapRelated(c, word, append(cand[:base], l...), wn+len(k), wlst, cpd, nodes, stop)
				if *stop {
					return
				}
				if c.sugTimeUp() {
					*stop = true
					return
				}
			}
		}
	}
	if !inMap {
		d.mapRelated(c, word, append(cand[:base], word[wn]), wn+1, wlst, cpd, nodes, stop)
	}
}

// swapchar tries swapping adjacent characters, and two pairs in short
// words.
func (d *Dictionary) swapchar(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	n := len(word)
	if n < 2 {
		return
	}
	cand := slices.Clone(word)
	for i := 0; i < n-1; i++ {
		if d.utf8 && c.sugTimeUp() {
			return
		}
		cand[i], cand[i+1] = cand[i+1], cand[i]
		d.testsug(c, wlst, d.cs.str(cand), cpd, info)
		cand[i], cand[i+1] = cand[i+1], cand[i]
	}
	if n == 4 || n == 5 {
		cand[0] = word[1]
		cand[1] = word[0]
		cand[2] = word[2]
		cand[n-2] = word[n-1]
		cand[n-1] = word[n-2]
		d.testsug(c, wlst, d.cs.str(cand), cpd, info)
		if n == 5 {
			cand[0] = word[0]
			cand[1] = word[2]
			cand[2] = word[1]
			d.testsug(c, wlst, d.cs.str(cand), cpd, info)
		}
	}
}

// longswapchar tries swapping characters up to four apart.
func (d *Dictionary) longswapchar(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	cand := slices.Clone(word)
	for p := range cand {
		for q := range cand {
			dist := p - q
			if dist < 0 {
				dist = -dist
			}
			if dist > 1 && dist <= maxCharDistance && cand[p] != cand[q] {
				cand[p], cand[q] = cand[q], cand[p]
				d.testsug(c, wlst, d.cs.str(cand), cpd, info)
				cand[p], cand[q] = cand[q], cand[p]
			}
		}
	}
}

// badcharkey tries the upper-case form and keyboard neighbours of each
// character.
func (d *Dictionary) badcharkey(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	cand := slices.Clone(word)
	key := d.keyChars
	for i := range cand {
		tmpc := cand[i]
		if d.utf8 {
			cand[i] = d.cs.toUpperPlain(tmpc)
		} else {
			cand[i] = d.cs.toUpper(tmpc)
		}
		if cand[i] != tmpc {
			d.testsug(c, wlst, d.cs.str(cand), cpd, info)
			cand[i] = tmpc
		}
		if len(key) == 0 {
			continue
		}
		loc := 0
		for loc < len(key) && key[loc] != tmpc {
			loc++
		}
		for loc < len(key) {
			if c.sugTimeUp() {
				return
			}
			if loc > 0 && key[loc-1] != '|' {
				cand[i] = key[loc-1]
				d.testsug(c, wlst, d.cs.str(cand), cpd, info)
			}
			if loc+1 < len(key) && key[loc+1] != '|' {
				cand[i] = key[loc+1]
				d.testsug(c, wlst, d.cs.str(cand), cpd, info)
			}
			for loc++; loc < len(key) && key[loc] != tmpc; loc++ {
			}
		}
		cand[i] = tmpc
	}
}

// badchar tries each TRY character in place of each character.
func (d *Dictionary) badchar(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	cand := slices.Clone(word)
	c.startLocal()
	defer c.stopLocal()
	for _, t := range d.tryChars {
		for i := len(cand) - 1; i >= 0; i-- {
			tmpc := cand[i]
			if tmpc == t {
				continue
			}
			cand[i] = t
			d.testsug(c, wlst, d.cs.str(cand), cpd, info)
			if c.localStop {
				return
			}
			cand[i] = tmpc
		}
	}
}

// extrachar tries dropping each character.
func (d *Dictionary) extrachar(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	n := len(word)
	if n < 2 {
		return
	}
	for i := 0; i < n; i++ {
		idx := n - 1 - i
		cand := append(slices.Clone(word[:idx]), word[idx+1:]...)
		d.testsug(c, wlst, d.cs.str(cand), cpd, info)
	}
}

// forgotchar tries inserting each TRY character at each position.
func (d *Dictionary) forgotchar(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	n := len(word)
	cand := make([]rune, n+1)
	c.startLocal()
	defer c.stopLocal()
	for _, t := range d.tryChars {
		for i := 0; i <= n; i++ {
			idx := n - i
			copy(cand, word[:idx])
			cand[idx] = t
			copy(cand[idx+1:], word[idx:])
			d.testsug(c, wlst, d.cs.str(cand), cpd, info)
			if c.localStop {
				return
			}
		}
	}
}

// movechar tries moving a character up to four places.
func (d *Dictionary) movechar(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	n := len(word)
	if n < 2 {
		return
	}
	cand := slices.Clone(word)
	for p := 0; p < n; p++ {
		for q := p + 1; q < n && q-p <= maxCharDistance; q++ {
			cand[q], cand[q-1] = cand[q-1], cand[q]
			if q-p < 2 {
				continue
			}
			d.testsug(c, wlst, d.cs.str(cand), cpd, info)
		}
		copy(cand, word)
	}
	for p := n - 1; p >= 0; p-- {
		for q := p - 1; q >= 0 && p-q <= maxCharDistance; q-- {
			cand[q], cand[q+1] = cand[q+1], cand[q]
			if p-q < 2 {
				continue
			}
			d.testsug(c, wlst, d.cs.str(cand), cpd, info)
		}
		copy(cand, word)
	}
}

// doubletwochars undoes a doubled pair of characters (vacacation).
func (d *Dictionary) doubletwochars(c *ctx, wlst *[]string, word []rune, cpd int, info *int) {
	n := len(word)
	if n < 5 {
		return
	}
	state := 0
	for i := 2; i < n; i++ {
		if word[i] == word[i-2] {
			state++
			if state == 3 || (state == 2 && i >= 4) {
				cand := append(slices.Clone(word[:i-1]), word[i+1:]...)
				d.testsug(c, wlst, d.cs.str(cand), cpd, info)
				state = 0
			}
		} else {
			state = 0
		}
	}
}

// twowords tries splitting the word in two. It reports whether there is
// a good suggestion (a dictionary word pair, or good was already set).
func (d *Dictionary) twowords(c *ctx, wlst *[]string, word string, cpd int, good bool, info *int) bool {
	wl := len(word)
	if wl < 3 {
		return false
	}
	forbidden := false
	if d.langNum == langHU {
		forbidden = d.checkForbidden(c, word)
	}
	for k := d.cs.nextChar(word, 0); k < wl; k = d.cs.nextChar(word, k) {
		first, second := word[:k], word[k:]
		for _, sep := range []string{" ", "-"} {
			if sep == "-" && !d.langWithDash {
				break
			}
			cand := first + sep + second
			if cpd == 0 && d.sugCheckword(c, cand, cpd) != 0 {
				*info |= spellBestSug
				if !good {
					good = true
					*wlst = (*wlst)[:0]
				}
				*wlst = slices.Insert(*wlst, 0, cand)
			}
		}
		if len(*wlst) < maxSuggestions && !d.nosplitsugs && !good {
			c1 := d.sugCheckword(c, first, cpd)
			if c1 == 0 {
				continue
			}
			c2 := d.sugCheckword(c, second, cpd)
			if c2 == 0 {
				continue
			}
			sep := " "
			if d.langNum == langHU && !forbidden {
				pm1, p1 := word[k-1], word[k]
				if (pm1 == p1 && ((k > 1 && pm1 == word[k-2]) || pm1 == at(word, k+1))) || (c1 == 3 && c2 >= 2) {
					sep = "-"
				}
			}
			cand := first + sep + second
			cwrd := !slices.Contains(*wlst, cand)
			if cwrd && len(*wlst) < maxSuggestions {
				*wlst = append(*wlst, cand)
			}
			if !d.nosplitsugs && d.langWithDash && d.cs.clen(second) > 1 && d.cs.clen(first) > 1 {
				cand = first + "-" + second
				if slices.Contains(*wlst, cand) {
					cwrd = false
				}
				if len(*wlst) < maxSuggestions && cwrd {
					*wlst = append(*wlst, cand)
				}
			}
		}
	}
	return good
}
