package datetime

import (
	"strings"
)

// Pattern fields, in ICU's UDateTimePatternField order (which the
// distance tie-break and top-field choice depend on).
const (
	fEra = iota
	fYear
	fQuarter
	fMonth
	fWeekOfYear
	fWeekOfMonth
	fWeekday
	fDayOfYear
	fDayOfWeekInMonth
	fDay
	fDayPeriod
	fHour
	fMinute
	fSecond
	fFractional
	fZone
	fieldCount
)

const dateMask = 1<<fEra | 1<<fYear | 1<<fQuarter | 1<<fMonth | 1<<fWeekOfYear | 1<<fWeekOfMonth |
	1<<fWeekday | 1<<fDayOfYear | 1<<fDayOfWeekInMonth | 1<<fDay
const timeMask = 1<<fDayPeriod | 1<<fHour | 1<<fMinute | 1<<fSecond | 1<<fFractional | 1<<fZone

// Type values, as in ICU's dtptngen.cpp.
const (
	tNumeric = 0x100
	tDelta   = 0x10
	tNarrow  = -0x101
	tShorter = -0x102
	tShort   = -0x103
	tLong    = -0x104
)

type dtType struct {
	ch             byte
	field          int
	typ            int
	minLen, maxLen int
}

// dtTypes is ICU's dtTypes table (the rows ECMA-402 can reach, plus the
// rest of the common letters).
var dtTypes = []dtType{
	{'G', fEra, tShort, 1, 3},
	{'G', fEra, tLong, 4, 0},
	{'G', fEra, tNarrow, 5, 0},
	{'y', fYear, tNumeric, 1, 20},
	{'Y', fYear, tNumeric + tDelta, 1, 20},
	{'u', fYear, tNumeric + 2*tDelta, 1, 20},
	{'r', fYear, tNumeric + 3*tDelta, 1, 20},
	{'U', fYear, tShort, 1, 3},
	{'U', fYear, tLong, 4, 0},
	{'U', fYear, tNarrow, 5, 0},
	{'Q', fQuarter, tNumeric, 1, 2},
	{'Q', fQuarter, tShort, 3, 0},
	{'Q', fQuarter, tLong, 4, 0},
	{'Q', fQuarter, tNarrow, 5, 0},
	{'q', fQuarter, tNumeric + tDelta, 1, 2},
	{'q', fQuarter, tShort - tDelta, 3, 0},
	{'q', fQuarter, tLong - tDelta, 4, 0},
	{'q', fQuarter, tNarrow - tDelta, 5, 0},
	{'M', fMonth, tNumeric, 1, 2},
	{'M', fMonth, tShort, 3, 0},
	{'M', fMonth, tLong, 4, 0},
	{'M', fMonth, tNarrow, 5, 0},
	{'L', fMonth, tNumeric + tDelta, 1, 2},
	{'L', fMonth, tShort - tDelta, 3, 0},
	{'L', fMonth, tLong - tDelta, 4, 0},
	{'L', fMonth, tNarrow - tDelta, 5, 0},
	{'l', fMonth, tNumeric + tDelta, 1, 1},
	{'w', fWeekOfYear, tNumeric, 1, 2},
	{'W', fWeekOfMonth, tNumeric, 1, 0},
	{'E', fWeekday, tShort, 1, 3},
	{'E', fWeekday, tLong, 4, 0},
	{'E', fWeekday, tNarrow, 5, 0},
	{'E', fWeekday, tShorter, 6, 0},
	{'c', fWeekday, tNumeric + 2*tDelta, 1, 2},
	{'c', fWeekday, tShort - 2*tDelta, 3, 0},
	{'c', fWeekday, tLong - 2*tDelta, 4, 0},
	{'c', fWeekday, tNarrow - 2*tDelta, 5, 0},
	{'c', fWeekday, tShorter - 2*tDelta, 6, 0},
	{'e', fWeekday, tNumeric + tDelta, 1, 2},
	{'e', fWeekday, tShort - tDelta, 3, 0},
	{'e', fWeekday, tLong - tDelta, 4, 0},
	{'e', fWeekday, tNarrow - tDelta, 5, 0},
	{'e', fWeekday, tShorter - tDelta, 6, 0},
	{'d', fDay, tNumeric, 1, 2},
	{'g', fDay, tNumeric + tDelta, 1, 20},
	{'D', fDayOfYear, tNumeric, 1, 3},
	{'F', fDayOfWeekInMonth, tNumeric, 1, 0},
	{'a', fDayPeriod, tShort, 1, 3},
	{'a', fDayPeriod, tLong, 4, 0},
	{'a', fDayPeriod, tNarrow, 5, 0},
	{'b', fDayPeriod, tShort - tDelta, 1, 3},
	{'b', fDayPeriod, tLong - tDelta, 4, 0},
	{'b', fDayPeriod, tNarrow - tDelta, 5, 0},
	{'B', fDayPeriod, tShort - 3*tDelta, 1, 3},
	{'B', fDayPeriod, tLong - 3*tDelta, 4, 0},
	{'B', fDayPeriod, tNarrow - 3*tDelta, 5, 0},
	{'H', fHour, tNumeric + 10*tDelta, 1, 2},
	{'k', fHour, tNumeric + 11*tDelta, 1, 2},
	{'h', fHour, tNumeric, 1, 2},
	{'K', fHour, tNumeric + tDelta, 1, 2},
	{'J', fHour, tNumeric + 5*tDelta, 1, 2},
	{'j', fHour, tNumeric + 6*tDelta, 1, 6},
	{'C', fHour, tNumeric + 7*tDelta, 1, 6},
	{'m', fMinute, tNumeric, 1, 2},
	{'s', fSecond, tNumeric, 1, 2},
	{'A', fSecond, tNumeric + tDelta, 1, 1000},
	{'S', fFractional, tNumeric, 1, 1000},
	{'v', fZone, tShort - 2*tDelta, 1, 0},
	{'v', fZone, tLong - 2*tDelta, 4, 0},
	{'z', fZone, tShort, 1, 3},
	{'z', fZone, tLong, 4, 0},
	{'Z', fZone, tNarrow - tDelta, 1, 3},
	{'Z', fZone, tLong - tDelta, 4, 0},
	{'Z', fZone, tShort - tDelta, 5, 0},
	{'O', fZone, tShort - tDelta, 1, 0},
	{'O', fZone, tLong - tDelta, 4, 0},
	{'V', fZone, tShort - tDelta, 1, 0},
	{'V', fZone, tLong - tDelta, 2, 0},
	{'V', fZone, tLong - 1 - tDelta, 3, 0},
	{'V', fZone, tLong - 2 - tDelta, 4, 0},
	{'X', fZone, tNarrow - tDelta, 1, 0},
	{'X', fZone, tShort - tDelta, 2, 0},
	{'X', fZone, tLong - tDelta, 4, 0},
	{'x', fZone, tNarrow - tDelta, 1, 0},
	{'x', fZone, tShort - tDelta, 2, 0},
	{'x', fZone, tLong - tDelta, 4, 0},
}

