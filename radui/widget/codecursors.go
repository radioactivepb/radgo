package widget

import (
	"cmp"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/internal/undojoin"
	"git.radon.win/radon/radgo/radlib/intl/message"
	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/window"
)

// Multiple cursors: carets and selections of a CodeEditor beside the main
// one (c.caret and c.anchor), which type and move with it.

// MaxCodeCursors is the most cursors a CodeEditor has at once.
//
// Experimental: new in 1.4.
const MaxCodeCursors = 10000

// CodeSelection is one cursor of a CodeEditor: the selection from Anchor,
// its fixed end, to Caret, the end that moves, as byte offsets. The two
// are equal for a bare caret.
//
// Experimental: new in 1.4.
type CodeSelection struct {
	Anchor int // the fixed end
	Caret  int // the end that moves
}

// codeCursor is a cursor with what the editor remembers about it.
type codeCursor struct {
	anchor, caret int
	after         int // CodeEditor.after
	prefer        int // CodeEditor.preferCol
	hasPrefer     bool
	main          bool // the main cursor
}

func (k codeCursor) lo() int    { return min(k.anchor, k.caret) }
func (k codeCursor) hi() int    { return max(k.anchor, k.caret) }
func (k codeCursor) bare() bool { return k.anchor == k.caret }

// codeCursorStep is the tag of an undo step made at several cursors
// (undojoin.Run): where the cursors were and how long the text was before
// it, and after it.
type codeCursorStep struct {
	before, after   []codeCursor
	lenBefore, lenN int
}

// codeCopied is what Copy put on the clipboard from several selections, so
// that Paste at as many cursors gives each its own.
type codeCopied struct {
	all   string // the clipboard's text, with "\n" for line breaks
	parts []string
}

// codeWordSel is the selection a search for whole words made last.
type codeWordSel struct {
	a, b    int
	version uint64
	ok      bool
}

// --- the set of cursors ---

// Selections returns the cursors: the other ones in the order of the text,
// then the main one, whose range Selection returns. There is always one.
//
// Experimental: new in 1.4.
func (c *CodeEditor) Selections() []CodeSelection {
	c.flush()
	out := make([]CodeSelection, 0, len(c.more)+1)
	for _, k := range c.more {
		out = append(out, CodeSelection{k.anchor, k.caret})
	}
	return append(out, CodeSelection{c.anchor.Offset(), c.caret.Offset()})
}

// SetSelections puts a cursor at each of sels; the last is the main one,
// which is scrolled into view. Offsets are clamped to the text and moved
// back to a character boundary, and cursors that overlap become one. Past
// MaxCodeCursors cursors, the first ones of sels are dropped. With none
// it does nothing. It ends a snippet being filled in and closes the
// completion list when there is more than one cursor.
//
// Experimental: new in 1.4.
func (c *CodeEditor) SetSelections(sels []CodeSelection) {
	if len(sels) == 0 {
		return
	}
	c.flush()
	sels = sels[max(0, len(sels)-MaxCodeCursors):]
	cs := make([]codeCursor, len(sels))
	for i, s := range sels {
		cs[i] = codeCursor{anchor: c.snapOff(s.Anchor), caret: c.snapOff(s.Caret)}
	}
	cs[len(cs)-1].main = true
	c.buf.Seal()
	c.setCursors(cs)
	c.checkCompletions()
	c.sync(true)
}

// collapse leaves only the main cursor.
func (c *CodeEditor) collapse() {
	if len(c.more) > 0 {
		c.more = nil
		c.cursorGen++
		c.Invalidate()
	}
}

// mainCursor returns the main cursor, and putCursor puts it at k.
func (c *CodeEditor) mainCursor() codeCursor {
	return codeCursor{anchor: c.anchor.Offset(), caret: c.caret.Offset(), after: c.after,
		prefer: c.preferCol, hasPrefer: c.hasPrefer, main: true}
}

func (c *CodeEditor) putCursor(k codeCursor) {
	c.anchor.Set(k.anchor)
	c.caret.Set(k.caret)
	c.after, c.preferCol, c.hasPrefer = k.after, k.prefer, k.hasPrefer
}

