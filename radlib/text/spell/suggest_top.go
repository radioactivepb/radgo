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

const maxMorphResult = 4 * 1024 * 1024

// spellFresh is a full check with its own budget, as Hunspell's spell
// calls from the suggester get their own time limit.
func (d *Dictionary) spellFresh(word string, info *int) bool {
	return d.spell(&ctx{budget: checkBudget}, word, info)
}

// suggestTop is HunspellImpl::suggest.
func (d *Dictionary) suggestTop(c *ctx, word string, stack []string) []string {
	if len(stack) > 512 || slices.Contains(stack, word) || c.budget < 0 {
		return nil
	}
	stack = append(stack, word)
	slst, capwords, abbv, captype := d.suggestInternal(c, word, stack)
	if d.complexprefixes {
		for i, s := range slst {
			slst[i] = d.cs.reverse(s)
		}
	}
	if capwords {
		for i, s := range slst {
			if cp := d.cs.initCap(s); cp != word {
				slst[i] = cp
			}
		}
	}
	if abbv > 0 && d.sugswithdots && len(word) >= abbv {
		for i := range slst {
			slst[i] += word[len(word)-abbv:]
		}
	}
	// Remove badly capitalized and forbidden forms.
	if (d.keepcase != 0 || d.forbiddenword != 0) && captype != noCap {
		l := 0
		for _, s := range slst {
			bad := !d.spellFresh(s, nil)
			if bad && strings.Contains(s, " ") {
				bad = false
				for _, part := range strings.Split(s, " ") {
					if part != "" && !d.spellFresh(part, nil) {
						bad = true
						break
					}
				}
			}
			if bad {
				t := d.cs.allSmall(s)
				if d.spellFresh(t, nil) {
					slst[l] = t
					l++
				} else if t = d.cs.initCap(t); d.spellFresh(t, nil) {
					slst[l] = t
					l++
				}
			} else {
				slst[l] = s
				l++
			}
		}
		slst = slst[:l]
	}
	// Remove duplicates.
	l := 0
	for j := range slst {
		if !slices.Contains(slst[:l], slst[j]) {
			slst[l] = slst[j]
			l++
		}
	}
	slst = slst[:l]
	if d.oconv != nil {
		total := 0
		l := 0
		for i := range slst {
			if conv, ok := d.oconv.conv(slst[i]); ok {
				slst[i] = conv
			}
			if len(slst[i]) > maxMorphResult-total {
				break
			}
			total += len(slst[i])
			if slst[i] == word {
				continue
			}
			slst[l] = slst[i]
			l++
		}
		slst = slst[:l]
	}
	return slst
}

