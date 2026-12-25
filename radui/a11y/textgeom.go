package a11y

// Text helpers shared by the platform adapters: byte, character and
// line arithmetic on Text, and its geometry. No build tag, so AT-SPI
// (atspi_linux.go) and UI Automation (uiatext.go) use the same code and
// it is tested on every platform. Moved unchanged from atspi_linux.go
// (radui #51, UIA_DESIGN.md slice 8).

import (
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/words"
)

// textChange returns the middle of ov that nv replaces: the character
// offset where it starts, the text deleted and the text inserted. It
// compares bytes and counts characters only up to the change, so a big
// text costs no copies.
func textChange(ov, nv string) (at int, del, ins string) {
	p, s := commonEnds(ov, nv)
	return utf8.RuneCountInString(ov[:p]), ov[p : len(ov)-s], nv[p : len(nv)-s]
}

// commonEnds returns the bytes ov and nv have in common at their start
// and, after that, at their end, both in whole characters.
func commonEnds(ov, nv string) (p, s int) {
	// Each end is moved to a byte that starts a character in both
	// texts. Any byte that is not a continuation byte does, whatever
	// comes before it (also in invalid UTF-8), so the shared prefix and
	// suffix hold the same characters in both texts.
	// Compare blocks first (string comparison is vectorised), then
	// bytes: a keystroke in a 10 MB text compares 10 MB.
	const block = 4096
	for p+block <= len(ov) && p+block <= len(nv) && ov[p:p+block] == nv[p:p+block] {
		p += block
	}
	for p < len(ov) && p < len(nv) && ov[p] == nv[p] {
		p++
	}
	for p > 0 && (p < len(ov) && !utf8.RuneStart(ov[p]) || p < len(nv) && !utf8.RuneStart(nv[p])) {
		p--
	}
	for s+block <= len(ov)-p && s+block <= len(nv)-p && ov[len(ov)-s-block:len(ov)-s] == nv[len(nv)-s-block:len(nv)-s] {
		s += block
	}
	for s < len(ov)-p && s < len(nv)-p && ov[len(ov)-1-s] == nv[len(nv)-1-s] {
		s++
	}
	for s > 0 && !utf8.RuneStart(ov[len(ov)-s]) {
		s--
	}
	return p, s
}

// terminalChange is textChange for a terminal whose carets are at the
// bytes oc and nc. When the change is output, it reaches up to the
// caret, although the line break before it, or the prompt, was there
// before: Orca speaks output that no key press led to only if the caret
// is right at its end (radgo #259).
//
// Other changes can look alike, and Orca would read too much of them: in
// a menu whose marker moves down, the row left too. So a line written
// over and then ended is not taken for output.
func terminalChange(ov, nv string, oc, nc int) (at int, del, ins string) {
	p, s := commonEnds(ov, nv)
	oc, nc = charStart(ov, oc), charStart(nv, nc)
	del, ins = ov[p:len(ov)-s], nv[p:len(nv)-s]
	if end := len(nv) - s; p < end && end < nc &&
		// No more than empty rows and the prompt, of one or two rows.
		strings.Count(strings.TrimLeft(nv[end:nc], " \n"), "\n") <= 1 &&
		(addsRows(del, ins) && strings.Count(nv[:nc], "\n") > strings.Count(ov[:oc], "\n") ||
			screenReplaced(ov, nv, oc, nc)) {
		s = len(nv) - nc
		del, ins = ov[p:len(ov)-s], nv[p:nc]
	}
	// Output written over a row that happens to start the same is told of
	// from the row's start: "2987" over "24", or the prompt that clear
	// leaves where another was. A change above the caret is not read.
	if len(nv)-s >= nc && strings.Trim(del, " \n") != "" && rowsAbove(ov, oc) != rowsAbove(nv, nc) {
		p = strings.LastIndexByte(ov[:p], '\n') + 1
		del, ins = ov[p:len(ov)-s], nv[p:len(nv)-s]
	}
	return utf8.RuneCountInString(ov[:p]), del, ins
}

