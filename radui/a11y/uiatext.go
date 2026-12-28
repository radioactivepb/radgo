package a11y

// The Text pattern of the Windows adapter, basic form (UIA_DESIGN.md
// section 4.3): ITextProvider on text fields and areas, and
// ITextRangeProvider objects over UTF-16 offsets. No build tag; tested
// with the fake client.
//
// A range is its own COM object holding its element's window, node ID
// and role and two offsets in UTF-16 units, under its own mutex (UIA may
// call one range from several threads). It reads the node's current
// Text on every call and clamps its offsets, so a range that outlives an
// edit stays valid. Units: Character (grapheme cluster), Word, Format
// (the runs of Text.Runs, else Word), Line (the visual lines when
// Text.Lines is set, else "\n" lines), Paragraph ("\n" lines), Document
// (Page too). Attributes and link elements come from Text.Runs
// (uiaattr.go); without runs only IsReadOnly is served, and for the rest
// GetAttributeValue answers UIA's reserved "not supported" value and
// FindAttribute finds nothing.

import (
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/words"
)

// uiaRange is the impl of a text range object.
type uiaRange struct {
	w    *uiaWin
	id   uint64
	role Role

	mu         sync.Mutex
	start, end int // UTF-16 units, start <= end
}

// maxMoves bounds the unit steps of one Move or MoveEndpointByUnit.
const maxMoves = 1 << 20

func bindTextMethods(set func(ifaceIndex, string, func(*comObject, *callArgs) uintptr)) {
	set(uiText, "GetSelection", textGetSelection)
	set(uiText, "GetVisibleRanges", textVisibleRanges)
	set(uiText, "RangeFromChild", textRangeFromChild)
	set(uiText, "RangeFromPoint", textRangeFromPoint)
	set(uiText, "get_DocumentRange", textDocumentRange)
	set(uiText, "get_SupportedTextSelection", func(o *comObject, a *callArgs) uintptr {
		c, hr := pattern(o, uiText, false)
		if hr != sOK {
			return uintptr(hr)
		}
		v := int32(supportedTextSelectionSingle)
		if !accepts(c.n, SetSelection) {
			v = supportedTextSelectionNone
		}
		writeI4(a, 0, v)
		return uintptr(sOK)
	})

	set(uiTextRange, "Clone", rangeClone)
	set(uiTextRange, "Compare", rangeCompare)
	set(uiTextRange, "CompareEndpoints", rangeCompareEndpoints)
	set(uiTextRange, "ExpandToEnclosingUnit", rangeExpand)
	set(uiTextRange, "FindAttribute", rangeFindAttribute)
	set(uiTextRange, "FindText", rangeFindText)
	set(uiTextRange, "GetAttributeValue", rangeAttribute)
	set(uiTextRange, "GetBoundingRectangles", rangeBounds)
	set(uiTextRange, "GetEnclosingElement", rangeEnclosing)
	set(uiTextRange, "GetText", rangeGetText)
	set(uiTextRange, "Move", rangeMove)
	set(uiTextRange, "MoveEndpointByUnit", rangeMoveEndpointByUnit)
	set(uiTextRange, "MoveEndpointByRange", rangeMoveEndpointByRange)
	set(uiTextRange, "Select", rangeSelect)
	set(uiTextRange, "AddToSelection", func(o *comObject, a *callArgs) uintptr { return orInvalid(rangeCheck(o)) })
	set(uiTextRange, "RemoveFromSelection", func(o *comObject, a *callArgs) uintptr { return orInvalid(rangeCheck(o)) })
	set(uiTextRange, "ScrollIntoView", func(o *comObject, a *callArgs) uintptr { return rangeCheck(o) })
	set(uiTextRange, "GetChildren", rangeChildren)
}

func orInvalid(hr uintptr) uintptr {
	if hresult(hr) == sOK {
		return uintptr(uiaEInvalidOperation)
	}
	return hr
}

// --- UTF-16 offsets ---

