package widget

import (
	"cmp"
	"hash/maphash"
	"slices"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Snippets: text with tab stops that a CodeEditor lets the user fill in
// one after the other (InsertSnippet).

// codeSnippetLimit is the most stop ranges a CodeEditor keeps of one
// snippet, which often comes from another program; the rest are dropped,
// but for the final stop.
const codeSnippetLimit = 1000

// Snippet is text with places for the user to fill in, the tab stops, as
// a language server's completions can be. The editor takes it parsed: it
// reads no snippet syntax. See CodeEditor.InsertSnippet.
//
// Experimental: new in 0.6. SnippetStop.Ranges may become a slice of
// structs before snippets are declared stable.
type Snippet struct {
	// Text is the text to insert, placeholders and all. Its line breaks
	// may be "\n", "\r\n" or "\r"; the document's own are inserted.
	Text string
	// Stops are the tab stops in the order they are visited. The last
	// one is where the caret ends up; a snippet with one stop only puts
	// the caret there, and one with none leaves it after the text.
	Stops []SnippetStop
}

// SnippetStop is one tab stop of a Snippet.
//
// Experimental: see Snippet.
type SnippetStop struct {
	// Ranges are byte ranges [start, end) of Snippet.Text; an empty one
	// is a bare caret position. More than one means mirrors: the first
	// is selected, and what is typed in it shows in the others too. They
	// should hold the same text. A range may lie inside another stop's
	// range (a nested placeholder). A range outside Text, one that ends
	// before it starts and one that overlaps an earlier one in any other
	// way than nesting in another stop's are ignored.
	Ranges [][2]int
	// Choices, if set, are offered in the completion list when the stop
	// is reached; the one chosen replaces the stop's text. The last stop
	// offers none: the mode has ended there.
	Choices []string
}

// codeSnipSpan is one range of a stop, which follows edits.
type codeSnipSpan struct {
	start, end int
	stop       int // index into codeSnippet.stops
	order      int // its place among the ranges given for the stop
	// parent is the index of the smallest range that holds this one, or
	// -1. The ranges are kept in the order of the text, a parent before
	// its children, which tells apart empty ranges at one offset.
	parent int
	dead   bool // its text was replaced
}

// codeSnippet is a CodeEditor's snippet mode.
type codeSnippet struct {
	start, end int // the whole snippet, following edits
	spans      []codeSnipSpan
	stops      [][]int // each stop's spans, the primary one first
	choices    [][]string
	cur        int // the stop being filled in
	prim       int // the span of cur last selected or typed in
	target     int // the span the editor's own edit is in, or -1
	history    bool
	// atStart and atEnd count the bytes an undo or redo inserted right
	// before and after the snippet: its own, if they were deleted there.
	atStart, atEnd int
	// saved are the stops' ranges at the texts the snippet has had, the
	// oldest first, and at the one it has now. An undo or redo takes its
	// ranges from there: the change alone does not tell in which of two
	// stops that touch a deleted text stood, nor bring back a nested stop
	// that was typed over.
	saved []codeSnippetState
	at    int
}

// codeSnippetState is the ranges of a snippet's stops, from the
// snippet's start, at one of its texts.
type codeSnippetState struct {
	n     int // the text's length
	sum   uint64
	spans []codeSnipSpan
}

const (
	// codeSnippetHashed is the longest snippet text whose ranges are
	// saved, which reads the text at each edit.
	codeSnippetHashed = 64 << 10
	// codeSnippetSaved is the most ranges kept in codeSnippet.saved.
	codeSnippetSaved = 1 << 15
)

var codeSnippetSeed = maphash.MakeSeed()

// snippetSum returns the hash of the snippet's text.
func (c *CodeEditor) snippetSum(sn *codeSnippet) uint64 {
	var h maphash.Hash
	h.SetSeed(codeSnippetSeed)
	for ch := range c.buf.Snapshot().Chunks(sn.start, sn.end) {
		h.Write(ch)
	}
	return h.Sum64()
}

// saveSnippet saves the ranges at the present text, dropping those of
// undone edits when the text is a new one.
func (c *CodeEditor) saveSnippet(sn *codeSnippet) {
	n := sn.end - sn.start
	if n > codeSnippetHashed {
		sn.saved, sn.at = nil, 0
		return
	}
	st := codeSnippetState{n: n, sum: c.snippetSum(sn), spans: slices.Clone(sn.spans)}
	for i := range st.spans {
		st.spans[i].start -= sn.start
		st.spans[i].end -= sn.start
	}
	if sn.at < len(sn.saved) {
		if x := &sn.saved[sn.at]; x.n == n && x.sum == st.sum {
			*x = st
			return
		}
		clear(sn.saved[sn.at+1:])
		sn.saved = sn.saved[:sn.at+1]
	}
	if len(sn.saved) > 1 && len(sn.saved)*len(sn.spans) >= codeSnippetSaved {
		sn.saved = slices.Delete(sn.saved, 0, len(sn.saved)/2)
	}
	sn.saved = append(sn.saved, st)
	sn.at = len(sn.saved) - 1
}

// restoreSnippet takes the ranges saved at the present text, after an
// undo or a redo. It reports false when there are none: the insertion of
// the snippet was undone, or an edit too long ago.
func (c *CodeEditor) restoreSnippet(sn *codeSnippet, redo bool) bool {
	n := sn.end - sn.start
	if n > codeSnippetHashed {
		return false
	}
	sum, step := c.snippetSum(sn), -1
	if redo {
		step = 1
	}
	for i := sn.at; i >= 0 && i < len(sn.saved); i += step {
		if x := &sn.saved[i]; x.n == n && x.sum == sum {
			sn.at = i
			copy(sn.spans, x.spans)
			for k := range sn.spans {
				sn.spans[k].start += sn.start
				sn.spans[k].end += sn.start
			}
			return true
		}
	}
	return false
}

// InsertSnippet replaces bytes [start, end) of the text with s, as one
// undo step, puts the caret in the first tab stop with its text
// selected, and starts snippet mode. Later lines of s.Text take the
// indentation of the line it is inserted on, and their leading tabs
// become the editor's indent unit (tabs, with UseTabs).
//
// In snippet mode the stops are boxed, and inlay hints inside the
// snippet are not shown. Tab goes to the next stop and
// Shift+Tab to the one before; typing in a stop changes its mirrors in
// the same undo step, and text being composed by an input method shows
// in them once committed. (A stop with mirrors takes one undo step for
// each key, not one for a run of typing.) The mode ends on Escape, when
// the last stop is reached, when the caret or selection leaves the
// snippet, and on an edit or undo that changes the snippet's text
// outside the current stop. Edits outside the snippet, such as an import
// added at the top of the file by OnCompleted, keep the mode. While a
// completion list shows, Escape closes it and Enter takes the
// highlighted item. Tab goes to the next stop when the list opened by
// itself; it takes the item after Ctrl+Space, or once the arrows have
// moved the highlight.
//
// Inside snippet mode, a snippet with two or more stops starts the mode
// afresh with its own stops; one with fewer, put inside the current
// stop, is plain text there and the mode goes on.
//
// start and end are clamped to the text and moved back to character
// boundaries. A read-only editor does nothing. OnChange is called. Call
// it from the UI goroutine; s is not retained.
//
// Experimental: see Snippet.
func (c *CodeEditor) InsertSnippet(start, end int, s Snippet) {
	if c.readOnly {
		return
	}
	c.flush()
	start, end = c.runeOff(min(start, end)), c.runeOff(max(start, end))
	ls := c.buf.LineStart(c.buf.LineOf(start))
	indent := c.slice(ls, c.indentEnd(ls, start))
	out, at := codeSnippetText(s.Text, c.newline(), indent, c.indentUnit())
	sn := newCodeSnippet(s, at)

	if old := c.snip; old != nil && len(sn.stops) < 2 && old.spanAt(start, end) >= 0 {
		// Plain text in the current stop; the mode goes on.
		sa, sb := len(out), len(out)
		if len(sn.stops) == 1 {
			p := sn.spans[sn.stops[0][0]]
			sa, sb = p.start, p.end
		}
		// A program's text, not the word typed: replace counts it as
		// the user's, so the list and an ask under way go here (#469).
		c.CloseCompletions()
		c.compAsk.reset = true
		c.buf.Seal()
		c.replace(start, end, out)
		c.buf.Seal()
		at := c.caret.Offset() - len(out) // mirrors before may have grown
		c.anchor.Set(at + sa)
		c.caret.Set(at + sb)
		c.sync(true)
		return
	}

	c.EndSnippet()
	c.CloseCompletions()
	c.buf.Seal()
	if start != end || out != "" {
		c.buf.ReplaceString(start, end-start, out)
	}
	c.buf.Seal()
	sn.start, sn.end = start, start+len(out)
	for i := range sn.spans {
		sn.spans[i].start += start
		sn.spans[i].end += start
	}
	a, b := sn.end, sn.end
	if len(sn.stops) > 0 {
		sn.prim = sn.stops[0][0]
		a, b = sn.spans[sn.prim].start, sn.spans[sn.prim].end
	}
	c.anchor.Set(a)
	c.caret.Set(b)
	if c.nClosed > 0 {
		// A closed fold that the snippet's lines went into shows them.
		var lines []int
		for ln, last := c.buf.LineOf(sn.start), c.buf.LineOf(sn.end); ln <= last; ln++ {
			lines = append(lines, ln)
		}
		c.openFoldsAt(lines)
	}
	if len(sn.stops) > 1 {
		c.snip = sn
		c.saveSnippet(sn)
		c.relayHints()
	}
	c.edited()
	c.sync(true)
	c.showChoices()
}

// SnippetActive reports whether the editor is in snippet mode (see
// InsertSnippet).
//
// Experimental: see Snippet.
func (c *CodeEditor) SnippetActive() bool { return c.snip != nil }

// EndSnippet leaves snippet mode, as Escape does; the text and the
// selection stay.
//
// Experimental: see Snippet.
func (c *CodeEditor) EndSnippet() {
	if c.snip == nil {
		return
	}
	c.snip = nil
	c.relayHints()
	if c.comp != nil && c.comp.choice {
		c.CloseCompletions()
	}
	c.Invalidate()
}

// codeSnippetText returns text as it is to be inserted, with the line
// breaks nl, later lines indented by indent and their leading tabs as
// unit, and the offset in it of each offset of text.
func codeSnippetText(text, nl, indent, unit string) (string, []int) {
	var b strings.Builder
	at := make([]int, len(text)+1)
	for i := 0; i < len(text); {
		at[i] = b.Len()
		if ch := text[i]; ch != '\n' && ch != '\r' {
			b.WriteByte(ch)
			i++
			continue
		}
		if strings.HasPrefix(text[i:], "\r\n") {
			at[i+1] = b.Len()
			i++
		}
		i++
		b.WriteString(nl)
		b.WriteString(indent)
		for ; i < len(text) && text[i] == '\t'; i++ {
			at[i] = b.Len()
			b.WriteString(unit)
		}
	}
	at[len(text)] = b.Len()
	return b.String(), at
}

// newCodeSnippet checks s's stops and returns them at the offsets of the
// inserted text (at), from 0.
func newCodeSnippet(s Snippet, at []int) *codeSnippet {
	sn := &codeSnippet{target: -1}
	var spans []codeSnipSpan
	stops := 0
	// take adds the good ranges of s.Stops[i] as the next stop. looks
	// bounds the ranges looked at, however many are bad.
	looks := 0
	take := func(i, limit int) {
		n := 0
		for order, r := range s.Stops[i].Ranges {
			a, b := r[0], r[1]
			if len(spans) >= limit || looks == 0 {
				break
			}
			looks--
			if a < 0 || b < a || b > len(s.Text) {
				continue
			}
			for a > 0 && a < len(s.Text) && !utf8.RuneStart(s.Text[a]) {
				a--
			}
			for b > a && b < len(s.Text) && !utf8.RuneStart(s.Text[b]) {
				b--
			}
			x := codeSnipSpan{start: at[a], end: at[b], stop: stops, order: order}
			if slices.ContainsFunc(spans, func(y codeSnipSpan) bool {
				if x.start < y.end && y.start < x.end {
					// Overlapping: only nesting in another stop is kept.
					nested := x.start >= y.start && x.end <= y.end || y.start >= x.start && y.end <= x.end
					return x.stop == y.stop || !nested
				}
				return x.stop == y.stop && x.start == y.start && x.end == y.end
			}) {
				continue
			}
			spans = append(spans, x)
			n++
		}
		if n > 0 {
			stops++
			sn.choices = append(sn.choices, slices.Clone(s.Stops[i].Choices[:min(len(s.Stops[i].Choices), codeCompLimit)]))
		}
	}
	// The final stop is kept when the others fill the limit.
	last := len(s.Stops) - 1
	looks = 4 * codeSnippetLimit
	for i := 0; i < last && len(spans) < codeSnippetLimit-1 && looks > 0; i++ {
		take(i, codeSnippetLimit-1)
	}
	if last >= 0 {
		looks = codeSnippetLimit
		take(last, codeSnippetLimit)
	}

	// The order of the text: at one offset an empty range first, then
	// the longer before the shorter, which it holds.
	slices.SortStableFunc(spans, func(x, y codeSnipSpan) int {
		if d := cmp.Compare(x.start, y.start); d != 0 {
			return d
		}
		if (x.start == x.end) != (y.start == y.end) {
			if x.start == x.end {
				return -1
			}
			return 1
		}
		return cmp.Compare(y.end, x.end)
	})
	sn.stops = make([][]int, stops)
	var open []int
	for i := range spans {
		x := &spans[i]
		for len(open) > 0 {
			p := spans[open[len(open)-1]]
			// An empty range at either end of p stands beside it.
			if x.start >= p.start && x.end <= p.end && p.start < p.end &&
				(x.start < x.end || x.start > p.start && x.start < p.end) {
				break
			}
			open = open[:len(open)-1]
		}
		x.parent = -1
		if len(open) > 0 {
			x.parent = open[len(open)-1]
		}
		open = append(open, i)
		sn.stops[x.stop] = append(sn.stops[x.stop], i)
	}
	sn.spans = spans
	// The primary range of each stop is the one given first.
	for _, st := range sn.stops {
		slices.SortFunc(st, func(i, j int) int { return cmp.Compare(spans[i].order, spans[j].order) })
	}
	return sn
}

// holds reports whether the bytes [a, b] lie in the span.
func (x *codeSnipSpan) holds(a, b int) bool { return !x.dead && x.start <= a && b <= x.end }

// spanAt returns the current stop's span that holds [a, b], or -1: the
// one last used, when it does.
func (sn *codeSnippet) spanAt(a, b int) int {
	if sn.spans[sn.prim].stop == sn.cur && sn.spans[sn.prim].holds(a, b) {
		return sn.prim
	}
	for _, i := range sn.stops[sn.cur] {
		if sn.spans[i].holds(a, b) {
			return i
		}
	}
	return -1
}

// live returns the first span of stop i that is still there, or -1.
func (sn *codeSnippet) live(i int) int {
	for _, k := range sn.stops[i] {
		if !sn.spans[k].dead {
			return k
		}
	}
	return -1
}

// inside reports whether span i lies in span k.
func (sn *codeSnippet) inside(i, k int) bool {
	for i = sn.spans[i].parent; i >= 0; i = sn.spans[i].parent {
		if i == k {
			return true
		}
	}
	return false
}

// adjustSnippet moves the snippet's ranges through a change to the
// buffer, or ends the mode when the change is in the snippet but not in
// the current stop.
func (c *CodeEditor) adjustSnippet(ch buffer.Change) {
	sn := c.snip
	if sn == nil {
		return
	}
	off, cut, delta := ch.Off, ch.Off+ch.Removed, ch.Inserted-ch.Removed
	// The editor's own edits (target) and undo and redo belong to the
	// current stop when they fit it. A program's edit at an end of the
	// snippet (an import) is outside it.
	k := -1
	switch {
	case sn.target >= 0 && sn.spans[sn.target].holds(off, cut):
		k = sn.target
	case sn.history && sn.spanAt(off, cut) >= 0:
		k = sn.spanAt(off, cut)
	case cut <= sn.start:
		if sn.history && ch.Removed == 0 && off == sn.start {
			sn.atStart += ch.Inserted
		}
		sn.start += delta
		sn.end += delta
		for i := range sn.spans {
			sn.spans[i].start += delta
			sn.spans[i].end += delta
		}
		return
	case off >= sn.end:
		if sn.history && ch.Removed == 0 && off == sn.end {
			sn.atEnd += ch.Inserted
		}
		return
	default:
		if k = sn.spanAt(off, cut); k < 0 {
			c.snip = nil
			c.relayHints()
			return
		}
	}
	for i := range sn.spans {
		x := &sn.spans[i]
		switch {
		case x.dead:
		case i == k || sn.inside(k, i):
			x.end += delta
		case sn.inside(i, k):
			switch {
			case x.start <= off && cut <= x.end && (ch.Removed > 0 && x.start < x.end || x.start < off && off < x.end):
				x.end += delta
			case x.end <= off:
			case x.start >= cut:
				x.start += delta
				x.end += delta
			default:
				x.dead = true
			}
		case i > k:
			x.start += delta
			x.end += delta
		}
	}
	sn.end += delta
}

// snippetHistory is called before an undo or redo, whose changes belong
// to the current stop when they fit it. The func it returns is called
// after, and puts the stops back where they were at that text, or ends
// the mode when the snippet's insertion was undone.
func (c *CodeEditor) snippetHistory(redo bool) func() {
	sn := c.snip
	if sn == nil {
		return func() {}
	}
	c.saveSnippet(sn) // a program's edit may have come since
	sn.history, sn.atStart, sn.atEnd = true, 0, 0
	return func() {
		sn.history = false
		if c.snip != sn {
			return
		}
		if sn.atStart > 0 || sn.atEnd > 0 {
			// Text that came back at an end of the snippet is the
			// snippet's own if it had that text before: then the change
			// was outside the current stop, and ends the mode. Else it
			// is a program's, such as an import.
			sn.start, sn.end = sn.start-sn.atStart, sn.end+sn.atEnd
			if c.restoreSnippet(sn, redo) {
				c.EndSnippet()
				return
			}
			sn.start, sn.end = sn.start+sn.atStart, sn.end-sn.atEnd
		}
		if !c.restoreSnippet(sn, redo) {
			c.EndSnippet()
		}
	}
}

// snippetEdit is called before the editor replaces bytes [a, b]; the
// func it returns is called after, and copies the current stop's text to
// its mirrors in the same undo step.
func (c *CodeEditor) snippetEdit(a, b int) func() {
	if c.comp != nil && c.comp.choice {
		c.CloseCompletions() // the choice is being typed over
	}
	sn := c.snip
	if sn == nil {
		return func() {}
	}
	k := sn.spanAt(a, b)
	if k < 0 {
		return func() {}
	}
	c.saveSnippet(sn) // a program's edit may have come since
	sn.target, sn.prim = k, k
	mirrors := len(sn.stops[sn.cur]) > 1
	if mirrors {
		c.buf.BeginGroup()
	}
	return func() {
		if mirrors {
			if c.snip == sn {
				c.mirrorSnippet(sn, k)
			}
			c.buf.EndGroup()
		}
		sn.target = -1
		if c.snip == sn {
			c.saveSnippet(sn)
		}
	}
}

// mirrorSnippet gives the current stop's other spans the text of span k,
// changing only what differs, and keeps the caret where it is in k.
func (c *CodeEditor) mirrorSnippet(sn *codeSnippet, k int) {
	src := &sn.spans[k]
	rel := c.caret.Offset() - src.start
	want := c.slice(src.start, src.end)
	changed := false
	for _, i := range sn.stops[sn.cur] {
		m := &sn.spans[i]
		if i == k || m.dead || c.snip != sn {
			continue
		}
		have := c.slice(m.start, m.end)
		if have == want {
			continue
		}
		p, q := codeCommon(have, want)
		sn.target = i
		c.buf.ReplaceString(m.start+p, len(have)-p-q, want[p:len(want)-q])
		changed = true
	}
	if changed {
		c.caret.Set(src.start + rel)
		c.anchor.Set(src.start + rel)
	}
}

// codeCommon returns the lengths of the start and the end that a and b
// share, in whole characters and without overlap.
func codeCommon(a, b string) (head, tail int) {
	n := min(len(a), len(b))
	for head < n && a[head] == b[head] {
		head++
	}
	for head > 0 && (head < len(a) && !utf8.RuneStart(a[head]) || head < len(b) && !utf8.RuneStart(b[head])) {
		head--
	}
	for tail < n-head && a[len(a)-1-tail] == b[len(b)-1-tail] {
		tail++
	}
	for tail > 0 && !utf8.RuneStart(a[len(a)-tail]) {
		tail--
	}
	return head, tail
}

// snippetTrim cuts from the start of a completion, which is to replace
// [a, b) with s, what it leaves as it is, so that completing a word that
// began before the current stop keeps the mode.
func (c *CodeEditor) snippetTrim(a, b int, s string) (int, string) {
	if c.snip == nil || c.snip.spanAt(a, b) >= 0 {
		return a, s
	}
	p, _ := codeCommon(c.slice(a, b), s)
	return a + p, s[p:]
}

// checkSnippet ends the mode when the caret or selection has left the
// snippet, and follows the caret into another stop.
func (c *CodeEditor) checkSnippet() {
	sn := c.snip
	if sn == nil {
		return
	}
	a, b := c.Selection()
	if c.readOnly || a < sn.start || b > sn.end {
		c.EndSnippet()
		return
	}
	if sn.spanAt(a, b) >= 0 {
		return
	}
	// The smallest range of another stop that holds them, but the last.
	best := -1
	for i := range sn.spans {
		x := &sn.spans[i]
		if x.holds(a, b) && x.stop != len(sn.stops)-1 && (best < 0 || x.end-x.start < sn.spans[best].end-sn.spans[best].start) {
			best = i
		}
	}
	if best >= 0 {
		sn.cur, sn.prim = sn.spans[best].stop, best
		c.Invalidate()
	}
}

// snippetKey handles Tab, Shift+Tab and Escape in snippet mode.
func (c *CodeEditor) snippetKey(e *KeyEvent) bool {
	if c.snip == nil || !e.Pressed || c.readOnly {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	switch {
	case e.Key == window.KeyTab && (m == 0 || m == window.ModShift):
		c.tabEsc = false
		if c.preedit != "" {
			return true // the input method's text stays where it is
		}
		c.CloseCompletions()
		if m == 0 {
			c.snippetStep(1)
		} else {
			c.snippetStep(-1)
		}
	case e.Key == window.KeyEscape && m == 0:
		c.tabEsc = false
		c.EndSnippet()
	default:
		return false
	}
	return true
}

// snippetStep selects the next stop (dir 1) or the one before (-1).
// Reaching the last one ends the mode.
func (c *CodeEditor) snippetStep(dir int) {
	sn := c.snip
	for i := sn.cur + dir; i >= 0 && i < len(sn.stops); i += dir {
		k := sn.live(i)
		if k < 0 {
			continue
		}
		sn.cur, sn.prim = i, k
		if i == len(sn.stops)-1 {
			c.EndSnippet()
		}
		c.selectStop(sn.spans[k].start, sn.spans[k].end)
		c.showChoices()
		return
	}
	if dir > 0 { // the last stop's text is gone
		c.EndSnippet()
		c.selectStop(sn.end, sn.end)
	}
}

func (c *CodeEditor) selectStop(a, b int) {
	c.buf.Seal()
	c.anchor.Set(a)
	c.caret.Set(b)
	c.hasPrefer = false
	c.resetBlink()
	c.sync(true)
}

// showChoices shows the current stop's choices, if it has any, in the
// completion list.
func (c *CodeEditor) showChoices() {
	sn := c.snip
	r := c.root
	if sn == nil || r == nil || c.Theme() == nil || len(sn.choices[sn.cur]) == 0 {
		return
	}
	c.CloseCompletions()
	x := sn.spans[sn.prim]
	cp := c.newCompletions()
	cp.choice, cp.word, cp.stop = true, x.start, c.slice(x.start, x.end)
	for _, s := range sn.choices[sn.cur] {
		cp.items = append(cp.items, CompletionItem{Label: s})
	}
	c.comp = cp
	if !c.refilterCompletions(true) {
		return
	}
	if i := slices.Index(sn.choices[sn.cur], c.slice(x.start, x.end)); i >= 0 {
		cp.list.Select(i)
	}
	cp.layer = &Layer{Widget: cp.list, Side: window.PopupBelow, Owner: c}
	c.placeCompletions()
	r.Push(cp.layer)
	c.placeCompletions()
	c.announceCompletion()
}

// choiceStands reports whether the choices still belong to the
// selection: the current stop's whole text.
func (c *CodeEditor) choiceStands() bool {
	sn := c.snip
	if sn == nil || c.readOnly {
		return false
	}
	a, b := c.Selection()
	x := sn.spans[sn.prim]
	return x.stop == sn.cur && a == x.start && b == x.end
}

// acceptChoice puts s in place of the current stop's text.
func (c *CodeEditor) acceptChoice(s string) {
	ok := c.choiceStands()
	c.CloseCompletions()
	if !ok {
		return
	}
	x := c.snip.spans[c.snip.prim]
	c.buf.Seal()
	c.replace(x.start, x.end, c.lineBreaks(s))
	c.buf.Seal()
	c.sync(true)
}

// paintSnippet boxes the stops on line ln, laid out as row, whose top is
// y: the current stop and its mirrors in the accent colour, the other
// stops fainter, and where the caret ends up muted. An empty stop is a
// short line below its place.
func (c *CodeEditor) paintSnippet(p *Painter, row *codeRow, ln int, ox, y float64) {
	sn := c.snip
	if sn == nil {
		return
	}
	ls, le := c.buf.LineStart(ln), c.buf.LineEnd(ln)
	lh := c.lineH()
	t := p.Theme
	for i := range sn.spans {
		x := &sn.spans[i]
		if x.dead || x.start > le || x.end < ls {
			continue
		}
		cur, final := x.stop == sn.cur, x.stop == len(sn.stops)-1
		a, b := max(x.start, ls), min(x.end, le)
		x0, x1 := c.spanX(row, ln, a, b)
		// Text being composed at the end of the current stop is in it.
		if cur && row.shift > 0 && b == c.caret.Offset() {
			if s := row.spans(row.leftEdge(row.at), row.rightEdge(row.at+row.shift)); len(s) > 0 {
				if a == b {
					x0, x1 = s[0].lo, s[len(s)-1].hi
				}
				x0, x1 = min(x0, s[0].lo), max(x1, s[len(s)-1].hi)
			}
		}
		if x1-x0 < 1 {
			if x.start < ls && a == b {
				continue // a stop from above, nothing of it here
			}
			// An empty stop, or one that only holds a line break.
			col := t.Accent
			switch {
			case final:
				col = t.TextMuted
			case !cur:
				col = t.Accent.WithAlpha(170)
			}
			// A tick below the place, unlike the caret.
			half := c.cellW() * 0.4
			p.Fill(gfx.Rect{X: ox + x0 - half, Y: y + lh - 2, W: 2 * half, H: 2}, col)
			continue
		}
		r := gfx.Rect{X: ox + x0, Y: y + 0.5, W: x1 - x0, H: lh - 1}
		fill, line := t.Accent.WithAlpha(30), t.Accent.WithAlpha(160)
		switch {
		case cur:
			fill, line = t.Accent.WithAlpha(46), t.Accent
		case final:
			fill, line = t.TextMuted.WithAlpha(22), t.TextMuted.WithAlpha(150)
		}
		p.Fill(r, fill)
		p.StrokeRound(r, 2, 1, line)
	}
}