// terminalEdit is how a terminal's text o became n: the lines gone went
// off the top, then ins took the place of del at character at. Every
// adapter goes by it: Linux tells clients of the edit, Windows and macOS
// say what of it is output (terminalOutput).
func terminalEdit(o, n *Text) (gone string, at int, del, ins string) {
	ov, oc := o.Value, o.Caret
	if g := scrolledOff(ov, n.Value); g != "" && !clearedAbove(ov[len(g):], n.Value, n.Caret) {
		gone, ov, oc = g, ov[len(g):], max(0, oc-len(g))
	}
	at, del, ins = terminalChange(ov, n.Value, oc, n.Caret)
	return gone, at, del, cutAtCaret(ins, at, runes(n.Value, n.Caret))
}

// clearedAbove reports whether the rows above the caret's went away with
// nothing written, as by Ctrl+L: what is left of the text, ov, and nv
// differ only in empty rows below the caret, the byte nc of nv. Told as
// a scroll, Orca would hear of the empty rows alone. The caret's row is
// told of anew instead, so that Orca reads the prompt and what is typed
// (radgo #275).
func clearedAbove(ov, nv string, nc int) bool {
	nc = charStart(nv, nc)
	return ov != nv && strings.Trim(nv[nc:], " \n") == "" && rowsAbove(nv, nc) == "" &&
		strings.HasPrefix(ov, nv[:nc]) && strings.Trim(ov[nc:], " \n") == ""
}

// cutAtCaret drops the empty rows below the caret, a character offset,
// from the text ins that a terminal inserted at character at. Orca wants
// the caret at the end of what it reads, and with an event of their own
// for the empty rows it reads the caret's row again: after Ctrl+L the
// prompt twice. No event tells of them then; clients that ask for the
// text find them.
func cutAtCaret(ins string, at, caret int) string {
	if caret > at {
		if i := bytesAt(ins, caret-at); strings.Trim(ins[i:], " \n") == "" {
			return ins[:i]
		}
	}
	return ins
}

// isOutput reports whether a terminal's change from o to n is output, as
// far as the text says: it changes the rows above the caret's, by adding
// some or by scrolling. Typing changes the caret's row, and may change
// rows below it, such as the ruler of an editor.
func isOutput(o, n *Text) bool {
	return o.Value != n.Value &&
		rowsAbove(o.Value, charStart(o.Value, o.Caret)) != rowsAbove(n.Value, charStart(n.Value, n.Caret))
}

// rowsAbove returns the rows of s above the one with byte c.
func rowsAbove(s string, c int) string { return s[:strings.LastIndexByte(s[:c], '\n')+1] }

// losesOutput reports whether text that is in cur but not in told, the
// text last told of, is scrolled or wiped away when cur becomes next.
func losesOutput(told, cur, next string) bool {
	if cur == next {
		return false
	}
	start, _ := commonEnds(told[len(scrolledOff(told, cur)):], cur)
	if gone := scrolledOff(cur, next); gone != "" {
		return len(gone) > start
	}
	same, _ := commonEnds(cur, next)
	return same < start
}

// addsRows reports whether ins has more rows than del, not counting
// empty rows at their ends, or replaces only blanks.
func addsRows(del, ins string) bool {
	rows := func(s string) int { return strings.Count(strings.TrimRight(s, "\n"), "\n") }
	return strings.Trim(del, " \n") == "" || rows(ins) > rows(del)
}

// screenReplaced reports whether so much output came at once that no row
// is left where it was: the caret is on an empty row in both texts, with
// nothing below it.
func screenReplaced(ov, nv string, oc, nc int) bool {
	empty := func(s string, c int) bool {
		return c > 0 && s[c-1] == '\n' && strings.Trim(s[c:], " \n") == ""
	}
	if !empty(ov, oc) || !empty(nv, nc) {
		return false
	}
	for ov, nv = ov[:oc], nv[:nc]; ov != "" && nv != ""; {
		var o, n string
		o, ov, _ = strings.Cut(ov, "\n")
		n, nv, _ = strings.Cut(nv, "\n")
		if o == n && o != "" {
			return false
		}
	}
	return true
}

