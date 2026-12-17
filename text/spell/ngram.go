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
	maxRoots     = 100
	maxWords     = 100
	maxGuess     = 200
	maxPhonSugs  = 2
	ngLongerWore = 1 << 0
	ngAnyMis     = 1 << 1
	ngWeighted   = 1 << 3
)

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

func containsRunes(hay, needle []rune) bool {
	n := len(needle)
	for i := 0; i+n <= len(hay); i++ {
		if slices.Equal(hay[i:i+n], needle) {
			return true
		}
	}
	return false
}

// ngram is SuggestMgr::ngram: an n-gram similarity score of s2 to s1.
func ngram(n int, s1, s2 []rune, opt int) int {
	l1, l2 := len(s1), len(s2)
	if l2 == 0 {
		return 0
	}
	weighted := opt&ngWeighted != 0
	nscore := 0
	for j := 1; j <= n; j++ {
		ns := 0
		for i := 0; i <= l1-j; i++ {
			if containsRunes(s2, s1[i:i+j]) {
				ns++
			} else if weighted {
				ns--
				if i == 0 || i == l1-j {
					ns--
				}
			}
		}
		nscore += ns
		if ns < 2 && !weighted {
			break
		}
	}
	ns := 0
	if opt&ngLongerWore != 0 {
		ns = l2 - l1 - 2
	}
	if opt&ngAnyMis != 0 {
		ns = absInt(l2-l1) - 2
	}
	return nscore - max(ns, 0)
}

// leftCommon is SuggestMgr::leftcommonsubstring: the length of the common
// start of s1 and s2, allowing s2 to be capitalized.
func (d *Dictionary) leftCommon(s1, s2 []rune, lower func(rune) rune) int {
	l1, l2 := len(s1), len(s2)
	if l1 == 0 || l2 == 0 {
		return 0
	}
	if d.complexprefixes {
		if s1[l1-1] == s2[l2-1] && (d.utf8 || l1 <= l2) {
			return 1
		}
		return 0
	}
	if s1[0] != s2[0] && s1[0] != lower(s2[0]) {
		return 0
	}
	i := 1
	for i < l1 && i < l2 && s1[i] == s2[i] {
		i++
	}
	return i
}

// commonCharPos is SuggestMgr::commoncharacterpositions.
func (d *Dictionary) commonCharPos(s1, s2 []rune) (num int, swap bool) {
	l1, l2 := len(s1), len(s2)
	if l1 == 0 || l2 == 0 {
		return 0, false
	}
	t := slices.Clone(s2)
	switch {
	case d.complexprefixes:
		t[l2-1] = d.cs.toLower(t[l2-1])
	case d.utf8:
		t[0] = d.cs.toLower(t[0])
	default:
		for i := range t {
			t[i] = d.cs.toLower(t[i])
		}
	}
	diff := 0
	var diffpos [2]int
	for i := 0; i < l1 && i < l2; i++ {
		if s1[i] == t[i] {
			num++
		} else {
			if diff < 2 {
				diffpos[diff] = i
			}
			diff++
		}
	}
	swap = diff == 2 && l1 == l2 && s1[diffpos[0]] == t[diffpos[1]] && s1[diffpos[1]] == t[diffpos[0]]
	return num, swap
}

// lcsLen is SuggestMgr::lcslen, with its 8-bit signed table cells.
func lcsLen(s, s2 []rune) int {
	m, n := len(s), len(s2)
	if m == 0 || n == 0 {
		return 0
	}
	const (
		up = iota + 1
		left
		upLeft
	)
	c := make([]int8, (m+1)*(n+1))
	b := make([]byte, (m+1)*(n+1))
	for i := 1; i <= m; i++ {
		for j := 1; j <= n; j++ {
			switch {
			case s[i-1] == s2[j-1]:
				c[i*(n+1)+j] = c[(i-1)*(n+1)+j-1] + 1
				b[i*(n+1)+j] = upLeft
			case c[(i-1)*(n+1)+j] >= c[i*(n+1)+j-1]:
				c[i*(n+1)+j] = c[(i-1)*(n+1)+j]
				b[i*(n+1)+j] = up
			default:
				c[i*(n+1)+j] = c[i*(n+1)+j-1]
				b[i*(n+1)+j] = left
			}
		}
	}
	l := 0
	for i, j := m, n; i != 0 && j != 0; {
		switch b[i*(n+1)+j] {
		case upLeft:
			l++
			i--
			j--
		case up:
			i--
		default:
			j--
		}
	}
	return l
}

