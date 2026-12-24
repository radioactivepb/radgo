package widget

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/fuzzy"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// codeCompLimit is the most completions a CodeEditor keeps of one
// list (ShowCompletions); the rest are dropped.
const codeCompLimit = 5000

// Bounds of the completion list: the rows it shows before it scrolls,
// how far back the word being completed may start, and how much of a
// label or detail is drawn.
const (
	codeCompRows   = 10
	codeWordReach  = 256
	codeCompLabel  = 200
	codeCompWidthN = 200 // the items measured for the list's width
)

// CompletionItem is one completion offered by a CodeEditor's OnComplete
// or ShowCompletions. Its fields map onto a language server's
// CompletionItem: Label, Detail, insertText (Text), filterText (Filter)
// and textEdit's range (HasRange, Start and End, converted to byte
// offsets with buffer.UTF16 and the OffsetUnits of the Snapshot taken
// when OnComplete was called, as the range is in that text).
type CompletionItem struct {
	// Label is what the list shows, and what is inserted when Text is
	// empty.
	Label string
	// Detail, if set, shows muted at the right of the row: a type or a
	// signature.
	Detail string
	// Text, if set, is inserted in place of Label. It is inserted as it
	// is: snippet placeholders are not expanded (see Snippet).
	Text string
	// Snippet, if set, is inserted in place of Text and Label, with its
	// tab stops, as InsertSnippet does: a language server's snippet,
	// parsed.
	//
	// Experimental: may change in any release.
	Snippet *Snippet
	// Filter, if set, is matched against the typed word in place of
	// Label.
	Filter string
	// HasRange says the item replaces bytes [Start, End) of the text as
	// it was when the completions were asked for. The editor moves the
	// range through the edits made since, End moving on with what is
	// typed at the caret after Complete asked. Without it, or
	// when the range does not hold the offset asked at, the item
	// replaces the word before the caret (letters, digits and
	// underscores).
	HasRange   bool
	Start, End int
	// Data is the application's own, such as the language server's
	// item, for OnCompleted.
	Data any
}

// codeComp is a CodeEditor's completion list while it shows.
type codeComp struct {
	items        []CompletionItem
	starts, ends []int // each item's range, following edits; starts[i] < 0 for none
	word         int   // where the word being completed starts, following edits
	query        string
	hits         []int // indices into items, best first
	list         *List
	layer        *Layer
	m            *fuzzy.Matcher
	choice       bool // the items are a snippet stop's choices
	moved        bool // the user has moved the highlight
	recheck      bool // choices: checkCompletions is posted
}

// codeWordRune reports whether r is part of a word for completion.
func codeWordRune(r rune) bool { return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) }

// codeAllWord reports whether s is made of word runes only.
func codeAllWord(s string) bool {
	for _, r := range s {
		if !codeWordRune(r) {
			return false
		}
	}
	return true
}

// wordStart returns where the word that ends at off starts, looking
// back at most codeWordReach bytes on off's line.
func (c *CodeEditor) wordStart(off int) int {
	ls := c.buf.LineStart(c.buf.LineOf(off))
	from := max(ls, off-codeWordReach)
	b := c.buf.Slice(from, off)
	for len(b) > 0 {
		r, n := utf8.DecodeLastRune(b)
		if r == utf8.RuneError && n <= 1 || !codeWordRune(r) {
			break
		}
		b = b[:len(b)-n]
	}
	return from + len(b)
}

// Complete asks OnComplete for the completions at the caret and shows
// them, as Ctrl+Space does. It does nothing without OnComplete, in a
// read-only editor or with text selected.
func (c *CodeEditor) Complete() {
	if c.OnComplete == nil || c.readOnly {
		return
	}
	c.flush()
	if c.hasSelection() {
		return
	}
	p := c.caret.Offset()
	// An asynchronous answer (ShowCompletions later) maps its item
	// ranges through the edits recorded here since (#316, #49).
	c.compAsk = codeAsk{off: p, ok: true}
	if items := c.OnComplete(p); items != nil {
		c.ShowCompletions(p, items)
	}
}