// cursors returns every cursor in the order of the text, those that
// overlap as one.
func (c *CodeEditor) cursors() []codeCursor {
	if len(c.more) == 0 {
		return []codeCursor{c.mainCursor()}
	}
	return joinCursors(append(slices.Clone(c.more), c.mainCursor()))
}

// setCursors makes cs the cursors. One of them is the main one.
func (c *CodeEditor) setCursors(cs []codeCursor) {
	cs = joinCursors(cs)
	c.more = nil
	if len(cs) > 1 {
		c.more = make([]codeCursor, 0, len(cs)-1)
		c.EndSnippet()
		c.CloseCompletions()
		c.compAsk.reset = true
	}
	for _, k := range cs {
		if k.main {
			c.putCursor(k)
		} else {
			c.more = append(c.more, k)
		}
	}
	c.cursorGen++
	c.Invalidate()
	c.resetBlink()
}

// joinCursors sorts cs by where they are and joins those that overlap, and
// a bare caret with a selection or caret it touches. The main cursor stays
// the main one.
func joinCursors(cs []codeCursor) []codeCursor {
	order := func(x, y codeCursor) int {
		return cmp.Or(cmp.Compare(x.lo(), y.lo()), cmp.Compare(x.hi(), y.hi()))
	}
	if !slices.IsSortedFunc(cs, order) {
		slices.SortStableFunc(cs, order)
	}
	out := cs[:0]
	for _, k := range cs {
		if len(out) > 0 {
			last := &out[len(out)-1]
			if k.lo() < last.hi() || k.lo() == last.hi() && (k.bare() || last.bare()) {
				*last = joinCursor(*last, k)
				continue
			}
		}
		out = append(out, k)
	}
	return out
}

// joinCursor returns the cursor over both a and b. It goes the way of the
// main one, if that is one of them and has a selection.
func joinCursor(a, b codeCursor) codeCursor {
	k, other := a, b
	if b.main || !a.main && a.bare() {
		k, other = b, a
	}
	back := k.caret < k.anchor
	if k.bare() {
		back = other.caret < other.anchor
	}
	lo, hi := min(a.lo(), b.lo()), max(a.hi(), b.hi())
	k.anchor, k.caret = lo, hi
	if back {
		k.anchor, k.caret = hi, lo
	}
	k.main = a.main || b.main
	return k
}

// eachCursor runs f with each cursor in turn as the main one, for what f
// does to it: f moves the caret and the anchor and edits nothing. The main
// cursor is last.
func (c *CodeEditor) eachCursor(f func()) {
	if len(c.more) == 0 {
		f()
		return
	}
	cs := c.cursors()
	m := slices.IndexFunc(cs, func(k codeCursor) bool { return k.main })
	c.sweeping = true
	run := func(i int) {
		c.putCursor(cs[i])
		f()
		k := c.mainCursor()
		k.main = i == m
		cs[i] = k
	}
	for i := range cs {
		if i != m {
			run(i)
		}
	}
	run(m)
	c.sweeping = false
	c.setCursors(cs)
}

// adjustCursors moves the other cursors through a change to the buffer, as
// the buffer moves the caret's mark.
func (c *CodeEditor) adjustCursors(ch buffer.Change) {
	if len(c.more) == 0 || c.cursorEdit {
		return
	}
	end, delta := ch.Off+ch.Removed, ch.Inserted-ch.Removed
	move := func(p int) int {
		switch {
		case p < ch.Off:
			return p
		case p >= end:
			return p + delta
		}
		return ch.Off + ch.Inserted
	}
	for i := range c.more {
		k := &c.more[i]
		k.anchor, k.caret = move(k.anchor), move(k.caret)
	}
}

// tidyCursors brings the other cursors in order after changes that were
// not made at them: apart, and out of the middle of "\r\n".
func (c *CodeEditor) tidyCursors() {
	if len(c.more) == 0 || c.cursorEdit {
		return
	}
	fix := func(p int) int {
		if p = c.clampOff(p); p > 0 && p < c.buf.Len() {
			p = min(p, c.buf.LineEnd(c.buf.LineOf(p)))
		}
		return p
	}
	for i := range c.more {
		k := &c.more[i]
		k.anchor, k.caret = fix(k.anchor), fix(k.caret)
	}
	if n := len(c.more); len(c.cursors()) != n+1 {
		c.setCursors(c.cursors())
	}
}