// canonicalRow is ICU's FormatParser::getCanonicalIndex (strict =
// false): the last row for the letter whose minimum length fits.
func canonicalRow(ch byte, n int) *dtType {
	var best *dtType
	for i := 0; i < len(dtTypes); i++ {
		r := &dtTypes[i]
		if r.ch != ch {
			continue
		}
		best = r
		if i+1 == len(dtTypes) || dtTypes[i+1].ch != ch {
			return r
		}
		if dtTypes[i+1].minLen <= n {
			continue
		}
		return r
	}
	return best
}

// tokens splits a pattern as ICU's FormatParser does: runs of one ASCII
// letter, or single other bytes (UTF-8 sequences stay whole). Like
// ICU's it stops after MAX_DT_TOKEN (50) tokens, counting UTF-16 units
// for other characters, so the rest of a long pattern is ignored.
func tokens(p string) []string {
	var out []string
	n := 0
	for i := 0; i < len(p) && n < maxTokens; {
		c := p[i]
		j := i + 1
		switch {
		case isLetter(c):
			for j < len(p) && p[j] == c {
				j++
			}
		case c >= 0x80:
			for j < len(p) && p[j]&0xC0 == 0x80 {
				j++
			}
		}
		out = append(out, p[i:j])
		n++
		if j-i == 4 {
			n++ // a surrogate pair is two ICU tokens
		}
		i = j
	}
	return out
}

// maxTokens is ICU's MAX_DT_TOKEN.
const maxTokens = 50

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

// quoteEnd is ICU's getQuoteLiteral: from a "'" token at i, the index of
// the closing quote token (escaped ” pairs stay inside).
func quoteEnd(toks []string, i int) int {
	i++
	for i < len(toks) {
		if toks[i] == "'" {
			if i+1 < len(toks) && toks[i+1] == "'" {
				i += 2
				continue
			}
			return i
		}
		i++
	}
	return i
}

// fields is ICU's SkeletonFields: one letter run per field.
type fields [fieldCount]struct {
	ch byte
	n  int
}