// ShowCompletions shows items, the completions at offset, in a list
// under the word being typed; none closes the list. OnComplete calls it
// with what it returns; a language-server client whose OnComplete
// returns nil calls it when the server answers, on the UI goroutine
// (Root.Post), with the offset OnComplete was given. The editor moves
// that offset and the item ranges through the edits made since the
// last ask. A client drops answers to earlier asks, and calls Complete
// again to replace a list the server marked incomplete.
//
// The list is dropped, and one showing is kept, when it no longer fits
// the text: the caret has gone before offset or off its line, or what
// was typed since is not a word. As more of the word is typed the list
// narrows to the items that fuzzily match it, best first, and it closes
// when none match, when the caret leaves the word or when the editor
// loses the keyboard. Up, Down, Page Up and Page Down choose an item;
// Enter, Tab or a click inserts it; Escape closes the list. While a
// snippet's stops are being filled in, Tab goes to the next stop instead
// of taking from a list that opened by itself; after Ctrl+Space, or once
// the arrows have moved the highlight, Tab takes the item. Items past
// the 5000th are dropped.
func (c *CodeEditor) ShowCompletions(offset int, items []CompletionItem) {
	c.flush()
	if len(items) == 0 {
		c.CloseCompletions()
		return
	}
	r := c.root
	p := c.caret.Offset()
	// An answer to the last ask is in the text as it was then: move
	// offset, and below the item ranges, through the edits made since.
	// Past codeAskChanges edits the ranges are dropped and items replace
	// the word. An edit that replaced the text before offset (a paste
	// over the word, SetText) leaves the answer meaningless: it is
	// dropped. Deleting text there (Backspace) moves offset back.
	a, asked := c.compAsk, offset
	since := a.ok && a.off == offset
	if since && a.reset {
		return
	}
	if since && !a.lost {
		for _, ch := range a.changes {
			if cut := ch.Off + ch.Removed; ch.Removed > 0 && ch.Off < offset &&
				(offset < cut || offset == cut && ch.Inserted > 0) {
				return
			}
			offset = codeAdjust(offset, ch, false)
		}
	}
	if r == nil || c.readOnly || c.Theme() == nil || c.hasSelection() ||
		offset < 0 || offset > p || p-offset > codeWordReach || c.buf.LineOf(offset) != c.buf.LineOf(p) ||
		!codeAllWord(c.slice(offset, p)) {
		return
	}
	items = slices.Clone(items[:min(len(items), codeCompLimit)])
	cp := c.comp
	if cp == nil {
		cp = c.newCompletions()
	}
	cp.items, cp.word, cp.query, cp.hits = items, c.wordStart(offset), "", nil
	cp.choice = false
	cp.starts, cp.ends = make([]int, len(items)), make([]int, len(items))
	for i, it := range items {
		cp.starts[i] = -1
		if !it.HasRange || it.Start > asked || it.End < asked || it.Start < 0 || since && a.lost {
			continue
		}
		start, end, ok := it.Start, it.End, true
		if since {
			start, end, ok = a.mapRange(start, end)
		}
		if ok {
			cp.starts[i] = c.runeOff(c.clampOff(start))
			cp.ends[i] = c.runeOff(c.clampOff(max(start, end)))
		}
	}
	c.comp = cp
	if !c.refilterCompletions(true) {
		return
	}
	if cp.layer == nil {
		cp.layer = &Layer{Widget: cp.list, Side: window.PopupBelow, Owner: c}
		c.placeCompletions()
		r.Push(cp.layer)
	}
	c.placeCompletions()
}

// newCompletions makes the list.
func (c *CodeEditor) newCompletions() *codeComp {
	cp := &codeComp{}
	l := NewList(0, nil)
	l.SetFocusable(false) // the keyboard stays in the editor
	l.leftPickOnly = true
	l.NoTypeAhead = true
	l.PaintRow = c.paintCompletion
	l.Label = stringsOf(c).Suggestions
	l.OnSelect = func() {
		if i := l.SelectedIndex(); i >= 0 && c.comp == cp {
			c.acceptCompletion(i)
		}
	}
	cp.list = l
	return cp
}

// CloseCompletions closes the completion list, if it shows.
func (c *CodeEditor) CloseCompletions() {
	cp := c.comp
	if cp == nil {
		return
	}
	c.comp = nil
	// The list's own Root: the editor has none left in detachHook.
	if r := cp.list.root; cp.layer != nil && r != nil {
		r.Pop(cp.layer)
	}
}

