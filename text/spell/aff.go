// SPDX-License-Identifier: MPL-2.0
//
// Derived from Hunspell 1.7 (MPL 1.1/GPL 2/LGPL 2.1), used under MPL-2.0.
//
// This Source Code Form is subject to the terms of the Mozilla Public
// License, v. 2.0. If a copy of the MPL was not distributed with this
// file, You can obtain one at https://mozilla.org/MPL/2.0/.

package spell

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

type flag = uint16

// Flag modes (FLAG in the .aff file).
const (
	flagChar = iota
	flagLong
	flagNum
	flagUTF8
)

const (
	onlyUpcaseFlag flag = 65511 // marks hidden capitalized forms
	defaultFlags   flag = 65510
)

// hasFlag is Hunspell's TESTAFF: flags is sorted.
func hasFlag(flags []flag, f flag) bool {
	if len(flags) < 8 {
		for _, x := range flags {
			if x == f {
				return true
			}
		}
		return false
	}
	_, ok := slices.BinarySearch(flags, f)
	return ok
}

type repEntry struct {
	pattern string
	out     [4]string // anywhere, at start, at end, whole word
}

type patEntry struct {
	pattern, pattern2, pattern3 string
	cond, cond2                 flag
}

// lines splits a file into lines the way Hunspell's FileMgr and mychomp do.
func splitLines(data string) []string {
	ls := strings.Split(data, "\n")
	if n := len(ls); n > 0 && ls[n-1] == "" {
		ls = ls[:n-1]
	}
	for i, l := range ls {
		if strings.HasSuffix(l, "\r") {
			l = l[:len(l)-1]
		}
		ls[i] = l
	}
	return ls
}

// fields splits on spaces and tabs (Hunspell's mystrsep).
func fields(s string) []string {
	return strings.FieldsFunc(s, func(r rune) bool { return r == ' ' || r == '\t' })
}