func (f *fields) String() string {
	var b strings.Builder
	for _, x := range f {
		for i := 0; i < x.n; i++ {
			b.WriteByte(x.ch)
		}
	}
	return b.String()
}

func (f *fields) first() byte {
	for _, x := range f {
		if x.n > 0 {
			return x.ch
		}
	}
	return 0
}

// skeleton is ICU's PtnSkeleton.
type skeleton struct {
	typ      [fieldCount]int
	orig     fields
	base     fields
	addedDay bool
}

func (s *skeleton) mask() int {
	m := 0
	for i, t := range s.typ {
		if t != 0 {
			m |= 1 << i
		}
	}
	return m
}

func (s *skeleton) set(f int, ch byte, n int, typ int) {
	s.orig[f].ch, s.orig[f].n = ch, n
	s.typ[f] = typ
}

// newSkeleton is ICU's DateTimeMatcher::set.
func newSkeleton(pattern string) *skeleton {
	s := &skeleton{}
	toks := tokens(pattern)
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t == "'" {
			i = quoteEnd(toks, i)
			continue
		}
		if !isLetter(t[0]) {
			continue
		}
		r := canonicalRow(t[0], len(t))
		if r == nil {
			continue
		}
		typ := r.typ
		if typ > 0 {
			typ += len(t)
		}
		s.set(r.field, t[0], len(t), typ)
		s.base[r.field].ch, s.base[r.field].n = r.ch, r.minLen
	}
	if s.orig[fMinute].n > 0 && s.orig[fFractional].n > 0 && s.orig[fSecond].n == 0 {
		s.set(fSecond, 's', 1, tNumeric+1)
		s.base[fSecond].ch, s.base[fSecond].n = 's', 1
	}
	if s.orig[fHour].n > 0 {
		if hc := s.orig[fHour].ch; hc == 'h' || hc == 'K' {
			if s.orig[fDayPeriod].n == 0 {
				s.set(fDayPeriod, 'a', 1, tShort)
				s.base[fDayPeriod].ch, s.base[fDayPeriod].n = 'a', 1
				s.addedDay = true
			}
		} else {
			s.orig[fDayPeriod].n, s.base[fDayPeriod].n = 0, 0
			s.typ[fDayPeriod] = 0
		}
	}
	return s
}

// skeletonString is ICU's PtnSkeleton::getSkeleton (an added default
// day period is left out).
func (s *skeleton) skeletonString() string {
	r := s.orig.String()
	if s.addedDay {
		if i := strings.IndexByte(r, 'a'); i >= 0 {
			r = r[:i] + r[i+1:]
		}
	}
	return r
}

const (
	extraField   = 0x10000
	missingField = 0x1000
)

type distInfo struct{ missing, extra int }

// distance is ICU's DateTimeMatcher::getDistance (s is the request).
func (s *skeleton) distance(other *skeleton, include int, d *distInfo) int {
	*d = distInfo{}
	res := 0
	for i := 0; i < fieldCount; i++ {
		my := 0
		if include&(1<<i) != 0 {
			my = s.typ[i]
		}
		ot := other.typ[i]
		if my == ot {
			continue
		}
		switch {
		case my == 0:
			res += extraField
			d.extra |= 1 << i
		case ot == 0:
			res += missingField
			d.missing |= 1 << i
		case my > ot:
			res += my - ot
		default:
			res += ot - my
		}
	}
	return res
}

// ptnElem is one entry of ICU's PatternMap.
type ptnElem struct {
	base      string
	skel      *skeleton
	pattern   string
	specified bool
}

// generator is a per-locale DateTimePatternGenerator. Entries live in 52
// buckets by the first letter of their base skeleton, in insertion order,
// which is the order getBestRaw visits them.
type generator struct {
	boot        [52][]*ptnElem
	appendItems [fieldCount]string
	appendNames [fieldCount]string
	dateTime    [4]string // full, long, medium, short glue
	hourChar    byte
	decimal     string
	afKeys      map[string]bool
}

func bootIndex(c byte) int {
	switch {
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return 26 + int(c-'a')
	}
	return -1
}

func (g *generator) byBase(base string) *ptnElem {
	if base == "" {
		return nil
	}
	if i := bootIndex(base[0]); i >= 0 {
		for _, e := range g.boot[i] {
			if e.base == base {
				return e
			}
		}
	}
	return nil
}

func (g *generator) bySkeleton(s *skeleton) *ptnElem {
	i := bootIndex(s.base.first())
	if i < 0 {
		return nil
	}
	for _, e := range g.boot[i] {
		if e.skel.orig == s.orig {
			return e
		}
	}
	return nil
}

