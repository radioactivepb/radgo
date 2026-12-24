package a11y

// The formatting and links of a Text with Runs, as the Text pattern
// serves them: the Format unit, GetAttributeValue, FindAttribute and the
// link elements inside a range. No build tag; tested with the fake
// client.

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Text attribute IDs, style IDs and the values they take, from
// UIAutomationClient.h.
const (
	uiaFontNameAttributeID           = 40005
	uiaFontWeightAttributeID         = 40007
	uiaIsItalicAttributeID           = 40014
	uiaIsReadOnlyAttributeID         = 40015
	uiaStrikethroughStyleAttributeID = 40026
	uiaAnnotationTypesAttributeID    = 40031
	uiaStyleIDAttributeID            = 40034

	uiaStyleHeading1     = 70001 // to Heading9, 70009
	uiaStyleNormal       = 70012
	uiaStyleQuote        = 70014
	uiaStyleBulletedList = 70015
	uiaStyleNumberedList = 70016

	uiaAnnotationSpellingError = 60001

	uiaLineSingle = 1
)

// formatSpan is the Format unit around byte offset b: the text between
// the nearest places where a run starts or ends. Such a place before a
// line break moves past it, so the break stays with the text it ends. A
// place inside a link does not count: Narrator says "link" for every unit,
// so a link with a bold word would be read as three (#296).
func formatSpan(t *Text, b int) (int, int) {
	s := t.Value
	n := 2 * len(t.Runs)
	at := func(k int) int {
		p := t.Runs[k/2].Start
		if k%2 == 1 {
			p = t.Runs[k/2].End
		}
		p = max(0, min(p, len(s)))
		for p < len(s) && s[p] == '\n' {
			p++
		}
		return p
	}
	links := textLinks(t)
	usable := func(p int) bool {
		if p <= 0 || p >= len(s) || !utf8.RuneStart(s[p]) {
			return false
		}
		i := sort.Search(len(links), func(k int) bool { return links[k].end > p })
		return i == len(links) || links[i].start >= p
	}
	j := sort.Search(n, func(k int) bool { return at(k) > b })
	start, end := 0, len(s)
	for k := j - 1; k >= 0; k-- {
		if p := at(k); p <= b && usable(p) {
			start = p
			break
		}
	}
	for k := j; k < n; k++ {
		if p := at(k); p > b && usable(p) {
			end = p
			break
		}
	}
	return start, end
}

// attrValue is the value of one attribute, comparable with ==. The zero
// value is UIA's "not supported".
type attrValue struct {
	vt uint16
	n  int32
	s  string
}

// attrOf is the value of attribute id over run r; ok is false for an
// attribute that is not served.
func attrOf(r TextRun, id int32) (v attrValue, ok bool) {
	flag := func(a TextAttr, on, off int32) int32 {
		if r.Attrs&a != 0 {
			return on
		}
		return off
	}
	switch id {
	case uiaFontWeightAttributeID:
		return attrValue{vt: vtI4, n: flag(TextBold, 700, 400)}, true
	case uiaIsItalicAttributeID:
		return attrValue{vt: vtBool, n: flag(TextItalic, 1, 0)}, true
	case uiaStrikethroughStyleAttributeID:
		return attrValue{vt: vtI4, n: flag(TextStrikethrough, uiaLineSingle, 0)}, true
	case uiaFontNameAttributeID:
		// Only code's family is known.
		if r.Attrs&TextCode != 0 {
			return attrValue{vt: vtBSTR, s: "monospace"}, true
		}
		return attrValue{}, true
	case uiaAnnotationTypesAttributeID:
		return attrValue{vt: vtArray | vtI4, n: flag(TextMisspelled, uiaAnnotationSpellingError, 0)}, true
	case uiaStyleIDAttributeID:
		n := int32(uiaStyleNormal)
		switch {
		case r.Heading > 0:
			n = uiaStyleHeading1 + int32(min(r.Heading, 9)) - 1
		case r.Block == TextBlockBulleted:
			n = uiaStyleBulletedList
		case r.Block == TextBlockNumbered:
			n = uiaStyleNumberedList
		case r.Block == TextBlockQuote:
			n = uiaStyleQuote
		}
		return attrValue{vt: vtI4, n: n}, true
	}
	return attrValue{}, false
}

// onlyBreaks reports whether s is nothing but line breaks, which carry no
// formatting of their own.
func onlyBreaks(s string) bool {
	for i := range len(s) {
		if s[i] != '\n' {
			return false
		}
	}
	return s != ""
}

// attrPieces calls f with each stretch of [bs, be) that has one run, in
// order, until f returns false. breaks marks a stretch of line breaks.
func attrPieces(t *Text, bs, be int, f func(r TextRun, start, end int, breaks bool) bool) {
	for at := bs; at < be; {
		r := textSpan(t, at)
		end := max(at+1, min(r.End, be))
		if !f(r, at, end, onlyBreaks(t.Value[at:end])) {
			return
		}
		at = end
	}
}