// u16Len is the length of s in UTF-16 units.
func u16Len(s string) int {
	n := 0
	for _, r := range s {
		n += max(utf16.RuneLen(r), 1) // invalid bytes decode as U+FFFD
	}
	return n
}

// u16ToByte converts a UTF-16 offset in s to a byte offset, rounding
// down to the start of a character (an offset inside a surrogate pair).
func u16ToByte(s string, u int) int {
	if u <= 0 {
		return 0
	}
	n := 0
	for i, r := range s {
		k := max(utf16.RuneLen(r), 1)
		if n+k > u {
			return i
		}
		n += k
	}
	return len(s)
}

// byteToU16 converts a byte offset in s to a UTF-16 offset.
func byteToU16(s string, b int) int {
	b = max(0, min(b, len(s)))
	for b > 0 && b < len(s) && !utf8.RuneStart(s[b]) {
		b--
	}
	return u16Len(s[:b])
}

// --- units, in byte offsets ---

// unitOf maps a TextUnit onto the units served (section 4.3).
func unitOf(u int32) int32 {
	switch u {
	case textUnitCharacter, textUnitWord, textUnitLine, textUnitParagraph:
		return u
	case textUnitFormat:
		return textUnitWord
	}
	return textUnitDocument
}

// prevRune is the start of the character before byte offset b.
func prevRune(s string, b int) int {
	_, n := utf8.DecodeLastRuneInString(s[:b])
	return b - n
}

// enclosing is the unit of tx around byte offset b: [start, end). At the
// end of a non-empty text it is the last unit.
func enclosing(tx *Text, unit int32, b int) (int, int) {
	s := tx.Value
	if len(s) == 0 {
		return 0, 0
	}
	b = max(0, min(b, len(s)))
	if b == len(s) {
		b = prevRune(s, b)
	}
	for b > 0 && !utf8.RuneStart(s[b]) {
		b--
	}
	if unit == textUnitFormat && tx.Runs != nil {
		return formatSpan(tx, b)
	}
	switch unitOf(unit) {
	case textUnitCharacter, textUnitWord:
		bs := segBounds(s, unitOf(unit))
		// The last boundary at or before b, and the one after it.
		k, _ := slices.BinarySearch(bs, int32(b+1))
		return int(bs[k-1]), int(bs[k])
	case textUnitLine:
		if len(tx.Lines) > 0 {
			return lineSpan(s, tx.Lines, b)
		}
		return hardLine(s, b)
	case textUnitParagraph:
		return hardLine(s, b)
	}
	return 0, len(s)
}

// segIndex caches the Character or Word boundaries of the last text
// asked for, so a Move of count steps costs O(count) after one O(n)
// pass, not O(line length) per step (review 2, U1). Texts are compared
// by value; a snapshot's unchanged text is the same string, which
// compares in O(1).
var segIndex struct {
	sync.Mutex
	s  [2]string
	at [2][]int32
}

// segBounds is every grapheme (unit Character) or word boundary of s,
// 0 and len(s) included, in order. As in Word and the browsers, a word
// takes the spaces after it, so that Narrator does not stop on them;
// spaces at the start of a line and line breaks stand alone. Segmenting the whole text equals
// segmenting from each "\n" line start, because both break after every
// line break (UAX #29 GB4, WB3a).
func segBounds(s string, unit int32) []int32 {
	k, segs := 0, segment.Graphemes(s)
	if unit == textUnitWord {
		k, segs = 1, segment.WordsOptions(s, &words.Options)
	}
	segIndex.Lock()
	if bs := segIndex.at[k]; bs != nil && segIndex.s[k] == s {
		segIndex.Unlock()
		return bs
	}
	segIndex.Unlock()
	bs := []int32{0}
	p := 0
	word := false // the last boundary ends a word, not spaces or a line break
	for seg := range segs {
		// Invalid UTF-8 can end a segment inside what counts as one
		// character elsewhere; the boundary moves to the next start.
		if p += len(seg); p < len(s) && !utf8.RuneStart(s[p]) {
			continue
		}
		if unit == textUnitWord && isBlank(seg) && word {
			bs[len(bs)-1] = int32(p)
			continue
		}
		bs = append(bs, int32(p))
		word = !isBlank(seg) && !strings.ContainsAny(seg, lineBreaks)
	}
	segIndex.Lock()
	segIndex.s[k], segIndex.at[k] = s, bs
	segIndex.Unlock()
	return bs
}