// selecting reports whether any cursor has text selected.
func (c *CodeEditor) selecting() bool {
	return c.hasSelection() || slices.ContainsFunc(c.more, func(k codeCursor) bool { return !k.bare() })
}

// selectedParts returns the text selected by each cursor that has a
// selection, in the order of the text.
func (c *CodeEditor) selectedParts() []string {
	var parts []string
	for _, k := range c.cursors() {
		if !k.bare() {
			parts = append(parts, c.slice(k.lo(), k.hi()))
		}
	}
	return parts
}

// copyText is the text Copy puts on the clipboard: every selection, each
// on lines of its own.
func (c *CodeEditor) copyText() string { return strings.Join(c.selectedParts(), c.newline()) }

// announceCursors has a screen reader say how many cursors there are now,
// if that changed: it is told only of the main one.
func (c *CodeEditor) announceCursors() {
	n := len(c.more) + 1
	if r := c.root; r != nil && n != max(1, c.cursorsSaid) {
		r.Announce(formatString(c, func(s *Strings) string { return s.CursorCount }, message.Args{"count": n}), a11y.Polite)
	}
	c.cursorsSaid = n
}

// --- editing at every cursor ---

// codeCursorEdit is what one cursor does: [a, b) becomes s, and then the
// cursor is from anchor to caret, counted from a in the new text.
type codeCursorEdit struct {
	a, b          int
	s             string
	anchor, caret int
}

// typeAt is the edit that puts s over the selection of k.
func typeAt(k codeCursor, s string) codeCursorEdit {
	return codeCursorEdit{a: k.lo(), b: k.hi(), s: s, anchor: len(s), caret: len(s)}
}

// editCursors makes the edit that plan returns for each cursor, given its
// place among them, as one undo step; plan edits nothing and answers for
// the text as it is. What two deletions share is deleted once, and of two
// other edits that overlap the first is made. With own it is an undo step
// of its own, else typing and deleting go on in the last one as they do
// with one cursor.
func (c *CodeEditor) editCursors(own bool, plan func(i int, k codeCursor) codeCursorEdit) {
	if c.readOnly {
		return
	}
	cs := c.cursors()
	typing, deleting, over := true, true, false
	step := &codeCursorStep{before: slices.Clone(cs), lenBefore: c.buf.Len()}
	edits := make([]buffer.Edit, 0, len(cs))
	lines := make([]int, 0, 2*len(cs)) // those the edits start and end on
	end, delta := 0, 0                 // the last edit's end, and what the edits add
	for i := range cs {
		k := &cs[i]
		e := plan(i, *k)
		if e.a < end {
			if e.s != "" || e.b <= end {
				e = codeCursorEdit{} // done by the one before
			}
			e.a, e.b = end, max(end, e.b)
		}
		deleting = deleting && e.s == "" && k.bare()
		over = over || e.a < e.b
		typing = typing && e.s != "" && !strings.Contains(e.s, "\n")
		at := e.a + delta
		k.anchor, k.caret, k.after, k.hasPrefer = at+e.anchor, at+e.caret, at+e.caret, false
		if e.a == e.b && e.s == "" {
			continue
		}
		edits = append(edits, buffer.Edit{Off: e.a, Len: e.b - e.a, Text: []byte(e.s)})
		lines = append(lines, c.buf.LineOf(e.a), c.buf.LineOf(e.b))
		end = e.b
		delta += len(e.s) - (e.b - e.a)
	}
	if len(edits) == 0 {
		return
	}
	kind := undojoin.Other
	switch {
	case own:
	case typing:
		if over {
			c.buf.Seal() // typing over a selection begins a step
		}
		kind = undojoin.Typing
	case deleting:
		kind = undojoin.Delete
	}
	c.applyAtCursors(kind, step, edits, lines, cs)
}