// atoi is C's atoi: leading blanks, optional sign, digits, garbage after.
func atoi(s string) int {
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

// lineReader walks the lines of the affix file.
type lineReader struct {
	lines []string
	pos   int
}

func (r *lineReader) next() (string, bool) {
	if r.pos >= len(r.lines) {
		return "", false
	}
	l := r.lines[r.pos]
	r.pos++
	if r.pos == 1 {
		l = strings.TrimPrefix(l, "\xef\xbb\xbf")
	}
	return l, true
}

func (d *Dictionary) warnf(format string, args ...any) {
	if len(d.warnings) < 100 {
		d.warnings = append(d.warnings, fmt.Sprintf(format, args...))
	}
}

// decodeFlags is HashMgr::decode_flags. The result is not sorted.
func (d *Dictionary) decodeFlags(s string) []flag {
	if s == "" {
		return nil
	}
	switch d.flagMode {
	case flagLong:
		n := len(s) / 2
		out := make([]flag, n)
		for i := 0; i < n; i++ {
			out[i] = flag(s[2*i])<<8 | flag(s[2*i+1])
		}
		return out
	case flagNum:
		var out []flag
		for _, p := range strings.Split(s, ",") {
			i := atoi(p)
			if i < 0 || i > 65535 {
				i = 0
			}
			out = append(out, flag(i))
		}
		return out
	case flagUTF8:
		var out []flag
		for _, r := range s {
			out = append(out, flag(r))
		}
		return out
	}
	out := make([]flag, len(s))
	for i := 0; i < len(s); i++ {
		out[i] = flag(s[i])
	}
	return out
}

func (d *Dictionary) decodeFlag(s string) flag {
	switch d.flagMode {
	case flagLong:
		if len(s) >= 2 {
			return flag(s[0])<<8 | flag(s[1])
		}
		return 0
	case flagNum:
		i := atoi(s)
		if i < 0 || i > 65535 {
			i = 0
		}
		return flag(i)
	case flagUTF8:
		r, _ := utf8.DecodeRuneInString(s)
		if s == "" || r > 0xFFFF {
			return 0
		}
		return flag(r)
	}
	if s == "" {
		return 0
	}
	return flag(s[0])
}

func sortedFlags(f []flag) []flag {
	slices.Sort(f)
	return f
}

// parseString is csutil's parse_string: the line's second field.
func parseString(line string, out *string) bool {
	if *out != "" {
		return false
	}
	f := fields(line)
	if len(f) < 2 {
		return false
	}
	*out = f[1]
	return true
}

// tableCount reads "KEYWORD n" and returns n, or -1.
func tableCount(line string) int {
	f := fields(line)
	if len(f) < 2 {
		return -1
	}
	return atoi(f[1])
}

// loadConfig is HashMgr::load_config: the settings the dictionary
// loader needs.
func (d *Dictionary) loadConfig(lines []string) {
	r := &lineReader{lines: lines}
	var enc string
	for {
		line, ok := r.next()
		if !ok {
			break
		}
		if strings.HasPrefix(line, "FLAG") && len(line) > 4 && isSpace(line[4]) {
			if strings.Contains(line, "long") {
				d.flagMode = flagLong
			}
			if strings.Contains(line, "num") {
				d.flagMode = flagNum
			}
			if strings.Contains(line, "UTF-8") {
				d.flagMode = flagUTF8
			}
		}
		if strings.HasPrefix(line, "FORBIDDENWORD") {
			var st string
			if !parseString(line, &st) {
				return
			}
			d.forbiddenword = d.decodeFlag(st)
		}
		if strings.HasPrefix(line, "SET") {
			if !parseString(line, &enc) {
				return
			}
			d.encoding = enc
		}
		if strings.HasPrefix(line, "LANG") {
			var l string
			if !parseString(line, &l) {
				return
			}
			d.lang = l
		}
		if strings.HasPrefix(line, "IGNORE") {
			var ig string
			if !parseString(line, &ig) {
				return
			}
			d.ignore = ig
		}
		if strings.HasPrefix(line, "AF") && len(line) > 2 && isSpace(line[2]) {
			if !d.parseAliasF(line, r) {
				return
			}
		}
		if strings.HasPrefix(line, "AM") && len(line) > 2 && isSpace(line[2]) {
			if !d.parseAliasM(line, r) {
				return
			}
		}
		if strings.HasPrefix(line, "COMPLEXPREFIXES") {
			d.complexprefixes = true
		}
		if strings.HasPrefix(line, "REP") {
			if !d.parseRep(line, r) {
				return
			}
		}
		if (strings.HasPrefix(line, "SFX") || strings.HasPrefix(line, "PFX")) && len(line) > 3 && isSpace(line[3]) && len(d.rep) > 0 {
			break
		}
	}
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\v' || c == '\f'
}

func (d *Dictionary) parseAliasF(line string, r *lineReader) bool {
	if d.aliasF != nil {
		return false
	}
	n := tableCount(line)
	if n < 1 {
		d.warnf("bad AF table")
		return false
	}
	d.aliasF = make([][]flag, 0, min(n, 16384))
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		var alias []flag
		got := false
		if ok {
			f := fields(nl)
			if len(f) >= 1 && strings.HasPrefix(f[0], "AF") {
				got = true
				if len(f) >= 2 {
					alias = sortedFlags(d.decodeFlags(f[1]))
				}
			}
		}
		if !got {
			d.aliasF = nil
			d.warnf("bad AF line")
			return false
		}
		d.aliasF = append(d.aliasF, alias)
	}
	return true
}

func (d *Dictionary) parseAliasM(line string, r *lineReader) bool {
	if d.aliasM != nil {
		return false
	}
	n := tableCount(line)
	if n < 1 {
		return false
	}
	d.aliasM = make([]string, 0, min(n, 16384))
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			d.aliasM = nil
			return false
		}
		f := fields(nl)
		if len(f) < 1 || !strings.HasPrefix(f[0], "AM") {
			d.aliasM = nil
			return false
		}
		rest := ""
		if len(f) >= 2 {
			rest = nl[strings.Index(nl, f[1]):]
		}
		d.aliasM = append(d.aliasM, rest)
	}
	return true
}