// lineBreaks are the characters that end a line in UAX #29 (WB3a).
const lineBreaks = "\n\r\v\f\u0085\u2028\u2029"

// isBlank reports whether s is spaces and tabs, with no line break.
func isBlank(s string) bool {
	for _, r := range s {
		if !unicode.IsSpace(r) || strings.ContainsRune(lineBreaks, r) {
			return false
		}
	}
	return s != ""
}

// nextBoundary is the first unit boundary after b, or -1 at the end.
func nextBoundary(tx *Text, unit int32, b int) int {
	if b >= len(tx.Value) {
		return -1
	}
	_, en := enclosing(tx, unit, b)
	if en <= b {
		return len(tx.Value)
	}
	return en
}

// prevBoundary is the last unit boundary before b, or -1 at the start.
func prevBoundary(tx *Text, unit int32, b int) int {
	if b <= 0 {
		return -1
	}
	st, _ := enclosing(tx, unit, prevRune(tx.Value, min(b, len(tx.Value))))
	return st
}

// moveBy moves byte offset b by count unit boundaries and reports how
// many it moved.
func moveBy(tx *Text, unit int32, b, count int) (int, int) {
	moved := 0
	for moved < min(abs(count), maxMoves) {
		var nb int
		if count > 0 {
			nb = nextBoundary(tx, unit, b)
		} else {
			nb = prevBoundary(tx, unit, b)
		}
		if nb < 0 {
			break
		}
		b = nb
		moved++
	}
	if count < 0 {
		moved = -moved
	}
	return b, moved
}

func abs(x int) int {
	if x < 0 {
		return -x
	}
	return x
}

// --- resolving ranges ---

// rangeCtx is a range's element and text at the time of a call.
type rangeCtx struct {
	r    *uiaRange
	c    uiaCall
	tx   *Text
	s    string
	bs   int // the range in bytes
	be   int
	u16n int
}

// resolve reads the range's node; the caller holds r.mu. Offsets are
// clamped to the current text.
func (r *uiaRange) resolve() (rc rangeCtx, hr hresult) {
	s := r.w.snap.Load()
	if s == nil {
		return rc, uiaEElementNotAvailable
	}
	n := s.node(r.id)
	if n == nil || n.Role != r.role || n.Text == nil || n.Role == RolePassword {
		return rc, uiaEElementNotAvailable
	}
	rc.r, rc.tx, rc.s = r, n.Text, n.Text.Value
	rc.c = uiaCall{w: r.w, s: s, n: n, id: r.id}
	rc.u16n = u16Len(rc.s)
	r.start = max(0, min(r.start, rc.u16n))
	r.end = max(r.start, min(r.end, rc.u16n))
	rc.bs, rc.be = u16ToByte(rc.s, r.start), u16ToByte(rc.s, r.end)
	return rc, sOK
}

// setBytes stores a range given in bytes, in order.
func (rc *rangeCtx) setBytes(bs, be int) {
	if be < bs {
		bs, be = be, bs
	}
	rc.r.start, rc.r.end = byteToU16(rc.s, bs), byteToU16(rc.s, be)
	rc.bs, rc.be = bs, be
}

func rangeOf(o *comObject) (*uiaRange, hresult) {
	r, ok := o.impl.(*uiaRange)
	if !ok {
		return nil, eNotImpl
	}
	return r, sOK
}

// rangeCheck answers S_OK while the range's element still exists.
func rangeCheck(o *comObject) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	_, hr = r.resolve()
	return uintptr(hr)
}

