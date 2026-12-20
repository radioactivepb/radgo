// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import (
	"sort"
	"strings"
)

// A repList is an ICONV or OCONV table (Hunspell's RepList): patterns
// sorted bytewise, each with outputs for the four anchorings.
type repList struct {
	pats []string
	outs [][4]string
}

func newRepList() *repList { return &repList{} }

// add is RepList::add: a leading "_" anchors a pattern at the word start,
// a trailing one at the end, and other "_" mean spaces.
func (r *repList) add(pat, out string) {
	if pat == "" || out == "" {
		return
	}
	typ := 0
	if pat[0] == '_' {
		pat = pat[1:]
		typ = 1
	}
	if pat != "" && pat[len(pat)-1] == '_' {
		typ += 2
		pat = pat[:len(pat)-1]
	}
	pat = strings.ReplaceAll(pat, "_", " ")
	out = strings.ReplaceAll(out, "_", " ")
	i := sort.SearchStrings(r.pats, pat)
	if i < len(r.pats) && r.pats[i] == pat {
		r.outs[i][typ] = out
		return
	}
	r.pats = append(r.pats, "")
	r.outs = append(r.outs, [4]string{})
	copy(r.pats[i+1:], r.pats[i:])
	copy(r.outs[i+1:], r.outs[i:])
	r.pats[i] = pat
	r.outs[i] = [4]string{}
	r.outs[i][typ] = out
}

// find returns the longest pattern of at most maxLen bytes that starts
// word, or -1 (RepList::find).
func (r *repList) find(word string, maxLen int) int {
	ret := -1
	for i, p := range r.pats {
		if len(p) <= maxLen && strings.HasPrefix(word, p) {
			ret = i
		}
	}
	return ret
}

// replace picks the output for a match (RepList::replace).
func (r *repList) replace(wordLen, ind int, atStart bool) string {
	typ := 0
	if atStart {
		typ = 1
	}
	if wordLen == len(r.pats[ind]) {
		typ = 2
		if atStart {
			typ = 3
		}
	}
	for typ != 0 && r.outs[ind][typ] == "" {
		if typ == 2 && !atStart {
			typ = 0
		} else {
			typ--
		}
	}
	return r.outs[ind][typ]
}

// conv applies the table to word, reporting whether anything changed.
func (r *repList) conv(word string) (string, bool) {
	var b strings.Builder
	changed := false
	for i := 0; i < len(word); i++ {
		n := -1
		var out string
		for maxLen := len(word) - i; maxLen > 0; {
			m := r.find(word[i:], maxLen)
			if m < 0 {
				break
			}
			out = r.replace(len(word)-i, m, i == 0)
			if out != "" {
				n = m
				break
			}
			if len(r.pats[m]) == 0 {
				break
			}
			maxLen = len(r.pats[m]) - 1
		}
		if n < 0 {
			b.WriteByte(word[i])
			continue
		}
		b.WriteString(out)
		if len(r.pats[n]) > 0 {
			i += len(r.pats[n]) - 1
		}
		changed = true
	}
	return b.String(), changed
}