func (d *Dictionary) getAliasF(s string) []flag {
	i := atoi(s)
	if i > 0 && i <= len(d.aliasF) {
		return d.aliasF[i-1]
	}
	d.warnf("bad flag alias %q", s)
	return nil
}

func (d *Dictionary) parseRep(line string, r *lineReader) bool {
	if len(d.rep) > 0 {
		return false
	}
	n := tableCount(line)
	if n < 1 {
		return false
	}
	for j := 0; j < n; j++ {
		nl, _ := r.next()
		var e repEntry
		typ := 0
		f := fields(nl)
		if len(f) >= 1 && strings.HasPrefix(f[0], "REP") {
			if len(f) >= 2 {
				p := f[1]
				if strings.HasPrefix(p, "^") {
					typ = 1
					p = p[1:]
				}
				p = strings.ReplaceAll(p, "_", " ")
				if strings.HasSuffix(p, "$") {
					typ += 2
					p = p[:len(p)-1]
				}
				e.pattern = p
			}
			if len(f) >= 3 {
				e.out[typ] = strings.ReplaceAll(f[2], "_", " ")
			}
		}
		if e.pattern == "" || e.out[typ] == "" {
			d.rep = nil
			d.warnf("bad REP line")
			return false
		}
		d.rep = append(d.rep, e)
	}
	return true
}