// CompletionsShown reports whether the completion list shows.
func (c *CodeEditor) CompletionsShown() bool { return c.comp != nil }

// focusLost closes the list when the editor loses the keyboard, but for
// a press on the list itself, which clears the focus (the list cannot
// take it): the focus comes back when the list closes, or now when the
// press picked nothing.
func (c *CodeEditor) focusLost() {
	cp, r := c.comp, c.root
	if cp == nil {
		return
	}
	if r == nil || r.buttons == 0 || !cp.list.hovered {
		// The keyboard is on its way elsewhere, such as to a command
		// palette: closing the list must not give it back here.
		if cp.layer != nil {
			cp.layer.cleared = true
		}
		c.CloseCompletions()
		return
	}
	r.Post(func() {
		if c.comp == cp && r.Focus() == nil && c.root == r {
			r.SetFocus(c)
		}
	})
}

// codeAskChanges is how many buffer changes after an ask are kept to
// map an asynchronous answer's item ranges; past it they are dropped.
const codeAskChanges = 64

// codeAsk is where Complete last asked OnComplete, and the buffer
// changes made since, in order (#49).
type codeAsk struct {
	off     int
	ok      bool
	lost    bool // more than codeAskChanges changes were made
	reset   bool // SetText replaced the text: answers are dropped
	changes []buffer.Change
}

// mapRange moves an item range [start, end), in the text at the ask,
// through the changes made since. End past the ask's offset takes in
// text typed at the caret since; End at the offset stays before it, as
// Start at the offset does. Start before the offset moves on with text
// inserted right before it, staying at the word's start. ok is false
// when a change replaced text across either end, or the whole range,
// or deleted all of a range that was not empty, so the range no longer
// means anything.
func (a *codeAsk) mapRange(start, end int) (int, int, bool) {
	startAfter, after, empty := start < a.off, end > a.off, start == end
	for _, ch := range a.changes {
		if ch.Removed > 0 {
			cut := ch.Off + ch.Removed
			if ch.Off < start && start < cut || ch.Off < end && end < cut ||
				ch.Inserted > 0 && ch.Off <= start && end <= cut && start < end {
				return 0, 0, false
			}
		}
		start = codeAdjust(start, ch, startAfter && ch.Removed == 0)
		end = codeAdjust(end, ch, after)
	}
	return start, end, start < end || empty
}

// adjustCompletions moves the list's offsets through a change.
func (c *CodeEditor) adjustCompletions(ch buffer.Change) {
	if a := &c.compAsk; a.ok && !a.lost {
		if len(a.changes) == codeAskChanges {
			a.lost, a.changes = true, nil
		} else {
			a.changes = append(a.changes, ch)
		}
	}
	cp := c.comp
	if cp == nil {
		return
	}
	if r := c.root; cp.choice && !cp.recheck && r != nil {
		// A program's edit, such as a late import: the list follows the
		// stop, or closes with it, without waiting for an event.
		cp.recheck = true
		r.Post(func() {
			cp.recheck = false
			if c.comp == cp && c.root == r {
				c.flush()
				c.checkCompletions()
			}
		})
	}
	cp.word = codeAdjust(cp.word, ch, false)
	for i, s := range cp.starts {
		if s >= 0 {
			cp.starts[i] = codeAdjust(s, ch, false)
			cp.ends[i] = codeAdjust(cp.ends[i], ch, true)
		}
	}
}

// checkCompletions closes the list when the caret has left the word,
// and narrows it to what was typed (after each event).
func (c *CodeEditor) checkCompletions() {
	cp := c.comp
	if cp == nil {
		return
	}
	if cp.choice {
		if !c.choiceStands() {
			c.CloseCompletions()
			return
		}
		cp.word = c.snip.spans[c.snip.prim].start
		c.placeCompletions()
		return
	}
	p := c.caret.Offset()
	if c.hasSelection() || c.readOnly || p < cp.word || p-cp.word > codeWordReach ||
		c.buf.LineOf(p) != c.buf.LineOf(cp.word) || !codeAllWord(c.slice(cp.word, p)) {
		c.CloseCompletions()
		return
	}
	if c.refilterCompletions(false) {
		c.placeCompletions()
	}
}