// applyAtCursors makes edits, which are in the order of the text, touch
// lines and do not overlap, and puts the cursors at cs.
func (c *CodeEditor) applyAtCursors(kind undojoin.Kind, step *codeCursorStep, edits []buffer.Edit, lines []int, cs []codeCursor) {
	c.openFoldsAt(lines)
	c.ownEdit, c.cursorEdit = true, true
	if kind == undojoin.Other {
		c.buf.Seal()
	}
	tag := undojoin.Run(c.buf, kind, step, func() { c.buf.Apply(edits) })
	c.ownEdit, c.cursorEdit = false, false
	c.setCursors(cs)
	if st, ok := tag.(*codeCursorStep); ok {
		st.after, st.lenN = c.cursors(), c.buf.Len()
	}
	c.edited()
}

// restoreCursors puts the cursors where they were before the undo step
// tag, or with redo after it. It reports false when the step was not made
// at several cursors, or another edit has joined it since.
func (c *CodeEditor) restoreCursors(tag any, redo bool) bool {
	st, ok := tag.(*codeCursorStep)
	if !ok {
		return false
	}
	cs, n := st.before, st.lenBefore
	if redo {
		cs, n = st.after, st.lenN
	}
	if n != c.buf.Len() || len(cs) == 0 {
		return false
	}
	c.setCursors(slices.Clone(cs))
	return true
}

// pasteParts returns what each of n cursors gets of the pasted s: its own
// part when s was copied from as many selections or has as many lines,
// else all of it.
func (c *CodeEditor) pasteParts(s string, n int) []string {
	t := strings.ReplaceAll(s, "\r\n", "\n")
	if c.copied != nil && c.copied.all == t && len(c.copied.parts) == n {
		return c.copied.parts
	}
	if l := strings.Split(strings.TrimSuffix(t, "\n"), "\n"); len(l) == n {
		return l
	}
	return slices.Repeat([]string{s}, n)
}

// pasteAtCursors is paste with several cursors.
func (c *CodeEditor) pasteAtCursors(s string) {
	parts := c.pasteParts(s, len(c.cursors()))
	c.editCursors(true, func(i int, k codeCursor) codeCursorEdit { return typeAt(k, c.lineBreaks(parts[i])) })
}

// enterAtCursors is enter with several cursors.
func (c *CodeEditor) enterAtCursors() {
	nl := c.newline()
	c.editCursors(true, func(_ int, k codeCursor) codeCursorEdit {
		if c.ContinueLists {
			p := codePlan{CodeEditor: c, k: k}
			if continueList(&p) {
				return p.result()
			}
		}
		if c.NoAutoIndent {
			return typeAt(k, nl)
		}
		s, at := c.enterText(k.lo(), k.hi())
		e := typeAt(k, s)
		e.anchor, e.caret = at, at
		return e
	})
}

// tabAtCursors is tab with several cursors: it indents the lines that they
// touch when one of them has whole lines or more than one line selected.
func (c *CodeEditor) tabAtCursors(out bool) {
	lines := out || slices.ContainsFunc(c.cursors(), func(k codeCursor) bool {
		_, _, whole := c.tabLines(k.lo(), k.hi())
		return whole
	})
	if lines {
		c.indentAtCursors(out)
		return
	}
	c.editCursors(true, func(_ int, k codeCursor) codeCursorEdit { return typeAt(k, c.tabText(k.lo())) })
}

// indentAtCursors adds a level of indentation to every line a cursor
// touches, or with out takes one off. The cursors stay on their text.
func (c *CodeEditor) indentAtCursors(out bool) {
	if c.readOnly {
		return
	}
	cs := c.cursors()
	step := &codeCursorStep{before: slices.Clone(cs), lenBefore: c.buf.Len()}
	var edits []buffer.Edit
	next := 0
	for _, k := range cs {
		la, lb, _ := c.tabLines(k.lo(), k.hi())
		edits = c.indentEdits(edits, max(la, next), lb, out)
		next = max(next, lb+1)
	}
	if len(edits) == 0 {
		return
	}
	// sum[i] is what the first i edits add.
	sum := make([]int, len(edits)+1)
	lines := make([]int, len(edits))
	for i, e := range edits {
		sum[i+1] = sum[i] + len(e.Text) - e.Len
		lines[i] = c.buf.LineOf(e.Off)
	}
	// moved is where p goes. The start of a selection at the start of a
	// line stays there, so that the indentation is selected too.
	moved := func(p int, stay bool) int {
		i := sort.Search(len(edits), func(i int) bool { return edits[i].Off >= p })
		if i < len(edits) && edits[i].Off == p && !stay {
			i++
		}
		if i > 0 {
			p = max(p, edits[i-1].Off+edits[i-1].Len)
		}
		return p + sum[i]
	}
	for i := range cs {
		k := &cs[i]
		a, b := moved(k.lo(), !k.bare()), moved(k.hi(), false)
		if !k.bare() && k.hi() == c.buf.LineStart(c.buf.LineOf(k.hi())) {
			b = moved(k.hi(), true) // that line is not indented for this one
		}
		if k.caret < k.anchor {
			a, b = b, a
		}
		k.anchor, k.caret, k.after, k.hasPrefer = a, b, 0, false
	}
	c.applyAtCursors(undojoin.Other, step, edits, lines, cs)
}