// parseAff is AffixMgr::parse_file.
func (d *Dictionary) parseAff(lines []string) {
	r := &lineReader{lines: lines}
	dup := map[flag]uint8{}
	rules := map[string]bool{}
	pf := func(line string, out *flag) bool {
		if *out != 0 && *out < defaultFlags {
			return false
		}
		var s string
		if !parseString(line, &s) {
			return false
		}
		*out = d.decodeFlag(s)
		return true
	}
	pn := func(line string, out *int) bool {
		if *out != -1 {
			return false
		}
		var s string
		if !parseString(line, &s) {
			return false
		}
		*out = atoi(s)
		return true
	}
	var enc, lang string
	for {
		line, ok := r.next()
		if !ok {
			break
		}
		fail := func(what string) {
			d.warnf("affix file line %d: bad %s", r.pos, what)
		}
		has := func(kw string) bool { return strings.HasPrefix(line, kw) }
		if has("KEY") && !parseString(line, &d.key) {
			fail("KEY")
			return
		}
		if has("TRY") && !parseString(line, &d.try) {
			fail("TRY")
			return
		}
		if has("SET") && !parseString(line, &enc) {
			fail("SET")
			return
		}
		if has("COMPLEXPREFIXES") {
			d.complexprefixes = true
		}
		if has("COMPOUNDFLAG") && !pf(line, &d.compoundflag) {
			fail("COMPOUNDFLAG")
			return
		}
		if has("COMPOUNDBEGIN") {
			t := &d.compoundbegin
			if d.complexprefixes {
				t = &d.compoundend
			}
			if !pf(line, t) {
				fail("COMPOUNDBEGIN")
				return
			}
		}
		if has("COMPOUNDMIDDLE") && !pf(line, &d.compoundmiddle) {
			fail("COMPOUNDMIDDLE")
			return
		}
		if has("COMPOUNDEND") {
			t := &d.compoundend
			if d.complexprefixes {
				t = &d.compoundbegin
			}
			if !pf(line, t) {
				fail("COMPOUNDEND")
				return
			}
		}
		if has("COMPOUNDWORDMAX") && !pn(line, &d.cpdwordmax) {
			fail("COMPOUNDWORDMAX")
			return
		}
		if has("COMPOUNDROOT") && !pf(line, &d.compoundroot) {
			fail("COMPOUNDROOT")
			return
		}
		if has("COMPOUNDPERMITFLAG") && !pf(line, &d.compoundpermitflag) {
			fail("COMPOUNDPERMITFLAG")
			return
		}
		if has("COMPOUNDFORBIDFLAG") && !pf(line, &d.compoundforbidflag) {
			fail("COMPOUNDFORBIDFLAG")
			return
		}
		if has("COMPOUNDMORESUFFIXES") {
			d.compoundmoresuffixes = true
		}
		if has("CHECKCOMPOUNDDUP") {
			d.checkcompounddup = true
		}
		if has("CHECKCOMPOUNDREP") {
			d.checkcompoundrep = true
		}
		if has("CHECKCOMPOUNDTRIPLE") {
			d.checkcompoundtriple = true
		}
		if has("SIMPLIFIEDTRIPLE") {
			d.simplifiedtriple = true
		}
		if has("CHECKCOMPOUNDCASE") {
			d.checkcompoundcase = true
		}
		if has("NOSUGGEST") && !pf(line, &d.nosuggest) {
			fail("NOSUGGEST")
			return
		}
		if has("NONGRAMSUGGEST") && !pf(line, &d.nongramsuggest) {
			fail("NONGRAMSUGGEST")
			return
		}
		if has("FORBIDDENWORD") && !pf(line, &d.forbiddenwordAff) {
			fail("FORBIDDENWORD")
			return
		}
		if has("LEMMA_PRESENT") {
			var x flag
			if !pf(line, &x) {
				fail("LEMMA_PRESENT")
				return
			}
		}
		if has("CIRCUMFIX") && !pf(line, &d.circumfix) {
			fail("CIRCUMFIX")
			return
		}
		if has("ONLYINCOMPOUND") && !pf(line, &d.onlyincompound) {
			fail("ONLYINCOMPOUND")
			return
		}
		if has("PSEUDOROOT") && !pf(line, &d.needaffix) {
			fail("PSEUDOROOT")
			return
		}
		if has("NEEDAFFIX") && !pf(line, &d.needaffix) {
			fail("NEEDAFFIX")
			return
		}
		if has("COMPOUNDMIN") {
			if !pn(line, &d.cpdmin) {
				fail("COMPOUNDMIN")
				return
			}
			if d.cpdmin < 1 {
				d.cpdmin = 1
			}
		}
		if has("COMPOUNDSYLLABLE") {
			f := fields(line)
			if len(f) < 2 {
				fail("COMPOUNDSYLLABLE")
				return
			}
			d.cpdmaxsyllable = atoi(f[1])
			v := "AEIOUaeiou"
			if len(f) >= 3 {
				v = f[2]
			}
			d.cpdvowels = d.charsOf(v)
			slices.Sort(d.cpdvowels)
		}
		if has("SYLLABLENUM") && !parseString(line, &d.cpdsyllablenum) {
			fail("SYLLABLENUM")
			return
		}
		if has("CHECKNUM") {
			d.checknum = true
		}
		if has("WORDCHARS") && !parseString(line, &d.wordchars) {
			fail("WORDCHARS")
			return
		}
		if has("IGNORE") {
			var ig string
			if !parseString(line, &ig) {
				fail("IGNORE")
				return
			}
		}
		if has("ICONV") {
			if d.iconv != nil || !d.parseConv(line, r, "ICONV", &d.iconv) {
				fail("ICONV")
				return
			}
		}
		if has("OCONV") {
			if d.oconv != nil || !d.parseConv(line, r, "OCONV", &d.oconv) {
				fail("OCONV")
				return
			}
		}
		if has("PHONE") {
			if !d.parsePhone(line, r) {
				fail("PHONE")
				return
			}
		}
		if has("CHECKCOMPOUNDPATTERN") && !d.parseCheckCpd(line, r) {
			fail("CHECKCOMPOUNDPATTERN")
			return
		}
		if has("COMPOUNDRULE") && !d.parseDefCpd(line, r) {
			fail("COMPOUNDRULE")
			return
		}
		if has("MAP") && !d.parseMap(line, r) {
			fail("MAP")
			return
		}
		if has("BREAK") && !d.parseBreak(line, r) {
			fail("BREAK")
			return
		}
		if has("LANG") && !parseString(line, &lang) {
			fail("LANG")
			return
		}
		if has("VERSION") {
			d.version = strings.TrimLeft(line[7:], " \t")
		}
		if has("MAXNGRAMSUGS") && !pn(line, &d.maxngramsugs) {
			fail("MAXNGRAMSUGS")
			return
		}
		if has("ONLYMAXDIFF") {
			d.onlymaxdiff = true
		}
		if has("MAXDIFF") && !pn(line, &d.maxdiff) {
			fail("MAXDIFF")
			return
		}
		if has("MAXCPDSUGS") && !pn(line, &d.maxcpdsugs) {
			fail("MAXCPDSUGS")
			return
		}
		if has("NOSPLITSUGS") {
			d.nosplitsugs = true
		}
		if has("FULLSTRIP") {
			d.fullstrip = true
		}
		if has("SUGSWITHDOTS") {
			d.sugswithdots = true
		}
		if has("KEEPCASE") && !pf(line, &d.keepcase) {
			fail("KEEPCASE")
			return
		}
		if has("FORCEUCASE") && !pf(line, &d.forceucase) {
			fail("FORCEUCASE")
			return
		}
		if has("WARN") && !pf(line, &d.warn) {
			fail("WARN")
			return
		}
		if has("FORBIDWARN") {
			d.forbidwarn = true
		}
		if has("SUBSTANDARD") && !pf(line, &d.substandard) {
			fail("SUBSTANDARD")
			return
		}
		if has("CHECKSHARPS") {
			d.checksharps = true
		}
		var ft byte
		if has("PFX") {
			ft = 'P'
			if d.complexprefixes {
				ft = 'S'
			}
		}
		if has("SFX") {
			ft = 'S'
			if d.complexprefixes {
				ft = 'P'
			}
		}
		if ft != 0 && !d.parseAffix(line, ft, r, dup, rules) {
			fail("affix")
			return
		}
	}
}