// scrolledOff returns the lines, with their breaks, that went off the
// top of a terminal's text when ov became nv, or "" when saying so would
// not make the change shorter. The rest of the change is that from
// ov[len(gone):] to nv: for output on a full screen only the new lines,
// not the whole screen again (radgo #250; from RadTerm).
func scrolledOff(ov, nv string) (gone string) {
	plain := changeSize(ov, nv)
	// At least the first line goes, so a typed letter ends here and a
	// long scrollback is not split into lines.
	if plain <= strings.IndexByte(ov, '\n')+1 {
		return ""
	}
	ol := strings.Split(strings.TrimRight(ov, " \n"), "\n")
	nl := strings.Split(nv, "\n")
	// What lines up as a scroll may be another change, as a prompt is
	// often the start of an earlier line: only a shorter change counts.
	for _, rows := range []int{scrolledRows(ol, nl), scrolledAbove(ol, nl)} {
		n := rows // each line with its break
		for _, l := range ol[:rows] {
			n += len(l)
		}
		if rows > 0 && n+changeSize(ov[n:], nv) < plain {
			return ov[:n]
		}
	}
	return ""
}

// changeSize is how many bytes the change from ov to nv deletes and
// inserts.
func changeSize(ov, nv string) int {
	p, s := commonEnds(ov, nv)
	return len(ov) + len(nv) - 2*(p+s)
}

// scrolledAbove returns how many rows went off the top of a screen whose
// last rows stay where they are, such as the status and command rows of
// an editor (radgo #257), or 0. It is the fewest rows without which the
// most rows from the top are those of nl.
func scrolledAbove(ol, nl []string) int {
	// eq[i] is how many rows of all[i:] start all (the Z algorithm, which
	// takes linear time).
	all := append(slices.Clone(nl[:min(len(nl), len(ol))]), ol...)
	eq := make([]int, len(all))
	n, best := 0, 0
	first := len(all) - len(ol)
	for i, l, r := 1, 0, 0; i < len(all); i++ {
		if i < r {
			eq[i] = min(r-i, eq[i-l])
		}
		for i+eq[i] < len(all) && all[eq[i]] == all[i+eq[i]] {
			eq[i]++
		}
		if i+eq[i] > r {
			l, r = i, i+eq[i]
		}
		if k := min(eq[i], first); i > first && k > best {
			n, best = i-first, k
		}
	}
	return n
}

// scrolledRows returns how many of the rows ol went off the top when all
// that is left of them, but for the last, starts nl; 0 for none.
func scrolledRows(ol, nl []string) int {
	// The last row with text may have been typed on, and the empty rows
	// below it filled. It can also have lost blanks, which an app may
	// keep only before the cursor.
	m := len(ol) - 1
	last := ol[m]
	if m == 0 {
		return 0
	}
	for len(nl) <= m {
		nl = append(nl, "") // an app may leave out empty rows at the end
	}
	// Find the fewest lines to drop so that the rest of ol[:m] starts
	// nl, and last starts the line after it. If last fits nowhere, the
	// lines above it decide: a pager's prompt, a status line or a
	// progress line is replaced, not typed on. This is
	// Knuth-Morris-Pratt, as comparing at every offset takes quadratic
	// time on many equal lines. border[i] is the length of the longest
	// proper prefix of nl[:i+1] that also ends it.
	border := make([]int, m)
	for i, k := 1, 0; i < m; i++ {
		for k > 0 && nl[i] != nl[k] {
			k = border[k-1]
		}
		if nl[i] == nl[k] {
			k++
		}
		border[i] = k
	}
	k := 0 // how many lines of nl end the lines of ol seen so far
	for _, l := range ol[1:m] {
		for k > 0 && l != nl[k] {
			k = border[k-1]
		}
		if l == nl[k] {
			k++
		}
	}
	above := k
	for !strings.HasPrefix(nl[k], last) {
		if k == 0 {
			k = above
			break
		}
		k = border[k-1]
	}
	if k == 0 && !strings.HasPrefix(nl[0], last) {
		return 0 // nothing lines up
	}
	return m - k
}