// imeAtCursors puts an input method's text in at every cursor. What it
// deletes around the main one is deleted at the others only where they
// have the same text: what it wrote itself before.
func (c *CodeEditor) imeAtCursors(from, to int, commit string) {
	a, b := c.Selection()
	before, after := c.slice(from, a), c.slice(b, to)
	n := c.buf.Len()
	c.editCursors(false, func(_ int, k codeCursor) codeCursorEdit {
		e := typeAt(k, commit)
		if i := e.a - len(before); i >= 0 && c.slice(i, e.a) == before {
			e.a = i
		}
		if i := e.b + len(after); i <= n && c.slice(e.b, i) == after {
			e.b = i
		}
		return e
	})
}

// deleteAtCursors deletes the selection of each cursor that has one, and
// what at gives for the offset of each bare caret.
func (c *CodeEditor) deleteAtCursors(at func(p int) (a, b int)) {
	c.editCursors(false, func(_ int, k codeCursor) codeCursorEdit {
		if k.bare() {
			k.anchor, k.caret = at(k.caret)
		}
		return typeAt(k, "")
	})
}

// codePlan lets the commands of textcmd.go work at one of several cursors:
// it notes the edit and the selection they make instead of making them.
type codePlan struct {
	*CodeEditor
	k    codeCursor
	e    codeCursorEdit
	done bool
}

// Selection is the cursor's range.
func (p *codePlan) Selection() (start, end int) { return p.k.lo(), p.k.hi() }

// ReadOnly is false: editCursors has looked.
func (p *codePlan) ReadOnly() bool { return false }

// Replace notes an edit.
func (p *codePlan) Replace(a, b int, s string) {
	p.e, p.done = codeCursorEdit{a: a, b: b, s: s, anchor: len(s), caret: len(s)}, true
}

// Select notes where the cursor goes after it.
func (p *codePlan) Select(anchor, caret int) {
	if p.done {
		p.e.anchor, p.e.caret = anchor-p.e.a, caret-p.e.a
	}
}

// result is the noted edit, or one that leaves the cursor as it is.
func (p *codePlan) result() codeCursorEdit {
	if !p.done {
		a := p.k.lo()
		return codeCursorEdit{a: a, b: a, anchor: p.k.anchor - a, caret: p.k.caret - a}
	}
	return p.e
}

// command runs a command of textcmd.go at every cursor, as one undo step.
func (c *CodeEditor) command(run func(t textCmdTarget)) {
	if len(c.more) == 0 {
		run(c)
		return
	}
	c.editCursors(true, func(_ int, k codeCursor) codeCursorEdit {
		p := codePlan{CodeEditor: c, k: k}
		run(&p)
		return p.result()
	})
	c.sync(true)
}

// --- adding cursors ---