func (d *Dictionary) charsOf(s string) []rune {
	if d.cs != nil {
		return d.cs.chars(s)
	}
	return []rune(s)
}

func (d *Dictionary) parseConv(line string, r *lineReader, kw string, out **repList) bool {
	n := tableCount(line)
	if n < 1 {
		return false
	}
	rl := newRepList()
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		f := fields(nl)
		if len(f) < 1 || !strings.HasPrefix(f[0], kw) {
			return false
		}
		if len(f) < 3 {
			return false
		}
		rl.add(f[1], f[2])
	}
	*out = rl
	return true
}

func (d *Dictionary) parseCheckCpd(line string, r *lineReader) bool {
	if d.parsedCheckCpd {
		return false
	}
	d.parsedCheckCpd = true
	n := tableCount(line)
	if n < 1 {
		return false
	}
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		var e patEntry
		f := fields(nl)
		if len(f) < 1 || !strings.HasPrefix(f[0], "CHECKCOMPOUNDPATTERN") {
			d.checkcpd = nil
			return false
		}
		if len(f) >= 2 {
			e.pattern = f[1]
			if i := strings.IndexByte(e.pattern, '/'); i >= 0 {
				e.cond = d.decodeFlag(e.pattern[i+1:])
				e.pattern = e.pattern[:i]
			}
		}
		if len(f) >= 3 {
			e.pattern2 = f[2]
			if i := strings.IndexByte(e.pattern2, '/'); i >= 0 {
				e.cond2 = d.decodeFlag(e.pattern2[i+1:])
				e.pattern2 = e.pattern2[:i]
			}
		}
		if len(f) >= 4 {
			e.pattern3 = f[3]
			d.simplifiedcpd = true
		}
		d.checkcpd = append(d.checkcpd, e)
	}
	return true
}

