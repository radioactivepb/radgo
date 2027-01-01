package widget

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/text/buffer"
	"git.radon.win/radon/radgo/radlib/text/fuzzy"

	"git.radon.win/radon/radgo/radui/a11y"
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
	choice       bool      // the items are a snippet stop's choices
	stop         string    // choices: the stop's text when the list opened
	moved        bool      // the user has moved the highlight
	guard        codeGuard // the word and the ranges the items replace
	recheck      bool      // checkCompletions is posted
}

// codeGuard follows the text [lo, hi) that a completion list, or the ask
// for one, is about, and notes what a program did to it (#469). Edits the
// editor makes for the user at the caret move it; any other change to
// that text means that an item would replace something it was not offered
// for.
type codeGuard struct {
	lo, hi int
	tail   int  // where a program first inserted at hi, or -1
	broken bool // a program changed the text in [lo, hi)
}

// change moves g through ch; own says the editor made it for the user.
func (g *codeGuard) change(ch buffer.Change, own bool) {
	if !own {
		switch {
		case ch.Removed > 0 && ch.Off < g.hi && ch.Off+ch.Removed > g.lo,
			ch.Inserted > 0 && g.lo <= ch.Off && ch.Off < g.hi:
			g.broken = true
		case ch.Inserted > 0 && ch.Off == g.hi && (g.tail < 0 || ch.Off < g.tail):
			// Behind the caret until the caret is past it: a program
			// may insert here and move the caret back (a closing
			// bracket).
			g.tail = ch.Off
		}
	}
	g.lo = codeAdjust(g.lo, ch, false)
	g.hi = codeAdjust(g.hi, ch, own)
	if g.tail >= 0 {
		g.tail = codeAdjust(g.tail, ch, own)
	}
}

// lost reports whether, with the caret at p, what would be replaced is no
// longer what was being completed.
func (g *codeGuard) lost(p int) bool { return g.broken || g.tail >= 0 && p > g.tail }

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
// read-only editor, with text selected or with several cursors.
func (c *CodeEditor) Complete() {
	if c.OnComplete == nil || c.readOnly {
		return
	}
	c.flush()
	if c.hasSelection() || len(c.more) > 0 {
		return
	}
	p := c.caret.Offset()
	// An asynchronous answer (ShowCompletions later) maps its item
	// ranges through the edits recorded here since (#316, #49).
	c.compAsk = codeAsk{off: p, ok: true, guard: codeGuard{lo: p, hi: p, tail: -1}}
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
// An answer to an ask is dropped when the editor has lost the keyboard
// since, and the list does not open over what has it now.
//
// The list is dropped, and one showing is kept, when it no longer fits
// the text: the caret has gone before offset or off its line, what was
// typed since is not a word, or the caret is past text that the program
// has since inserted at it. As more of the word is typed the list
// narrows to the items that fuzzily match it, best first, and it closes
// when none match, when the caret leaves the word or when the editor
// loses the keyboard. It closes too when the program selects text or
// moves the caret out of the word (Select, SelectAll, GoToLine), or
// changes the word or other text that an item would replace (Replace,
// Undo, an edit on the Buffer and so on); edits elsewhere leave it
// open. Once any of that has happened no item is inserted: the key that
// would have taken one goes to the editor. Up, Down, Page Up and Page
// Down choose an item; Enter, Tab or a click inserts it; Escape closes
// the list. While a snippet's stops are being filled in, Tab goes to the
// next stop instead of taking from a list that opened by itself; after
// Ctrl+Space, or once the arrows have moved the highlight, Tab takes the
// item. Items past the 5000th are dropped.
//
// To screen readers the list's items are named by their labels and
// described by their details. The arrow keys, and Ctrl+Space, take a
// screen reader to the highlighted item while the keyboard stays in the
// editor, and typing brings it back to the text; a list that opens by
// itself has its highlighted item announced.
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
	// So is an answer when the caret is now past text that a program
	// inserted at it, which an item would replace as if it were typed.
	if since && (a.reset || a.guard.lost(p)) {
		return
	}
	if since && !a.lost {
		for _, ch := range a.changes {
			if cut := ch.Off + ch.Removed; ch.Removed > 0 && ch.Off < offset &&
				(offset < cut || offset == cut && ch.Inserted > 0) {
				return
			}
			offset = codeAdjust(offset, ch.Change, false)
		}
	}
	if r == nil || c.readOnly || c.Theme() == nil || c.hasSelection() || len(c.more) > 0 ||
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
	cp.guard = codeGuard{lo: cp.word, hi: p, tail: -1}
	for i, s := range cp.starts {
		if s >= 0 {
			cp.guard.lo, cp.guard.hi = min(cp.guard.lo, s), max(cp.guard.hi, cp.ends[i])
		}
	}
	c.comp = cp
	if !c.refilterCompletions(true) {
		return
	}
	// The list Ctrl+Space asked for puts a screen reader on its first
	// row; one that opens while typing leaves it in the text, and says
	// what Enter would take.
	cp.list.accPointed, c.compPoint = c.compPoint, false
	if cp.layer == nil {
		cp.layer = &Layer{Widget: cp.list, Side: window.PopupBelow, Owner: c}
		// The editor may move with the list open, as a dock's panel
		// does when another opens above it.
		l := cp.layer
		l.follow = func() gfx.Rect { c.placeCompletions(); return l.Anchor }
		c.placeCompletions()
		r.Push(cp.layer)
		if !cp.list.accPointed {
			c.announceCompletion()
		}
	}
	c.placeCompletions()
}