// SelectNextMatch selects the word at the caret, or, with text selected,
// adds a cursor that selects the next place with the same text, as Ctrl+D
// (Command+D on macOS) does. After the end of the text it goes on from the
// start. The new cursor is the main one. Upper and lower case are
// different, and after a word was selected by it, only whole words are
// found. It reports false when there was nothing to select or add.
//
// Experimental: new in 1.4.
func (c *CodeEditor) SelectNextMatch() bool {
	c.flush()
	if !c.hasSelection() {
		ok := false
		c.eachCursor(func() { ok = c.selectWord() }) // the main one's is the last
		if ok {
			c.wordSelected()
		}
		c.sync(true)
		return ok
	}
	cs := c.cursors()
	if len(cs) >= MaxCodeCursors {
		return false
	}
	a, b := c.Selection()
	word := c.wholeWord()
	sep := []byte(c.slice(a, b))
	for from, wrapped := b, false; ; {
		i := c.buf.Index(sep, from)
		if i < 0 || wrapped && i >= a {
			if wrapped {
				return false
			}
			from, wrapped = 0, true
			continue
		}
		// The first cursor that ends after the start of the match.
		k := sort.Search(len(cs), func(k int) bool { return cs[k].hi() > i })
		if k < len(cs) && cs[k].lo() < i+len(sep) {
			from = cs[k].hi()
			continue
		}
		if !c.isMatch(i, i+len(sep), word) {
			from = i + len(sep)
			continue
		}
		back := c.caret.Offset() < c.anchor.Offset()
		for j := range cs {
			cs[j].main = false
		}
		n := codeCursor{anchor: i, caret: i + len(sep), main: true}
		if back {
			n.anchor, n.caret = n.caret, n.anchor
		}
		c.buf.Seal()
		c.setCursors(append(cs, n))
		if word {
			c.wordSelected()
		}
		c.publishPrimary()
		c.sync(true)
		return true
	}
}

// SelectAllMatches selects every place with the selected text, or with the
// word at the caret, as Ctrl+Shift+L (Command+Shift+L on macOS) does, and
// returns how many there are, at most MaxCodeCursors. It finds what
// SelectNextMatch finds. The view stays where it is. With no word at the
// caret it does nothing and returns 0.
//
// Experimental: new in 1.4.
func (c *CodeEditor) SelectAllMatches() int {
	c.flush()
	if !c.hasSelection() {
		if !c.selectWord() {
			return 0
		}
		c.wordSelected()
	}
	m := c.mainCursor()
	a, b := c.Selection()
	word := c.wholeWord()
	sep := []byte(c.slice(a, b))
	m.hasPrefer = false
	cs := []codeCursor{m}
	for from := 0; len(cs) < MaxCodeCursors; {
		i := c.buf.Index(sep, from)
		if i < 0 {
			break
		}
		if i < b && i+len(sep) > a {
			from = b // the main one, or over it
			continue
		}
		from = i + len(sep)
		if !c.isMatch(i, from, word) {
			continue
		}
		k := codeCursor{anchor: i, caret: from}
		if m.caret < m.anchor {
			k.anchor, k.caret = k.caret, k.anchor
		}
		cs = append(cs, k)
	}
	c.buf.Seal()
	c.setCursors(cs)
	if word {
		c.wordSelected()
	}
	c.publishPrimary()
	c.sync(false)
	return len(c.more) + 1
}

// selectWord selects the word the bare caret is in or next to. It leaves a
// selection as it is, and reports whether there is one.
func (c *CodeEditor) selectWord() bool {
	if c.hasSelection() {
		return true
	}
	p := c.caret.Offset()
	a, b := c.wordStart(p), p
	rest := c.buf.Slice(p, min(c.buf.LineEnd(c.buf.LineOf(p)), p+codeWordReach))
	for len(rest) > 0 {
		r, n := utf8.DecodeRune(rest)
		if r == utf8.RuneError && n <= 1 || !codeWordRune(r) {
			break
		}
		b += n
		rest = rest[n:]
	}
	if a == b {
		return false
	}
	c.buf.Seal()
	c.anchor.Set(a)
	c.caret.Set(b)
	c.after, c.hasPrefer = b, false
	c.Invalidate()
	return true
}

// wordSelected notes that the main selection is a whole word, found by a
// search for it, and wholeWord reports whether it still is.
func (c *CodeEditor) wordSelected() {
	a, b := c.Selection()
	c.wordSel = codeWordSel{a: a, b: b, version: c.buf.Version(), ok: true}
}

func (c *CodeEditor) wholeWord() bool {
	a, b := c.Selection()
	return c.wordSel == codeWordSel{a: a, b: b, version: c.buf.Version(), ok: true}
}