func (d *Dictionary) parseDefCpd(line string, r *lineReader) bool {
	if d.parsedDefCpd {
		return false
	}
	d.parsedDefCpd = true
	n := tableCount(line)
	if n < 1 {
		return false
	}
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		f := fields(nl)
		if len(f) < 1 || !strings.HasPrefix(f[0], "COMPOUNDRULE") {
			return false
		}
		var rule []flag
		if len(f) >= 2 {
			p := f[1]
			if strings.IndexByte(p, '(') >= 0 {
				for k := 0; k < len(p); k++ {
					chb, che := k, k+1
					if p[k] == '(' {
						if e := strings.IndexByte(p[k:], ')'); e >= 0 {
							chb, che = k+1, k+e
							k = k + e
						}
					}
					if chb < len(p) && (p[chb] == '*' || p[chb] == '?') {
						rule = append(rule, flag(p[chb]))
					} else {
						rule = append(rule, d.decodeFlags(p[chb:che])...)
					}
				}
			} else {
				rule = d.decodeFlags(p)
			}
		}
		if len(rule) == 0 {
			return false
		}
		d.defcpd = append(d.defcpd, rule)
	}
	return true
}

func (d *Dictionary) parseMap(line string, r *lineReader) bool {
	if d.parsedMap {
		return false
	}
	d.parsedMap = true
	n := tableCount(line)
	if n < 1 {
		return false
	}
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		f := fields(nl)
		if len(f) < 1 || !strings.HasPrefix(f[0], "MAP") {
			return false
		}
		var m []string
		if len(f) >= 2 {
			p := f[1]
			for k := 0; k < len(p); k++ {
				chb, che := k, k+1
				if p[k] == '(' {
					if e := strings.IndexByte(p[k:], ')'); e >= 0 {
						chb, che = k+1, k+e
						k += e
					}
				} else if d.utf8 && p[k]&0xC0 == 0xC0 {
					k++
					for k < len(p) && isCont(p[k]) {
						k++
					}
					che = k
					k--
				}
				m = append(m, p[chb:che])
			}
		}
		if len(m) == 0 {
			return false
		}
		d.maptable = append(d.maptable, m)
	}
	return true
}

func (d *Dictionary) parseBreak(line string, r *lineReader) bool {
	if d.parsedBreak {
		return false
	}
	d.parsedBreak = true
	n := tableCount(line)
	if n < 0 {
		return false
	}
	if n == 0 {
		return true
	}
	if len(fields(line)) != 2 {
		return false
	}
	for j := 0; j < n; j++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		f := fields(nl)
		if len(f) < 1 || !strings.HasPrefix(f[0], "BREAK") {
			return false
		}
		if len(f) >= 2 {
			d.breaktable = append(d.breaktable, f[1])
		}
	}
	return len(d.breaktable) == n
}

// parseAffix is AffixMgr::parse_affix.
func (d *Dictionary) parseAffix(line string, at byte, r *lineReader, dup map[flag]uint8, rules map[string]bool) bool {
	f := fields(line)
	if len(f) < 4 {
		return false
	}
	aflag := d.decodeFlag(f[1])
	bit := uint8(1)
	if at == 'P' {
		bit = 2
	}
	dup[aflag] += bit
	xprod := f[2][0]
	numents := atoi(f[3])
	if numents <= 0 {
		return false
	}
	type parsed struct {
		a    *affix
		rule string
	}
	var ents []parsed
	for ent := 0; ent < numents; ent++ {
		nl, ok := r.next()
		if !ok {
			return false
		}
		p := fields(nl)
		if len(p) < 4 {
			return false
		}
		if d.decodeFlag(p[1]) != aflag {
			return false
		}
		a := &affix{flag: aflag, xprod: xprod == 'Y', prefix: at == 'P'}
		// The rule text from the strip field to the end, for duplicates.
		rule := nl[fieldStart(nl, 2):]
		a.strip = p[2]
		if d.complexprefixes {
			a.strip = d.cs.reverse(a.strip)
		}
		if a.strip == "0" {
			a.strip = ""
		}
		app := p[3]
		if i := strings.IndexByte(app, '/'); i >= 0 {
			fl := app[i+1:]
			app = app[:i]
			if d.aliasF != nil {
				a.cont = d.getAliasF(fl)
			} else {
				a.cont = sortedFlags(d.decodeFlags(fl))
			}
			d.havecontclass = true
			for _, c := range a.cont {
				d.contclasses[c] = true
			}
		}
		app = d.removeIgnored(app)
		if d.complexprefixes {
			app = d.cs.reverse(app)
		}
		if app == "0" {
			app = ""
		}
		a.appnd = app
		cond := "."
		if len(p) >= 5 {
			cond = p[4]
			if d.complexprefixes {
				cond = reverseCondition(d.cs.reverse(cond))
			}
			if a.strip != "" && cond != "." && d.redundantCondition(at, a.strip, cond) {
				cond = "."
			}
		}
		a.setCondition(cond, d.utf8)
		ents = append(ents, parsed{a, rule})
	}
	for _, e := range ents {
		key := string([]byte{at, xprod}) + strconv.Itoa(int(aflag)) + " " + e.rule
		if rules[key] {
			continue
		}
		rules[key] = true
		d.addAffix(e.a)
	}
	return true
}

