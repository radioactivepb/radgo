package a11y

import (
	"slices"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Text answers for macOS: NSAccessibility counts text in UTF-16 code
// units, Text in bytes. They are the platform-independent part of
// nsaxtext_darwin.go, kept without a build tag so that they are tested
// on every platform, as nsaxactions.go is.

// hasAXText reports whether n's element answers for its text. A
// password field never does.
func hasAXText(n *Node) bool { return n.Text != nil && n.Role != RolePassword }

// onlyTextParts reports whether n's children are all links and pictures
// of its text, as a paragraph's are.
func onlyTextParts(n *Node) bool {
	return n.Text != nil && !slices.ContainsFunc(n.Children, func(id uint64) bool {
		return !slices.ContainsFunc(n.Text.Runs, func(r TextRun) bool { return r.part() == id })
	})
}

// canSelectText reports whether n's element says that its caret and
// selection can be set. A terminal that is typed in says so even when it
// refuses SetSelection: VoiceOver takes a field that can't for text that is
// only shown, and reads no letter as the caret moves (radgo #545).
func canSelectText(n *Node) bool {
	return hasAXText(n) && (accepts(n, SetSelection) ||
		n.Role == RoleTerminal && n.States&Editable != 0 && n.States&Disabled == 0)
}

// canSetText reports whether it may replace n's text. The value of a
// spin button is its number, not its text. A terminal's never is, as in
// Terminal.app: with a value that can be set, VoiceOver's quick navigation
// doesn't work in iTerm2.
func canSetText(n *Node) bool {
	return hasAXText(n) && n.Role != RoleTerminal && n.Value == nil && accepts(n, SetText)
}

// selectRequest is the request (but for its Window) that setting n's
// selected text range to r makes, or false when n takes none. asked, if
// not nil, is the text that n was asked to take since its last update:
// r is a range of that.
func selectRequest(n *Node, asked *string, r axRange) (Request, bool) {
	if n == nil || !hasAXText(n) || !accepts(n, SetSelection) {
		return Request{}, false
	}
	s := n.Text.Value
	if asked != nil {
		s = *asked
	}
	lo, hi, ok := r.bytes(s)
	return Request{Node: n.ID, Kind: SetSelection, Start: lo, End: hi}, ok
}

// askedText is what n holds once it took text s: a field of one line
// makes a space of each line break, as package widget's does.
func askedText(n *Node, s string) string {
	if n.States&Multiline != 0 {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); {
		if k := lineBreak(s, i); k > 0 {
			b.WriteByte(' ')
			i += k
			continue
		}
		_, k := utf8.DecodeRuneInString(s[i:])
		b.WriteString(s[i : i+k])
		i += k
	}
	return b.String()
}

// utf16Len is the length in UTF-16 code units of s[:b].
func utf16Len(s string, b int) int {
	b = min(max(b, 0), len(s))
	n := 0
	for _, r := range s[:b] {
		n += utf16Units(r)
	}
	return n
}

// utf16Units is how many UTF-16 code units r takes: two past U+FFFF.
// An invalid byte is read as U+FFFD, one unit, as darwin.String makes it.
func utf16Units(r rune) int { return max(1, utf16.RuneLen(r)) }

// byteAt16 is the byte offset of UTF-16 offset u in s: the character
// holding it, or len(s) when u is at or past the end.
func byteAt16(s string, u int) int {
	n := 0
	for i, r := range s {
		if n += utf16Units(r); n > u {
			return i
		}
	}
	return len(s)
}

// axRange is a range of UTF-16 code units, as NSRange is. NSNotFound
// and other values too big for an int come in as negative numbers.
type axRange struct{ loc, n int }

// bytes returns r in bytes of s. It reports false for a range that is
// not in s, which AppKit answers with nil.
func (r axRange) bytes(s string) (lo, hi int, ok bool) {
	if r.loc < 0 || r.n < 0 || r.loc > len(s) || r.n > len(s) {
		return 0, 0, false // a UTF-16 length is never more than the bytes
	}
	lo = byteAt16(s, r.loc)
	at := utf16Len(s, lo) // before r.loc inside a surrogate pair
	for hi = lo; at < r.loc+r.n; {
		if hi == len(s) {
			return 0, 0, false
		}
		c, size := utf8.DecodeRuneInString(s[hi:])
		at += utf16Units(c)
		hi += size
	}
	if r.n == 0 {
		hi = lo
	}
	return lo, hi, true
}

// axRangeOf is the range of the bytes from lo to hi of s.
func axRangeOf(s string, lo, hi int) axRange {
	at := utf16Len(s, lo)
	return axRange{at, utf16Len(s[min(max(lo, 0), len(s)):], hi-lo)}
}

// axString is the text of range r (AXStringForRange).
func axString(t *Text, r axRange) (string, bool) {
	lo, hi, ok := r.bytes(t.Value)
	if !ok {
		return "", false
	}
	return t.Value[lo:hi], true
}

// lineZones says where the lines t.Lines describes are in t.Value,
// which may be only those on screen (see lineSpan): they start at byte
// first, after head "\n" lines, and end at byte last, break included;
// more says that "\n" lines follow, if only the empty one after a break
// that ends the text. Without Lines the whole text follows.
func lineZones(t *Text) (head, first, last int, more bool) {
	if len(t.Lines) == 0 {
		return 0, 0, 0, true
	}
	s := t.Value
	first = min(t.Lines[0].Start, len(s))
	head = strings.Count(s[:first], "\n")
	if first > 0 && s[first-1] != '\n' {
		head++ // the lines start inside a wrapped one
	}
	end := min(t.Lines[len(t.Lines)-1].End, len(s))
	last = end + lineBreak(s, end)
	return head, first, last, last > end || last < len(s)
}

// lineIndex is the line holding byte offset b, counting from 0. An
// offset at a soft wrap belongs to the line it starts, as in lineOf.
// Lines outside t.Lines are "\n" lines.
func lineIndex(t *Text, b int) int {
	s := t.Value
	b = min(max(b, 0), len(s))
	head, first, last, more := lineZones(t)
	switch {
	case b < first:
		return strings.Count(s[:b], "\n")
	case b < last || !more:
		return head + lineOf(t.Lines, b)
	}
	return head + len(t.Lines) + strings.Count(s[last:b], "\n")
}

// axLineRange is the range of line i, its line break included, as
// NSTextView answers AXRangeForLine. It reports false for no such line.
func axLineRange(t *Text, i int) (axRange, bool) {
	s := t.Value
	head, first, last, more := lineZones(t)
	if i < 0 {
		return axRange{}, false
	}
	if i < head {
		lo, hi, ok := nthLine(s[:first], i)
		return axRangeOf(s, lo, hi), ok
	}
	if i -= head; i < len(t.Lines) {
		end := last
		if i+1 < len(t.Lines) {
			end = max(t.Lines[i].Start, min(t.Lines[i+1].Start, len(s)))
		}
		return axRangeOf(s, t.Lines[i].Start, end), true
	}
	if i -= len(t.Lines); !more {
		return axRange{}, false
	}
	lo, hi, ok := nthLine(s[last:], i)
	if !ok {
		return axRange{}, false
	}
	return axRangeOf(s, last+lo, last+hi), true
}

// nthLine is the "\n"-ended line i of s, counting from 0.
func nthLine(s string, i int) (lo, hi int, ok bool) {
	for ; i > 0; i-- {
		_, end := hardLine(s, lo)
		if end == lo || s[end-1] != '\n' {
			return 0, 0, false
		}
		lo = end
	}
	lo, hi = hardLine(s, lo)
	return lo, hi, true
}

// axCharRange is the range of the character (grapheme cluster) holding
// UTF-16 offset u (AXRangeForIndex). It reports false past the end.
func axCharRange(t *Text, u int) (axRange, bool) {
	s := t.Value
	if u < 0 || u > len(s) {
		return axRange{}, false
	}
	b := byteAt16(s, u)
	if b == len(s) {
		return axRange{}, false
	}
	// A cluster never crosses a line break, so start at the line.
	lo, hi := hardLine(s, b)
	for lo < hi {
		n := segment.FirstGrapheme(s[lo:hi])
		if b < lo+n {
			return axRangeOf(s, lo, lo+n), true
		}
		lo += n
	}
	return axRange{}, false
}

// axBounds is the box around range r in the window's content area
// (AXBoundsForRange), or false when the text has no geometry there.
func axBounds(t *Text, r axRange) (gfx.Rect, bool) {
	lo, hi, ok := r.bytes(t.Value)
	if !ok || len(t.Lines) == 0 {
		return gfx.Rect{}, false
	}
	_, from, to, more := lineZones(t)
	if hi < from || lo > to || lo == to && more || hi == from && lo < hi {
		return gfx.Rect{}, false // not on screen
	}
	lo, hi = max(lo, from), min(hi, to)
	first, last := lineOf(t.Lines, lo), lineOf(t.Lines, max(lo, hi-1))
	var out gfx.Rect
	for k := first; k <= last; k++ {
		ln := &t.Lines[k]
		x0, x1 := ln.caretSpan(max(lo, ln.Start), min(hi, ln.End))
		if hi == lo {
			x1 = x0
		}
		b := gfx.Rect{X: x0, Y: ln.Bounds.Y, W: x1 - x0, H: ln.Bounds.H}
		if k == first {
			out = b
			continue
		}
		x, y := min(out.X, b.X), min(out.Y, b.Y)
		out = gfx.Rect{X: x, Y: y, W: max(out.X+out.W, b.X+b.W) - x, H: max(out.Y+out.H, b.Y+b.H) - y}
	}
	return out, true
}

// axStyle is a stretch of an attributed string that has one run: its
// range in the string's own UTF-16 units.
type axStyle struct {
	r axRange
	TextRun
}

// axStyles are the runs that the bytes from lo to hi of t touch, plain
// stretches and runs of line breaks left out.
func axStyles(t *Text, lo, hi int) (out []axStyle) {
	at, from := 0, lo // the UTF-16 offset of byte from in the string
	attrPieces(t, lo, hi, func(r TextRun, start, end int, breaks bool) bool {
		if breaks || r.Attrs == 0 && r.part() == 0 {
			return true
		}
		at += utf16Len(t.Value[from:], start-from)
		n := utf16Len(t.Value[start:], end-start)
		out = append(out, axStyle{axRange{at, n}, r})
		at, from = at+n, end
		return true
	})
	return out
}