// sortByScore is SuggestMgr::bubblesort: a stable sort by decreasing
// score, moving words (and origs) along.
func sortByScore(words, origs []string, set []bool, sc []int) {
	for m := 1; m < len(sc); m++ {
		for j := m; j > 0 && sc[j-1] < sc[j]; j-- {
			sc[j-1], sc[j] = sc[j], sc[j-1]
			words[j-1], words[j] = words[j], words[j-1]
			set[j-1], set[j] = set[j], set[j-1]
			if origs != nil {
				origs[j-1], origs[j] = origs[j], origs[j-1]
			}
		}
	}
}

// copyField returns the value of the first morphological field with the
// given tag ("ph:").
func copyField(data, tag string) (string, bool) {
	i := strings.Index(data, tag)
	if i < 0 {
		return "", false
	}
	v := data[i+len(tag):]
	if j := strings.IndexAny(v, " \t\n"); j >= 0 {
		v = v[:j]
	}
	return v, true
}

type guessWord struct {
	word, orig string
	allow      bool
}

// pfxAdd is PfxEntry::add.
func (d *Dictionary) pfxAdd(a *affix, word string) (string, bool) {
	l := len(word)
	if (l > len(a.strip) || (l == 0 && d.fullstrip)) && l >= len(a.conds) &&
		d.testPrefixCond(a, word) && strings.HasPrefix(word, a.strip) {
		return a.appnd + word[len(a.strip):], true
	}
	return "", false
}

// sfxAdd is SfxEntry::add.
func (d *Dictionary) sfxAdd(a *affix, word string) (string, bool) {
	l := len(word)
	if (l > len(a.strip) || (l == 0 && d.fullstrip)) && l >= len(a.conds) &&
		d.testSuffixCond(a, word) && strings.HasSuffix(word, a.strip) {
		return word[:l-len(a.strip)] + a.appnd, true
	}
	return "", false
}

func (d *Dictionary) affixBlocked(cont []flag) bool {
	return len(cont) > 0 && ((d.needaffix != 0 && hasFlag(cont, d.needaffix)) ||
		(d.circumfix != 0 && hasFlag(cont, d.circumfix)) ||
		(d.onlyincompound != 0 && hasFlag(cont, d.onlyincompound)))
}

// expandRootword is AffixMgr::expand_rootword: the affixed forms of a
// dictionary word whose affixes fit the misspelled word bad.
func (d *Dictionary) expandRootword(e *entry, bad, phon string, hasPhon bool) []guessWord {
	var wl []guessWord
	ts, ap := e.word, e.flags
	if !(len(ap) > 0 && ((d.needaffix != 0 && hasFlag(ap, d.needaffix)) ||
		(d.onlyincompound != 0 && hasFlag(ap, d.onlyincompound)))) {
		wl = append(wl, guessWord{word: ts})
		if hasPhon && len(wl) < maxWords {
			wl = append(wl, guessWord{word: phon, orig: ts})
		}
	}
	for _, f := range ap {
		for _, a := range d.sfxByFlag[f] {
			if !(a.appnd == "" || (len(bad) > len(a.appnd) && strings.HasSuffix(bad, a.appnd))) || d.affixBlocked(a.cont) {
				continue
			}
			nw, ok := d.sfxAdd(a, ts)
			if !ok || nw == "" || len(wl) >= maxWords {
				continue
			}
			wl = append(wl, guessWord{word: nw, allow: a.xprod})
			if hasPhon && len(wl) < maxWords {
				wl = append(wl, guessWord{word: phon + a.appnd, orig: nw})
			}
		}
	}
	n := len(wl)
	for j := 1; j < n; j++ {
		if !wl[j].allow {
			continue
		}
		for _, f := range ap {
			for _, a := range d.pfxByFlag[f] {
				if !a.xprod || !(a.appnd == "" || (len(bad) > len(a.appnd) && strings.HasPrefix(bad, a.appnd))) {
					continue
				}
				nw, ok := d.pfxAdd(a, wl[j].word)
				if ok && nw != "" && len(wl) < maxWords {
					wl = append(wl, guessWord{word: nw, allow: a.xprod})
				}
			}
		}
	}
	for _, f := range ap {
		for _, a := range d.pfxByFlag[f] {
			if !(a.appnd == "" || (len(bad) > len(a.appnd) && strings.HasPrefix(bad, a.appnd))) || d.affixBlocked(a.cont) {
				continue
			}
			nw, ok := d.pfxAdd(a, ts)
			if ok && nw != "" && len(wl) < maxWords {
				wl = append(wl, guessWord{word: nw, allow: a.xprod})
			}
		}
	}
	return wl
}