// add is ICU's addPatternWithOptionalSkeleton.
func (g *generator) add(pattern, cldrSkeleton string, override bool) {
	var sk *skeleton
	if cldrSkeleton == "" {
		sk = newSkeleton(pattern)
	} else {
		sk = newSkeleton(cldrSkeleton)
	}
	base := sk.base.String()
	if dup := g.byBase(base); dup != nil && (!dup.specified || (cldrSkeleton != "" && !override)) {
		if !override {
			return
		}
	}
	if dup := g.bySkeleton(sk); dup != nil {
		if !override || (cldrSkeleton != "" && dup.specified) {
			return
		}
	}
	i := bootIndex(sk.base.first())
	if i < 0 {
		return
	}
	for _, e := range g.boot[i] {
		if e.base == base && e.skel.typ == sk.typ {
			e.pattern = pattern
			e.specified = cldrSkeleton != ""
			return
		}
	}
	g.boot[i] = append(g.boot[i], &ptnElem{base, sk, pattern, cldrSkeleton != ""})
}

// bestRaw is ICU's getBestRaw.
func (g *generator) bestRaw(req *skeleton, include int) (*ptnElem, distInfo) {
	var best *ptnElem
	bestDist := int(^uint32(0) >> 1)
	bestMissing := -1
	var bestInfo, d distInfo
	for _, bucket := range g.boot {
		for _, e := range bucket {
			dist := req.distance(e.skel, include, &d)
			if dist < bestDist || (dist == bestDist && bestMissing < d.missing) {
				bestDist, bestMissing, bestInfo = dist, d.missing, d
				best = g.bySkeleton(e.skel)
				if dist == 0 {
					return best, bestInfo
				}
			}
		}
	}
	return best, bestInfo
}

const (
	flagFixFractional = 1 << iota
	flagCapJ
)

const flagMatchHourLength = 1 << 8 // UDATPG_MATCH_HOUR_FIELD_LENGTH

// adjust is ICU's adjustFieldTypes.
func (g *generator) adjust(req *skeleton, pattern string, e *ptnElem, flags int) string {
	var spec *skeleton
	if e != nil && e.specified {
		spec = e.skel
	}
	var b strings.Builder
	toks := tokens(pattern)
	for i := 0; i < len(toks); i++ {
		t := toks[i]
		if t == "'" {
			j := quoteEnd(toks, i)
			for k := i; k <= j && k < len(toks); k++ {
				b.WriteString(toks[k])
			}
			i = j
			continue
		}
		if !isLetter(t[0]) {
			b.WriteString(t)
			continue
		}
		r := canonicalRow(t[0], len(t))
		if r == nil {
			b.WriteString(t)
			continue
		}
		f := r.field
		if flags&flagFixFractional != 0 && f == fSecond {
			b.WriteString(t)
			b.WriteString(g.decimal)
			for k := 0; k < req.orig[fFractional].n; k++ {
				b.WriteByte(req.orig[fFractional].ch)
			}
			continue
		}
		if req.typ[f] == 0 {
			b.WriteString(t)
			continue
		}
		reqCh, reqLen := req.orig[f].ch, req.orig[f].n
		if reqCh == 'E' && reqLen < 3 {
			reqLen = 3
		}
		adjLen := reqLen
		switch {
		case f == fMinute || f == fSecond || (f == fHour && flags&flagMatchHourLength == 0):
			adjLen = len(t)
		case spec != nil && reqCh != 'c' && reqCh != 'e':
			patNum, reqNum := r.typ > 0, req.typ[f] > 0
			if spec.orig[f].n == reqLen || patNum != reqNum {
				adjLen = len(t)
			}
		}
		c := reqCh
		if f == fHour || f == fMonth || f == fWeekday || (f == fYear && reqCh != 'Y') {
			c = t[0]
		}
		if c == 'E' && adjLen < 3 {
			c = 'e'
		}
		if f == fHour && g.hourChar != 0 {
			switch {
			case flags&flagCapJ != 0 || reqCh == g.hourChar:
				c = g.hourChar
			case reqCh == 'h' && g.hourChar == 'K':
				c = 'K'
			case reqCh == 'H' && g.hourChar == 'k':
				c = 'k'
			case reqCh == 'k' && g.hourChar == 'H':
				c = 'H'
			case reqCh == 'K' && g.hourChar == 'h':
				c = 'h'
			}
		}
		b.WriteString(strings.Repeat(string(c), adjLen))
	}
	return b.String()
}

func topBit(mask int) int {
	if mask == 0 {
		return 0
	}
	i := 0
	for mask != 0 {
		mask >>= 1
		i++
	}
	if i-1 > fZone {
		return fZone
	}
	return i - 1
}