// isMatch reports whether a cursor may select [a, b), a place with the text
// looked for: not half of a "\r\n", and with word only a whole word.
func (c *CodeEditor) isMatch(a, b int, word bool) bool {
	for _, p := range [...]int{a, b} {
		if p > c.buf.LineEnd(c.buf.LineOf(p)) {
			return false
		}
	}
	return !word || c.isWord(a, b)
}

// isWord reports whether no letter, digit or underscore is next to [a, b).
func (c *CodeEditor) isWord(a, b int) bool {
	snap := c.buf.Snapshot()
	if a > 0 {
		if r, _ := snap.RuneBefore(a); codeWordRune(r) {
			return false
		}
	}
	if b < snap.Len() {
		if r, _ := snap.RuneAt(b); codeWordRune(r) {
			return false
		}
	}
	return true
}

// AddCursorAbove adds a caret on the line above each cursor, in its
// column, as Ctrl+Alt+Up (Command+Option+Up on macOS) and Shift+Alt+Up do.
//
// Experimental: new in 1.4.
func (c *CodeEditor) AddCursorAbove() { c.addCursorLine(-1) }

// AddCursorBelow adds a caret on the line below each cursor, in its
// column, as Ctrl+Alt+Down (Command+Option+Down on macOS) and
// Shift+Alt+Down do.
//
// Experimental: new in 1.4.
func (c *CodeEditor) AddCursorBelow() { c.addCursorLine(1) }

func (c *CodeEditor) addCursorLine(n int) {
	c.flush()
	cs := c.cursors()
	c.sweeping = true
	for i, count := 0, len(cs); i < count && len(cs) < MaxCodeCursors; i++ {
		c.putCursor(cs[i])
		ln := c.buf.LineOf(cs[i].caret)
		c.vertical(n, false)
		cs[i].prefer, cs[i].hasPrefer = c.preferCol, true
		if k := c.mainCursor(); c.buf.LineOf(k.caret) != ln {
			k.main, cs[i].main = cs[i].main, false
			cs = append(cs, k)
		}
	}
	c.sweeping = false
	c.buf.Seal()
	c.setCursors(cs)
	c.sync(true)
}

// SelectColumns selects a box of text: on each line from line to toLine,
// what is shown from column col to toCol, with a cursor each. Lines and
// columns count from 0, a tab takes the columns up to the next tab stop,
// and toLine and toCol are where the carets are. A line that ends before
// the box is left out, unless all do. Lines in closed folds are left out
// too. Dragging with Shift+Alt does this.
//
// Experimental: new in 1.4.
func (c *CodeEditor) SelectColumns(line, col, toLine, toCol int) {
	c.flush()
	last := c.buf.LineCount() - 1
	clampLine := func(ln int) int { return c.shownLine(max(0, min(ln, last))) }
	line, toLine = clampLine(line), clampLine(toLine)
	col, toCol = max(0, col), max(0, toCol)
	tw := c.tabWidth()
	var cs []codeCursor
	// From the far end, so that the main one is kept at the limit.
	for ln, n := toLine, 0; n < MaxCodeCursors; n++ {
		k := codeCursor{anchor: c.offsetShownAt(ln, col, tw), caret: c.offsetShownAt(ln, toCol, tw)}
		if c.shownColumn(c.buf.LineEnd(ln), tw) >= min(col, toCol) {
			cs = append(cs, k)
		}
		if ln == line {
			break
		}
		if ln < line {
			ln = c.nextLine(ln)
		} else {
			ln = c.shownLine(ln - 1)
		}
	}
	if len(cs) == 0 {
		p := c.buf.LineEnd(toLine)
		cs = append(cs, codeCursor{anchor: p, caret: p})
	}
	cs[0].main = true
	c.buf.Seal()
	c.setCursors(cs)
	c.sync(true)
}

// --- input ---

