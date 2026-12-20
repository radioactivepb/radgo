// SPDX-License-Identifier: MPL-2.0
//
// Derived from libhyphen 2.8 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package hyphen

import (
	"strings"
)

// The pattern engine is a port of libhyphen (hunspell/hyphen), the
// library LibreOffice uses: a finite automaton over the bytes of the
// dictionary encoding, with fallback states, two levels (compound parts,
// then patterns) and non-standard (replacing) hyphenation.

const (
	maxChars         = 100 // MAX_CHARS: longest pattern line
	maxName          = 20  // MAX_NAME: longest encoding line
	maxCompoundDepth = 32
)

type trans struct {
	ch   byte
	next int
}

type state struct {
	match     []byte // digit string, nil if the state is no pattern
	repl      *string
	replindex int8
	replcut   int8
	fallback  int
	trans     []trans
}

// A level is one libhyphen HyphenDict.
type level struct {
	lhmin, rhmin, clhmin, crhmin int
	nohyphen                     []string // nil if no NOHYPHEN
	utf8                         bool
	states                       []state
	next                         *level
}

type builder struct {
	lv       *level
	hash     map[string]int
	patterns int // pattern lines loaded
}

func newBuilder(utf8 bool) *builder {
	b := &builder{lv: &level{utf8: utf8}, hash: map[string]int{"": 0}}
	b.lv.states = []state{{fallback: -1}}
	return b
}

func (b *builder) getState(s string) int {
	if n, ok := b.hash[s]; ok {
		return n
	}
	n := len(b.lv.states)
	b.hash[s] = n
	b.lv.states = append(b.lv.states, state{fallback: -1})
	return n
}

func catoi(s string) int {
	s = strings.TrimLeft(s, " \t\n\r\v\f")
	i, neg := 0, false
	if i < len(s) && (s[i] == '+' || s[i] == '-') {
		neg = s[i] == '-'
		i++
	}
	n := 0
	for ; i < len(s) && s[i] >= '0' && s[i] <= '9'; i++ {
		n = n*10 + int(s[i]-'0')
		if n > 1<<31-1 {
			n = 1<<31 - 1
		}
	}
	if neg {
		return -n
	}
	return n
}

// chomp is hnj_strchomp.
func chomp(s string) string {
	k := len(s)
	if k > 0 && (s[k-1] == '\r' || s[k-1] == '\n') {
		s = s[:k-1]
	}
	if k > 1 && len(s) >= k-1 && s[k-2] == '\r' {
		s = s[:k-2]
	}
	return s
}

func cstr(s string) string {
	if i := strings.IndexByte(s, 0); i >= 0 {
		return s[:i]
	}
	return s
}

// loadLine is hnj_hyphen_load_line.
func (b *builder) loadLine(buf string) {
	buf = cstr(buf)
	d := b.lv
	switch {
	case strings.HasPrefix(buf, "LEFTHYPHENMIN"):
		d.lhmin = int(int8(catoi(buf[13:])))
		return
	case strings.HasPrefix(buf, "RIGHTHYPHENMIN"):
		d.rhmin = int(int8(catoi(buf[14:])))
		return
	case strings.HasPrefix(buf, "COMPOUNDLEFTHYPHENMIN"):
		d.clhmin = int(int8(catoi(buf[21:])))
		return
	case strings.HasPrefix(buf, "COMPOUNDRIGHTHYPHENMIN"):
		d.crhmin = int(int8(catoi(buf[22:])))
		return
	case strings.HasPrefix(buf, "NOHYPHEN"):
		sp := strings.TrimLeft(buf[8:], " \t")
		d.nohyphen = nil
		if sp != "" {
			sp = chomp(sp)
			// The first character is never taken as a separator.
			if sp == "" {
				d.nohyphen = []string{""}
			} else {
				parts := strings.Split(sp[1:], ",")
				parts[0] = sp[:1] + parts[0]
				d.nohyphen = parts
			}
		}
		return
	}
	b.patterns++
	var repl *string
	replindex, replcut := 0, 0
	if r := strings.IndexByte(buf, '/'); r >= 0 {
		rest := buf[r+1:]
		buf = buf[:r]
		if idx := strings.IndexByte(rest, ','); idx >= 0 {
			after := rest[idx+1:]
			rest = rest[:idx]
			if idx2 := strings.IndexByte(after, ','); idx2 >= 0 {
				replindex = int(int8(int(int8(catoi(after[:idx2]))) - 1))
				replcut = int(int8(catoi(after[idx2+1:])))
			}
		} else {
			rest = chomp(rest)
			replindex = 0
			for i := 0; i < len(buf) && buf[i] > ' ' && replcut < 127; i++ {
				c := buf[i]
				if (c < '0' || c > '9') && c != '.' && !(d.utf8 && c>>6 == 2) {
					replcut++
				}
			}
		}
		s := rest
		repl = &s
	}
	word := make([]byte, 0, maxChars)
	pattern := make([]byte, 1, maxChars)
	pattern[0] = '0'
	j := 0
	for i := 0; i < len(buf) && buf[i] > ' ' && j < maxChars-2; i++ {
		if buf[i] >= '0' && buf[i] <= '9' {
			pattern[j] = buf[i]
		} else {
			word = append(word, buf[i])
			j++
			pattern = append(pattern, '0')
		}
	}
	i := 0
	if repl == nil {
		for i < len(pattern) && pattern[i] == '0' {
			i++
		}
	} else {
		dot := len(word) > 0 && word[0] == '.'
		if dot {
			i++
		}
		if d.utf8 {
			pu, ps := -1, -1
			pc := 0
			if dot {
				pc = 1
			}
			for ; pc < len(word)+1; pc++ {
				var c byte
				if pc < len(word) {
					c = word[pc]
				}
				if c>>6 != 2 {
					pu++
				}
				if ps < 0 && replindex == pu {
					ps = replindex
					replindex = int(int8(pc))
				}
				if ps >= 0 && pu-ps == replcut {
					replcut = int(int8(pc - replindex))
					break
				}
			}
			if dot {
				replindex = int(int8(replindex - 1))
			}
		}
	}
	w := string(word)
	_, found := b.hash[w]
	sn := b.getState(w)
	st := &d.states[sn]
	st.match = append([]byte(nil), pattern[i:]...)
	st.repl = repl
	st.replindex = int8(replindex)
	if replcut == 0 {
		for k := 0; k < len(word); k++ {
			if word[k] != '.' {
				replcut++
			}
		}
	}
	st.replcut = int8(replcut)
	for ; !found && j > 0; j-- {
		last := sn
		ch := word[j-1]
		word = word[:j-1]
		w = string(word)
		_, found = b.hash[w]
		sn = b.getState(w)
		d.states[sn].trans = append(d.states[sn].trans, trans{ch, last})
	}
}