// runes converts a byte offset in s to a character offset.
func runes(s string, b int) int {
	b = max(0, min(b, len(s)))
	return utf8.RuneCountInString(s[:b])
}

// bytesAt converts a character offset in s to a byte offset.
func bytesAt(s string, r int) int {
	if r <= 0 {
		return 0
	}
	for i := range s {
		if r == 0 {
			return i
		}
		r--
	}
	return len(s)
}

// span finds the segment of granularity g around character offset off:
// 0 character, 1 word, 2 sentence, 3 line, 4 paragraph. Lines are the
// visual lines when the text is laid out; otherwise a line ends at "\n".
func span(s string, lines []TextLine, off int, g uint32) (start, end int) {
	n := utf8.RuneCountInString(s)
	off = max(0, min(off, n))
	if g == 0 {
		if off >= n {
			return n, n
		}
		return off, off + 1
	}
	b := bytesAt(s, off)
	if g == 3 && len(lines) > 0 {
		st, en := lineSpan(s, lines, b)
		return runes(s, st), runes(s, en)
	}
	var segs func(string) func(func(string) bool)
	switch g {
	case 1:
		segs = func(s string) func(func(string) bool) {
			return func(y func(string) bool) { segment.WordsOptions(s, &words.Options)(y) }
		}
	case 2:
		segs = func(s string) func(func(string) bool) { return func(y func(string) bool) { segment.Sentences(s)(y) } }
	default:
		segs = func(s string) func(func(string) bool) {
			return func(y func(string) bool) {
				for line := range strings.SplitAfterSeq(s, "\n") {
					if !y(line) {
						return
					}
				}
			}
		}
	}
	pos := 0
	for seg := range segs(s) {
		e := pos + len(seg)
		if b < e || e == len(s) {
			return runes(s, pos), runes(s, e)
		}
		pos = e
	}
	return n, n
}

// lineSpan is the visual line of s holding byte offset b, in bytes.
// Lines may be only those on screen (radui-go issue #168): the last one
// ends at its own break, and an offset outside them gets its "\n" line,
// cut where the supplied lines begin or end. It costs O(log lines) plus
// the "\n" line's length outside them, never O(len(s)).
func lineSpan(s string, lines []TextLine, b int) (start, end int) {
	last := lines[len(lines)-1].End
	last += lineBreak(s, last)
	if b < lines[0].Start || b >= last && last < len(s) {
		st, en := hardLine(s, b)
		if b < lines[0].Start {
			en = min(en, lines[0].Start)
		} else {
			st = max(st, last)
		}
		return st, en
	}
	k := lineOf(lines, b)
	st, en := lines[k].Start, last
	if k+1 < len(lines) {
		en = lines[k+1].Start
	}
	return st, en
}

// lineBreak is the length of the line break at byte offset i of s: 2
// for "\r\n", the character's length for "\n", "\r", VT, FF, NEL,
// U+2028 or U+2029, and 0 for anything else or the end of s.
func lineBreak(s string, i int) int {
	if i < 0 || i >= len(s) {
		return 0
	}
	if strings.HasPrefix(s[i:], "\r\n") {
		return 2
	}
	switch r, n := utf8.DecodeRuneInString(s[i:]); r {
	case '\n', '\r', '\v', '\f', 0x85, 0x2028, 0x2029:
		return n
	}
	return 0
}

// hardLine is the "\n"-ended line of s holding byte offset b, its break
// included.
func hardLine(s string, b int) (start, end int) {
	start = strings.LastIndexByte(s[:b], '\n') + 1
	end = len(s)
	if i := strings.IndexByte(s[b:], '\n'); i >= 0 {
		end = b + i + 1
	}
	return start, end
}

// lineOf returns the line holding byte offset b: the last line that
// starts at or before b. An offset at a soft wrap belongs to the line
// it starts. An offset before the first line belongs to the first line
// (index 0), so the extents of text scrolled above the visible rows are
// the top row's, not the bottom's. With no lines it returns 0, which the
// caller must not index. lines are in text order, so this is a binary
// search (the range calls look up every character of a range).
func lineOf(lines []TextLine, b int) int {
	k := sort.Search(len(lines), func(i int) bool { return lines[i].Start > b }) - 1
	if k < 0 {
		return 0
	}
	return k
}