// otherRange finds the range object behind an ITextRangeProvider
// pointer a client passed in; it must be one of ours, over the same
// element.
func otherRange(r *uiaRange, p uintptr) (*uiaRange, bool) {
	if p == 0 {
		return nil, false
	}
	o := lookup(p, uiTextRange)
	if o == nil {
		return nil, false
	}
	q, ok := o.impl.(*uiaRange)
	if !ok || q.w != r.w || q.id != r.id || q.role != r.role {
		return nil, false
	}
	return q, true
}

// otherEnds finds the range p names (otherRange) and reads its offsets.
// It is called before r's lock is taken, and holds q's lock only while
// it reads, so no thread ever holds two range locks: two threads that
// compare a with b and b with a cannot deadlock (#305). When q is r
// itself its offsets are not read here; the caller reads them under
// r's lock (sameEnds).
func otherEnds(r *uiaRange, p uintptr) (q *uiaRange, qs, qe int, ok bool) {
	q, ok = otherRange(r, p)
	if !ok || q == r {
		return q, 0, 0, ok
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	return q, q.start, q.end, true
}

// sameEnds returns qs, qe, or r's offsets when q is r; r's lock is held.
func sameEnds(r, q *uiaRange, qs, qe int) (int, int) {
	if q == r {
		return r.start, r.end
	}
	return qs, qe
}

// newRangeObj makes a range object over node c with UTF-16 offsets.
func newRangeObj(w *uiaWin, id uint64, role Role, start, end int) *comObject {
	return newTextRange(&uiaRange{w: w, id: id, role: role, start: start, end: end})
}

// giveRanges writes a VT_UNKNOWN SAFEARRAY of the given ranges to out
// parameter k and drops our references.
func giveRanges(a *callArgs, k int, objs ...*comObject) uintptr {
	for _, o := range objs {
		if o == nil {
			for _, o := range objs {
				if o != nil {
					o.release()
				}
			}
			return uintptr(eOutOfMemory)
		}
	}
	sa := newUnknownArray(objs)
	for _, o := range objs {
		o.release()
	}
	if sa == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(k), sa)
	return uintptr(sOK)
}

// --- ITextProvider ---

func textGetSelection(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiText, false)
	if hr != sOK {
		return uintptr(hr)
	}
	tx := c.n.Text
	st, en := tx.SelStart, tx.SelEnd
	if st == en {
		st, en = tx.Caret, tx.Caret
	}
	if en < st {
		st, en = en, st
	}
	return giveRanges(a, 0, newRangeObj(c.w, c.id, c.n.Role, byteToU16(tx.Value, st), byteToU16(tx.Value, en)))
}

func textVisibleRanges(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiText, false)
	if hr != sOK {
		return uintptr(hr)
	}
	return giveRanges(a, 0, newRangeObj(c.w, c.id, c.n.Role, 0, u16Len(c.n.Text.Value)))
}

func textDocumentRange(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiText, false)
	if hr != sOK {
		return uintptr(hr)
	}
	r := newRangeObj(c.w, c.id, c.n.Role, 0, u16Len(c.n.Text.Value))
	if r == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 0, r, uiTextRange)
	return uintptr(sOK)
}

func textRangeFromPoint(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiText, false)
	if hr != sOK {
		return uintptr(hr)
	}
	pt, ok := a.point(0)
	if !ok || math.IsNaN(pt.x) || math.IsNaN(pt.y) {
		return uintptr(eInvalidArg)
	}
	x, y := c.w.screen(c.s, c.id).fromScreen(pt.x, pt.y)
	b := nearestOffset(c.n.Text, x, y)
	u := byteToU16(c.n.Text.Value, b)
	r := newRangeObj(c.w, c.id, c.n.Role, u, u)
	if r == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 1, r, uiTextRange)
	return uintptr(sOK)
}