// fieldStart returns the byte offset of field n (0-based) of s.
func fieldStart(s string, n int) int {
	i := 0
	for k := 0; ; k++ {
		for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
			i++
		}
		if k == n {
			return i
		}
		for i < len(s) && s[i] != ' ' && s[i] != '\t' {
			i++
		}
	}
}

// reverseCondition is AffixMgr::reverse_condition, applied after
// reversing the bytes of a condition.
func reverseCondition(s string) string {
	p := []byte(s)
	neg := false
	for k := len(p) - 1; k >= 0; k-- {
		switch p[k] {
		case '[':
			if neg {
				p[k+1] = '['
			} else {
				p[k] = ']'
			}
		case ']':
			p[k] = '['
			if neg {
				p[k+1] = '^'
			}
			neg = false
		case '^':
			if k+1 < len(p) && p[k+1] == ']' {
				neg = true
			} else if neg {
				p[k+1] = p[k]
			}
		default:
			if neg {
				p[k+1] = p[k]
			}
		}
	}
	return string(p)
}

// redundantCondition is AffixMgr::redundant_condition (UTF-8 conditions
// are only checked for the simple literal case, as in Hunspell).
func (d *Dictionary) redundantCondition(ft byte, strip, cond string) bool {
	stripl, condl := len(strip), len(cond)
	if ft == 'P' {
		if strings.HasPrefix(strip, cond) {
			return true
		}
		if d.utf8 {
			return false
		}
		i, j := 0, 0
		for ; i < stripl && j < condl; i, j = i+1, j+1 {
			if cond[j] != '[' {
				if cond[j] != strip[i] {
					return false
				}
			} else {
				neg := j+1 < condl && cond[j+1] == '^'
				in := false
				for {
					j++
					if j < condl && strip[i] == cond[j] {
						in = true
					}
					if !(j < condl-1 && cond[j] != ']') {
						break
					}
				}
				if j == condl-1 && cond[j] != ']' {
					return false
				}
				if neg == in {
					return false
				}
			}
		}
		return j >= condl
	}
	if stripl >= condl && strip[stripl-condl:] == cond {
		return true
	}
	if d.utf8 {
		return false
	}
	i, j := stripl-1, condl-1
	for ; i >= 0 && j >= 0; i, j = i-1, j-1 {
		if cond[j] != ']' {
			if cond[j] != strip[i] {
				return false
			}
		} else if j > 0 {
			in := false
			for {
				j--
				if strip[i] == cond[j] {
					in = true
				}
				if !(j > 0 && cond[j] != '[') {
					break
				}
			}
			if j == 0 && cond[j] != '[' {
				return false
			}
			neg := cond[j+1] == '^'
			if neg == in {
				return false
			}
		}
	}
	return j < 0
}

func (d *Dictionary) removeIgnored(s string) string {
	if d.ignore == "" {
		return s
	}
	if d.utf8 {
		return strings.Map(func(r rune) rune {
			if strings.ContainsRune(d.ignore, r) {
				return -1
			}
			return r
		}, s)
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if strings.IndexByte(d.ignore, s[i]) < 0 {
			b = append(b, s[i])
		}
	}
	return string(b)
}