// announceCompletion has a screen reader say the highlighted item of a
// list that just opened.
func (c *CodeEditor) announceCompletion() {
	cp, r := c.comp, c.root
	if cp == nil || r == nil {
		return
	}
	it, ok := cp.shown(cp.list.SelectedIndex())
	if !ok {
		return
	}
	s := it.Label
	if it.Detail != "" {
		s += ", " + it.Detail
	}
	r.Announce(oneLine(s), a11y.Polite)
}

// shown returns item i of the list as it shows.
func (cp *codeComp) shown(i int) (CompletionItem, bool) {
	if i < 0 || i >= len(cp.hits) {
		return CompletionItem{}, false
	}
	return cp.items[cp.hits[i]], true
}

// accKeyList is the completion list: the arrow keys move its highlight
// while the keyboard stays in the editor.
func (c *CodeEditor) accKeyList() *List {
	if cp := c.comp; cp != nil {
		return cp.list
	}
	return nil
}

// newCompletions makes the list.
func (c *CodeEditor) newCompletions() *codeComp {
	cp := &codeComp{}
	l := NewList(0, nil)
	l.SetFocusable(false) // the keyboard stays in the editor
	l.leftPickOnly = true
	l.NoTypeAhead = true
	l.PaintRow = c.paintCompletion
	// What screen readers call a row; PaintRow draws it.
	l.Text = func(i int) string {
		it, _ := cp.shown(i)
		return oneLine(it.Label)
	}
	l.accessHook = func(i int, n *a11y.Node) {
		it, _ := cp.shown(i)
		n.Description = oneLine(it.Detail)
	}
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
// press picked nothing. An answer still on its way is dropped.
func (c *CodeEditor) focusLost() {
	cp, r := c.comp, c.root
	if r == nil || r.buttons == 0 || cp == nil || !cp.list.hovered {
		c.compAsk.reset = true
	}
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
	reset   bool // SetText, a drop or a screen reader's edit: answers are dropped
	changes []codeChange
	guard   codeGuard // the caret, for what a program inserts there
}

// codeChange is a change made since an ask; own says the editor made it
// for the user.
type codeChange struct {
	buffer.Change
	own bool
}

// mapRange moves an item range [start, end), in the text at the ask,
// through the changes made since. End past the ask's offset takes in
// text typed at the caret since; End at the offset stays before it, as
// Start at the offset does. Start before the offset moves on with text
// inserted right before it, staying at the word's start. End does not
// take in what a program inserts at it. ok is false when a change
// replaced text across either end, or the whole range, or deleted all
// of a range that was not empty, or when a line break, or any text of a
// program's, was put inside it, so the range no longer means anything.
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
		if ch.Inserted > 0 && (!ch.own || ch.InsertedLines > 0) && ch.Off < end &&
			(start < ch.Off || start == ch.Off && !startAfter) {
			return 0, 0, false
		}
		start = codeAdjust(start, ch.Change, startAfter && ch.Removed == 0)
		end = codeAdjust(end, ch.Change, after && ch.own)
	}
	return start, end, start < end || empty
}

