package a11y

import (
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

// canSelectText reports whether an assistive technology may move n's
// caret and selection. A terminal takes no such request.
func canSelectText(n *Node) bool {
	return hasAXText(n) && n.Role != RoleTerminal && n.States&Disabled == 0
}

// canSetText reports whether it may replace n's text. The value of a
// spin button is its number, not its text.
func canSetText(n *Node) bool {
	return canSelectText(n) && n.Value == nil && n.States&Editable != 0 && n.States&ReadOnly == 0
}

// selectRequest is the request (but for its Window) that setting n's
// selected text range to r makes, or false when n takes none.
func selectRequest(n *Node, r axRange) (Request, bool) {
	if n == nil || !canSelectText(n) {
		return Request{}, false
	}
	lo, hi, ok := r.bytes(n.Text.Value)
	return Request{Node: n.ID, Kind: SetSelection, Start: lo, End: hi}, ok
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

// lineIndex is the visual line holding byte offset b, counting from 0.
// An offset at a soft wrap belongs to the line it starts, as in lineOf.
func lineIndex(t *Text, b int) int {
	if len(t.Lines) > 0 {
		return lineOf(t.Lines, b)
	}
	return strings.Count(t.Value[:min(max(b, 0), len(t.Value))], "\n")
}

// axLineRange is the range of line i, its line break included, as
// NSTextView answers AXRangeForLine. It reports false for no such line.
func axLineRange(t *Text, i int) (axRange, bool) {
	s := t.Value
	if i < 0 {
		return axRange{}, false
	}
	if len(t.Lines) > 0 {
		if i >= len(t.Lines) {
			return axRange{}, false
		}
		end := t.Lines[i].End
		end = min(end+lineBreak(s, end), len(s))
		if i+1 < len(t.Lines) {
			end = max(t.Lines[i].Start, min(t.Lines[i+1].Start, len(s)))
		}
		return axRangeOf(s, t.Lines[i].Start, end), true
	}
	at := 0
	for ; i > 0; i-- {
		_, end := hardLine(s, at)
		if end == at || s[end-1] != '\n' {
			return axRange{}, false
		}
		at = end
	}
	lo, hi := hardLine(s, at)
	return axRangeOf(s, lo, hi), true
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
	first, last := lineOf(t.Lines, lo), lineOf(t.Lines, max(lo, hi-1))
	var out gfx.Rect
	for k := first; k <= last; k++ {
		ln := &t.Lines[k]
		x0, x1 := ln.caretX(max(lo, ln.Start)), ln.caretX(min(hi, ln.End))
		if hi == lo {
			x1 = x0
		}
		b := gfx.Rect{X: min(x0, x1), Y: ln.Bounds.Y, W: max(x0, x1) - min(x0, x1), H: ln.Bounds.H}
		if k == first {
			out = b
			continue
		}
		x, y := min(out.X, b.X), min(out.Y, b.Y)
		out = gfx.Rect{X: x, Y: y, W: max(out.X+out.W, b.X+b.W) - x, H: max(out.Y+out.H, b.Y+b.H) - y}
	}
	return out, true
}