// nearestOffset is the byte offset of the character at (x, y), or the
// caret position nearest to it on the nearest line; 0 with no lines.
func nearestOffset(tx *Text, x, y float64) int {
	if b := offsetAt(tx, x, y); b >= 0 {
		return b
	}
	best, bestD := -1, math.Inf(1)
	for k := range tx.Lines {
		ln := &tx.Lines[k]
		d := 0.0
		if y < ln.Bounds.Y {
			d = ln.Bounds.Y - y
		} else if y >= ln.Bounds.Y+ln.Bounds.H {
			d = y - (ln.Bounds.Y + ln.Bounds.H)
		}
		if d < bestD {
			best, bestD = k, d
		}
	}
	if best < 0 {
		return 0
	}
	ln := &tx.Lines[best]
	b, bd := ln.Start, math.Inf(1)
	for i := ln.xStart(); i <= min(ln.End, ln.xEnd()); i++ {
		if cx := ln.at(i); !math.IsNaN(cx) && math.Abs(cx-x) < bd {
			b, bd = i, math.Abs(cx-x)
		}
	}
	return max(0, min(b, len(tx.Value)))
}

// --- ITextRangeProvider ---

func rangeClone(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	r.mu.Lock()
	st, en := r.start, r.end
	r.mu.Unlock()
	q := newRangeObj(r.w, r.id, r.role, st, en)
	if q == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 0, q, uiTextRange)
	return uintptr(sOK)
}

func rangeCompare(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	q, qs, qe, ok := otherEnds(r, a.word(0))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, hr := r.resolve(); hr != sOK {
		return uintptr(hr)
	}
	same := false
	if ok {
		qs, qe = sameEnds(r, q, qs, qe)
		same = qs == r.start && qe == r.end
	} else if a.word(0) == 0 {
		return uintptr(eInvalidArg)
	}
	writeBOOL(a, 1, same)
	return uintptr(sOK)
}

func rangeCompareEndpoints(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	q, qs, qe, ok := otherEnds(r, a.word(1))
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, hr := r.resolve(); hr != sOK {
		return uintptr(hr)
	}
	if !ok {
		return uintptr(eInvalidArg)
	}
	qs, qe = sameEnds(r, q, qs, qe)
	mine, theirs := r.start, qs
	if a.i32(0) == textEndpointEnd {
		mine = r.end
	}
	if a.i32(2) == textEndpointEnd {
		theirs = qe
	}
	writeI4(a, 3, int32(max(-1<<30, min(1<<30, mine-theirs))))
	return uintptr(sOK)
}

func rangeExpand(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	rc, hr := r.resolve()
	if hr != sOK {
		return uintptr(hr)
	}
	st, en := enclosing(rc.tx, a.i32(0), rc.bs)
	rc.setBytes(st, en)
	return uintptr(sOK)
}

func rangeFindText(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	needle, ok := bstrString(a.word(0), maxInUnits)
	if !ok {
		return uintptr(eInvalidArg)
	}
	backward, fold := a.i32(1) != 0, a.i32(2) != 0
	r.mu.Lock()
	rc, hr := r.resolve()
	r.mu.Unlock()
	if hr != sOK {
		return uintptr(hr)
	}
	if needle == "" {
		return uintptr(eInvalidArg)
	}
	hay := rc.s[rc.bs:rc.be]
	at := -1
	switch {
	case !fold && backward:
		at = strings.LastIndex(hay, needle)
	case !fold:
		at = strings.Index(hay, needle)
	default:
		at = indexFold(hay, needle, backward)
	}
	if at < 0 {
		return uintptr(sOK) // NULL: not found
	}
	bs := rc.bs + at
	q := newRangeObj(r.w, r.id, r.role, byteToU16(rc.s, bs), byteToU16(rc.s, bs+len(needle)))
	if q == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 3, q, uiTextRange)
	return uintptr(sOK)
}

// foldRune is the smallest rune of r's simple case-folding orbit, so two
// runes are equal under strings.EqualFold exactly when their foldRunes
// are.
func foldRune(r rune) rune {
	m := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		m = min(m, f)
	}
	return m
}