// rangeValue is the value of attribute id over [bs, be); mixed is true
// when it has more than one. Line breaks count only in a range of nothing
// else, and white space at the end only in a range of white space: a word
// unit has the spaces after it, and they seldom have the word's format.
func rangeValue(t *Text, id int32, bs, be int) (v attrValue, mixed, ok bool) {
	if v, ok = attrOf(textSpan(t, bs), id); !ok {
		return v, false, false
	}
	if n := len(strings.TrimRightFunc(t.Value[bs:be], unicode.IsSpace)); n > 0 {
		be = bs + n
	}
	seen := false
	attrPieces(t, bs, be, func(r TextRun, _, _ int, breaks bool) bool {
		if breaks {
			return true
		}
		w, _ := attrOf(r, id)
		if !seen {
			v, seen = w, true
			return true
		}
		mixed = w != v
		return !mixed
	})
	return v, mixed, true
}

// findAttr is the first stretch of [bs, be), or with backward the last,
// over which match holds.
func findAttr(t *Text, id int32, bs, be int, backward bool, match func(attrValue) bool) (start, end int, found bool) {
	open := false
	attrPieces(t, bs, be, func(r TextRun, s, e int, breaks bool) bool {
		if breaks {
			return true
		}
		if v, _ := attrOf(r, id); match(v) {
			if !open {
				start, open, found = s, true, true
			}
			end = e
			return true
		}
		open = false
		return backward || !found
	})
	return start, end, found
}

func setAttr(a *callArgs, k int, v attrValue) hresult {
	out := (*variant)(ptrAt(a.out(k)))
	switch v.vt {
	case vtI4:
		out.setI4(v.n)
	case vtBool:
		out.setBool(v.n != 0)
	case vtBSTR:
		b := newBSTR(v.s)
		if b == 0 {
			return eOutOfMemory
		}
		out.setPtr(vtBSTR, b)
	case vtArray | vtI4:
		var types []int32
		if v.n != 0 {
			types = []int32{v.n}
		}
		sa := newInt32Array(types)
		if sa == 0 {
			return eOutOfMemory
		}
		out.setPtr(vtArray|vtI4, sa)
	default:
		return setReserved(out, "UiaGetReservedNotSupportedValue", uiaOS.notSupportedValue)
	}
	return sOK
}

func setReserved(out *variant, name string, get func(uiaOS) uintptr) hresult {
	if p := callOut(name, get); p != 0 {
		out.setPtr(vtUnknown, p)
	}
	return sOK
}

// readOnlyAttr is the IsReadOnly attribute of n's text: one value for all
// of it, with or without Runs. Narrator reads "not supported" as
// read-only.
func readOnlyAttr(n *Node) attrValue {
	v := attrValue{vt: vtBool}
	if valueReadOnly(n) {
		v.n = 1
	}
	return v
}

// nodeAttr is an attribute that n has one value of, whatever its Runs say.
func nodeAttr(n *Node, id int32) (attrValue, bool) {
	switch {
	case id == uiaIsReadOnlyAttributeID:
		return readOnlyAttr(n), true
	case id == uiaStyleIDAttributeID && n.Role == RoleHeading && n.Text.Runs != nil:
		// The element is the heading and says so (HeadingLevel). Said of
		// its text too, Narrator reads the level twice (#296).
		return attrValue{vt: vtI4, n: uiaStyleNormal}, true
	}
	return attrValue{}, false
}

func rangeAttribute(o *comObject, a *callArgs) uintptr {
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
	out := (*variant)(ptrAt(a.out(1)))
	v, ok := nodeAttr(rc.c.n, a.i32(0))
	if !ok && rc.tx.Runs != nil {
		w, mixed, ok := rangeValue(rc.tx, a.i32(0), rc.bs, rc.be)
		if mixed {
			return uintptr(setReserved(out, "UiaGetReservedMixedAttributeValue", uiaOS.mixedValue))
		}
		if ok {
			v = w
		}
	}
	return uintptr(setAttr(a, 1, v))
}

// attrMatch reads the VARIANT a client searches for.
func attrMatch(want variant) (func(attrValue) bool, bool) {
	switch want.vt {
	case vtI4:
		n := want.i4()
		return func(v attrValue) bool { return (v.vt == vtI4 || v.vt == vtArray|vtI4) && v.n == n }, true
	case vtBool:
		b := want.boolean()
		return func(v attrValue) bool { return v.vt == vtBool && (v.n != 0) == b }, true
	case vtBSTR:
		s, ok := bstrString(want.ptr(), maxInUnits)
		return func(v attrValue) bool { return v.vt == vtBSTR && v.s == s }, ok
	}
	return nil, false
}