// cursorsKey handles the keys that move several cursors or go back to one.
// The rest of the keys do what they do with one, at every cursor.
func (c *CodeEditor) cursorsKey(e *KeyEvent) bool {
	if len(c.more) == 0 || c.sweeping {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch e.Key {
	case window.KeyEscape:
		if m != 0 {
			return false
		}
		c.collapse()
		c.announceCursors()
	case window.KeyLeft, window.KeyRight, window.KeyUp, window.KeyDown, window.KeyHome, window.KeyEnd:
		used := false
		c.eachCursor(func() { used = c.key(e) })
		if used && m.Has(window.ModShift) {
			c.publishPrimary()
		}
		return used
	default:
		return false
	}
	c.tabEsc = false
	return true
}

// lateKey handles the keys that add cursors. It comes after the program's
// own shortcuts, so one that had such a key before keeps it (lateKeyer).
func (c *CodeEditor) lateKey(e *KeyEvent) bool {
	if c.NoMultiCursor {
		return false
	}
	var f func()
	switch {
	case e.Shortcut(window.ModPrimary, window.KeyD):
		f = func() { c.SelectNextMatch() }
	case e.Shortcut(window.ModPrimary|window.ModShift, window.KeyL):
		f = func() { c.SelectAllMatches() }
	case e.Shortcut(window.ModPrimary|window.ModAlt, window.KeyUp),
		e.Shortcut(window.ModShift|window.ModAlt, window.KeyUp):
		f = c.AddCursorAbove
	case e.Shortcut(window.ModPrimary|window.ModAlt, window.KeyDown),
		e.Shortcut(window.ModShift|window.ModAlt, window.KeyDown):
		f = c.AddCursorBelow
	default:
		return false
	}
	if c.finishPreedit() {
		return true
	}
	f()
	c.announceCursors()
	return true
}

// cursorPress handles a press of the primary button with Alt held, at
// offset i: it adds a cursor there, or takes away the one that is there,
// and with Shift selects the box from the caret. It reports false for a
// press that is for the main cursor.
func (c *CodeEditor) cursorPress(e *PointerEvent, i int) bool {
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock | window.ModShift)
	if c.NoMultiCursor || m != window.ModAlt {
		c.collapse()
		return false
	}
	if e.Clicks >= 2 {
		// The word or line at the cursor that the first press added.
		return c.cursorGone
	}
	c.cursorGone = false
	if e.Mods.Has(window.ModShift) {
		p := c.anchor.Offset()
		c.boxLine, c.boxCol = c.buf.LineOf(p), c.shownColumn(p, c.tabWidth())
		c.collapse()
		c.dragUnit = codeDragBox
		c.dragBox(e)
		return true
	}
	cs := c.cursors()
	if at := slices.IndexFunc(cs, func(k codeCursor) bool { return k.lo() <= i && i <= k.hi() }); at >= 0 && len(cs) > 1 {
		gone := cs[at]
		cs = slices.Delete(cs, at, at+1)
		if gone.main {
			cs[len(cs)-1].main = true
		}
		c.setCursors(cs)
		c.cursorGone = true
		c.dragUnit = 0
		return true
	}
	if len(cs) >= MaxCodeCursors {
		return true
	}
	for k := range cs {
		cs[k].main = false
	}
	c.EndSnippet()
	// Not joined with what it is in or touches before it is let go, as it
	// may be dragged on from there.
	c.more = cs
	c.cursorGen++
	c.dragUnit = 1
	c.moveNear(i, e.Pos, false)
	return true
}

// codeDragBox is the dragUnit of a drag that selects a box.
const codeDragBox = 4

// dragBox selects the box from where the drag began to the pointer.
func (c *CodeEditor) dragBox(e *PointerEvent) {
	ox, _ := c.origin()
	col := int(math.Round((e.Pos.X - ox) / c.cellW()))
	c.SelectColumns(c.boxLine, c.boxCol, c.lineAtY(e.Pos.Y), col)
}

// cursorsDropped joins the cursors that a drag left over one another.
func (c *CodeEditor) cursorsDropped() {
	if len(c.more) > 0 {
		c.setCursors(c.cursors())
	}
	c.announceCursors()
}

// cursorsIn returns the cursors, in the order of the text, that touch
// [a, b], the main one among them.
func (c *CodeEditor) cursorsIn(a, b int) []codeCursor {
	out := []codeCursor{c.mainCursor()}
	// While one is dragged over others they may overlap; they are still in
	// order of their starts.
	n := sort.Search(len(c.more), func(i int) bool { return c.more[i].lo() > b })
	for _, k := range c.more[:n] {
		if k.hi() >= a {
			out = append(out, k)
		}
	}
	return out
}