// indexFold is the byte offset of the first (or with backward, the last)
// substring of hay that is len(needle) bytes long and equal to needle
// under strings.EqualFold, or -1. It is a KMP search over case-folded
// runes, so it costs O(len(hay) + len(needle)) whatever the client's
// needle (review 2, U3).
func indexFold(hay, needle string, backward bool) int {
	if len(needle) > len(hay) {
		return -1
	}
	var pat []rune
	for _, r := range needle {
		pat = append(pat, foldRune(r))
	}
	fail := make([]int, len(pat)) // KMP failure function
	for i, k := 1, 0; i < len(pat); i++ {
		for k > 0 && pat[i] != pat[k] {
			k = fail[k-1]
		}
		if pat[i] == pat[k] {
			k++
		}
		fail[i] = k
	}
	// starts[j%len(pat)] is the byte offset where the rune j runes back
	// began, to find a match's start in O(1).
	starts := make([]int, len(pat))
	at, k, j := -1, 0, 0
	for i, r := range hay {
		starts[j%len(pat)] = i
		j++
		f := foldRune(r)
		for k > 0 && f != pat[k] {
			k = fail[k-1]
		}
		if f == pat[k] {
			k++
		}
		if k == len(pat) {
			k = fail[k-1]
			st := starts[(j-len(pat))%len(pat)]
			_, n := utf8.DecodeRuneInString(hay[i:])
			if i+n-st == len(needle) {
				at = st
				if !backward {
					return at
				}
			}
		}
	}
	return at
}

// lineRects are the boxes of [bs, be) on each line it touches, in window
// coordinates; a degenerate range gets a zero-width box at its caret.
func lineRects(tx *Text, bs, be int) []gfx.Rect {
	var out []gfx.Rect
	for k := range tx.Lines {
		ln := &tx.Lines[k]
		if be < ln.Start || bs > ln.End || bs == be && (bs < ln.Start || bs > ln.End) {
			continue
		}
		if bs != be && (be <= ln.Start && ln.Start != ln.End || bs >= ln.End && ln.Start != ln.End) {
			continue
		}
		l, r := ln.caretSpan(max(bs, ln.Start), min(be, ln.End))
		out = append(out, gfx.Rect{X: l, Y: ln.Bounds.Y, W: r - l, H: ln.Bounds.H})
		if bs == be {
			break
		}
	}
	return out
}

func rangeBounds(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	r.mu.Lock()
	rc, hr := r.resolve()
	r.mu.Unlock()
	if hr != sOK {
		return uintptr(hr)
	}
	rects := lineRects(rc.tx, rc.bs, rc.be)
	m := r.w.screen(rc.c.s, r.id)
	v := make([]float64, 0, 4*len(rects))
	for _, b := range rects {
		sr := m.toScreen(b)
		v = append(v, sr.left, sr.top, sr.width, sr.height)
	}
	sa := newFloat64Array(v)
	if sa == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(0), sa)
	return uintptr(sOK)
}

func rangeGetText(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	limit := a.i32(0)
	if limit < -1 {
		return uintptr(eInvalidArg)
	}
	r.mu.Lock()
	rc, hr := r.resolve()
	st, en := r.start, r.end
	r.mu.Unlock()
	if hr != sOK {
		return uintptr(hr)
	}
	if limit >= 0 && en-st > int(limit) {
		en = st + int(limit)
	}
	b := newBSTR(rc.s[u16ToByte(rc.s, st):u16ToByte(rc.s, en)])
	if b == 0 {
		return uintptr(eOutOfMemory)
	}
	writeWord(a.out(1), b)
	return uintptr(sOK)
}

