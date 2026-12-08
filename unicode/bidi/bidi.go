// Package bidi implements the Unicode Bidirectional Algorithm (UAX #9):
// it resolves embedding levels for mixed left-to-right and right-to-left
// text and reorders lines for display.
//
// Resolve takes UTF-8 text, splits it into paragraphs at paragraph
// separators, and computes a level for every code point. Lines are then
// reordered with Result.VisualRuns. Levels are reported per code point
// along with the byte offset of each code point.
package bidi

import (
	"git.radon.win/radon/radlib-go/internal/utf8g"
)

// Text is a string or byte slice.
type Text = utf8g.Text

// Class is a Bidi_Class value.
type Class uint8

// Bidi_Class values, in table order (see gen.go).
const (
	L Class = iota
	R
	AL
	EN
	ES
	ET
	AN
	CS
	NSM
	BN
	B
	S
	WS
	ON
	LRE
	LRO
	RLE
	RLO
	PDF
	LRI
	RLI
	FSI
	PDI
)

var classNames = [...]string{"L", "R", "AL", "EN", "ES", "ET", "AN", "CS", "NSM", "BN", "B", "S", "WS", "ON",
	"LRE", "LRO", "RLE", "RLO", "PDF", "LRI", "RLI", "FSI", "PDI"}

// String returns the Class as readable text.
func (c Class) String() string {
	if int(c) < len(classNames) {
		return classNames[c]
	}
	return "Class(?)"
}

// LookupClass returns the Bidi_Class of r.
func LookupClass(r rune) Class { return Class(classTable.Lookup(r) & 0x1F) }

func search(data string, r rune) (rune, bool) {
	n := len(data) / 6
	lo, hi := 0, n
	get := func(i int) rune {
		return rune(data[i])<<16 | rune(data[i+1])<<8 | rune(data[i+2])
	}
	for lo < hi {
		m := (lo + hi) / 2
		v := get(6 * m)
		switch {
		case v == r:
			return get(6*m + 3), true
		case v < r:
			lo = m + 1
		default:
			hi = m
		}
	}
	return 0, false
}

// Mirror returns the Bidi_Mirroring_Glyph of r: the character to display
// in place of r at an odd (right-to-left) level, such as ')' for '('.
func Mirror(r rune) (rune, bool) {
	if r < 0 || r > 0x10FFFF || mirrorBlocks[r>>14]&(1<<((r>>8)&63)) == 0 {
		return 0, false
	}
	return search(mirrorData, r)
}

// mirrorBlocks has a bit for each 256-character block holding a mirrored
// character, so text without mirrored characters skips the search.
var mirrorBlocks = func() (b [0x110000 >> 14]uint64) {
	for i := 0; i+6 <= len(mirrorData); i += 6 {
		r := rune(mirrorData[i])<<16 | rune(mirrorData[i+1])<<8 | rune(mirrorData[i+2])
		b[r>>14] |= 1 << ((r >> 8) & 63)
	}
	return
}()

// Direction selects how a paragraph's base level is chosen.
type Direction int

const (
	// Auto uses the first strong character (rules P2 and P3), falling back
	// to left-to-right.
	Auto Direction = iota
	LeftToRight
	RightToLeft
)

const maxDepth = 125

type bracket struct {
	typ uint8 // 0 none, 1 open, 2 close
	id  rune  // opening bracket, canonicalized
}

func canonBracket(r rune) rune {
	switch r {
	case 0x2329:
		return 0x3008
	case 0x232A:
		return 0x3009
	}
	return r
}

func bracketOf(r rune) bracket {
	t := uint8(classTable.Lookup(r)>>5) & 3
	switch t {
	case 1:
		return bracket{1, canonBracket(r)}
	case 2:
		o, _ := search(bracketData, r)
		return bracket{2, canonBracket(o)}
	}
	return bracket{}
}

// paragraph resolves one paragraph. cls holds the original classes; brk
// may be nil (no paired brackets). It returns the levels after rule I2
// (before L1) and the paragraph level.
type paragraph struct {
	initial        []Class
	types          []Class
	levels         []uint8
	brk            []bracket
	level          uint8
	matchPDI       []int   // for isolate initiators: index of matching PDI or -1
	matchIni       []int   // for PDIs: index of matching initiator or -1
	explicitLevels []uint8 // levels after X1-X9, before W1-I2
}

func isIsolateInit(c Class) bool { return c == LRI || c == RLI || c == FSI }
func removedByX9(c Class) bool {
	return c == LRE || c == RLE || c == LRO || c == RLO || c == PDF || c == BN
}