// typedForCompletion asks for completions after s was typed, when it
// ends in one of CompleteOn or begins a word with AutoComplete.
func (c *CodeEditor) typedForCompletion(s string) {
	if c.OnComplete == nil || c.readOnly || s == "" {
		return
	}
	if c.comp != nil {
		if codeAllWord(s) {
			return // checkCompletions narrows the list
		}
		c.CloseCompletions()
	}
	c.compByKey = false // a list from here on opens by itself
	last, _ := utf8.DecodeLastRuneInString(s)
	if last != utf8.RuneError && strings.ContainsRune(c.CompleteOn, last) {
		c.Complete()
		return
	}
	if !c.AutoComplete || !codeAllWord(s) {
		return
	}
	p := c.caret.Offset()
	if c.wordStart(p) == p-len(s) {
		c.Complete()
	}
}

// refilterCompletions narrows the list to the items that match the
// word typed so far. It closes the list and reports false when none
// match.
func (c *CodeEditor) refilterCompletions(force bool) bool {
	cp := c.comp
	q := ""
	if !cp.choice { // choices are all offered
		q = c.slice(cp.word, c.caret.Offset())
	}
	if !force && q == cp.query && cp.hits != nil {
		return true
	}
	cp.query = q
	cp.hits = cp.hits[:0]
	pat, err := fuzzy.Compile(q, nil)
	if err != nil || pat.Empty() {
		for i := range cp.items {
			cp.hits = append(cp.hits, i)
		}
	} else {
		if cp.m == nil {
			cp.m = pat.NewMatcher()
		} else {
			cp.m.Reset(pat)
		}
		ranked, err := cp.m.RankFunc(len(cp.items), func(i int) string {
			if f := cp.items[i].Filter; f != "" {
				return f
			}
			return cp.items[i].Label
		}, nil)
		if err == nil {
			for _, h := range ranked {
				cp.hits = append(cp.hits, h.Index)
			}
		}
	}
	if len(cp.hits) == 0 {
		c.CloseCompletions()
		return false
	}
	l := cp.list
	l.RowHeight = c.lineH() + 6
	l.SetCount(len(cp.hits))
	l.Select(0)
	cp.moved = false
	h := float64(min(len(cp.hits), codeCompRows)) * l.RowHeight
	cols := 16
	for _, i := range cp.hits[:min(len(cp.hits), codeCompWidthN)] {
		it := cp.items[i]
		n := min(utf8.RuneCountInString(it.Label), codeCompLabel)
		if it.Detail != "" {
			n += 3 + min(utf8.RuneCountInString(it.Detail), codeCompLabel)
		}
		cols = max(cols, n)
	}
	w := min(560, float64(cols+2)*c.cellW()+2*c.Theme().Padding)
	if l.MinW != w || l.MinH != h {
		l.MinW, l.MaxW, l.MinH, l.MaxH = w, w, h, h
		l.Relayout()
	}
	l.Invalidate()
	return true
}

// placeCompletions puts the list under the start of the word.
func (c *CodeEditor) placeCompletions() {
	cp := c.comp
	if cp == nil || cp.layer == nil || c.Theme() == nil {
		return
	}
	ln := c.buf.LineOf(cp.word)
	if c.lineHidden(ln) {
		return // folding closes the list
	}
	ox, oy := c.origin()
	wr := c.WindowRect()
	r := c.row(ln)
	x := r.caretAt(r.leftEdge(c.lineByte(r, ln, cp.word))) // under the word, past a hint before it
	a := gfx.Rect{X: wr.X + ox + x - c.Theme().Padding, Y: wr.Y + oy + c.lineTop(ln), W: 1, H: c.lineH()}
	l := cp.layer
	if l.Anchor == a {
		return
	}
	l.Anchor = a
	if l.win != nil {
		l.pw = -1 // Reposition the popup window
	}
	if r := c.root; r != nil {
		r.needLayout = true
		r.dirty = true
	}
	cp.list.Invalidate()
}