// rangeMove is Move(unit, count): a degenerate range moves by count
// boundaries; any other range is first normalized to the unit holding
// its start, moved by count units, and covers that unit.
func rangeMove(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	unit, count := a.i32(0), int(a.i32(1))
	r.mu.Lock()
	defer r.mu.Unlock()
	rc, hr := r.resolve()
	if hr != sOK {
		return uintptr(hr)
	}
	if count == 0 {
		writeI4(a, 2, 0)
		return uintptr(sOK)
	}
	if rc.bs == rc.be {
		b, moved := moveBy(rc.tx, unit, rc.bs, count)
		rc.setBytes(b, b)
		writeI4(a, 2, int32(moved))
		return uintptr(sOK)
	}
	st, _ := enclosing(rc.tx, unit, rc.bs)
	b, moved := moveBy(rc.tx, unit, st, count)
	if b >= len(rc.s) && moved > 0 {
		// Moved past the last unit: back to the last one.
		b, moved = prevBoundary(rc.tx, unit, len(rc.s)), moved-1
		if b < 0 {
			b = 0
		}
	}
	_, en := enclosing(rc.tx, unit, b)
	rc.setBytes(b, max(b, en))
	writeI4(a, 2, int32(moved))
	return uintptr(sOK)
}

func rangeMoveEndpointByUnit(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	ep, unit, count := a.i32(0), a.i32(1), int(a.i32(2))
	r.mu.Lock()
	defer r.mu.Unlock()
	rc, hr := r.resolve()
	if hr != sOK {
		return uintptr(hr)
	}
	from := rc.bs
	if ep == textEndpointEnd {
		from = rc.be
	}
	b, moved := moveBy(rc.tx, unit, from, count)
	if ep == textEndpointEnd && count == 1 && rc.bs == rc.be && unitOf(unit) == textUnitWord {
		b = max(b, linkEndFrom(rc.tx, from))
	}
	setEndpoint(&rc, ep, b)
	writeI4(a, 3, int32(moved))
	return uintptr(sOK)
}

// setEndpoint moves one endpoint to byte offset b; if it crosses the
// other, the range collapses there.
func setEndpoint(rc *rangeCtx, ep int32, b int) {
	if ep == textEndpointEnd {
		if b < rc.bs {
			rc.setBytes(b, b)
		} else {
			rc.setBytes(rc.bs, b)
		}
		return
	}
	if b > rc.be {
		rc.setBytes(b, b)
	} else {
		rc.setBytes(b, rc.be)
	}
}

// linkEndFrom is the end of the link that starts at byte offset b, or 0.
//
// Narrator, arriving at a link in scan mode from below, reads it a word at
// a time by moving the end of an empty range, and says "link" once more
// before the last word (#316). Taken from its first letter, the link is
// therefore one word here. Ctrl+arrow word reading uses
// ExpandToEnclosingUnit and Move, which still stop at every word.
func linkEndFrom(t *Text, b int) int {
	links := textLinks(t)
	i := sort.Search(len(links), func(k int) bool { return links[k].start >= b })
	if i == len(links) || links[i].start != b {
		return 0
	}
	return links[i].end
}

func rangeMoveEndpointByRange(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	q, qs, qe, ok := otherEnds(r, a.word(1))
	r.mu.Lock()
	defer r.mu.Unlock()
	rc, hr := r.resolve()
	if hr != sOK {
		return uintptr(hr)
	}
	if !ok {
		return uintptr(eInvalidArg)
	}
	qs, qe = sameEnds(r, q, qs, qe)
	u := qs
	if a.i32(2) == textEndpointEnd {
		u = qe
	}
	setEndpoint(&rc, a.i32(0), u16ToByte(rc.s, min(u, rc.u16n)))
	return uintptr(sOK)
}

func rangeSelect(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	if r.w.ad.closed.Load() || r.w.removed.Load() {
		return uintptr(uiaEElementNotAvailable)
	}
	r.mu.Lock()
	rc, hr := r.resolve()
	r.mu.Unlock()
	if hr != sOK {
		return uintptr(hr)
	}
	if rc.c.n.States&Disabled != 0 {
		return uintptr(uiaEElementNotEnabled)
	}
	return rc.c.request(Request{Kind: SetSelection, Start: rc.bs, End: rc.be})
}