func newParagraph(cls []Class, brk []bracket, dir Direction) *paragraph {
	p := &paragraph{initial: cls, brk: brk}
	n := len(cls)
	p.types = make([]Class, n)
	copy(p.types, cls)
	p.levels = make([]uint8, n)
	p.matchIsolates()
	switch dir {
	case LeftToRight:
		p.level = 0
	case RightToLeft:
		p.level = 1
	default:
		p.level = 0
		if p.firstStrong(0, n) == 1 {
			p.level = 1
		}
	}
	p.explicit()
	p.explicitLevels = append([]uint8(nil), p.levels...)
	p.resolveRuns()
	return p
}

// matchIsolates implements BD9.
func (p *paragraph) matchIsolates() {
	n := len(p.initial)
	p.matchPDI = make([]int, n)
	p.matchIni = make([]int, n)
	var stack []int
	for i, c := range p.initial {
		p.matchPDI[i], p.matchIni[i] = -1, -1
		switch {
		case isIsolateInit(c):
			stack = append(stack, i)
		case c == PDI && len(stack) > 0:
			j := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			p.matchPDI[j] = i
			p.matchIni[i] = j
		case c == B:
			stack = stack[:0]
		}
	}
}

// firstStrong returns 0 for L, 1 for R/AL, or -1, skipping isolates
// (P2), within [from, to).
func (p *paragraph) firstStrong(from, to int) int {
	for i := from; i < to; i++ {
		switch c := p.initial[i]; {
		case c == L:
			return 0
		case c == R || c == AL:
			return 1
		case isIsolateInit(c):
			if m := p.matchPDI[i]; m >= 0 {
				i = m
			} else {
				return -1
			}
		case c == B:
			return -1
		}
	}
	return -1
}

// explicit implements X1-X8.
func (p *paragraph) explicit() {
	type entry struct {
		level    uint8
		override Class // ON, L or R
		isolate  bool
	}
	stack := make([]entry, 0, maxDepth+2)
	stack = append(stack, entry{p.level, ON, false})
	overflowIsolate, overflowEmbedding, validIsolate := 0, 0, 0
	for i, c := range p.initial {
		top := stack[len(stack)-1]
		switch c {
		case RLE, LRE, RLO, LRO:
			var nl uint8
			if c == RLE || c == RLO {
				nl = (top.level + 1) | 1
			} else {
				nl = (top.level + 2) &^ 1
			}
			p.levels[i] = top.level
			if nl <= maxDepth && overflowIsolate == 0 && overflowEmbedding == 0 {
				ov := ON
				if c == RLO {
					ov = R
				} else if c == LRO {
					ov = L
				}
				stack = append(stack, entry{nl, ov, false})
			} else if overflowIsolate == 0 {
				overflowEmbedding++
			}
		case RLI, LRI, FSI:
			p.levels[i] = top.level
			if top.override != ON {
				p.types[i] = top.override
			}
			rtl := c == RLI
			if c == FSI {
				end := p.matchPDI[i]
				if end < 0 {
					end = len(p.initial)
				}
				rtl = p.firstStrong(i+1, end) == 1
			}
			var nl uint8
			if rtl {
				nl = (top.level + 1) | 1
			} else {
				nl = (top.level + 2) &^ 1
			}
			if nl <= maxDepth && overflowIsolate == 0 && overflowEmbedding == 0 {
				validIsolate++
				stack = append(stack, entry{nl, ON, true})
			} else {
				overflowIsolate++
			}
		case PDI:
			if overflowIsolate > 0 {
				overflowIsolate--
			} else if validIsolate > 0 {
				overflowEmbedding = 0
				for !stack[len(stack)-1].isolate {
					stack = stack[:len(stack)-1]
				}
				stack = stack[:len(stack)-1]
				validIsolate--
			}
			top = stack[len(stack)-1]
			p.levels[i] = top.level
			if top.override != ON {
				p.types[i] = top.override
			}
		case PDF:
			if overflowIsolate > 0 {
			} else if overflowEmbedding > 0 {
				overflowEmbedding--
			} else if !top.isolate && len(stack) >= 2 {
				stack = stack[:len(stack)-1]
			}
			p.levels[i] = top.level
		case B:
			p.levels[i] = p.level
		case BN:
			p.levels[i] = top.level
		default:
			p.levels[i] = top.level
			if top.override != ON {
				p.types[i] = top.override
			}
		}
	}
	// X9: removed characters are treated as BN from here on.
	for i, c := range p.initial {
		if removedByX9(c) {
			p.types[i] = BN
		}
	}
}