// adjustCompletions moves the list's offsets through a change.
func (c *CodeEditor) adjustCompletions(ch buffer.Change) {
	own := c.ownEdit
	if a := &c.compAsk; a.ok {
		a.guard.change(ch, own)
		if !a.lost {
			if len(a.changes) == codeAskChanges {
				a.lost, a.changes = true, nil
			} else {
				a.changes = append(a.changes, codeChange{ch, own})
			}
		}
	}
	cp := c.comp
	if cp == nil {
		return
	}
	cp.guard.change(ch, own)
	cp.word = codeAdjust(cp.word, ch, false)
	for i, s := range cp.starts {
		if s >= 0 {
			cp.starts[i] = codeAdjust(s, ch, false)
			cp.ends[i] = codeAdjust(cp.ends[i], ch, own)
		}
	}
	// A program's edit need not come with an event, and its caret may
	// still move: look once it is done, so that a stale list goes away.
	if r := c.root; r != nil && !cp.recheck {
		cp.recheck = true
		r.Post(func() {
			cp.recheck = false
			if c.comp == cp && c.root == r {
				c.checkCompletions()
			}
		})
	}
}

// checkCompletions closes the list when the caret has left the word or
// the program changed what the list is for, and narrows it to what was
// typed. It runs after each event, after the program moves the caret or
// edits, and before a key or a click acts on the list, which may come
// after neither.
func (c *CodeEditor) checkCompletions() {
	cp := c.comp
	if cp == nil {
		return
	}
	c.flush()
	if cp.choice {
		// A choice replaces the stop's whole text, which must not have
		// taken in a program's since (#469).
		if !c.choiceStands() || c.SelectedText() != cp.stop {
			c.CloseCompletions()
			return
		}
		cp.word = c.snip.spans[c.snip.prim].start
		c.placeCompletions()
		return
	}
	p := c.caret.Offset()
	if c.hasSelection() || c.readOnly || cp.guard.lost(p) || p < cp.word || p-cp.word > codeWordReach ||
		c.buf.LineOf(p) != c.buf.LineOf(cp.word) || !codeAllWord(c.slice(cp.word, p)) {
		c.CloseCompletions()
		return
	}
	cp.guard.hi = max(cp.guard.hi, p)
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
	c.compPoint = false // typing goes on: a screen reader stays in the text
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

// completionPreselecter is the Data of an item that is selected, not the
// first, while nothing of the word is typed: widget/lspedit's for the
// item a language server preselects.
type completionPreselecter interface{ CompletionPreselected() bool }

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
	sel := 0
	if q == "" {
		sel = max(0, slices.IndexFunc(cp.hits, func(i int) bool {
			p, ok := cp.items[i].Data.(completionPreselecter)
			return ok && p.CompletionPreselected()
		}))
	}
	l.Select(sel)
	cp.moved, l.accPointed = false, false // typing goes on in the text
	c.sizeCompletions()
	l.Invalidate()
	return true
}

// sizeCompletions sizes the list's rows and the list for the items it
// shows and the font they are drawn in.
func (c *CodeEditor) sizeCompletions() {
	cp := c.comp
	if cp == nil || c.Theme() == nil {
		return
	}
	l := cp.list
	l.RowHeight = c.lineH() + 6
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
		// The highlighted row stays in the view the list is getting.
		l.s.view, l.s.content = Size{w, h}, Size{w, float64(len(cp.hits)) * l.RowHeight}
		l.ScrollToRow(l.SelectedIndex())
	}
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
		c.compByKey, c.compPoint = true, true
		c.Complete()
		return true
	}
	c.checkCompletions() // the program may have moved the caret or edited
	cp := c.comp
	if cp == nil || m != 0 || c.preedit != "" { // an item would go in beside what is being composed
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
		cp.moved, l.accPointed = true, true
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
	// A click comes to the list, not through the editor's events: look
	// again, and take the clicked item only if it is still offered.
	k := cp.hits[i]
	c.checkCompletions()
	if c.comp != cp || !slices.Contains(cp.hits, k) {
		return
	}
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