// finish puts in the fallback states.
func (b *builder) finish() *level {
	for key, val := range b.hash {
		if key == "" {
			continue
		}
		for j := 1; ; j++ {
			if sn, ok := b.hash[key[j:]]; ok {
				b.lv.states[val].fallback = sn
				break
			}
		}
	}
	return b.lv
}

// lineReader is hnj_get_line_mem: lines of at most n-1 bytes including
// the newline; longer lines are skipped.
type lineReader struct {
	data     string
	warnings *[]string
}

func (r *lineReader) next(n int) (string, bool) {
	for len(r.data) > 0 {

		limit := n - 1
		i := 0
		for i < len(r.data) && i < limit && r.data[i] != '\n' {
			i++
		}
		hasNL := i < limit && i < len(r.data) && r.data[i] == '\n'
		cp := i
		if hasNL {
			cp = i + 1
		}
		line := r.data[:cp]
		r.data = r.data[cp:]
		if !hasNL && len(r.data) > 0 {
			if k := strings.IndexByte(r.data, '\n'); k >= 0 {
				r.data = r.data[k+1:]
			} else {
				r.data = ""
			}
			if !strings.HasPrefix(line, "%") && r.warnings != nil && len(*r.warnings) < 100 {
				*r.warnings = append(*r.warnings, "skipped a pattern line longer than 98 bytes")
			}
			continue
		}
		return line, true
	}
	return "", false
}

// load is hnj_hyphen_load_impl.
func load(data string, warnings *[]string) (top *level, cset string, patterns int) {
	r := &lineReader{data: data, warnings: warnings}
	if l, ok := r.next(maxName); ok {
		if i := strings.IndexAny(l, "\r\n"); i >= 0 {
			l = l[:i]
		}
		cset = cstr(l)
	}
	utf8 := cset == "UTF-8"
	var dict [2]*level
	nextlevel := false
	for k := 0; k < 2; k++ {
		b := newBuilder(utf8)
		if k == 0 || nextlevel {
			for {
				line, ok := r.next(maxChars)
				if !ok {
					break
				}
				if strings.HasPrefix(line, "NEXTLEVEL") {
					nextlevel = true
					break
				}
				if !strings.HasPrefix(line, "%") {
					b.loadLine(line)
				}
			}
		} else {
			if !utf8 {
				b.loadLine("NOHYPHEN ',-\n")
			} else {
				b.loadLine("NOHYPHEN ',–,’,-\n")
			}
			b.loadLine("1-1\n")
			b.loadLine("1'1\n")
			if utf8 {
				b.loadLine("1–1\n")
				b.loadLine("1’1\n")
			}
		}
		if k == 0 || nextlevel {
			patterns += b.patterns
		}
		dict[k] = b.finish()
	}
	if nextlevel {
		dict[0].next = dict[1]
		return dict[0], cset, patterns
	}
	d0, d1 := dict[0], dict[1]
	d1.next = d0
	d1.lhmin, d1.rhmin = d0.lhmin, d0.rhmin
	d1.clhmin = d0.clhmin
	if d1.clhmin == 0 {
		d1.clhmin = d0.lhmin
		if d1.clhmin == 0 {
			d1.clhmin = 3
		}
	}
	d1.crhmin = d0.crhmin
	if d1.crhmin == 0 {
		d1.crhmin = d0.rhmin
		if d1.crhmin == 0 {
			d1.crhmin = 3
		}
	}
	return d1, cset, patterns
}
