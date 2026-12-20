// SPDX-License-Identifier: MPL-2.0
//
// Derived from libhyphen 2.8 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package hyphen

import "strings"

// reps holds libhyphen's rep, pos and cut arrays; rep == nil means the
// arrays are not allocated.
type reps struct {
	rep      []*string
	pos, cut []int
}

func (r *reps) alloc(n int) {
	if r.rep == nil {
		r.rep = make([]*string, n)
	}
	if r.pos == nil {
		r.pos = make([]int, n)
	}
	if r.cut == nil {
		r.cut = make([]int, n)
	}
}

func (r *reps) have() bool { return r.rep != nil && r.pos != nil && r.cut != nil }

// at reads a C buffer: zero past the end.
func at(b []byte, i int) byte {
	if i < 0 || i >= len(b) {
		return 0
	}
	return b[i]
}

func prepChar(c byte) byte {
	if c >= '0' && c <= '9' {
		return '.'
	}
	return c
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// ligature is hnj_ligature as libhyphen is built by default (without
// LONG_LIGATURE): the extra letters counted for the U+FB00-FB06
// ligatures, 0 for the two-letter ones and 1 for ffi and ffl.
func ligature(c byte) int {
	switch c {
	case 0x83, 0x84:
		return 1
	}
	return 0
}

// strnlen is hnj_hyphen_strnlen: the letters in the first n bytes.
func strnlen(word []byte, n int, utf8 bool) int {
	i, j := 0, 0
	for j < n && at(word, j) != 0 {
		i++
		if utf8 && at(word, j) == 0xEF && at(word, j+1) == 0xAC {
			i += ligature(at(word, j+2))
		}
		for j++; utf8 && at(word, j)&0xc0 == 0x80; j++ {
		}
	}
	return i
}

func strIndex(s *string, c byte) int { return strings.IndexByte(*s, c) }

// lhminCut is hnj_hyphen_lhmin.
func lhminCut(utf8 bool, word []byte, size int, hyphens []byte, r *reps, lhmin int) {
	i := 1
	if utf8 && at(word, 0) == 0xEF && at(word, 1) == 0xAC {
		i += ligature(at(word, 2))
	}
	for j := 0; isDigit(at(word, j)); j++ {
		i--
	}
	for j := 0; i < lhmin && j < size && at(word, j) != 0; i++ {
		for {
			if r.have() && r.rep[j] != nil {
				rh := strIndex(r.rep[j], '=')
				if rh >= 0 && strnlen(word, j-r.pos[j]+1, utf8)+strnlen([]byte(*r.rep[j]), rh, utf8) < lhmin {
					r.rep[j] = nil
					hyphens[j] = '0'
				}
			} else {
				hyphens[j] = '0'
			}
			j++
			if utf8 && at(word, j) == 0xEF && at(word, j+1) == 0xAC {
				i += ligature(at(word, j+2))
			}
			if !(j < size && utf8 && at(word, j)&0xc0 == 0x80) {
				break
			}
		}
	}
}

// rhminCut is hnj_hyphen_rhmin.
func rhminCut(utf8 bool, word []byte, size int, hyphens []byte, r *reps, rhmin int) {
	i := 0
	for j := size - 1; j > 0 && isDigit(at(word, j)); j-- {
		i--
	}
	for j := size - 1; i < rhmin && j > 0; j-- {
		if r.have() && r.rep[j] != nil {
			rh := strIndex(r.rep[j], '=')
			start := j - r.pos[j] + r.cut[j] + 1
			wl := 0
			if start >= 0 && start <= size {
				wl = strnlen(word[min(start, len(word)):], size-start, utf8)
			}
			if rh >= 0 && wl+strnlen([]byte((*r.rep[j])[rh+1:]), len(*r.rep[j])-rh-1, utf8) < rhmin {
				r.rep[j] = nil
				hyphens[j] = '0'
			}
		} else {
			hyphens[j] = '0'
		}
		if c := at(word, j); !utf8 || c&0xc0 == 0xc0 || c&0x80 != 0x80 {
			i++
		}
	}
}

// hyphDepth is hnj_hyphen_hyph_depth. word is a C buffer: it may hold
// bytes past size, which some steps read as libhyphen does.
func (d *level) hyphDepth(word []byte, size int, hyphens []byte, r *reps,
	clhmin, crhmin, lend, rend, depth int, work *int) {
	prepSize := size + 3
	prep := make([]byte, prepSize)
	matchrepl := make([]*string, size+3)
	matchstart := make([]int, size+3)
	matchcut := make([]int, size+3)
	isrepl := false
	j := 0
	prep[j] = '.'
	j++
	for i := 0; i < size; i++ {
		prep[j] = prepChar(at(word, i))
		j++
	}
	prep[j] = '.'
	j++
	for i := 0; i < j; i++ {
		hyphens[i] = '0'
	}
	st := 0
	for i := 0; i < j; i++ {
		ch := prep[i]
		found := false
		for !found {
			if st == -1 {
				st = 0
				break
			}
			hs := &d.states[st]
			next := -1
			for _, t := range hs.trans {
				if t.ch == ch {
					next = t.next
					break
				}
			}
			if next >= 0 {
				st = next
				found = true
			} else {
				st = hs.fallback
			}
		}
		if !found {
			continue
		}
		s := &d.states[st]
		match := s.match
		if match == nil {
			continue
		}
		offset := i + 1 - len(match)
		if s.repl != nil {
			isrepl = true
		}
		ri, rc := int(s.replindex), int(s.replcut)
		for k := max(-offset, 0); k < len(match); k++ {
			if hyphens[offset+k] < match[k] {
				hyphens[offset+k] = match[k]
				if match[k]&1 != 0 && s.repl != nil && k >= ri && k <= ri+rc && offset+ri >= 0 {
					matchrepl[offset+k] = s.repl
					matchstart[offset+k] = offset + ri
					matchcut[offset+k] = rc
				} else {
					matchrepl[offset+k] = nil
				}
			}
		}
	}
	i := 0
	for ; i < j-3; i++ {
		hyphens[i] = hyphens[i+1]
	}
	for ; i < size; i++ {
		hyphens[i] = '0'
	}
	hyphens[size] = 0

	end := 0
	for i := 1; isrepl && i <= size; i++ {
		start := matchstart[i]
		if matchrepl[i] != nil && start >= end && matchcut[i] >= 1 {
			r.alloc(size)
			cp := *matchrepl[i]
			r.rep[i-1] = &cp
			r.pos[i-1] = i - start
			r.cut[i-1] = min(matchcut[i], size-start)
			end = start + matchcut[i]
		}
	}

	if d.next == nil {
		return
	}
	rep2 := &reps{rep: make([]*string, size), pos: make([]int, size), cut: make([]int, size)}
	hyphens2 := make([]byte, size+3)
	begin := 0
	dirty := 0 // rep2 entries the last part may have set
	split := depth < maxCompoundDepth && *work >= size
	if split {
		*work -= size
	}
	for i := 0; i < size && split; i++ {
		if !(hyphens[i]&1 != 0 || (begin > 0 && i+1 == size)) {
			continue
		}
		if i-begin > 0 {
			hyph := 0
			same := size
			prep[i+2] = 0
			if r.have() && r.rep[i] != nil {
				rp := *r.rep[i]
				l := strings.IndexByte(rp, '=')
				offset := 2 + i - r.pos[i]
				n := prepSize - offset - 1
				if offset < 0 {
					n = 0
				}
				for k := 0; k < n; k++ { // strncpy
					if k < len(rp) {
						prep[offset+k] = rp[k]
					} else {
						prep[offset+k] = 0
					}
				}
				prep[prepSize-1] = 0
				if l >= 0 {
					hyph = l - r.pos[i]
					if 2+i+hyph >= 0 && 2+i+hyph < prepSize {
						prep[2+i+hyph] = 0
					}
				}
				same = i + 1 - r.pos[i]
				for same < size && prep[same+1] != 0 && prep[same+1] == prepChar(at(word, same)) {
					same++
				}
			}
			sub := i - begin + 1 + hyph
			if sub >= size {
				sub = size - 1
			}
			if sub+begin+2 > prepSize {
				sub = prepSize - begin - 2
			}
			if sub < 1 {
				sub = 1
			}
			for k := 0; k < i-begin; k++ {
				hyphens2[k] = '0'
			}
			l2, r2 := lend, rend
			if begin > 0 {
				l2 = 0
			}
			if hyphens[i]&1 != 0 {
				r2 = 0
			}
			d.hyphDepth(prep[begin+1:], sub, hyphens2, rep2, clhmin, crhmin, l2, r2, depth+1, work)
			dirty = min(max(sub+3, i-begin), size)
			if sub < i-begin {
				hyphens2[sub] = '0'
			}
			for k := 0; k < i-begin; k++ {
				if begin+k >= same || (rep2.rep[k] != nil && begin+k+1-rep2.pos[k]+rep2.cut[k] > same) {
					hyphens[begin+k] = '0'
					continue
				}
				hyphens[begin+k] = hyphens2[k]
				if rep2.rep[k] != nil {
					r.alloc(size)
					r.rep[begin+k] = rep2.rep[k]
					r.pos[begin+k] = rep2.pos[k]
					r.cut[begin+k] = rep2.cut[k]
					rep2.rep[k] = nil
				}
			}
			prep[i+2] = at(word, i+1)
			if r.have() && r.rep[i] != nil {
				for k := 0; k < size; k++ {
					prep[k+1] = prepChar(at(word, k))
				}
				prep[size+1] = '.'
				prep[size+2] = 0
			}
		}
		begin = i + 1
		// Only the part's entries can be set (clearing all of rep2 here
		// made words with many parts quadratic).
		for k := range rep2.rep[:dirty] {
			rep2.rep[k] = nil
		}
		dirty = 0
	}
	if begin == 0 {
		d.next.hyphDepth(word, size, hyphens, r, clhmin, crhmin, lend, rend, depth+1, work)
		if lend == 0 {
			lhminCut(d.utf8, word, size, hyphens, r, clhmin)
		}
		if rend == 0 {
			rhminCut(d.utf8, word, size, hyphens, r, crhmin)
		}
	}
}

// nohyphenCut is hnj_hyphen_nohyphen.
func (d *level) nohyphenCut(word []byte, size int, hyphens []byte) {
	for _, nh := range d.nohyphen {
		n := len(nh)
		if n == 0 {
			continue
		}
		for k := 0; k+n <= size; k++ {
			if string(word[k:k+n]) == nh {
				hyphens[k+n-1] = '0'
				if k > 0 {
					hyphens[k-1] = '0'
				}
			}
		}
	}
}

// hyphword is hnj_hyphen_hyphword: the word with "=" at standard points
// and the replacements written in.
func hyphword(word []byte, size int, hyphens []byte, r *reps) string {
	if size <= 0 {
		return ""
	}
	limit := 2*size - 1
	out := make([]byte, 0, limit)
	nonstandard := r.have()
	start := make([]int, size)
	for i := 0; i < size && len(out) < limit; i++ {
		start[i] = len(out)
		out = append(out, word[i])
		if hyphens[i]&1 == 0 || len(out) >= limit {
			continue
		}
		if nonstandard && r.rep[i] != nil && r.pos[i] >= 0 && r.pos[i] <= i+1 {
			first := i + 1 - r.pos[i]
			end := min(first+r.cut[i], size)
			if first <= i {
				out = out[:start[first]]
			} else if first < end {
				start[first] = len(out)
			}
			s := *r.rep[i]
			for k := 0; k < len(s) && s[k] != 0 && len(out) < limit; k++ {
				out = append(out, s[k])
			}
			jj := len(out)
			for k := first + 1; k < end; k++ {
				start[k] = jj
			}
			for k := end - 1; k > first && jj-(end-k) >= 0 && out[jj-(end-k)] == word[k]; k-- {
				start[k] = jj - (end - k)
			}
			if end-1 > i {
				i = end - 1
			}
		} else {
			out = append(out, '=')
		}
	}
	return string(out)
}

// norm is hnj_hyphen_norm: byte positions to UTF-8 character positions.
func norm(word []byte, size int, hyphens []byte, r *reps) bool {
	if at(word, 0)>>6 == 2 {
		return false
	}
	j := -1
	for i := 0; i < size; i++ {
		if word[i]>>6 != 2 {
			j++
		}
		hyphens[j] = hyphens[i]
		if r.have() {
			l := r.pos[i]
			r.pos[j] = 0
			for k := 0; k < l; k++ {
				if at(word, i-k)>>6 != 2 {
					r.pos[j]++
				}
			}
			k := i - l + 1
			l = k + r.cut[i]
			r.cut[j] = 0
			for ; k < l && k < size; k++ {
				if at(word, k)>>6 != 2 {
					r.cut[j]++
				}
			}
			if j != i {
				r.rep[j] = r.rep[i]
				r.rep[i] = nil
				r.pos[i] = 0
				r.cut[i] = 0
			}
		}
	}
	hyphens[j+1] = 0
	return true
}

// result is the output of one libhyphen hyphenation.
type result struct {
	hyphens []byte // per character (UTF-8) or byte, odd digits are points
	reps    reps
	hword   string
}

// hyphenate is hnj_hyphen_hyphenate_hyphenmin (hnj_hyphen_hyphenate3
// with the hyphenmins already merged).
func (d *level) hyphenate(word []byte, lhmin, rhmin, clhmin, crhmin int) (result, bool) {
	size := len(word)
	if size < 1 {
		return result{}, false
	}
	buf := append(append([]byte(nil), word...), 0)
	hyphens := make([]byte, size+5)
	var r reps
	work := maxCompoundDepth * (size + maxChars)
	d.hyphDepth(buf, size, hyphens, &r, clhmin, crhmin, 1, 1, 0, &work)
	if lhmin <= 0 {
		lhmin = 2
	}
	if rhmin <= 0 {
		rhmin = 2
	}
	lhminCut(d.utf8, buf, size, hyphens, &r, lhmin)
	rhminCut(d.utf8, buf, size, hyphens, &r, rhmin)
	if d.nohyphen != nil {
		d.nohyphenCut(buf, size, hyphens)
	}
	res := result{hword: hyphword(buf, size, hyphens, &r)}
	if d.utf8 && !norm(buf, size, hyphens, &r) {
		return result{}, false
	}
	if i := indexByte(hyphens, 0); i >= 0 {
		hyphens = hyphens[:i]
	}
	res.hyphens = hyphens
	res.reps = r
	return res, true
}

func indexByte(b []byte, c byte) int {
	for i, x := range b {
		if x == c {
			return i
		}
	}
	return -1
}