func dirOf(level uint8) Class {
	if level&1 != 0 {
		return R
	}
	return L
}

// resolveRuns implements X10 and W1-I2 on each isolating run sequence.
func (p *paragraph) resolveRuns() {
	n := len(p.types)
	// Level runs over characters not removed by X9.
	var runs [][]int
	var cur []int
	for i := 0; i < n; i++ {
		if removedByX9(p.initial[i]) {
			continue
		}
		if len(cur) > 0 && p.explicitLevels[i] != p.explicitLevels[cur[0]] {
			runs = append(runs, cur)
			cur = nil
		}
		cur = append(cur, i)
	}
	if len(cur) > 0 {
		runs = append(runs, cur)
	}
	runOf := make(map[int]int, len(runs))
	for ri, r := range runs {
		runOf[r[0]] = ri
	}
	for _, r := range runs {
		first := r[0]
		if p.initial[first] == PDI && p.matchIni[first] >= 0 {
			continue // continues an earlier sequence
		}
		seq := append([]int(nil), r...)
		for {
			last := seq[len(seq)-1]
			if !isIsolateInit(p.initial[last]) {
				break
			}
			m := p.matchPDI[last]
			if m < 0 {
				break
			}
			ri, ok := runOf[m]
			if !ok {
				break
			}
			seq = append(seq, runs[ri]...)
		}
		p.resolveSequence(seq)
	}
	// Removed characters take the level of the preceding character.
	for i := 0; i < n; i++ {
		if removedByX9(p.initial[i]) {
			if i == 0 {
				p.levels[i] = p.level
			} else {
				p.levels[i] = p.levels[i-1]
			}
		}
	}
}

func (p *paragraph) resolveSequence(seq []int) {
	n := len(p.types)
	level := p.explicitLevels[seq[0]]
	// sos
	prevLevel := p.level
	for i := seq[0] - 1; i >= 0; i-- {
		if !removedByX9(p.initial[i]) {
			prevLevel = p.explicitLevels[i]
			break
		}
	}
	sos := dirOf(max(level, prevLevel))
	// eos
	last := seq[len(seq)-1]
	nextLevel := p.level
	if !isIsolateInit(p.initial[last]) {
		for i := last + 1; i < n; i++ {
			if !removedByX9(p.initial[i]) {
				nextLevel = p.explicitLevels[i]
				break
			}
		}
	}
	eos := dirOf(max(level, nextLevel))

	t := make([]Class, len(seq))
	for k, i := range seq {
		t[k] = p.types[i]
	}
	// W1
	for k := range t {
		if t[k] == NSM {
			if k == 0 {
				t[k] = sos
			} else if pc := t[k-1]; isIsolateInit(pc) || pc == PDI {
				t[k] = ON
			} else {
				t[k] = pc
			}
		}
	}
	// W2, W3
	lastStrong := sos
	for k := range t {
		switch t[k] {
		case L, R, AL:
			lastStrong = t[k]
		case EN:
			if lastStrong == AL {
				t[k] = AN
			}
		}
	}
	for k := range t {
		if t[k] == AL {
			t[k] = R
		}
	}
	// W4
	for k := 1; k+1 < len(t); k++ {
		switch {
		case t[k] == ES && t[k-1] == EN && t[k+1] == EN:
			t[k] = EN
		case t[k] == CS && t[k-1] == EN && t[k+1] == EN:
			t[k] = EN
		case t[k] == CS && t[k-1] == AN && t[k+1] == AN:
			t[k] = AN
		}
	}
	// W5
	for k := 0; k < len(t); k++ {
		if t[k] != ET {
			continue
		}
		e := k
		for e < len(t) && t[e] == ET {
			e++
		}
		if (k > 0 && t[k-1] == EN) || (e < len(t) && t[e] == EN) {
			for j := k; j < e; j++ {
				t[j] = EN
			}
		}
		k = e - 1
	}
	// W6
	for k := range t {
		if t[k] == ES || t[k] == ET || t[k] == CS {
			t[k] = ON
		}
	}
	// W7
	lastStrong = sos
	for k := range t {
		switch t[k] {
		case L, R:
			lastStrong = t[k]
		case EN:
			if lastStrong == L {
				t[k] = L
			}
		}
	}
	// N0
	if p.brk != nil {
		p.pairBrackets(seq, t, sos, level)
	}
	// N1, N2
	isNI := func(c Class) bool {
		return c == B || c == S || c == WS || c == ON || c == LRI || c == RLI || c == FSI || c == PDI
	}
	strongDir := func(c Class) Class {
		if c == EN || c == AN {
			return R
		}
		return c
	}
	e := dirOf(level)
	for k := 0; k < len(t); k++ {
		if !isNI(t[k]) {
			continue
		}
		j := k
		for j < len(t) && isNI(t[j]) {
			j++
		}
		before := sos
		if k > 0 {
			before = strongDir(t[k-1])
		}
		after := eos
		if j < len(t) {
			after = strongDir(t[j])
		}
		d := e
		if before == after && (before == L || before == R) {
			d = before
		}
		for x := k; x < j; x++ {
			t[x] = d
		}
		k = j - 1
	}
	// I1, I2
	for k, i := range seq {
		lv := p.levels[i]
		switch {
		case lv&1 == 0 && t[k] == R:
			lv++
		case lv&1 == 0 && (t[k] == AN || t[k] == EN):
			lv += 2
		case lv&1 == 1 && (t[k] == L || t[k] == EN || t[k] == AN):
			lv++
		}
		p.levels[i] = lv
		p.types[i] = t[k]
	}
}