// completionKey handles Ctrl+Space and the keys of an open list.
func (c *CodeEditor) completionKey(e *KeyEvent) bool {
	if !e.Pressed {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if e.Key == window.KeySpace && m == window.ModCtrl && c.OnComplete != nil {
		c.compByKey = true
		c.Complete()
		return true
	}
	cp := c.comp
	if cp == nil || m != 0 {
		return false
	}
	l := cp.list
	cur, n := max(0, l.SelectedIndex()), len(cp.hits)
	// Tab means "next stop" in a snippet: a list that opened on its own
	// must not take it and insert something not asked for, such as an
	// item that adds an import.
	if e.Key == window.KeyTab && c.snip != nil && !cp.choice && !cp.moved && !c.compByKey {
		return false // for snippetKey, which closes the list
	}
	switch e.Key {
	case window.KeyUp, window.KeyDown, window.KeyPageUp, window.KeyPageDown:
		cp.moved = true
	}
	switch e.Key {
	case window.KeyUp:
		l.Select((cur - 1 + n) % n)
	case window.KeyDown:
		l.Select((cur + 1) % n)
	case window.KeyPageUp:
		l.Select(max(0, cur-codeCompRows+1))
	case window.KeyPageDown:
		l.Select(min(n-1, cur+codeCompRows-1))
	case window.KeyEnter, window.KeyKPEnter, window.KeyTab:
		c.acceptCompletion(cur)
	case window.KeyEscape:
		c.CloseCompletions()
	default:
		return false
	}
	return true
}

// acceptCompletion inserts shown item i and closes the list.
func (c *CodeEditor) acceptCompletion(i int) {
	cp := c.comp
	if cp == nil || i < 0 || i >= len(cp.hits) {
		return
	}
	k := cp.hits[i]
	it := cp.items[k]
	if cp.choice {
		c.acceptChoice(it.Label)
		return
	}
	p := c.caret.Offset()
	a, b := cp.word, p
	if s := cp.starts[k]; s >= 0 {
		a, b = min(s, p), max(cp.ends[k], p)
	}
	s := it.Text
	if s == "" {
		s = it.Label
	}
	c.CloseCompletions()
	if c.readOnly {
		return
	}
	if it.Snippet != nil {
		c.InsertSnippet(a, b, *it.Snippet)
	} else {
		c.buf.Seal()
		if a == b && s == "" {
			return
		}
		a, s = c.snippetTrim(a, b, c.lineBreaks(s))
		if a == b && s == "" {
			c.anchor.Set(b) // all of it stood there
			c.caret.Set(b)
		}
		c.replace(a, b, s)
		c.buf.Seal()
		c.sync(true)
	}
	if c.OnCompleted != nil {
		c.OnCompleted(it)
	}
}

// codeCut cuts s to n runes for display.
func codeCut(s string, n int) string {
	if len(s) <= n {
		return s
	}
	i := 0
	for k := range s {
		if i == n {
			return s[:k] + "…"
		}
		i++
	}
	return s
}

// paintCompletion draws row i of the list: the label in the editor's
// font, and the detail muted at the right.
func (c *CodeEditor) paintCompletion(p *Painter, i int, r gfx.Rect, st RowState) {
	cp := c.comp
	if cp == nil || i >= len(cp.hits) {
		return
	}
	it := cp.items[cp.hits[i]]
	t := p.Theme
	f := c.face()
	col, mc := t.Text, t.TextMuted
	if st.Selected {
		col, mc = t.SelectionText, t.SelectionText
	}
	pad := t.Padding * 0.75
	lay := f.Layout(codeCut(strings.ReplaceAll(it.Label, "\n", " "), codeCompLabel), text.Options{Align: text.AlignLeft})
	p.Save()
	p.Clip(gfx.Rect{X: r.X + pad, Y: r.Y, W: max(1, r.W-2*pad), H: r.H})
	p.DrawLayout(lay, r.X+pad, r.Y+(r.H-lay.Height)/2, col)
	if it.Detail != "" {
		d := f.Layout(codeCut(strings.ReplaceAll(it.Detail, "\n", " "), codeCompLabel), text.Options{Align: text.AlignLeft})
		x := max(r.X+pad+lay.Width+2*c.cellW(), r.X+r.W-pad-d.Width)
		p.DrawLayout(d, x, r.Y+(r.H-d.Height)/2, mc)
	}
	p.Restore()
}