// rangeFindAttribute is FindAttribute(id, value, backward).
func rangeFindAttribute(o *comObject, a *callArgs) uintptr {
	r, hr := rangeOf(o)
	if hr != sOK {
		return uintptr(hr)
	}
	want, ok := a.variantIn(1)
	if !ok {
		return uintptr(eInvalidArg)
	}
	match, ok := attrMatch(want)
	r.mu.Lock()
	rc, hr := r.resolve()
	r.mu.Unlock()
	if hr != sOK {
		return uintptr(hr)
	}
	if !ok {
		return uintptr(sOK) // NULL: not found
	}
	s, e, found := rc.bs, rc.be, false
	if v, ok := nodeAttr(rc.c.n, a.i32(0)); ok {
		found = match(v)
	} else if rc.tx.Runs != nil {
		s, e, found = findAttr(rc.tx, a.i32(0), rc.bs, rc.be, a.i32(2) != 0, match)
	}
	if !found {
		return uintptr(sOK)
	}
	q := newRangeObj(r.w, r.id, r.role, byteToU16(rc.s, s), byteToU16(rc.s, e))
	if q == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 3, q, uiTextRange)
	return uintptr(sOK)
}

// linksIn are the text's links that [bs, be) touches; an empty range
// touches the link that holds it.
func linksIn(t *Text, bs, be int) []textLink {
	if be == bs {
		be++
	}
	links := textLinks(t)
	i := sort.Search(len(links), func(k int) bool { return links[k].end > bs })
	j := i
	for j < len(links) && links[j].start < be {
		j++
	}
	return links[i:j]
}

// rangeEnclosing is GetEnclosingElement: the link that holds the whole
// range, or else the text's element.
func rangeEnclosing(o *comObject, a *callArgs) uintptr {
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
	id := r.id
	if in := linksIn(rc.tx, rc.bs, rc.be); len(in) == 1 && in[0].start <= rc.bs && rc.be <= in[0].end && rc.c.s.node(in[0].id) != nil {
		id = in[0].id
	}
	give(a, 0, r.w.objFor(rc.c.s, id), uiSimple)
	return uintptr(sOK)
}

// rangeChildren is GetChildren: the elements of the links in the range. A
// link that holds the whole range is its enclosing element, not a child;
// Narrator would say it once more after its text (#296).
func rangeChildren(o *comObject, a *callArgs) uintptr {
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
	var objs []*comObject
	for _, l := range linksIn(rc.tx, rc.bs, rc.be) {
		if rc.c.s.node(l.id) == nil || l.start <= rc.bs && rc.be <= l.end || len(objs) >= math.MaxUint16 {
			continue
		}
		if q := r.w.objFor(rc.c.s, l.id); q != nil {
			objs = append(objs, q)
		}
	}
	return giveRanges(a, 0, objs...)
}

// linkText is the element whose text holds link id, its parent, and the
// link's place in that text.
func (s *uiaSnap) linkText(id uint64) (uint64, textLink, bool) {
	p := s.parent[id]
	n := s.node(p)
	if n == nil || !patternsOf(n).has(uiText) {
		return 0, textLink{}, false
	}
	links := textLinks(n.Text)
	i := slices.IndexFunc(links, func(l textLink) bool { return l.id == id })
	if i < 0 {
		return 0, textLink{}, false
	}
	return p, links[i], true
}

// textContainer is ITextChildProvider::get_TextContainer: the element
// whose text holds the link. An embedded object in a text has TextChild,
// as in the browsers (#316).
func textContainer(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiTextChild, false)
	if hr != sOK {
		return uintptr(hr)
	}
	p, _, ok := c.s.linkText(c.id)
	if !ok {
		return uintptr(uiaEElementNotAvailable)
	}
	give(a, 0, c.w.objFor(c.s, p), uiSimple)
	return uintptr(sOK)
}

// textChildRange is ITextChildProvider::get_TextRange: the link's text
// in its container's.
func textChildRange(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiTextChild, false)
	if hr != sOK {
		return uintptr(hr)
	}
	p, l, ok := c.s.linkText(c.id)
	if !ok {
		return uintptr(uiaEElementNotAvailable)
	}
	n := c.s.node(p)
	s := n.Text.Value
	q := newRangeObj(c.w, p, n.Role, byteToU16(s, l.start), byteToU16(s, l.end))
	if q == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 0, q, uiTextRange)
	return uintptr(sOK)
}

// textRangeFromChild is RangeFromChild(element): the text of a link.
func textRangeFromChild(o *comObject, a *callArgs) uintptr {
	c, hr := pattern(o, uiText, false)
	if hr != sOK {
		return uintptr(hr)
	}
	child := lookup(a.word(0), uiSimple)
	if child == nil || c.n.Text == nil || c.n.Role == RolePassword {
		return uintptr(eInvalidArg)
	}
	k, hr := uiaTarget(child)
	if hr != sOK {
		return uintptr(hr)
	}
	links := textLinks(c.n.Text)
	i := slices.IndexFunc(links, func(l textLink) bool { return l.id == k.id })
	if k.w != c.w || i < 0 {
		return uintptr(eInvalidArg)
	}
	s := c.n.Text.Value
	q := newRangeObj(c.w, c.id, c.n.Role, byteToU16(s, links[i].start), byteToU16(s, links[i].end))
	if q == nil {
		return uintptr(eOutOfMemory)
	}
	give(a, 1, q, uiTextRange)
	return uintptr(sOK)
}