// pairBrackets implements BD16 and N0.
func (p *paragraph) pairBrackets(seq []int, t []Class, sos Class, level uint8) {
	type opener struct {
		id  rune
		pos int
	}
	type pair struct{ open, close int }
	var stack []opener
	var pairs []pair
	for k, i := range seq {
		b := p.brk[i]
		if b.typ == 0 || t[k] != ON {
			continue
		}
		if b.typ == 1 {
			if len(stack) == 63 {
				break
			}
			stack = append(stack, opener{b.id, k})
			continue
		}
		for s := len(stack) - 1; s >= 0; s-- {
			if stack[s].id == b.id {
				pairs = append(pairs, pair{stack[s].pos, k})
				stack = stack[:s]
				break
			}
		}
	}
	if len(pairs) == 0 {
		return
	}
	// Sort by opening position (insertion sort; lists are short).
	for a := 1; a < len(pairs); a++ {
		for b := a; b > 0 && pairs[b].open < pairs[b-1].open; b-- {
			pairs[b], pairs[b-1] = pairs[b-1], pairs[b]
		}
	}
	e := dirOf(level)
	strong := func(c Class) Class {
		switch c {
		case L:
			return L
		case R, EN, AN:
			return R
		}
		return ON
	}
	for _, pr := range pairs {
		found := ON
		for k := pr.open + 1; k < pr.close; k++ {
			s := strong(t[k])
			if s == ON {
				continue
			}
			if s == e {
				found = e
				break
			}
			found = s
		}
		if found == ON {
			continue
		}
		d := found
		if found != e {
			// c.1/c.2: check the context before the opening bracket.
			ctx := sos
			for k := pr.open - 1; k >= 0; k-- {
				if s := strong(t[k]); s != ON {
					ctx = s
					break
				}
			}
			if ctx != found {
				d = e
			}
		}
		t[pr.open], t[pr.close] = d, d
		// NSMs following a bracket take its new type.
		for _, k := range []int{pr.open, pr.close} {
			for j := k + 1; j < len(t) && p.initial[seq[j]] == NSM; j++ {
				t[j] = d
			}
		}
	}
}

// lineLevels applies rule L1 to levels[start:end] and returns the result.
func lineLevels(initial []Class, levels []uint8, para uint8, start, end int) []uint8 {
	out := make([]uint8, end-start)
	copy(out, levels[start:end])
	trailing := true
	for i := end - 1; i >= start; i-- {
		c := initial[i]
		switch {
		case c == S || c == B:
			out[i-start] = para
			trailing = true
		case trailing && (c == WS || isIsolateInit(c) || c == PDI || removedByX9(c)):
			out[i-start] = para
		default:
			trailing = false
		}
	}
	return out
}

// reorder applies rule L2 to line levels and returns the visual order as
// indices into levels.
func reorder(levels []uint8) []int {
	n := len(levels)
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	if n == 0 {
		return order
	}
	hi, lowOdd := uint8(0), uint8(255)
	for _, l := range levels {
		hi = max(hi, l)
		if l&1 == 1 {
			lowOdd = min(lowOdd, l)
		}
	}
	for lv := hi; lv >= lowOdd && lv > 0; lv-- {
		for i := 0; i < n; {
			if levels[order[i]] < lv {
				i++
				continue
			}
			j := i
			for j < n && levels[order[j]] >= lv {
				j++
			}
			for a, b := i, j-1; a < b; a, b = a+1, b-1 {
				order[a], order[b] = order[b], order[a]
			}
			i = j
		}
	}
	return order
}