// charBox is the box of the character at byte offset b, in window
// coordinates. A line break or the end of the text has zero width.
func charBox(tx *Text, b int) gfx.Rect {
	ln := &tx.Lines[lineOf(tx.Lines, b)]
	l, r := ln.caretX(b), ln.caretX(b)
	for i := max(b+1, ln.xStart()); b < ln.End && i <= min(ln.End, ln.xEnd()); i++ {
		if x := ln.at(i); !math.IsNaN(x) {
			r = x
			break
		}
	}
	return gfx.Rect{X: min(l, r), Y: ln.Bounds.Y, W: math.Abs(r - l), H: ln.Bounds.H}
}

// xStart is the byte offset X[0] is for.
func (ln *TextLine) xStart() int { return max(ln.Start, ln.XStart) }

// xEnd is the last byte offset X covers (xStart-1 when X is empty).
func (ln *TextLine) xEnd() int { return ln.xStart() + len(ln.X) - 1 }

// at is the caret x before byte offset b of the line, NaN if unknown.
func (ln *TextLine) at(b int) float64 {
	if i := b - ln.xStart(); i >= 0 && i < len(ln.X) {
		return ln.X[i]
	}
	return math.NaN()
}

// caretX is the caret x at b, or at the start of the cluster holding b.
// An offset before the part X covers is at Bounds.X, one after it at
// X's last known position; the walk back stays within X, so a clipped
// long line costs no more than its part in view.
func (ln *TextLine) caretX(b int) float64 {
	b = max(ln.Start, min(b, ln.End))
	for i := min(b, ln.xEnd()); i >= ln.xStart(); i-- {
		if x := ln.at(i); !math.IsNaN(x) {
			return x
		}
	}
	return ln.Bounds.X
}

// caretSpan is the leftmost and rightmost caret x from lo to hi, which is
// not only those of its ends where directions mix: in a right-to-left
// item after a bullet at the left, both ends are left of most of it.
func (ln *TextLine) caretSpan(lo, hi int) (l, r float64) {
	l, r = ln.caretX(lo), ln.caretX(hi)
	l, r = min(l, r), max(l, r)
	for i := max(lo+1, ln.xStart()); i < min(hi, ln.xEnd()+1); i++ {
		if x := ln.at(i); !math.IsNaN(x) {
			l, r = min(l, x), max(r, x)
		}
	}
	return l, r
}

// offsetAt returns the byte offset of the character at (x, y) in window
// coordinates, or -1 when the point is on no character. Where directions
// mix, the box of the character before the change reaches over the text
// after it, so the narrowest box there is the one.
func offsetAt(tx *Text, x, y float64) int {
	for _, ln := range tx.Lines {
		if y < ln.Bounds.Y || y >= ln.Bounds.Y+ln.Bounds.H {
			continue
		}
		best, w := -1, math.Inf(1)
		for b := ln.xStart(); b < min(ln.End, ln.xEnd()+1); b++ {
			if math.IsNaN(ln.at(b)) {
				continue
			}
			c := charBox(tx, b)
			if x >= c.X && x < c.X+c.W && c.W < w {
				best, w = b, c.W
			}
		}
		if best >= 0 {
			return best
		}
	}
	return -1
}

// maxEventText is the most text, in bytes, a TextChanged signal
// carries. The signal still gives the whole change's offset and length
// in characters; only the text it quotes is cut, at a character
// boundary. Opening a big file in an editor inserts all of it, and a
// D-Bus message over 128 MB is not delivered at all; screen readers
// speak the start of a big insertion, if any of it.
const maxEventText = 1 << 20

// eventText returns s cut to maxEventText bytes at a character boundary.
func eventText(s string) string {
	if len(s) <= maxEventText {
		return s
	}
	n := maxEventText
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