// suggestInternal is HunspellImpl::suggest_internal.
func (d *Dictionary) suggestInternal(c *ctx, word string, stack []string) (slst []string, capwords bool, abbv, captype int) {
	if d.wordTooLong(word) {
		return
	}
	w := word
	if d.iconv != nil {
		if conv, ok := d.iconv.conv(word); ok {
			if d.wordTooLong(conv) {
				return
			}
			w = conv
		}
	}
	var scw string
	scw, captype, abbv = d.cleanWord(w)
	if scw == "" {
		return
	}
	wl := len(scw)
	good := false
	onlycmpdsug := false
	if captype == noCap && d.forceucase != 0 {
		info := spellOrigCap
		if d.checkword(c, scw, &info) != nil {
			return []string{d.cs.initCap(scw)}, capwords, abbv, captype
		}
	}
	sug := func(s string) {
		if d.sugSuggest(c, &slst, s, &onlycmpdsug, false) {
			good = true
		}
	}
	insert := func(s string) { slst = slices.Insert(slst, 0, s) }
	timeUp := func() bool { return c.budget < 0 }

	switch captype {
	case noCap:
		sug(scw)
		if timeUp() {
			return
		}
		if abbv > 0 {
			sug(scw + ".")
			if timeUp() {
				return
			}
		}
	case initCap:
		capwords = true
		sug(scw)
		if timeUp() {
			return
		}
		sug(d.cs.allSmall(scw))
		if timeUp() {
			return
		}
	case huhInitCap, huhCap:
		if captype == huhInitCap {
			capwords = true
		}
		sug(scw)
		if timeUp() {
			return
		}
		// something.The -> something. The
		if dot := strings.IndexByte(scw, '.'); dot >= 0 {
			if d.cs.captype(scw[dot+1:]) == initCap {
				insert(scw[:dot+1] + " " + scw[dot+1:])
			}
		}
		if captype == huhInitCap {
			// TheOpenOffice.org -> The OpenOffice.org
			sug(d.cs.initSmall(scw))
			if timeUp() {
				return
			}
		}
		wspace := d.cs.allSmall(scw)
		if d.spellFresh(wspace, nil) {
			insert(wspace)
		}
		prevns := len(slst)
		sug(wspace)
		if timeUp() {
			return
		}
		if captype == huhInitCap {
			wspace = d.cs.initCap(wspace)
			if d.spellFresh(wspace, nil) {
				insert(wspace)
			}
			sug(wspace)
			if timeUp() {
				return
			}
		}
		// aNew -> "a New" (instead of "a new")
		for j := prevns; j < len(slst); j++ {
			sp := strings.IndexByte(slst[j], ' ')
			if sp < 0 {
				continue
			}
			rest := slst[j][sp+1:]
			if len(rest) < wl && scw[wl-len(rest):] != rest {
				s := slst[j][:sp+1] + d.cs.initCap(rest)
				slst = slices.Delete(slst, j, j+1)
				insert(s)
			}
		}
	case allCap:
		wspace := d.cs.allSmall(scw)
		sug(wspace)
		if timeUp() {
			return
		}
		if d.keepcase != 0 && d.spellFresh(wspace, nil) {
			insert(wspace)
		}
		sug(d.cs.initCap(wspace))
		if timeUp() {
			return
		}
		for i, s := range slst {
			s = d.cs.allCap(s)
			if d.checksharps {
				s = strings.ReplaceAll(s, d.sharpS(), "SS")
			}
			slst[i] = s
		}
	}

	if d.langNum == langHU {
		for i, s := range slst {
			if pos := strings.IndexByte(s, '-'); pos >= 0 {
				info := 0
				d.spellFresh(s[:pos]+s[pos+1:], &info)
				b := []byte(s)
				if info&spellCompound != 0 && info&spellForbidden != 0 {
					b[pos] = ' '
				} else {
					b[pos] = '-'
				}
				slst[i] = string(b)
			}
		}
	}

	// N-gram suggestions when nothing good was found.
	if !good && (len(slst) == 0 || onlycmpdsug) && d.maxngramsugs != 0 {
		switch captype {
		case noCap:
			d.ngsuggest(c, &slst, scw, noCap)
		case huhInitCap, huhCap:
			if captype == huhInitCap {
				capwords = true
			}
			d.ngsuggest(c, &slst, d.cs.allSmall(scw), huhCap)
		case initCap:
			capwords = true
			d.ngsuggest(c, &slst, d.cs.allSmall(scw), initCap)
		case allCap:
			oldns := len(slst)
			d.ngsuggest(c, &slst, d.cs.allSmall(scw), allCap)
			for j := oldns; j < len(slst); j++ {
				slst[j] = d.cs.allCap(slst[j])
			}
		}
		if timeUp() {
			return
		}
	}

	// Dash suggestions (Afo-American -> Afro-American).
	if dashPos := strings.IndexByte(scw, '-'); dashPos >= 0 {
		nodashsug := true
		for _, s := range slst {
			if strings.Contains(s, "-") {
				nodashsug = false
				break
			}
		}
		prevPos := 0
		last := false
		for !good && nodashsug && !last {
			if dashPos == len(scw) {
				last = true
			}
			chunk := scw[prevPos:dashPos]
			if chunk != word && !d.spellFresh(chunk, nil) {
				nlst := d.suggestTop(c, chunk, stack)
				if timeUp() {
					return
				}
				for j := len(nlst) - 1; j >= 0; j-- {
					ws := scw[:prevPos] + nlst[j]
					if !last {
						ws += "-" + scw[dashPos+1:]
					}
					if d.wordTooLong(ws) {
						continue
					}
					info := 0
					if d.forbiddenword != 0 {
						d.checkword(c, ws, &info)
					}
					if info&spellForbidden == 0 {
						insert(ws)
					}
				}
				nodashsug = false
			}
			if !last {
				prevPos = dashPos + 1
				if k := strings.IndexByte(scw[prevPos:], '-'); k >= 0 {
					dashPos = prevPos + k
				} else {
					dashPos = len(scw)
				}
			}
		}
	}
	return
}