// bestAppending is ICU's getBestAppending.
func (g *generator) bestAppending(req *skeleton, missing, flags int) string {
	if missing == 0 {
		return ""
	}
	e, info := g.bestRaw(req, missing)
	if e == nil {
		return ""
	}
	result := g.adjust(req, e.pattern, e, flags)
	last := 0
	const secFrac = 1<<fSecond | 1<<fFractional
	for info.missing != 0 {
		if last == info.missing {
			break
		}
		if info.missing&secFrac == 1<<fFractional && missing&secFrac == secFrac {
			result = g.adjust(req, result, e, flags|flagFixFractional)
			info.missing &^= 1 << fFractional
			continue
		}
		start := info.missing
		var e2 *ptnElem
		e2, info = g.bestRaw(req, info.missing)
		if e2 == nil {
			break
		}
		temp := g.adjust(req, e2.pattern, e2, flags)
		top := topBit(start &^ info.missing)
		if f := g.appendItems[top]; f != "" {
			name := "'" + g.appendNames[top] + "'"
			result = simpleFormat(f, result, temp, name)
		}
		last = info.missing
	}
	return result
}

// simpleFormat substitutes {0}, {1}, {2} in one pass (ICU's
// SimpleFormatter, which treats quoted text in the pattern as literal).
func simpleFormat(pat string, args ...string) string {
	var b strings.Builder
	for i := 0; i < len(pat); i++ {
		c := pat[i]
		if c == '{' && i+2 < len(pat) && pat[i+2] == '}' && pat[i+1] >= '0' && pat[i+1] <= '9' {
			if n := int(pat[i+1] - '0'); n < len(args) {
				b.WriteString(args[n])
				i += 2
				continue
			}
		}
		if c == '\'' {
			// '' is a literal quote; 'text' quotes braces.
			if i+1 < len(pat) && pat[i+1] == '\'' {
				b.WriteByte('\'')
				i++
				continue
			}
			if i+1 < len(pat) && (pat[i+1] == '{' || pat[i+1] == '}') {
				j := strings.IndexByte(pat[i+1:], '\'')
				if j >= 0 {
					b.WriteString(pat[i+1 : i+1+j])
					i += j + 1
					continue
				}
			}
		}
		b.WriteByte(c)
	}
	return b.String()
}

// mapMeta is ICU's mapSkeletonMetacharacters for j and J (V8 never
// passes C).
func (g *generator) mapMeta(skel string) (string, int) {
	var b strings.Builder
	flags := 0
	inQuote := false
	for i := 0; i < len(skel); i++ {
		c := skel[i]
		switch {
		case c == '\'':
			inQuote = !inQuote
		case inQuote:
		case c == 'j':
			extra := 0
			for i+1 < len(skel) && skel[i+1] == 'j' {
				extra++
				i++
			}
			hourLen := 1 + extra&1
			dpLen := 1
			if extra >= 2 {
				dpLen = 3 + extra>>1
			}
			hc := g.hourChar
			if hc == 'H' || hc == 'k' {
				dpLen = 0
			}
			b.WriteString(strings.Repeat("a", dpLen))
			b.WriteString(strings.Repeat(string(hc), hourLen))
		case c == 'J':
			b.WriteByte('H')
			flags |= flagCapJ
		default:
			b.WriteByte(c)
		}
	}
	return b.String(), flags
}

// bestPattern is ICU's getBestPattern(skeleton,
// UDATPG_MATCH_HOUR_FIELD_LENGTH), as V8 calls it.
func (g *generator) bestPattern(skel string) string {
	return g.bestPatternOpt(skel, flagMatchHourLength)
}

// bestPatternOpt is getBestPattern with match options (only
// flagMatchHourLength is supported).
func (g *generator) bestPatternOpt(skel string, opt int) string {
	mapped, flags := g.mapMeta(skel)
	flags |= opt
	req := newSkeleton(mapped)
	e, info := g.bestRaw(req, -1)
	if e != nil && info.missing == 0 && info.extra == 0 {
		return g.adjust(req, e.pattern, e, flags)
	}
	need := req.mask()
	datePat := g.bestAppending(req, need&dateMask, flags)
	timePat := g.bestAppending(req, need&timeMask, flags)
	if datePat == "" {
		return timePat
	}
	if timePat == "" {
		return datePat
	}
	style := 3
	switch req.base[fMonth].n {
	case 4:
		style = 1
		if req.base[fWeekday].n > 0 {
			style = 0
		}
	case 3:
		style = 2
	}
	return simpleFormat(g.dateTime[style], timePat, datePat)
}