// ngsuggest is SuggestMgr::ngsuggest: suggestions for badly misspelled
// words from n-gram similarity to every dictionary word.
func (d *Dictionary) ngsuggest(c *ctx, wlst *[]string, w string, captype int) {
	word := w
	if d.complexprefixes {
		word = d.cs.reverse(w)
	}
	// Words with characters outside the BMP are scored byte by byte.
	nonbmp := d.utf8 && hasNonBMP(word)
	chars := d.cs.chars
	lower := d.cs.toLower
	if nonbmp {
		chars = func(s string) []rune {
			r := make([]rune, len(s))
			for i := 0; i < len(s); i++ {
				r[i] = rune(s[i])
			}
			return r
		}
		lower = func(r rune) rune { return r }
	}
	low := !nonbmp
	lowered := func(r []rune) []rune {
		r = slices.Clone(r)
		if low {
			for i := range r {
				r[i] = lower(r[i])
			}
		}
		return r
	}
	wword := chars(word)
	n := len(wword)
	maxLen := maxWordLen
	if d.utf8 && !nonbmp {
		maxLen = maxWordUTF8Len
	}
	if n > maxLen*4 {
		return
	}
	ph := d.phone
	var wtarget []rune
	phScore := false // score entries by their phonetic code
	if ph != nil {
		cand := word
		if !nonbmp {
			cand = d.cs.allCap(word)
		}
		// The phonetic work of the whole Suggest is bounded (#425):
		// once it is used up, the rest is scored by n-grams only.
		if !c.phoneInit {
			c.phoneInit, c.phoneWork = true, phoneBudget
		}
		t, ok := phonet(cand, ph, &c.phoneWork)
		phScore = ok
		wtarget = chars(t)
	}

	var roots [maxRoots]*entry
	var scores, scoresphon [maxRoots]int
	var rootsphon [maxRoots]string
	var rootsphonSet [maxRoots]bool
	for i := range scores {
		scores[i] = -100 * i
		scoresphon[i] = -100 * i
	}
	hasRoots := false
	lp, lpphon := maxRoots-1, maxRoots-1
	var buf, lbuf []rune
	appendChars := func(b []rune, s string) []rune {
		if nonbmp || !d.utf8 {
			for i := 0; i < len(s); i++ {
				b = append(b, rune(s[i]))
			}
			return b
		}
		for _, r := range s {
			b = append(b, r)
		}
		return b
	}
	for _, e := range d.hashOrder() {
		if (absInt(n-e.clen) > 4 && !nonbmp) ||
			(captype == noCap && e.initCap && ph == nil && d.langNum != langDE && !e.phon) ||
			(len(e.flags) > 0 && (hasFlag(e.flags, d.forbiddenword) || hasFlag(e.flags, onlyUpcaseFlag) ||
				hasFlag(e.flags, d.nosuggest) || hasFlag(e.flags, d.nongramsuggest) ||
				hasFlag(e.flags, d.onlyincompound))) {
			continue
		}
		wf := appendChars(buf[:0], e.word)
		buf = wf
		lw := append(lbuf[:0], wf...)
		lbuf = lw
		if low {
			for i, r := range lw {
				lw[i] = lower(r)
			}
		}
		sc := ngram(3, wword, lw, ngLongerWore) + d.leftCommon(wword, wf, lower)
		if e.phon {
			if f, ok := copyField(e.data, "ph:"); ok {
				wf := chars(f)
				if sc2 := ngram(3, wword, lowered(wf), ngLongerWore) + d.leftCommon(wword, wf, lower); sc2 > sc {
					sc = sc2
				}
			}
		}
		scphon := -20000
		if phScore && sc > 2 && absInt(n-e.clen) <= 3 {
			if f, ok := phonet(d.cs.allCap(e.word), ph, &c.phoneWork); ok {
				scphon = 2 * ngram(3, wtarget, chars(f), ngLongerWore)
			} else {
				phScore = false
			}
		}
		if sc > scores[lp] {
			scores[lp] = sc
			roots[lp] = e
			hasRoots = true
			lval := sc
			for j := range scores {
				if scores[j] < lval {
					lp = j
					lval = scores[j]
				}
			}
		}
		if scphon > scoresphon[lpphon] {
			scoresphon[lpphon] = scphon
			rootsphon[lpphon] = e.word
			rootsphonSet[lpphon] = true
			hasRoots = true
			lval := scphon
			for j := range scoresphon {
				if scoresphon[j] < lval {
					lpphon = j
					lval = scoresphon[j]
				}
			}
		}
	}
	if !hasRoots {
		return
	}

	// Threshold: the scores of the word with every fourth character
	// masked, at three offsets.
	thresh := 0
	for sp := 1; sp < 4; sp++ {
		mw := slices.Clone(wword)
		for k := sp; k < n; k += 4 {
			mw[k] = '*'
		}
		thresh += ngram(n, wword, lowered(mw), ngAnyMis)
	}
	thresh = thresh/3 - 1

	guess := make([]string, maxGuess)
	guessorig := make([]string, maxGuess)
	guessSet := make([]bool, maxGuess)
	gscore := make([]int, maxGuess)
	for i := range gscore {
		gscore[i] = -100 * i
	}
	lp = maxGuess - 1
	for _, rp := range roots {
		if rp == nil {
			continue
		}
		var field string
		hasField := false
		if rp.phon {
			field, hasField = copyField(rp.data, "ph:")
		}
		for _, g := range d.expandRootword(rp, word, field, hasField) {
			wf := chars(g.word)
			sc := ngram(n, wword, lowered(wf), ngAnyMis) + d.leftCommon(wword, wf, lower)
			if sc > thresh && sc > gscore[lp] {
				gscore[lp] = sc
				guess[lp] = g.word
				guessorig[lp] = g.orig
				guessSet[lp] = true
				lval := sc
				for j := range gscore {
					if gscore[j] < lval {
						lp = j
						lval = gscore[j]
					}
				}
			}
		}
	}
	sortByScore(guess, guessorig, guessSet, gscore)
	if ph != nil {
		sortByScore(rootsphon[:], nil, rootsphonSet[:], scoresphon[:])
	}

	// Rescore with longest common subsequence and other weights.
	fact := 1.0
	if d.maxdiff >= 0 {
		fact = (10.0 - float64(d.maxdiff)) / 5.0
	}
	isSwap := false
	for i := 0; i < maxGuess; i++ {
		if !guessSet[i] {
			continue
		}
		gl := chars(guess[i])
		if !nonbmp {
			gl = lowered(gl)
		}
		ln := len(gl)
		lcs := lcsLen(wword, gl)
		if n == ln && n == lcs {
			gscore[i] += 2000
			break
		}
		re := ngram(2, wword, gl, ngAnyMis|ngWeighted)
		if low {
			re += ngram(2, gl, lowered(wword), ngAnyMis|ngWeighted)
		} else {
			re += ngram(2, gl, wword, ngAnyMis|ngWeighted)
		}
		ccp := 0
		if !nonbmp {
			var num int
			num, isSwap = d.commonCharPos(wword, gl)
			if num > 0 {
				ccp = 1
			}
		}
		swapScore := 0
		if isSwap {
			swapScore = 10
		}
		penalty := 0
		if ph != nil {
			if float64(re) < float64(ln)*fact {
				penalty = -1000
			}
		} else if float64(re) < float64(n+ln)*fact {
			penalty = -1000
		}
		gscore[i] = 2*lcs - absInt(n-ln) + d.leftCommon(wword, gl, lower) + ccp + swapScore +
			ngram(4, wword, gl, ngAnyMis) + re + penalty
	}
	sortByScore(guess, guessorig, guessSet, gscore)

	if ph != nil {
		for i := 0; i < maxRoots; i++ {
			if !rootsphonSet[i] {
				continue
			}
			gl := chars(rootsphon[i])
			if !nonbmp {
				gl = lowered(gl)
			}
			scoresphon[i] += 2*lcsLen(wword, gl) - absInt(n-len(gl)) + d.leftCommon(wword, gl, lower)
		}
		sortByScore(rootsphon[:], nil, rootsphonSet[:], scoresphon[:])
	}

	oldns := len(*wlst)
	same := false
	for i := 0; i < maxGuess; i++ {
		if !guessSet[i] {
			continue
		}
		if !(len(*wlst) < oldns+d.sugNgram && len(*wlst) < maxSuggestions && (!same || gscore[i] > 1000)) {
			continue
		}
		if gscore[i] > 1000 {
			same = true
		} else if gscore[i] < -100 {
			same = true
			if len(*wlst) > oldns || d.onlymaxdiff {
				continue
			}
		}
		unique := true
		for _, j := range *wlst {
			src := guess[i]
			if guessorig[i] != "" {
				src = guessorig[i]
			}
			if strings.Contains(src, j) || d.sugCheckword(c, guess[i], 0) == 0 {
				unique = false
				break
			}
		}
		if unique {
			if guessorig[i] != "" {
				*wlst = append(*wlst, guessorig[i])
			} else {
				*wlst = append(*wlst, guess[i])
			}
		}
	}
	oldns = len(*wlst)
	if ph != nil {
		for i := range rootsphon {
			if !rootsphonSet[i] || !(len(*wlst) < oldns+maxPhonSugs && len(*wlst) < maxSuggestions) {
				continue
			}
			unique := true
			for _, j := range *wlst {
				if strings.Contains(rootsphon[i], j) || d.sugCheckword(c, rootsphon[i], 0) == 0 {
					unique = false
					break
				}
			}
			if unique {
				*wlst = append(*wlst, rootsphon[i])
			}
		}
	}
}
